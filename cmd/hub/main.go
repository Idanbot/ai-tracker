package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Idanbot/ai-tracker/internal/alerts"
	"github.com/Idanbot/ai-tracker/internal/analytics"
	"github.com/Idanbot/ai-tracker/internal/api"
	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/ingest"
	"github.com/Idanbot/ai-tracker/internal/metrics"
	"github.com/Idanbot/ai-tracker/internal/poller"
	"github.com/Idanbot/ai-tracker/internal/sqlitecopy"
	"github.com/Idanbot/ai-tracker/internal/store"
)

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to YAML config file")
	dbPath := flag.String("db", "", "override SQLite database path")
	listen := flag.String("listen", "", "override listen address")
	webDir := flag.String("web-dir", "", "override static web build directory")
	demoSeed := flag.Bool("demo-seed", false, "populate realistic demo data (useful for previews and audits)")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *webDir != "" {
		cfg.WebDir = *webDir
	}

	s, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer s.Close()

	// Restore Web UI settings persisted across restarts, preserving defaults for newly added fields.
	savedSettings := cfg.ToRuntimeSettings()
	if found, err := s.LoadSettingJSON("runtime_settings", &savedSettings); err == nil && found {
		if err := cfg.ApplyRuntimeSettings(savedSettings); err != nil {
			log.Printf("warning: ignored invalid persisted runtime_settings: %v", err)
		}
	}

	if *demoSeed {
		if err := api.SeedDemoData(s, cfg, time.Now().UTC()); err != nil {
			log.Fatalf("seed demo data: %v", err)
		}
	}

	var srvRef *api.Server
	getCfg := func() *config.Config {
		if srvRef != nil {
			return srvRef.GetConfig()
		}
		return cfg
	}

	tg := &alerts.TelegramClient{
		BotToken:   cfg.Telegram.BotToken,
		ChatID:     cfg.Telegram.ChatID,
		APIBaseURL: cfg.Telegram.APIBaseURL,
	}
	alertEng := alerts.NewEngine(s, getCfg, tg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	onPollEvent := func(provider string, rec analytics.ReconciliationResult, health store.ProviderHealth) {
		now := time.Now().UTC()
		alertEng.HandlePollEvent(ctx, now, provider, rec, health)
		_, _ = alertEng.FlushPending(ctx, now)
	}

	pollers := []poller.Poller{
		&poller.CodexPoller{Binary: cfg.Providers["codex"].CLIBinary},
		&poller.AgyPoller{Binary: cfg.Providers["antigravity"].CLIBinary},
		&poller.OpenCodePoller{
			Store: s,
			GetConfig: func() config.ProviderConf {
				return getCfg().Providers["opencode"]
			},
			APIKey: func() string {
				return getCfg().OpenCodeGoAPIKey
			},
			UsageURL: cfg.OpenCodeUsageURL,
		},
		poller.ClaudePoller{},
	}
	sched := poller.NewScheduler(s, getCfg, pollers, nil, nil, onPollEvent)
	exp := metrics.NewExporter()
	srvRef = api.NewServer(cfg, s, sched, alertEng, exp, cfg.WebDir)

	if !*demoSeed {
		go sched.Run(ctx)
		go runHermesWatcher(ctx, s, getCfg)
		if strings.ToLower(strings.TrimSpace(os.Getenv("AI_TRACKER_LOCAL_SCAN"))) != "false" {
			go runLocalHostWatcher(ctx, s, getCfg)
		}
		go runAlertLoop(ctx, s, alertEng, getCfg)
		go runVersionChecker(ctx, s, sched, alertEng, getCfg)
	}

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srvRef.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("ai-tracker-hub listening on %s (tz=%s, web=%s)", cfg.Listen, cfg.Timezone, cfg.WebDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

func runHermesWatcher(ctx context.Context, s *store.Store, getCfg func() *config.Config) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	poll := func() {
		cfg := getCfg()
		if !cfg.Hermes.Enabled || cfg.Hermes.DataDir == "" {
			return
		}
		dbPath := filepath.Join(cfg.Hermes.DataDir, "state.db")
		if _, err := os.Stat(dbPath); err != nil {
			return
		}
		sig := sqlitecopy.FileSignature(dbPath)
		prevSig, _ := s.GetCursor("sig:hermes:state.db")
		if sig != "" && sig == prevSig {
			return
		}
		var sinceUnix int64
		if cur, err := s.GetCursor("hermes:state.db"); err == nil && cur != "" {
			for _, ch := range cur {
				if ch >= '0' && ch <= '9' {
					sinceUnix = sinceUnix*10 + int64(ch-'0')
				}
			}
		}
		res, err := ingest.ParseHermesDB(dbPath, "homelab", cfg.Hermes.ProviderFilter, sinceUnix)
		if err != nil {
			log.Printf("hermes watcher error: %v", err)
			_ = s.InsertActivityLog(store.ActivityLog{
				Level:    "error",
				Provider: "opencode",
				Source:   "hermes",
				Summary:  "Hermes state.db read failed",
				Details:  err.Error(),
			})
			return
		}
		if res.SchemaDrift {
			h, _ := s.GetProviderHealth("opencode")
			h.SchemaDriftDetected = true
			h.LastError = res.DriftDetail
			_ = s.UpsertProviderHealth(h)
			_ = s.InsertActivityLog(store.ActivityLog{
				Level:    "warn",
				Provider: "opencode",
				Source:   "hermes",
				Summary:  "Hermes state.db schema drift detected",
				Details:  res.DriftDetail,
			})
			return
		}
		inserted := 0
		for _, ev := range res.Events {
			if ev.APIEquivUSD <= 0 {
				ev.APIEquivUSD = analytics.EventAPICost(cfg, ev)
			}
			if p5, pw, err := analytics.EstimateEventPct(s, ev); err == nil {
				ev.Estimated5hPct = p5
				ev.EstimatedWeeklyPct = pw
			}
			if ok, _ := s.InsertUsageEvent(ev); ok {
				inserted++
			}
		}
		if inserted > 0 {
			_ = s.InsertActivityLog(store.ActivityLog{
				Level:    "info",
				Provider: "opencode",
				Source:   "hermes",
				Summary:  "Ingested Hermes Agent session batch",
				Details:  dbPath,
			})
		}
		if res.NewCursor != "" {
			_ = s.SetCursor("hermes:state.db", res.NewCursor)
		}
		if sig != "" {
			_ = s.SetCursor("sig:hermes:state.db", sig)
		}
	}
	poll()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}

func runLocalHostWatcher(ctx context.Context, s *store.Store, getCfg func() *config.Config) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	hostID := strings.TrimSpace(os.Getenv("AI_TRACKER_HUB_HOST_ID"))
	if hostID == "" {
		hostID = "homelab"
	}

	persistEvents := func(cfg *config.Config, events []store.UsageEvent) int {
		inserted := 0
		for _, ev := range events {
			if ev.TS.IsZero() {
				ev.TS = time.Now().UTC()
			}
			if ev.APIEquivUSD <= 0 {
				ev.APIEquivUSD = analytics.EventAPICost(cfg, ev)
			}
			if ev.Estimated5hPct == 0 && ev.EstimatedWeeklyPct == 0 {
				if p5, pw, err := analytics.EstimateEventPct(s, ev); err == nil {
					ev.Estimated5hPct = p5
					ev.EstimatedWeeklyPct = pw
				}
			}
			if ok, err := s.InsertUsageEvent(ev); err == nil && ok {
				inserted++
			}
		}
		return inserted
	}

	scan := func() {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return
		}
		cfg := getCfg()
		res := ingest.ScanLocalSources(ingest.LocalScanOptions{
			HostID:           hostID,
			CodexDir:         filepath.Join(home, ".codex", "sessions"),
			GeminiDir:        filepath.Join(home, ".gemini"),
			OpenCodeDBPath:   filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
			CursorPrefix:     "local:",
			IncludeSnapshots: false,
		}, s)
		if res.OpenCodeErr != nil {
			log.Printf("local host watcher opencode.db error: %v", res.OpenCodeErr)
			_ = s.InsertActivityLog(store.ActivityLog{
				Level:    "warn",
				Provider: "opencode",
				Source:   "local-backfill",
				Summary:  "Local OpenCode DB read failed",
				Details:  res.OpenCodeErr.Error(),
			})
		}
		totalInserted := persistEvents(cfg, res.Batch.Events)
		if totalInserted > 0 {
			_ = s.InsertActivityLog(store.ActivityLog{
				Level:    "info",
				Provider: "system",
				Source:   "local-backfill",
				Summary:  "Ingested " + strconv.Itoa(totalInserted) + " local event(s) on " + hostID,
				Details:  home,
			})
		}
	}

	scan()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scan()
		}
	}
}

