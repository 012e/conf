//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

func TestMissingDepsEmptyPathDoctorAndCommands(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	emptyBin := t.TempDir()
	home := t.TempDir()
	xdgData := t.TempDir()
	env := append(append([]envOption(nil), base...),
		withEnv("PATH", emptyBin),
		withEnv("DISPLAY", ":99"),
		withEnv("HOME", home),
		withEnv("XDG_DATA_HOME", xdgData),
		withEnv("XDG_DATA_DIRS", t.TempDir()),
		withEnv("XDG_CONFIG_DIRS", t.TempDir()),
	)

	res := mustRunConf(t, []string{"--json", "doctor"}, env...)
	report := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, res.Stdout)

	cliBackends := map[string]bool{
		"wpctl":            true,
		"pactl":            true,
		"amixer":           true,
		"xrandr":           true,
		"logind":           true,
		"xset":             true,
		"xinput":           true,
		"setxkbmap":        true,
		"powerprofilesctl": true,
		"upower":           true,
		"bluetoothctl":     true,
		"dunstctl":         true,
		"xdg-mime":         true,
		"xdg-user-dirs":    true,
		"feh":              true,
		"xwallpaper":       true,
		"gsettings":        true,
	}
	seenCLI := map[string]bool{}
	seenPureGo := map[string]bool{}

	for _, dr := range report.Domains {
		for _, br := range dr.Backends {
			if cliBackends[br.Name] {
				seenCLI[br.Name] = true
				if br.OK {
					t.Errorf("expected backend %q (%s) OK=false with empty PATH, got OK=true (%q)", br.Name, dr.Domain, br.Reason)
				}
				if !strings.Contains(br.Reason, "not found in PATH") {
					t.Errorf("expected backend %q reason to mention 'not found in PATH', got %q", br.Name, br.Reason)
				}
			}
			if (dr.Domain == "default-apps" && br.Name == "mimeapps") || (dr.Domain == "default-dirs" && br.Name == "user-dirs") || (dr.Domain == "cursor" && br.Name == "xcursor") {
				seenPureGo[br.Name] = true
				if !br.OK || !br.Selected {
					t.Errorf("expected pure-Go backend %q (%s) OK=true Selected=true, got %+v", br.Name, dr.Domain, br)
				}
			}
		}
	}
	if len(seenCLI) != len(cliBackends) {
		t.Errorf("doctor missing CLI backends: got %d, want %d", len(seenCLI), len(cliBackends))
	}
	if !seenPureGo["mimeapps"] || !seenPureGo["user-dirs"] || !seenPureGo["xcursor"] {
		t.Errorf("expected mimeapps, user-dirs, and xcursor in doctor report: %v", seenPureGo)
	}

	// Failing --json commands for every CLI-backed domain must exit 1 with clean stdout and "not found in PATH" in stderr.
	for _, args := range [][]string{
		{"--json", "audio", "volume", "get"},
		{"--json", "display", "monitor", "list"},
		{"--json", "session", "screensaver", "get"},
		{"--json", "input", "pointer", "list"},
		{"--json", "input", "keyboard", "layout", "get"},
		{"--json", "power", "profile", "get"},
		{"--json", "bluetooth", "power", "get"},
		{"--json", "notify", "pause", "get"},
		{"--json", "personalization", "background", "get"},
	} {
		r := runConf(t, args, env...)
		assertCleanJSONError(t, r, 1, "not found in PATH")
	}

	// Known-but-missing explicit --backend exits 1 with clean JSON stdout.
	for _, args := range [][]string{
		{"--json", "audio", "--backend", "pactl", "volume", "get"},
		{"--json", "audio", "--backend", "amixer", "volume", "get"},
		{"--json", "audio", "--backend", "wpctl", "volume", "get"},
		{"--json", "display", "brightness", "--backend", "logind", "get"},
		{"--json", "display", "brightness", "--backend", "xrandr", "get"},
		{"--json", "power", "battery", "--backend", "upower", "get"},
		{"--json", "default-apps", "--backend", "xdg-mime", "mime", "get", "application/pdf"},
		{"--json", "default-dirs", "--backend", "xdg-user-dirs", "get", "download"},
		{"--json", "personalization", "background", "--backend", "feh", "get"},
		{"--json", "personalization", "background", "--backend", "xwallpaper", "get"},
		{"--json", "personalization", "background", "--backend", "gsettings", "get"},
		{"--json", "personalization", "cursor", "--backend", "gsettings", "get"},
	} {
		r := runConf(t, args, env...)
		assertCleanJSONError(t, r, 1, "not found in PATH")
	}

	// Unknown --backend exits 2 with clean JSON stdout.
	for _, args := range [][]string{
		{"--json", "audio", "--backend", "nope", "volume", "get"},
		{"--json", "display", "brightness", "--backend", "nope", "get"},
		{"--json", "power", "profile", "--backend", "nope", "get"},
		{"--json", "power", "battery", "--backend", "nope", "get"},
		{"--json", "bluetooth", "--backend", "nope", "power", "get"},
		{"--json", "default-apps", "--backend", "nope", "list"},
		{"--json", "default-dirs", "--backend", "nope", "list"},
		{"--json", "personalization", "background", "--backend", "nope", "get"},
		{"--json", "personalization", "cursor", "--backend", "nope", "get"},
	} {
		r := runConf(t, args, env...)
		assertCleanJSONError(t, r, 2, "unknown backend")
	}

	// Pure-Go backends still work end-to-end with empty PATH.
	appsDir := filepath.Join(xdgData, "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	desktopBody := "[Desktop Entry]\nType=Application\nName=Zathura\nExec=zathura %U\nMimeType=application/pdf;\n"
	if err := os.WriteFile(filepath.Join(appsDir, "org.pwmt.zathura.desktop"), []byte(desktopBody), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunConf(t, []string{"--json", "default-apps", "set", "pdf", "zathura"}, env...)
	gotApp := mustJSON[struct {
		Default *domain.DesktopApp `json:"default"`
	}](t, mustRunConf(t, []string{"--json", "default-apps", "get", "pdf"}, env...).Stdout)
	if gotApp.Default == nil || gotApp.Default.ID != "org.pwmt.zathura.desktop" {
		t.Fatalf("pure-Go default-apps failed under empty PATH: %+v", gotApp)
	}
	mustRunConf(t, []string{"--json", "default-apps", "unset", "pdf"}, env...)

	dlDir := filepath.Join(home, "dl")
	mustRunConf(t, []string{"--json", "default-dirs", "set", "download", dlDir, "--mkdir"}, env...)
	gotDir := mustJSON[domain.UserDir](t, mustRunConf(t, []string{"--json", "default-dirs", "get", "download"}, env...).Stdout)
	if gotDir.Path != dlDir {
		t.Fatalf("pure-Go default-dirs failed under empty PATH: %+v", gotDir)
	}
	mustRunConf(t, []string{"--json", "default-dirs", "unset", "download"}, env...)

	// Pure-Go xcursor works end-to-end under empty PATH.
	themeDir := filepath.Join(xdgData, "icons", "EmptyPath-Cursor")
	if err := os.MkdirAll(filepath.Join(themeDir, "cursors"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themeDir, "index.theme"), []byte("[Icon Theme]\nName=EmptyPath Cursor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed := mustJSON[[]domain.CursorTheme](t, mustRunConf(t, []string{"--json", "personalization", "cursor", "list"}, env...).Stdout)
	if len(listed) != 1 || listed[0].Name != "EmptyPath-Cursor" {
		t.Fatalf("pure-Go cursor list failed under empty PATH: %+v", listed)
	}
	mustRunConf(t, []string{"--json", "personalization", "cursor", "set", "EmptyPath-Cursor", "--size", "28"}, env...)
	gotCur := mustJSON[domain.CursorState](t, mustRunConf(t, []string{"--json", "personalization", "cursor", "get"}, env...).Stdout)
	if gotCur.Theme != "EmptyPath-Cursor" || gotCur.Size != 28 || !gotCur.Consistent {
		t.Fatalf("pure-Go cursor get failed under empty PATH: %+v", gotCur)
	}
}

func TestMissingDepsPartialBinaries(t *testing.T) {
	// 1. Multi-binary probe: xdg-user-dir present, xdg-user-dirs-update missing.
	t.Run("xdg-user-dirs partial", func(t *testing.T) {
		_, base := isolatedConfigOpts(t)
		partBin := t.TempDir()
		writeShim(t, partBin, "xdg-user-dir", "#!/bin/sh\nprintf '%s\\n' \"$HOME\"\n")
		env := append(append([]envOption(nil), base...), withEnv("PATH", partBin))

		res := mustRunConf(t, []string{"--json", "doctor"}, env...)
		report := mustJSON[struct {
			Domains []registry.DomainReport `json:"domains"`
		}](t, res.Stdout)
		found := false
		for _, dr := range report.Domains {
			if dr.Domain != "default-dirs" {
				continue
			}
			for _, br := range dr.Backends {
				if br.Name == "xdg-user-dirs" {
					found = true
					if br.OK {
						t.Errorf("expected xdg-user-dirs OK=false when xdg-user-dirs-update missing")
					}
					if !strings.Contains(br.Reason, "xdg-user-dirs-update not found in PATH") {
						t.Errorf("unexpected reason: %q", br.Reason)
					}
				}
			}
		}
		if !found {
			t.Fatal("xdg-user-dirs backend not found in doctor report")
		}

		r := runConf(t, []string{"--json", "default-dirs", "--backend", "xdg-user-dirs", "get", "download"}, env...)
		assertCleanJSONError(t, r, 1, "xdg-user-dirs-update not found in PATH")
	})

	// 2. Keyboard partial deps: setxkbmap present, xset & xkbcomp missing.
	t.Run("keyboard partial", func(t *testing.T) {
		requireEnv(t, "DISPLAY")
		setxkbmapPath, err := exec.LookPath("setxkbmap")
		if err != nil {
			if os.Getenv("CONF_E2E_STRICT") == "1" {
				t.Fatalf("setxkbmap not found in PATH (CONF_E2E_STRICT=1)")
			}
			t.Skip("setxkbmap not found in PATH")
		}
		_, base := isolatedConfigOpts(t)
		partBin := t.TempDir()
		if err := os.Symlink(setxkbmapPath, filepath.Join(partBin, "setxkbmap")); err != nil {
			t.Fatal(err)
		}
		env := append(append([]envOption(nil), base...), withEnv("PATH", partBin))

		// Layout get succeeds via graceful fallback when xkbcomp is absent.
		res := mustRunConf(t, []string{"--json", "input", "keyboard", "layout", "get"}, env...)
		kb := mustJSON[map[string]string](t, res.Stdout)
		if kb["layout"] == "" {
			t.Errorf("expected non-empty layout without xkbcomp, got %+v", kb)
		}

		// Repeat get/set require xset and must fail cleanly in JSON mode.
		rGet := runConf(t, []string{"--json", "input", "keyboard", "repeat", "get"}, env...)
		assertCleanJSONError(t, rGet, 1, "xset")

		rSet := runConf(t, []string{"--json", "input", "keyboard", "repeat", "set", "250", "35"}, env...)
		assertCleanJSONError(t, rSet, 1, "xset")
	})
}
