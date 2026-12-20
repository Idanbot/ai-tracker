package poller

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

var semverRe = regexp.MustCompile(`v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)`)

// VersionChecker checks installed vs. latest CLI versions once daily with jitter.
type VersionChecker struct {
	Store      *store.Store
	Runner     CommandRunner
	HTTPClient *http.Client
	Clock      Clock
	NPMBaseURL string
	OnUpdate   func(provider, installed, latest string)
}

// CheckAll checks all enabled providers and updates provider_health version fields.
func (vc *VersionChecker) CheckAll(ctx context.Context, cfg *config.Config) {
	if !cfg.Alerts.EnableCLIUpdateAlerts {
		return
	}
	for name, pc := range cfg.Providers {
		if !pc.Enabled || pc.CLIBinary == "" {
			continue
		}
		_ = vc.CheckProvider(ctx, name, pc)
	}
}

// CheckProvider checks a single provider's installed vs. latest CLI version.
func (vc *VersionChecker) CheckProvider(ctx context.Context, name string, pc config.ProviderConf) error {
	runner := vc.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	client := vc.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	now := time.Now().UTC()
	if vc.Clock != nil {
		now = vc.Clock.Now().UTC()
	}
	npmBase := vc.NPMBaseURL
	if npmBase == "" {
		npmBase = "https://registry.npmjs.org"
	}

	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stdout, stderr, err := runner.Run(vctx, pc.CLIBinary, "--version")
	installed := ""
	if err == nil || len(stdout) > 0 || len(stderr) > 0 {
		installed = extractSemver(string(stdout) + " " + string(stderr))
	}

	latest := ""
	switch {
	case pc.NPMPackage != "":
		latest = fetchNPMLatest(vctx, client, npmBase+"/"+pc.NPMPackage+"/latest")
	case pc.ReleasesURL != "":
		latest = fetchReleasesJSONLatest(vctx, client, pc.ReleasesURL, name)
	}

	health, err := vc.Store.GetProviderHealth(name)
	if err != nil {
		return err
	}
	if installed != "" {
		health.InstalledCLIVersion = installed
	}
	if latest != "" {
		health.LatestCLIVersion = latest
	}
	health.LastVersionCheckAt = &now
	health.UpdateAvailable = installed != "" && latest != "" && compareSemver(installed, latest) < 0
	if err := vc.Store.UpsertProviderHealth(health); err != nil {
		return err
	}
	if health.UpdateAvailable && vc.OnUpdate != nil {
		vc.OnUpdate(name, installed, latest)
	}
	return nil
}

func extractSemver(s string) string {
	m := semverRe.FindStringSubmatch(s)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

func fetchNPMLatest(ctx context.Context, client *http.Client, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return ""
	}
	return extractSemver(payload.Version)
}

func fetchReleasesJSONLatest(ctx context.Context, client *http.Client, url, provider string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return ""
	}
	// Handle both {"cli": {"version": "1.2.3"}} and {"latest": "1.2.3"} shapes defensively.
	for _, key := range []string{"cli", provider, "antigravity-cli", "latest", "version"} {
		v, ok := raw[key]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case string:
			if sv := extractSemver(x); sv != "" {
				return sv
			}
		case map[string]any:
			for _, sub := range []string{"version", "latest"} {
				if sv, ok := x[sub].(string); ok {
					if parsed := extractSemver(sv); parsed != "" {
						return parsed
					}
				}
			}
		}
	}
	return ""
}

// compareSemver compares core major.minor.patch versions (-1 if a < b, 0 if equal, 1 if a > b).
func compareSemver(a, b string) int {
	pa := strings.Split(strings.Split(a, "-")[0], ".")
	pb := strings.Split(strings.Split(b, "-")[0], ".")
	for i := 0; i < 3; i++ {
		var na, nb int
		if i < len(pa) {
			na, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			nb, _ = strconv.Atoi(pb[i])
		}
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
	}
	return 0
}