func runAlertLoop(ctx context.Context, s *store.Store, eng *alerts.Engine, getCfg func() *config.Config) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().UTC()
			cfg := getCfg()
			_, _ = eng.SendMorningBriefIfDue(ctx, now)
			_, _ = eng.FlushQuietQueue(ctx, now)
			snaps, _ := s.LatestQuotaSnapshots()
			snaps = store.FilterAuthoritativeSnapshots(snaps)
			for _, snap := range snaps {
				est5, estW, _ := analytics.ForwardEstimate(s, snap, now)
				ratio, _ := s.GetProviderWindowRatio(snap.Provider, snap.BucketGroup)
				_, _, defRatio := analytics.DefaultPriors(snap.Provider)
				rVal, rConf, rSamples := defRatio, 0.0, 0
				if ratio != nil {
					rVal, rConf, rSamples = ratio.WeeklyPctPer5h, ratio.Confidence, ratio.SamplesSeen
				}
				idle5 := snap.Has5hWindow && (snap.Reset5hAt == nil || snap.Reset5hAt.Year() <= 1971)
				plan := analytics.EstimateWeeklyPlan(analytics.PlanInput{
					Now:                     now,
					Has5hWindow:             snap.Has5hWindow,
					Current5hUsedPct:        est5,
					Current5hResetAt:        snap.Reset5hAt,
					Current5hIdle:           idle5,
					HasWeeklyWindow:         snap.HasWeeklyWindow,
					CurrentWeeklyUsedPct:    estW,
					WeeklyResetAt:           snap.ResetWeeklyAt,
					LearnedWeeklyPctPer5h:   rVal,
					LearnedConfidence:       rConf,
					LearnedSamples:          rSamples,
					TargetRemainingPct:      cfg.Alerts.WeeklyTargetRemainingPct,
					UnderuseLeadHours:       cfg.Alerts.WeeklyUnderuseLeadHours,
					UnderuseMinRemainingPct: cfg.Alerts.WeeklyUnderuseMinRemainingPct,
					ActiveHours:             cfg.ActiveHours,
					Location:                cfg.Location(),
				})
				eng.EvaluateSnapshot(ctx, now, snap, est5, estW, plan)
			}
			for name, pc := range cfg.Providers {
				if pc.Enabled {
					eng.NotifyMonthlyReset(ctx, now, name, pc.BillingResetDay)
				}
			}
			_, _ = eng.FlushPending(ctx, now)
		}
	}
}

func runVersionChecker(ctx context.Context, s *store.Store, sched *poller.Scheduler, eng *alerts.Engine, getCfg func() *config.Config) {
	vc := &poller.VersionChecker{
		Store: s,
		OnUpdate: func(provider, installed, latest string) {
			eng.NotifyCLIUpdate(ctx, time.Now().UTC(), provider, installed, latest)
		},
	}
	timer := time.NewTimer(sched.InitialJitterDelay(getCfg().Polling))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			cfg := getCfg()
			vc.CheckAll(ctx, cfg)
			timer.Reset(sched.NextVersionCheckDelay(cfg.Polling))
		}
	}
}
