//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/app"
	"conf/internal/config"
	"conf/internal/registry"
)

func TestCLIVersionHelpAndCompletion(t *testing.T) {
	_, env := isolatedConfigOpts(t)

	res := mustRunConf(t, []string{"version"}, env...)
	if !strings.Contains(res.Stdout, "conf "+app.Version) {
		t.Errorf("version stdout = %q, want %q", res.Stdout, "conf "+app.Version)
	}

	res = mustRunConf(t, []string{"--json", "version"}, env...)
	ver := mustJSON[map[string]string](t, res.Stdout)
	if ver["version"] != app.Version {
		t.Errorf("version JSON = %v, want %q", ver, app.Version)
	}

	for _, args := range [][]string{
		{"--help"},
		{"help"},
		{"audio", "--help"},
		{"display", "--help"},
		{"session", "--help"},
		{"pointer", "--help"},
		{"keyboard", "--help"},
		{"power", "--help"},
		{"bluetooth", "--help"},
		{"notify", "--help"},
		{"default-apps", "--help"},
		{"default-apps", "mime", "--help"},
		{"default-dirs", "--help"},
		{"personalization", "--help"},
		{"personalization", "background", "--help"},
		{"personalization", "cursor", "--help"},
		{"config", "--help"},
		{"audit", "--help"},
		{"doctor", "--help"},
	} {
		r := mustRunConf(t, args, env...)
		if !strings.Contains(r.Stdout, "Usage:") {
			t.Errorf("conf %v did not print Usage:\n%s", args, r.Stdout)
		}
	}

	for _, shell := range []string{"bash", "zsh", "fish"} {
		r := mustRunConf(t, []string{"completion", shell}, env...)
		if len(strings.TrimSpace(r.Stdout)) < 100 {
			t.Errorf("completion %s output unexpectedly short: %q", shell, r.Stdout)
		}
	}
}

