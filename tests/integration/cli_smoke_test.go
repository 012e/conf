package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"conf/internal/app"
	"conf/internal/audit"
	"conf/internal/config"
	"conf/internal/dbusmock"
	"conf/internal/domain"
	"conf/tests/testkit"
)

func TestCLIBinaryContract(t *testing.T) {
	t.Parallel()

	_, baseOpts := testkit.IsolatedConfigOpts(t)

	t.Run("version_and_help", func(t *testing.T) {
		t.Parallel()

		textVer := testkit.MustRunConf(t, []string{"version"}, baseOpts...)
		if !strings.Contains(textVer.Stdout, "conf "+app.Version) {
			t.Errorf("version stdout = %q, want %q", textVer.Stdout, "conf "+app.Version)
		}

		jsonVer := testkit.MustJSON[struct {
			Version string `json:"version"`
		}](t, testkit.MustRunConf(t, []string{"--json", "version"}, baseOpts...).Stdout)
		if jsonVer.Version != app.Version {
			t.Errorf("json version = %q, want %q", jsonVer.Version, app.Version)
		}

		for _, args := range [][]string{{"--help"}, {"help"}} {
			res := testkit.MustRunConf(t, args, baseOpts...)
			if !strings.Contains(res.Stdout, "Usage:") {
				t.Errorf("%v stdout missing Usage:\n%s", args, res.Stdout)
			}
		}

		for _, shell := range []string{"bash", "zsh", "fish"} {
			res := testkit.MustRunConf(t, []string{"completion", shell}, baseOpts...)
			if len(res.Stdout) <= 100 {
				t.Errorf("completion %s output too short (%d bytes)", shell, len(res.Stdout))
			}
		}
	})

	t.Run("usage_exit_codes", func(t *testing.T) {
		t.Parallel()

		usageCases := [][]string{
			{"no-such-command"},
			{"--no-such-flag"},
			{"--color", "purple", "version"},
			{"display", "--backend", "xrandr"},
			{"power", "--backend", "powerprofilesctl"},
			{"personalization", "--backend", "feh"},
		}
		for _, args := range usageCases {
			res := testkit.RunConf(t, args, baseOpts...)
			if res.Code != 2 {
				t.Errorf("conf %v exit code = %d, want 2\nstdout: %s\nstderr: %s", args, res.Code, res.Stdout, res.Stderr)
			}
		}

		unknownRes := testkit.RunConf(t, []string{"--json", "doctor", "--backend", "nope"}, baseOpts...)
		testkit.AssertCleanJSONError(t, unknownRes, 2, "unknown backend")
	})

	t.Run("color_controls", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			args    []string
			extra   []testkit.EnvOption
			wantESC bool
		}{
			{
				name:    "color_never",
				args:    []string{"--color=never", "doctor"},
				wantESC: false,
			},
			{
				name:    "color_always",
				args:    []string{"--color=always", "doctor"},
				wantESC: true,
			},
			{
				name:    "no_color_env",
				args:    []string{"doctor"},
				extra:   []testkit.EnvOption{testkit.WithEnv("NO_COLOR", "1")},
				wantESC: false,
			},
			{
				name:    "term_dumb",
				args:    []string{"doctor"},
				extra:   []testkit.EnvOption{testkit.WithEnv("TERM", "dumb")},
				wantESC: false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				opts := testkit.ExtendEnv(baseOpts, tc.extra...)
				res := testkit.MustRunConf(t, tc.args, opts...)
				hasESC := strings.Contains(res.Stdout, "\x1b[")
				if hasESC != tc.wantESC {
					t.Errorf("hasANSI = %v, want %v\nstdout: %q", hasESC, tc.wantESC, res.Stdout)
				}
			})
		}
	})

	t.Run("config_lifecycle", func(t *testing.T) {
		t.Parallel()

		xdgConfig, opts := testkit.IsolatedConfigOpts(t)
		wantPath := filepath.Join(xdgConfig, "conf", "config.toml")

		pathText := strings.TrimSpace(testkit.MustRunConf(t, []string{"config", "path"}, opts...).Stdout)
		if pathText != wantPath {
			t.Errorf("config path = %q, want %q", pathText, wantPath)
		}
		pathJSON := testkit.MustJSON[struct {
			Path string `json:"path"`
		}](t, testkit.MustRunConf(t, []string{"--json", "config", "path"}, opts...).Stdout)
		if pathJSON.Path != wantPath {
			t.Errorf("json config path = %q, want %q", pathJSON.Path, wantPath)
		}

		// dry-run does not create the file
		testkit.MustRunConf(t, []string{"config", "init", "--dry-run"}, opts...)
		if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
			t.Fatalf("config init --dry-run created %s (err=%v)", wantPath, err)
		}

		// init creates file
		testkit.MustRunConf(t, []string{"config", "init"}, opts...)
		diskBytes, err := os.ReadFile(wantPath)
		if err != nil {
			t.Fatalf("read created config: %v", err)
		}

		// duplicate init fails with exit 1
		dup := testkit.RunConf(t, []string{"config", "init"}, opts...)
		if dup.Code != 1 {
			t.Errorf("duplicate config init exit code = %d, want 1\nstderr: %s", dup.Code, dup.Stderr)
		}

		// overwrite sentinel via --force
		if err := os.WriteFile(wantPath, []byte("# sentinel\n"), 0o600); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}
		testkit.MustRunConf(t, []string{"config", "init", "--force"}, opts...)
		rawShow := testkit.MustRunConf(t, []string{"config", "show", "--raw"}, opts...).Stdout
		afterForce, err := os.ReadFile(wantPath)
		if err != nil {
			t.Fatalf("read forced config: %v", err)
		}
		if rawShow != string(afterForce) {
			t.Errorf("config show --raw does not match disk\nraw:  %q\ndisk: %q", rawShow, string(afterForce))
		}
		if string(afterForce) != string(diskBytes) {
			t.Errorf("config init --force did not restore template content")
		}

		// broken TOML fails config show and config show --json with exit 1
		badTOML := filepath.Join(t.TempDir(), "bad.toml")
		if err := os.WriteFile(badTOML, []byte("[backends\n"), 0o600); err != nil {
			t.Fatalf("write bad toml: %v", err)
		}
		badText := testkit.RunConf(t, []string{"--config", badTOML, "config", "show"}, opts...)
		if badText.Code != 1 {
			t.Errorf("broken toml exit code = %d, want 1\nstderr: %s", badText.Code, badText.Stderr)
		}
		badJSON := testkit.RunConf(t, []string{"--config", badTOML, "--json", "config", "show"}, opts...)
		testkit.AssertCleanJSONError(t, badJSON, 1, "")

		// YAML config decodes properly
		yamlPath := filepath.Join(t.TempDir(), "conf.yaml")
		yamlContent := "backends:\n  default-dirs: user-dirs\naliases:\n  default_dirs:\n    dl: download\n"
		if err := os.WriteFile(yamlPath, []byte(yamlContent), 0o600); err != nil {
			t.Fatalf("write yaml config: %v", err)
		}
		yamlCfg := testkit.MustJSON[config.Config](t, testkit.MustRunConf(t, []string{"--config", yamlPath, "--json", "config", "show"}, opts...).Stdout)
		if yamlCfg.BackendOverride("default-dirs") != "user-dirs" {
			t.Errorf("yaml backend override = %q, want %q", yamlCfg.BackendOverride("default-dirs"), "user-dirs")
		}
		if yamlCfg.ResolveAlias(config.AliasDefaultDirs, "dl") != "download" {
			t.Errorf("yaml alias dl = %q, want %q", yamlCfg.ResolveAlias(config.AliasDefaultDirs, "dl"), "download")
		}

		// JSON config decodes properly
		jsonPath := filepath.Join(t.TempDir(), "conf.json")
		jsonContent := `{"backends":{"default-apps":"mimeapps"},"aliases":{"default_apps":{"web":"firefox.desktop"}}}`
		if err := os.WriteFile(jsonPath, []byte(jsonContent), 0o600); err != nil {
			t.Fatalf("write json config: %v", err)
		}
		jsonCfg := testkit.MustJSON[config.Config](t, testkit.MustRunConf(t, []string{"--config", jsonPath, "--json", "config", "show"}, opts...).Stdout)
		if jsonCfg.BackendOverride("default-apps") != "mimeapps" {
			t.Errorf("json backend override = %q, want %q", jsonCfg.BackendOverride("default-apps"), "mimeapps")
		}
		if jsonCfg.ResolveAlias(config.AliasDefaultApps, "web") != "firefox.desktop" {
			t.Errorf("json alias web = %q, want %q", jsonCfg.ResolveAlias(config.AliasDefaultApps, "web"), "firefox.desktop")
		}
	})
}

