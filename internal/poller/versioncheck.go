package poller

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Idanbot/ai-tracker/internal/config"
	"github.com/Idanbot/ai-tracker/internal/store"
)

var semverRe = regexp.MustCompile(`v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)`)

// UpgradeCommand represents one concrete copy-paste command to upgrade a provider CLI on a specific host.
type UpgradeCommand struct {
	Label   string `json:"label"`
	Command string `json:"command"`
	Note    string `json:"note,omitempty"`
}

// BinaryProvenance describes exactly where a CLI binary lives and how it was installed/mounted.
type BinaryProvenance struct {
	BinaryPath    string
	ResolvedPath  string
	Environment   string // docker-bind-mount | docker-image | host-mise | host-npm | host
	InstallSource string
}

// InspectBinaryProvenance resolves a CLI binary on PATH, follows symlinks, detects Docker vs host,
// and checks /proc/self/mountinfo so bind-mounted host binaries inside Docker containers are clearly identified.
func InspectBinaryProvenance(bin string) BinaryProvenance {
	var p BinaryProvenance
	if strings.TrimSpace(bin) == "" {
		return p
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return p
	}
	p.BinaryPath = path
	resolved := path
	if eval, err := filepath.EvalSymlinks(path); err == nil && eval != "" {
		resolved = eval
	}
	p.ResolvedPath = resolved

	inDocker := isRunningInContainer()
	if inDocker {
		if mountRoot, mounted := detectMountInfoSource(path, resolved); mounted {
			p.Environment = "docker-bind-mount"
			if mountRoot != "" && mountRoot != "/" {
				p.ResolvedPath = mountRoot
				if strings.Contains(mountRoot, "mise") {
					p.InstallSource = "host bind-mount (mise)"
				} else {
					p.InstallSource = "host bind-mount"
				}
			} else {
				p.InstallSource = "host bind-mount"
			}
			return p
		}
		p.Environment = "docker-image"
		p.InstallSource = "container image"
		return p
	}

	low := strings.ToLower(resolved + " " + path)
	switch {
	case strings.Contains(low, "mise"):
		p.Environment = "host-mise"
		p.InstallSource = "mise"
	case strings.Contains(low, "node_modules") || strings.Contains(low, ".npm") || strings.Contains(low, "/nvm/") || strings.Contains(low, "/fnm/"):
		p.Environment = "host-npm"
		p.InstallSource = "npm"
	default:
		p.Environment = "host"
		p.InstallSource = "system"
	}
	return p
}

func isRunningInContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}
	if raw, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(raw)
		if strings.Contains(s, "docker") || strings.Contains(s, "containerd") || strings.Contains(s, "kubepods") {
			return true
		}
	}
	return false
}

// detectMountInfoSource checks /proc/self/mountinfo for a direct file bind-mount matching target paths,
// returning field 4 (the mount root path on the host filesystem, e.g. /home/user/.local/share/mise/installs/codex/0.179.0/bin/codex).
func detectMountInfoSource(paths ...string) (mountRoot string, found bool) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", false
	}
	defer f.Close()
	targets := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p != "" {
			targets[filepath.Clean(p)] = true
		}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// mountinfo columns: 0=id 1=parent 2=major:minor 3=root 4=mountpoint ...
		if len(fields) < 5 {
			continue
		}
		mp := unescapeMountInfoField(fields[4])
		if targets[filepath.Clean(mp)] {
			return unescapeMountInfoField(fields[3]), true
		}
	}
	return "", false
}