func TestConfigLifecycleAndEnvOverrides(t *testing.T) {
	xdg, env := isolatedConfigOpts(t)
	wantPath := filepath.Join(xdg, "conf", "config.toml")

	// config path (text and JSON)
	res := mustRunConf(t, []string{"config", "path"}, env...)
	if strings.TrimSpace(res.Stdout) != wantPath {
		t.Fatalf("config path = %q, want %q", strings.TrimSpace(res.Stdout), wantPath)
	}
	res = mustRunConf(t, []string{"--json", "config", "path"}, env...)
	pathJSON := mustJSON[map[string]string](t, res.Stdout)
	if pathJSON["path"] != wantPath {
		t.Fatalf("config path JSON = %v, want %q", pathJSON, wantPath)
	}

	// Missing default config: effective show succeeds (defaults + env overrides); --raw errors with hint
	envWithOverride := append(append([]envOption(nil), env...), withEnv("CONF_BACKENDS_AUDIO", "pactl"))
	effText := mustRunConf(t, []string{"config", "show"}, envWithOverride...).Stdout
	if !strings.Contains(effText, "pactl") {
		t.Errorf("effective config show TOML missing env override pactl:\n%s", effText)
	}
	res = mustRunConf(t, []string{"--json", "config", "show"}, envWithOverride...)
	cfg := mustJSON[config.Config](t, res.Stdout)
	if cfg.BackendOverride("audio") != "pactl" {
		t.Errorf("CONF_BACKENDS_AUDIO override = %q, want pactl", cfg.BackendOverride("audio"))
	}
	rawMiss := runConf(t, []string{"config", "show", "--raw"}, env...)
	if rawMiss.Code != 1 || !strings.Contains(rawMiss.Stderr, "conf config init") {
		t.Errorf("missing config show --raw: code=%d stderr=%q", rawMiss.Code, rawMiss.Stderr)
	}

	// config init --dry-run does not create file
	dryInit := mustJSON[struct {
		Created   string `json:"created"`
		Overwrite bool   `json:"overwrite"`
		DryRun    bool   `json:"dry_run"`
	}](t, mustRunConf(t, []string{"--json", "config", "init", "--dry-run"}, env...).Stdout)
	if dryInit.Created != wantPath || !dryInit.DryRun || dryInit.Overwrite {
		t.Errorf("unexpected config init --dry-run JSON: %+v", dryInit)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("config init --dry-run unexpectedly created %s", wantPath)
	}

	// config init creates file, refuses overwrite, and overwrites with --force
	res = mustRunConf(t, []string{"config", "init"}, env...)
	if !strings.Contains(res.Stdout, wantPath) {
		t.Errorf("config init stdout = %q, want path %q", res.Stdout, wantPath)
	}
	res = runConf(t, []string{"config", "init"}, env...)
	if res.Code != 1 || !strings.Contains(res.Stderr, "already exists") {
		t.Errorf("duplicate config init: code=%d stderr=%q", res.Code, res.Stderr)
	}
	forceInit := mustJSON[struct {
		Created   string `json:"created"`
		Overwrite bool   `json:"overwrite"`
		DryRun    bool   `json:"dry_run"`
	}](t, mustRunConf(t, []string{"--json", "config", "init", "--force"}, env...).Stdout)
	if forceInit.Created != wantPath || !forceInit.Overwrite || forceInit.DryRun {
		t.Errorf("unexpected config init --force JSON: %+v", forceInit)
	}

	// Raw config show matches disk exactly (and --json --raw returns {"path": ..., "raw": ...})
	diskBytes, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read initialized config: %v", err)
	}
	res = mustRunConf(t, []string{"config", "show", "--raw"}, env...)
	if res.Stdout != string(diskBytes) {
		t.Errorf("config show --raw stdout does not match file contents")
	}
	rawJSON := mustJSON[struct {
		Path string `json:"path"`
		Raw  string `json:"raw"`
	}](t, mustRunConf(t, []string{"--json", "config", "show", "--raw"}, env...).Stdout)
	if rawJSON.Path != wantPath || rawJSON.Raw != string(diskBytes) {
		t.Errorf("unexpected config show --json --raw: %+v", rawJSON)
	}

	// Broken config: --raw show succeeds, effective show fails, version/help/path still succeed
	badCfg := filepath.Join(t.TempDir(), "broken.toml")
	if err := os.WriteFile(badCfg, []byte("invalid = [toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = mustRunConf(t, []string{"--config", badCfg, "config", "show", "--raw"}, env...)
	if res.Stdout != "invalid = [toml" {
		t.Errorf("broken config show --raw = %q, want raw text", res.Stdout)
	}
	if r := runConf(t, []string{"--config", badCfg, "config", "show"}, env...); r.Code != 1 {
		t.Errorf("broken config show exit = %d, want 1", r.Code)
	}
	if r := runConf(t, []string{"--config", badCfg, "config", "show", "--json"}, env...); r.Code != 1 {
		t.Errorf("broken config show --json exit = %d, want 1", r.Code)
	}
	mustRunConf(t, []string{"--config", badCfg, "version"}, env...)

	// Explicit missing --config fails
	missingCfg := filepath.Join(t.TempDir(), "missing.toml")
	if r := runConf(t, []string{"--config", missingCfg, "config", "show"}, env...); r.Code != 1 {
		t.Errorf("missing explicit --config show exit = %d, want 1", r.Code)
	}
	if r := runConf(t, []string{"--config", missingCfg, "doctor"}, env...); r.Code != 1 {
		t.Errorf("missing explicit --config doctor exit = %d, want 1", r.Code)
	}
}

func TestDoctorAndOverrides(t *testing.T) {
	_, env := isolatedConfigOpts(t)

	res := mustRunConf(t, []string{"--json", "doctor"}, env...)
	report := mustJSON[struct {
		ConfigPath string                  `json:"config_path"`
		Domains    []registry.DomainReport `json:"domains"`
	}](t, res.Stdout)
	if len(report.Domains) != 14 {
		t.Fatalf("expected 14 domains in doctor report, got %d", len(report.Domains))
	}

	// Text table output works and respects --color=never / --color=always
	plain := mustRunConf(t, []string{"--color=never", "doctor"}, env...)
	if !strings.Contains(plain.Stdout, "DOMAIN") || strings.Contains(plain.Stdout, "\x1b[") {
		t.Errorf("plain doctor output unexpected: %q", plain.Stdout)
	}
	colored := mustRunConf(t, []string{"--color=always", "doctor"}, env...)
	if !strings.Contains(colored.Stdout, "\x1b[") {
		t.Errorf("expected ANSI escape codes with --color=always:\n%s", colored.Stdout)
	}
	noColorEnv := append(append([]envOption(nil), env...), withEnv("NO_COLOR", "1"))
	noColor := mustRunConf(t, []string{"doctor"}, noColorEnv...)
	if strings.Contains(noColor.Stdout, "\x1b[") {
		t.Errorf("expected no ANSI codes with NO_COLOR=1:\n%s", noColor.Stdout)
	}

	// Repeatable overrides
	res = mustRunConf(t, []string{"--json", "doctor", "--backend", "audio=pactl", "--backend", "display=xrandr"}, env...)
	overrideReport := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, res.Stdout)
	for _, dr := range overrideReport.Domains {
		if dr.Domain == "audio" {
			found := false
			for _, br := range dr.Backends {
				if br.Name == "pactl" && br.Override {
					found = true
				}
			}
			if !found {
				t.Errorf("expected pactl marked as override in audio domain: %+v", dr.Backends)
			}
		}
		if dr.Domain == "display" {
			found := false
			for _, br := range dr.Backends {
				if br.Name == "xrandr" && br.Override {
					found = true
				}
			}
			if !found {
				t.Errorf("expected xrandr marked as override in display domain: %+v", dr.Backends)
			}
		}
	}

	// Invalid overrides exit 2 (usage error)
	for _, bad := range [][]string{
		{"doctor", "--backend", "nonexistent"},
		{"doctor", "--backend", "bogus=pactl"},
		{"doctor", "--backend", "=pactl"},
		{"doctor", "--backend", "audio="},
		{"doctor", "--backend", "audio=pactl", "--backend", "audio=wpctl"},
	} {
		if r := runConf(t, bad, env...); r.Code != 2 {
			t.Errorf("conf %v exit = %d, want 2 (stderr: %s)", bad, r.Code, r.Stderr)
		}
	}
}