func TestBackendResolutionPrecedence(t *testing.T) {
	t.Parallel()

	busAddr := dbusmock.StartPrivateBus(t)
	dbusmock.StartNMOnAddr(t, busAddr)
	dbusmock.StartIWDOnAddr(t, busAddr)

	xdgConfig, baseOpts := testkit.IsolatedConfigOpts(t)
	opts := testkit.ExtendEnv(baseOpts, testkit.DBusEnv(busAddr))

	// 1. Auto-detect selects networkmanager (priority 120 > iwd 100).
	if got := testkit.SelectedBackend(t, domain.DomainWifi, opts...); got != "networkmanager" {
		t.Fatalf("auto-detect wifi = %q, want networkmanager", got)
	}

	// 2. config.toml overrides auto-detect.
	confDir := filepath.Join(xdgConfig, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir conf dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte("[backends]\nwifi = \"iwd\"\n"), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	if got := testkit.SelectedBackend(t, domain.DomainWifi, opts...); got != "iwd" {
		t.Fatalf("config.toml wifi = %q, want iwd", got)
	}

	// 3. CONF_BACKENDS_WIFI overrides config.toml.
	envOpts := testkit.ExtendEnv(opts, testkit.WithEnv("CONF_BACKENDS_WIFI", "networkmanager"))
	if got := testkit.SelectedBackend(t, domain.DomainWifi, envOpts...); got != "networkmanager" {
		t.Fatalf("CONF_BACKENDS_WIFI wifi = %q, want networkmanager", got)
	}

	// 4. --backend flag overrides CONF_BACKENDS_WIFI.
	domains := testkit.DoctorDomains(t, []string{"--backend", "wifi=iwd"}, envOpts...)
	var got string
	for _, dr := range domains {
		if dr.Domain == domain.DomainWifi {
			got = dr.Selected
			break
		}
	}
	if got != "iwd" {
		t.Fatalf("--backend wifi=iwd got %q, want iwd", got)
	}
}

func TestMissingDepsEmptyPath(t *testing.T) {
	t.Parallel()

	_, baseOpts := testkit.IsolatedConfigOpts(t)
	emptyPath := t.TempDir()
	homeDir := t.TempDir()
	xdgData := t.TempDir()
	xdgDataDirs := t.TempDir()
	xdgConfigDirs := t.TempDir()

	opts := testkit.ExtendEnv(baseOpts,
		testkit.WithEnv("PATH", emptyPath),
		testkit.WithEnv("DISPLAY", ":99"),
		testkit.WithEnv("WAYLAND_DISPLAY", ""),
		testkit.WithEnv("HOME", homeDir),
		testkit.WithEnv("XDG_DATA_HOME", xdgData),
		testkit.WithEnv("XDG_DATA_DIRS", xdgDataDirs),
		testkit.WithEnv("XDG_CONFIG_DIRS", xdgConfigDirs),
	)

	// Verify pure-Go backends are selected even with empty PATH.
	domains := testkit.DoctorDomains(t, nil, opts...)
	selected := make(map[string]string, len(domains))
	for _, dr := range domains {
		selected[dr.Domain] = dr.Selected
	}
	for dom, want := range map[string]string{
		domain.DomainDefaultApps: "mimeapps",
		domain.DomainDefaultDirs: "user-dirs",
		domain.DomainCursor:      "xcursor",
	} {
		if got := selected[dom]; got != want {
			t.Errorf("domain %q selected = %q, want %q", dom, got, want)
		}
	}

	// Seed a minimal desktop entry for default-apps round-trip.
	appsDir := filepath.Join(xdgData, "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatalf("mkdir applications: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "test-browser.desktop"), []byte("[Desktop Entry]\nType=Application\nName=Test Browser\nExec=/bin/true %u\nMimeType=x-scheme-handler/http;x-scheme-handler/https;text/html;\n"), 0o644); err != nil {
		t.Fatalf("write desktop file: %v", err)
	}

	testkit.MustRunConf(t, []string{"default-apps", "role", "set", "browser", "test-browser.desktop"}, opts...)
	gotApp := testkit.MustJSON[domain.MimeDefault](t, testkit.MustRunConf(t, []string{"--json", "default-apps", "role", "get", "browser"}, opts...).Stdout)
	if gotApp.Default == nil || gotApp.Default.ID != "test-browser.desktop" {
		t.Errorf("default-apps browser = %+v, want test-browser.desktop", gotApp.Default)
	}
	testkit.MustRunConf(t, []string{"default-apps", "role", "unset", "browser"}, opts...)

	// default-dirs round-trip.
	dlDir := filepath.Join(homeDir, "dl")
	testkit.MustRunConf(t, []string{"default-dirs", "set", "download", dlDir, "--mkdir"}, opts...)
	gotDir := testkit.MustJSON[domain.UserDir](t, testkit.MustRunConf(t, []string{"--json", "default-dirs", "get", "download"}, opts...).Stdout)
	if gotDir.Path != dlDir {
		t.Errorf("default-dirs download = %q, want %q", gotDir.Path, dlDir)
	}
	testkit.MustRunConf(t, []string{"default-dirs", "unset", "download"}, opts...)

	// cursor round-trip with a temp icon theme.
	themeDir := filepath.Join(xdgData, "icons", "TestCursor", "cursors")
	if err := os.MkdirAll(themeDir, 0o755); err != nil {
		t.Fatalf("mkdir cursor theme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(xdgData, "icons", "TestCursor", "index.theme"), []byte("[Icon Theme]\nName=TestCursor\nComment=Integration test cursor\n"), 0o644); err != nil {
		t.Fatalf("write index.theme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "left_ptr"), []byte("dummy"), 0o644); err != nil {
		t.Fatalf("write left_ptr: %v", err)
	}

	themes := testkit.MustJSON[[]domain.CursorTheme](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "list"}, opts...).Stdout)
	if !slices.ContainsFunc(themes, func(ct domain.CursorTheme) bool { return ct.Name == "TestCursor" }) {
		t.Errorf("cursor list missing TestCursor: %+v", themes)
	}
	testkit.MustRunConf(t, []string{"personalization", "cursor", "set", "TestCursor", "--size", "32"}, opts...)
	curState := testkit.MustJSON[domain.CursorState](t, testkit.MustRunConf(t, []string{"--json", "personalization", "cursor", "get"}, opts...).Stdout)
	if curState.Theme != "TestCursor" || curState.Size != 32 {
		t.Errorf("cursor get = %+v, want Theme=TestCursor Size=32", curState)
	}

	// Representative commands requiring external binaries fail cleanly in JSON mode.
	for _, args := range [][]string{
		{"--json", "audio", "volume", "get"},
		{"--json", "display", "monitor", "list"},
		{"--json", "notify", "get"},
	} {
		res := testkit.RunConf(t, args, opts...)
		testkit.AssertCleanJSONError(t, res, 1, "not found in PATH")
	}
}