func unescapeMountInfoField(s string) string {
	s = strings.ReplaceAll(s, `\040`, " ")
	s = strings.ReplaceAll(s, `\011`, "\t")
	s = strings.ReplaceAll(s, `\012`, "\n")
	s = strings.ReplaceAll(s, `\134`, `\`)
	return s
}

// VersionSourceURL returns the registry or release metadata URL queried for latest CLI version.
func VersionSourceURL(pc config.ProviderConf) string {
	if pc.NPMPackage != "" {
		return "https://registry.npmjs.org/" + pc.NPMPackage + "/latest"
	}
	return pc.ReleasesURL
}

// BuildUpgradeCommands returns concrete, copy-paste upgrade commands tailored to the detected host environment.
func BuildUpgradeCommands(provider, hostID, hostRole, env, binPath, resolvedPath string, pc config.ProviderConf) []UpgradeCommand {
	bin := pc.CLIBinary
	if bin == "" {
		bin = provider
	}
	role := strings.ToLower(strings.TrimSpace(hostRole))
	e := strings.ToLower(strings.TrimSpace(env))
	lowPaths := strings.ToLower(binPath + " " + resolvedPath)

	var cmds []UpgradeCommand
	switch e {
	case "docker-bind-mount":
		if strings.Contains(lowPaths, "mise") {
			cmds = append(cmds, UpgradeCommand{
				Label:   "1. Upgrade on host via mise",
				Command: fmt.Sprintf("mise upgrade %s", bin),
				Note:    "If deploy/docker-compose.override.yml mounts a version-pinned path (e.g. .../0.179.0/bin/" + bin + "), update it to .../latest/bin/" + bin + " or the new version path.",
			})
		} else if pc.NPMPackage != "" {
			cmds = append(cmds, UpgradeCommand{
				Label:   "1. Upgrade host binary",
				Command: fmt.Sprintf("npm i -g %s@latest", pc.NPMPackage),
				Note:    "Verify the bind-mounted path in deploy/docker-compose.override.yml points to the upgraded binary.",
			})
		} else {
			cmds = append(cmds, UpgradeCommand{
				Label:   "1. Upgrade bind-mounted binary on host",
				Command: fmt.Sprintf("which %s && %s --version", bin, bin),
				Note:    "Check deploy/docker-compose.override.yml for a version-pinned host volume mount.",
			})
		}
		cmds = append(cmds, UpgradeCommand{
			Label:   "2. Recreate hub container to pick up mount",
			Command: "docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.override.yml up -d --force-recreate hub",
			Note:    "Run from the repo root on " + hostID + " after updating the mount or binary (always pass --env-file .env so auth dirs stay mounted).",
		})
	case "docker-image":
		cmds = append(cmds, UpgradeCommand{
			Label:   "Rebuild & restart hub container",
			Command: "docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.override.yml build --no-cache hub && docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.override.yml up -d hub",
			Note:    "The CLI binary is baked into the hub Docker image (INSTALL_" + strings.ToUpper(bin) + "=true).",
		})
	case "host-mise":
		cmds = append(cmds, UpgradeCommand{
			Label:   fmt.Sprintf("Upgrade via mise on %s", hostID),
			Command: fmt.Sprintf("mise upgrade %s", bin),
			Note:    "Detected under mise install directory.",
		})
		if pc.NPMPackage != "" {
			cmds = append(cmds, UpgradeCommand{
				Label:   "Or pin latest in mise",
				Command: fmt.Sprintf("mise use -g %s@latest", bin),
			})
		}
	case "host-npm":
		if pc.NPMPackage != "" {
			cmds = append(cmds, UpgradeCommand{
				Label:   fmt.Sprintf("Upgrade npm package on %s", hostID),
				Command: fmt.Sprintf("npm i -g %s@latest", pc.NPMPackage),
			})
		}
	default:
		if role == "hub" {
			cmds = append(cmds, UpgradeCommand{
				Label:   "Rebuild hub container (if Docker) or update host CLI",
				Command: "docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.override.yml up -d --build hub",
				Note:    "If bind-mounted via deploy/docker-compose.override.yml, point mounts to .../latest/... and pass --env-file .env so auth dirs stay mounted.",
			})
		}
		if pc.NPMPackage != "" {
			cmds = append(cmds, UpgradeCommand{
				Label:   fmt.Sprintf("Upgrade via npm on %s", hostID),
				Command: fmt.Sprintf("npm i -g %s@latest", pc.NPMPackage),
			})
		} else {
			cmds = append(cmds, UpgradeCommand{
				Label:   fmt.Sprintf("Check %s CLI on %s", bin, hostID),
				Command: fmt.Sprintf("which %s && %s --version", bin, bin),
			})
		}
	}
	return cmds
}

// VersionChecker checks installed vs. latest CLI versions once daily with jitter,
// tracking both the hub machine and any remote agent hosts that report CLI versions.
type VersionChecker struct {
	Store        *store.Store
	Runner       CommandRunner
	HTTPClient   *http.Client
	Clock        Clock
	NPMBaseURL   string
	HostID       string
	HostRole     string
	OnUpdate     func(provider, installed, latest string)
	OnHostUpdate func(provider, hostID, hostRole, installed, latest, updateHint string)
}

// UpdateHintFor returns an actionable upgrade instruction for (provider, hostRole).
func UpdateHintFor(provider, hostRole string, pc config.ProviderConf) string {
	role := strings.ToLower(strings.TrimSpace(hostRole))
	if pc.NPMPackage != "" {
		if role == "hub" {
			return fmt.Sprintf("rebuild hub container (or update bind-mount) / npm i -g %s@latest", pc.NPMPackage)
		}
		return fmt.Sprintf("npm i -g %s@latest", pc.NPMPackage)
	}
	bin := pc.CLIBinary
	if bin == "" {
		bin = provider
	}
	if role == "hub" {
		return fmt.Sprintf("rebuild hub container or update bind-mounted %s CLI", bin)
	}
	return fmt.Sprintf("update %s CLI on this machine", bin)
}

func (vc *VersionChecker) resolvedHostID(cfg *config.Config) string {
	if strings.TrimSpace(vc.HostID) != "" {
		return strings.TrimSpace(vc.HostID)
	}
	if cfg != nil {
		return cfg.EffectiveHubHostID()
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	return "homelab-hub"
}

func (vc *VersionChecker) resolvedHostRole() string {
	if strings.TrimSpace(vc.HostRole) != "" {
		return strings.TrimSpace(vc.HostRole)
	}
	return "hub"
}

// CheckAll checks all enabled providers and updates provider_health and host_cli_versions.
func (vc *VersionChecker) CheckAll(ctx context.Context, cfg *config.Config) {
	if !cfg.Alerts.EnableCLIUpdateAlerts {
		return
	}
	if vc.HostID == "" && cfg != nil {
		vc.HostID = cfg.EffectiveHubHostID()
	}
	for name, pc := range cfg.Providers {
		if !pc.Enabled || pc.CLIBinary == "" {
			continue
		}
		_ = vc.CheckProvider(ctx, name, pc)
	}
}

// CheckProvider checks a single provider's installed vs. latest CLI version on the hub
// and evaluates all reported host CLI versions against latest.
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
	rawOut := strings.TrimSpace(string(stdout))
	if rawOut == "" {
		rawOut = strings.TrimSpace(string(stderr))
	}
	if idx := strings.IndexByte(rawOut, '\n'); idx >= 0 {
		rawOut = strings.TrimSpace(rawOut[:idx])
	}
	installed := ""
	if err == nil || len(stdout) > 0 || len(stderr) > 0 {
		installed = ExtractSemver(string(stdout) + " " + string(stderr))
	}

	var prov BinaryProvenance
	if vc.Runner == nil {
		prov = InspectBinaryProvenance(pc.CLIBinary)
	}

	latest := ""
	switch {
	case pc.NPMPackage != "":
		latest = fetchNPMLatest(vctx, client, npmBase+"/"+pc.NPMPackage+"/latest")
	case pc.ReleasesURL != "":
		latest = fetchReleasesJSONLatest(vctx, client, pc.ReleasesURL, name)
	}

	hostID := vc.resolvedHostID(nil)
	hostRole := vc.resolvedHostRole()
	if installed != "" {
		hint := UpdateHintFor(name, hostRole, pc)
		if prov.Environment == "docker-bind-mount" {
			hint = fmt.Sprintf("update bind-mounted %s on host (%s) & recreate hub", pc.CLIBinary, prov.ResolvedPath)
		} else if prov.Environment == "host-mise" {
			hint = fmt.Sprintf("mise upgrade %s", pc.CLIBinary)
		}
		_ = vc.Store.UpsertHostCLIVersion(store.HostCLIVersion{
			Provider:         name,
			HostID:           hostID,
			HostRole:         hostRole,
			CLIBinary:        pc.CLIBinary,
			BinaryPath:       prov.BinaryPath,
			ResolvedPath:     prov.ResolvedPath,
			Environment:      prov.Environment,
			InstallSource:    prov.InstallSource,
			RawOutput:        rawOut,
			InstalledVersion: installed,
			UpdateHint:       hint,
			ReportedAt:       now,
		})
	}

	health, err := vc.Store.GetProviderHealth(name)
	if err != nil {
		return err
	}
	if installed != "" {
		health.InstalledCLIVersion = installed
		health.CheckedHostID = hostID
	}
	if latest != "" {
		health.LatestCLIVersion = latest
	}
	health.LastVersionCheckAt = &now

	hostRows, _ := vc.Store.ListHostCLIVersions(name)
	anyOutdated := installed != "" && latest != "" && CompareSemver(installed, latest) < 0
	var outdatedHosts []store.HostCLIVersion
	for _, hr := range hostRows {
		if hr.InstalledVersion != "" && latest != "" && CompareSemver(hr.InstalledVersion, latest) < 0 {
			anyOutdated = true
			outdatedHosts = append(outdatedHosts, hr)
		}
	}
	health.UpdateAvailable = anyOutdated
	if err := vc.Store.UpsertProviderHealth(health); err != nil {
		return err
	}

	if anyOutdated {
		if vc.OnHostUpdate != nil {
			if len(outdatedHosts) > 0 {
				for _, hr := range outdatedHosts {
					hint := hr.UpdateHint
					if hint == "" {
						hint = UpdateHintFor(name, hr.HostRole, pc)
					}
					vc.OnHostUpdate(name, hr.HostID, hr.HostRole, hr.InstalledVersion, latest, hint)
				}
			} else {
				vc.OnHostUpdate(name, hostID, hostRole, installed, latest, UpdateHintFor(name, hostRole, pc))
			}
		} else if vc.OnUpdate != nil {
			vc.OnUpdate(name, installed, latest)
		}
	}
	return nil
}

// ExtractSemver extracts the first semantic version string (e.g. "0.44.1") from CLI output.
func ExtractSemver(s string) string {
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
	return ExtractSemver(payload.Version)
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
			if sv := ExtractSemver(x); sv != "" {
				return sv
			}
		case map[string]any:
			for _, sub := range []string{"version", "latest"} {
				if sv, ok := x[sub].(string); ok {
					if parsed := ExtractSemver(sv); parsed != "" {
						return parsed
					}
				}
			}
		}
	}
	return ""
}

// CompareSemver compares core major.minor.patch versions (-1 if a < b, 0 if equal, 1 if a > b).
func CompareSemver(a, b string) int {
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