func TestUsageErrorsExitCode2(t *testing.T) {
	_, env := isolatedConfigOpts(t)
	cases := [][]string{
		{"no-such-command"},
		{"audio", "no-such-sub"},
		{"--no-such-flag"},
		{"--color", "purple", "version"},
		{"version", "extra"},
		{"display", "brightness", "set"},
		{"display", "brightness", "up"},
		{"display", "brightness", "down"},
		{"keyboard", "repeat", "set", "0", "30"},
		{"keyboard", "repeat", "set", "200", "-5"},
	}
	for _, args := range cases {
		res := runConf(t, args, env...)
		if res.Code == 0 {
			t.Errorf("conf %v unexpectedly succeeded", args)
		}
		// Commands that return usageError or Cobra flag/arg errors exit 2.
		if args[0] != "keyboard" && res.Code != 2 {
			t.Errorf("conf %v exit = %d, want 2 (stderr: %s)", args, res.Code, res.Stderr)
		}
	}
}

func TestUnavailableDaemonsFailGracefully(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	offline := append(append([]envOption(nil), base...),
		withEnv("DISPLAY", ""),
		withEnv("WAYLAND_DISPLAY", ""),
		withEnv("DBUS_SESSION_BUS_ADDRESS", ""),
		withEnv("PULSE_SERVER", "unix:/nonexistent/pulse.sock"),
		withEnv("XDG_RUNTIME_DIR", t.TempDir()),
	)

	res := mustRunConf(t, []string{"--json", "doctor"}, offline...)
	report := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, res.Stdout)
	for _, dr := range report.Domains {
		switch dr.Domain {
		case "display", "session", "pointer", "keyboard", "notify", "background":
			if dr.Selected != "" {
				t.Errorf("expected domain %q unavailable offline, got selected=%q", dr.Domain, dr.Selected)
			}
		}
	}

	for _, args := range [][]string{
		{"display", "monitor", "list"},
		{"session", "idle", "get"},
		{"pointer", "list"},
		{"keyboard", "layout", "get"},
		{"notify", "get"},
	} {
		if r := runConf(t, args, offline...); r.Code != 1 {
			t.Errorf("offline conf %v exit = %d, want 1 (stderr: %s)", args, r.Code, r.Stderr)
		}
	}
}