func TestAuditConcurrentAndResilience(t *testing.T) {
	t.Parallel()

	t.Run("basic_lifecycle", func(t *testing.T) {
		t.Parallel()

		_, baseOpts := testkit.IsolatedConfigOpts(t)
		homeDir := t.TempDir()
		opts := testkit.ExtendEnv(baseOpts, testkit.WithEnv("HOME", homeDir))

		// Initially empty.
		initial := testkit.MustJSON[[]audit.Entry](t, testkit.MustRunConf(t, []string{"--json", "audit", "list"}, opts...).Stdout)
		if len(initial) != 0 {
			t.Fatalf("initial audit list len = %d, want 0", len(initial))
		}

		dlDir := filepath.Join(homeDir, "dl")
		testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, opts...)
		testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "unset", "download"}, opts...)

		entries := testkit.MustJSON[[]audit.Entry](t, testkit.MustRunConf(t, []string{"--json", "audit", "list", "--limit", "0"}, opts...).Stdout)
		if len(entries) != 2 {
			t.Fatalf("audit list len = %d, want 2: %+v", len(entries), entries)
		}

		// CONF_AUDIT_ENABLED=false suppresses new entries.
		disabledOpts := testkit.ExtendEnv(opts, testkit.WithEnv("CONF_AUDIT_ENABLED", "false"))
		testkit.MustRunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, disabledOpts...)
		entriesAfterDisable := testkit.MustJSON[[]audit.Entry](t, testkit.MustRunConf(t, []string{"--json", "audit", "list", "--limit", "0"}, opts...).Stdout)
		if len(entriesAfterDisable) != 2 {
			t.Errorf("audit list len after disabled = %d, want 2", len(entriesAfterDisable))
		}

		// clear removes all entries.
		testkit.MustRunConf(t, []string{"audit", "clear"}, opts...)
		afterClear := testkit.MustJSON[[]audit.Entry](t, testkit.MustRunConf(t, []string{"--json", "audit", "list"}, opts...).Stdout)
		if len(afterClear) != 0 {
			t.Errorf("audit list len after clear = %d, want 0", len(afterClear))
		}
	})

	t.Run("unwritable_audit_path", func(t *testing.T) {
		t.Parallel()

		_, baseOpts := testkit.IsolatedConfigOpts(t)
		homeDir := t.TempDir()
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatalf("write blocker file: %v", err)
		}
		badAuditPath := filepath.Join(blocker, "audit.jsonl")
		opts := testkit.ExtendEnv(baseOpts,
			testkit.WithEnv("HOME", homeDir),
			testkit.WithEnv("CONF_AUDIT_PATH", badAuditPath),
		)

		dlDir := filepath.Join(homeDir, "dl")
		res := testkit.MustRunConf(t, []string{"--json", "default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, opts...)
		if !json.Valid([]byte(res.Stdout)) {
			t.Errorf("stdout is not valid JSON: %q", res.Stdout)
		}
		if res.Stderr != "" {
			t.Errorf("expected empty stderr with unwritable audit path, got %q", res.Stderr)
		}
	})

	t.Run("concurrent_flock", func(t *testing.T) {
		t.Parallel()

		_, baseOpts := testkit.IsolatedConfigOpts(t)
		homeDir := t.TempDir()
		dlDir := filepath.Join(homeDir, "dl")
		opts := testkit.ExtendEnv(baseOpts, testkit.WithEnv("HOME", homeDir))

		const workers = 6
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				res := testkit.RunConf(t, []string{"default-dirs", "--backend", "user-dirs", "set", "download", dlDir, "--mkdir"}, opts...)
				if res.Code != 0 {
					t.Errorf("concurrent set failed (exit %d): %s", res.Code, res.Stderr)
				}
			}()
		}
		wg.Wait()

		entries := testkit.MustJSON[[]audit.Entry](t, testkit.MustRunConf(t, []string{"--json", "audit", "list", "--limit", "0"}, opts...).Stdout)
		if len(entries) != workers {
			t.Errorf("concurrent audit entries = %d, want %d", len(entries), workers)
		}
	})
}