func TestRootHelpCommandGroupingAndOrdering(t *testing.T) {
	_, env := isolatedConfigOpts(t)
	helpOut := mustRunConf(t, []string{"--help"}, env...).Stdout

	desktopIdx := strings.Index(helpOut, "Desktop Settings:")
	configIdx := strings.Index(helpOut, "Configuration & Diagnostics:")
	if desktopIdx < 0 || configIdx < 0 || desktopIdx >= configIdx {
		t.Fatalf("expected Desktop Settings: before Configuration & Diagnostics: in --help:\n%s", helpOut)
	}

	desktopOrder := []string{"audio", "display", "session", "pointer", "keyboard", "power", "bluetooth", "notify", "default-apps", "default-dirs", "personalization"}
	prev := desktopIdx
	for _, name := range desktopOrder {
		idx := strings.Index(helpOut[prev:], "\n  "+name)
		if idx < 0 {
			t.Fatalf("command %q not found in order after offset %d:\n%s", name, prev, helpOut)
		}
		prev += idx
	}

	configOrder := []string{"doctor", "config", "audit"}
	prev = configIdx
	for _, name := range configOrder {
		idx := strings.Index(helpOut[prev:], "\n  "+name)
		if idx < 0 {
			t.Fatalf("config command %q not found in order after offset %d:\n%s", name, prev, helpOut)
		}
		prev += idx
	}
}

func TestConfigFormatsYAMLAndJSON(t *testing.T) {
	_, env := isolatedConfigOpts(t)
	dir := t.TempDir()

	yamlPath := filepath.Join(dir, "config.yaml")
	yamlBody := `backends:
  audio: pactl
defaults:
  backlight: intel_backlight
aliases:
  audio_outputs:
    phones: alsa_output.usb-headset
`
	if err := os.WriteFile(yamlPath, []byte(yamlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	yamlCfg := mustJSON[config.Config](t, mustRunConf(t, []string{"--config", yamlPath, "--json", "config", "show"}, env...).Stdout)
	if yamlCfg.BackendOverride("audio") != "pactl" || yamlCfg.GetDefault("backlight", "") != "intel_backlight" || yamlCfg.ResolveAlias("audio_outputs", "phones") != "alsa_output.usb-headset" {
		t.Errorf("unexpected YAML config decode: %+v", yamlCfg)
	}

	jsonPath := filepath.Join(dir, "config.json")
	jsonBody := `{
  "backends": {"display": "xrandr"},
  "defaults": {"touchpad": "ELAN06FA"},
  "aliases": {"default_dirs": {"dl": "download"}}
}`
	if err := os.WriteFile(jsonPath, []byte(jsonBody), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonCfg := mustJSON[config.Config](t, mustRunConf(t, []string{"--config", jsonPath, "--json", "config", "show"}, env...).Stdout)
	if jsonCfg.BackendOverride("display") != "xrandr" || jsonCfg.GetDefault("touchpad", "") != "ELAN06FA" || jsonCfg.ResolveAlias("default_dirs", "dl") != "download" {
		t.Errorf("unexpected JSON config decode: %+v", jsonCfg)
	}
}

func TestBackendResolutionPrecedence(t *testing.T) {
	requireTool(t, "xdg-mime")
	requireTool(t, "xdg-user-dir")
	requireTool(t, "xdg-user-dirs-update")

	xdg, base := isolatedConfigOpts(t)
	home := t.TempDir()
	env := append(append([]envOption(nil), base...), withEnv("HOME", home))

	selectedFor := func(domainName string, extraArgs []string, extraEnv ...envOption) string {
		args := append([]string{"--json", "doctor"}, extraArgs...)
		runEnv := append(append([]envOption(nil), env...), extraEnv...)
		rep := mustJSON[struct {
			Domains []registry.DomainReport `json:"domains"`
		}](t, mustRunConf(t, args, runEnv...).Stdout)
		for _, dr := range rep.Domains {
			if dr.Domain == domainName {
				return dr.Selected
			}
		}
		return ""
	}

	// 1. Default auto-detect selects highest priority (mimeapps=100, user-dirs=100).
	if got := selectedFor("default-apps", nil); got != "mimeapps" {
		t.Fatalf("auto default-apps = %q, want mimeapps", got)
	}
	if got := selectedFor("default-dirs", nil); got != "user-dirs" {
		t.Fatalf("auto default-dirs = %q, want user-dirs", got)
	}

	// 2. config.toml [backends] overrides auto-detect.
	confDir := filepath.Join(xdg, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgBody := "[backends]\ndefault-apps = \"xdg-mime\"\ndefault-dirs = \"xdg-user-dirs\"\n"
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := selectedFor("default-apps", nil); got != "xdg-mime" {
		t.Fatalf("config.toml default-apps = %q, want xdg-mime", got)
	}
	if got := selectedFor("default-dirs", nil); got != "xdg-user-dirs" {
		t.Fatalf("config.toml default-dirs = %q, want xdg-user-dirs", got)
	}

	// 3. CONF_BACKENDS_* env overrides config.toml.
	if got := selectedFor("default-apps", nil, withEnv("CONF_BACKENDS_DEFAULT_APPS", "mimeapps")); got != "mimeapps" {
		t.Fatalf("env override default-apps = %q, want mimeapps", got)
	}

	// 4. --backend flag overrides both config.toml and CONF_BACKENDS_*.
	if got := selectedFor("default-apps", []string{"--backend", "default-apps=xdg-mime"}, withEnv("CONF_BACKENDS_DEFAULT_APPS", "mimeapps")); got != "xdg-mime" {
		t.Fatalf("flag override default-apps = %q, want xdg-mime", got)
	}
	// Live command also honors --backend over CONF_BACKENDS_DEFAULT_DIRS.
	liveEnv := append(append([]envOption(nil), env...), withEnv("CONF_BACKENDS_DEFAULT_DIRS", "xdg-user-dirs"))
	dlDir := filepath.Join(home, "dl-prec")
	mustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, liveEnv...)
	gotDir := mustJSON[struct {
		Source string `json:"source"`
	}](t, mustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "get", "download"}, liveEnv...).Stdout)
	if !strings.HasSuffix(gotDir.Source, "user-dirs.dirs") {
		t.Errorf("expected user-dirs.dirs source when --backend user-dirs overrides env, got %q", gotDir.Source)
	}
}

func TestScopedBackendFlagsColorAndNegativeArgs(t *testing.T) {
	_, env := isolatedConfigOpts(t)

	// --backend is scoped to subgroups on display, power, and personalization, so parent-level --backend exits 2.
	for _, args := range [][]string{
		{"display", "--backend", "xrandr"},
		{"power", "--backend", "powerprofilesctl"},
		{"personalization", "--backend", "feh"},
	} {
		if r := runConf(t, args, env...); r.Code != 2 {
			t.Errorf("parent-level --backend %v exited %d, want 2 (stderr: %s)", args, r.Code, r.Stderr)
		}
	}

	// config init --json returns {"created": "<path>", "overwrite": bool, "dry_run": bool}.
	initRes := mustJSON[struct {
		Created   string `json:"created"`
		Overwrite bool   `json:"overwrite"`
		DryRun    bool   `json:"dry_run"`
	}](t, mustRunConf(t, []string{"--json", "config", "init"}, env...).Stdout)
	if initRes.Created == "" || initRes.DryRun || initRes.Overwrite {
		t.Errorf("unexpected config init --json payload: %+v", initRes)
	}

	// Bare doctor --backend pactl (without domain=).
	bareDoc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor", "--backend", "pactl"}, env...).Stdout)
	foundOverride := false
	for _, dr := range bareDoc.Domains {
		if dr.Domain == "audio" {
			for _, br := range dr.Backends {
				if br.Name == "pactl" && br.Override {
					foundOverride = true
				}
			}
		}
	}
	if !foundOverride {
		t.Errorf("expected pactl marked as override with bare --backend pactl")
	}

	// TERM=dumb disables ANSI color codes.
	dumbEnv := append(append([]envOption(nil), env...), withEnv("TERM", "dumb"))
	dumbOut := mustRunConf(t, []string{"doctor"}, dumbEnv...).Stdout
	if strings.Contains(dumbOut, "\x1b[") {
		t.Errorf("expected no ANSI codes with TERM=dumb:\n%s", dumbOut)
	}

	// AllowNegativeArgs: negative numbers are passed as positional args (exit 1 validation/runtime error), not exit 2 unknown flag.
	if r := runConf(t, []string{"keyboard", "repeat", "set", "-10", "30"}, env...); r.Code != 1 {
		t.Errorf("negative repeat delay exited %d, want 1 (stderr: %s)", r.Code, r.Stderr)
	}
}
