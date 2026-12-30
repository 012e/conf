package defaultapps_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/cli/defaultapps"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type setCall struct {
	mime       string
	desktopIDs []string
	desktop    string
}

type unsetCall struct {
	mime    string
	desktop string
}

// basicBackend implements only domain.DefaultApps (like xdg-mime).
type basicBackend struct {
	defaults    map[string]domain.MimeDefault
	installed   []domain.DesktopApp
	extMimes    map[string]string
	knownMimes  map[string][]string
	setCalls    []setCall
	setErr      error
}

func (b *basicBackend) GetDefault(mimeType, desktop string) (domain.MimeDefault, error) {
	if desktop != "" {
		if md, ok := b.defaults[desktop+":"+mimeType]; ok {
			return md, nil
		}
	}
	if md, ok := b.defaults[mimeType]; ok {
		return md, nil
	}
	return domain.MimeDefault{MimeType: mimeType}, nil
}

func (b *basicBackend) SetDefault(mimeType string, desktopIDs []string, desktop string) error {
	if b.setErr != nil {
		return b.setErr
	}
	b.setCalls = append(b.setCalls, setCall{
		mime:       mimeType,
		desktopIDs: slices.Clone(desktopIDs),
		desktop:    desktop,
	})
	return nil
}

func (b *basicBackend) ListInstalled() ([]domain.DesktopApp, error) {
	return b.installed, nil
}

func (b *basicBackend) MimeForExtension(ext string) (string, error) {
	if m, ok := b.extMimes[strings.ToLower(ext)]; ok {
		return m, nil
	}
	return "", errors.New("unknown extension")
}

func (b *basicBackend) KnownMimes(prefix string) ([]string, error) {
	return b.knownMimes[strings.ToLower(prefix)], nil
}

// managerBackend implements both domain.DefaultApps and domain.DefaultAppsManager (like mimeapps).
type managerBackend struct {
	*basicBackend
	configured  []domain.MimeDefault
	unsetCalls  []unsetCall
	unsetMap    map[string]bool
	lastDesktop string
}

func (m *managerBackend) ListConfigured(desktop string) ([]domain.MimeDefault, error) {
	m.lastDesktop = desktop
	return m.configured, nil
}

func (m *managerBackend) UnsetDefault(mimeType, desktop string) (bool, error) {
	m.unsetCalls = append(m.unsetCalls, unsetCall{mime: mimeType, desktop: desktop})
	if m.unsetMap != nil {
		if removed, ok := m.unsetMap[mimeType]; ok {
			return removed, nil
		}
	}
	return false, nil
}

func sampleInstalled() []domain.DesktopApp {
	return []domain.DesktopApp{
		{
			ID:        "firefox.desktop",
			Name:      "Firefox",
			Exec:      "/usr/lib/firefox/firefox %u",
			TryExec:   "firefox",
			MimeTypes: []string{"x-scheme-handler/http", "x-scheme-handler/https", "text/html", "application/xhtml+xml"},
			Installed: true,
		},
		{
			ID:        "chromium.desktop",
			Name:      "Chromium",
			Exec:      `"/usr/bin/chromium" --incognito %U`,
			MimeTypes: []string{"x-scheme-handler/http", "x-scheme-handler/https", "text/html", "application/xhtml+xml"},
			Installed: true,
		},
		{
			ID:        "org.pwmt.zathura.desktop",
			Name:      "Zathura",
			Exec:      "/usr/bin/zathura %U",
			MimeTypes: []string{"application/pdf"},
			Installed: true,
		},
		{
			ID:        "org.gnome.Evince.desktop",
			Name:      "Document Viewer",
			Exec:      "evince %U",
			MimeTypes: []string{"application/pdf"},
			Installed: true,
		},
		{
			ID:        "mpv.desktop",
			Name:      "mpv Media Player",
			Exec:      "/usr/bin/mpv --player-operation-mode=pseudo-gui -- %U",
			TryExec:   "/usr/bin/mpv-bin",
			MimeTypes: []string{"video/mp4", "video/x-matroska"},
			Installed: true,
		},
		{
			ID:        "app.zen_browser.zen.desktop",
			Name:      "Zen Browser",
			Exec:      "/opt/zen/zen-bin %u",
			MimeTypes: []string{"x-scheme-handler/http", "x-scheme-handler/https", "text/html", "application/xhtml+xml"},
			Installed: true,
		},
		{
			ID:        "org.example.viewer.desktop",
			Name:      "Example Viewer",
			Exec:      "/usr/bin/exview %f",
			Installed: true,
		},
		{
			ID:        "com.hidden.viewer.desktop",
			Name:      "Hidden Viewer",
			Exec:      "/usr/bin/hview %f",
			NoDisplay: true,
			Installed: true,
		},
		{
			ID:        "org.foo.reader.desktop",
			Name:      "Foo Reader",
			Exec:      "/usr/bin/fooreader %f",
			Installed: true,
		},
		{
			ID:        "com.bar.reader.desktop",
			Name:      "Bar Reader",
			Exec:      "/usr/bin/barreader %f",
			Installed: true,
		},
	}
}

func newTestRoot(t *testing.T, b domain.DefaultApps, name string, cfg *config.Config) (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	if cfg == nil {
		cfg = config.Default()
	}
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.DefaultApps]("default-apps")
	reg.Register(registry.Factory[domain.DefaultApps]{
		Name:     name,
		Priority: 100,
		New:      func() (domain.DefaultApps, error) { return b, nil },
	})
	env := &cli.Env{
		Config:      cfg,
		Stdout:      &stdout,
		Stderr:      &stderr,
		ColorMode:   "never",
		DefaultApps: reg,
	}
	root := &cobra.Command{Use: "conf", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&env.JSONOutput, "json", false, "Emit JSON")
	root.AddCommand(defaultapps.New(env))
	return root, &stdout, &stderr
}

func TestListRolesStatesAndJSON(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(home, ".config", "mimeapps.list")
	firefox := &domain.DesktopApp{ID: "firefox.desktop", Name: "Firefox", Installed: true}
	chromium := &domain.DesktopApp{ID: "chromium.desktop", Name: "Chromium", Installed: true}
	zathura := &domain.DesktopApp{ID: "org.pwmt.zathura.desktop", Name: "Zathura", Installed: true}
	missing := &domain.DesktopApp{ID: "gone.desktop", Name: "gone.desktop", Installed: false}

	b := &basicBackend{
		defaults: map[string]domain.MimeDefault{
			// browser: mixed (firefox + chromium)
			"x-scheme-handler/http":  {MimeType: "x-scheme-handler/http", Default: firefox, Source: userFile},
			"x-scheme-handler/https": {MimeType: "x-scheme-handler/https", Default: firefox, Source: userFile},
			"text/html":              {MimeType: "text/html", Default: chromium, Source: userFile},
			"application/xhtml+xml":  {MimeType: "application/xhtml+xml", Default: chromium, Source: userFile},
			// pdf: consistent installed
			"application/pdf": {MimeType: "application/pdf", Default: zathura, Source: userFile},
			// mail: missing
			"x-scheme-handler/mailto": {MimeType: "x-scheme-handler/mailto", Default: missing, Source: userFile},
			// remaining roles unset
		},
	}

	root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
	root.SetArgs([]string{"default-apps", "role", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"ROLE", "APP", "DESKTOP ID", "FILE",
		"browser", "mixed (2)", "firefox.desktop, chromium.desktop",
		"pdf", "Zathura", "org.pwmt.zathura.desktop", "~/.config/mimeapps.list",
		"mail", "missing", "gone.desktop (missing)",
		"calendar", "(unset)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list output missing %q:\n%s", want, out)
		}
	}

	// JSON view
	root, stdout, _ = newTestRoot(t, b, "mimeapps", nil)
	root.SetArgs([]string{"--json", "default-apps", "role", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("list --json failed: %v", err)
	}
	var summaries []struct {
		Role       string               `json:"role"`
		Consistent bool                 `json:"consistent"`
		Default    *domain.DesktopApp   `json:"default"`
		Entries    []domain.MimeDefault `json:"entries"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &summaries); err != nil {
		t.Fatalf("unmarshal list JSON: %v\n%s", err, stdout.String())
	}
	if len(summaries) != 11 {
		t.Fatalf("expected 11 built-in roles, got %d", len(summaries))
	}
	if summaries[0].Role != "browser" || summaries[0].Consistent || summaries[0].Default != nil {
		t.Errorf("unexpected browser summary: %+v", summaries[0])
	}
	if summaries[1].Role != "pdf" || !summaries[1].Consistent || summaries[1].Default == nil || summaries[1].Default.ID != "org.pwmt.zathura.desktop" {
		t.Errorf("unexpected pdf summary: %+v", summaries[1])
	}
}

func TestListAllFlagRemoved(t *testing.T) {
	t.Parallel()
	b := &basicBackend{}
	root, _, _ := newTestRoot(t, b, "mimeapps", nil)
	root.SetArgs([]string{"default-apps", "role", "list", "--all"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected error for removed --all flag on default-apps list")
	}
}

func TestMimeListWithAndWithoutManager(t *testing.T) {
	t.Parallel()
	basic := &basicBackend{}
	root, _, _ := newTestRoot(t, basic, "xdg-mime", nil)
	root.SetArgs([]string{"default-apps", "mime", "list"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "--backend mimeapps") {
		t.Fatalf("expected manager-required error mentioning --backend mimeapps, got: %v", err)
	}

	zathura := &domain.DesktopApp{ID: "org.pwmt.zathura.desktop", Name: "Zathura", Installed: true}
	mgr := &managerBackend{
		basicBackend: &basicBackend{},
		configured: []domain.MimeDefault{
			{
				MimeType:  "application/pdf",
				Default:   zathura,
				Fallbacks: []string{"org.gnome.Evince.desktop"},
			},
		},
	}
	root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
	root.SetArgs([]string{"default-apps", "mime", "list", "--desktop", "sway"})
	if err := root.Execute(); err != nil {
		t.Fatalf("mime list failed: %v", err)
	}
	if mgr.lastDesktop != "sway" {
		t.Errorf("desktop flag = %q, want sway", mgr.lastDesktop)
	}
	for _, want := range []string{"MIME TYPE", "APP", "DESKTOP ID", "FALLBACKS", "application/pdf", "Zathura", "org.gnome.Evince.desktop"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("mime list missing %q:\n%s", want, stdout.String())
		}
	}

	// Empty JSON array when nil configured
	mgr.configured = nil
	root, stdout, _ = newTestRoot(t, mgr, "mimeapps", nil)
	root.SetArgs([]string{"--json", "default-apps", "mime", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("mime list --json failed: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "[]" {
		t.Errorf("expected empty JSON array [], got %q", stdout.String())
	}
}

func TestGetTargetsNotesAndJSON(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(home, ".config", "mimeapps.list")
	swayFile := filepath.Join(home, ".config", "sway-mimeapps.list")
	zathura := &domain.DesktopApp{ID: "org.pwmt.zathura.desktop", Name: "Zathura", Installed: true}
	firefox := &domain.DesktopApp{ID: "firefox.desktop", Name: "Firefox", Installed: true}
	chromium := &domain.DesktopApp{ID: "chromium.desktop", Name: "Chromium", Installed: true}
	missing := &domain.DesktopApp{ID: "gone.desktop", Name: "gone.desktop", Installed: false}

	b := &basicBackend{
		defaults: map[string]domain.MimeDefault{
			"application/pdf": {
				MimeType:   "application/pdf",
				Default:    zathura,
				Fallbacks:  []string{"org.gnome.Evince.desktop"},
				Source:     userFile,
				ShadowedBy: swayFile,
			},
			"x-scheme-handler/mailto": {
				MimeType: "x-scheme-handler/mailto",
				Default:  missing,
				Source:   userFile,
			},
			"x-scheme-handler/https": {
				MimeType: "x-scheme-handler/https",
				Default:  firefox,
				Source:   userFile,
			},
			"image/png": {
				MimeType: "image/png",
				Default:  firefox,
				Source:   userFile,
			},
			"image/jpeg": {
				MimeType: "image/jpeg",
				Default:  firefox,
				Source:   userFile,
			},
			"x-scheme-handler/http": {MimeType: "x-scheme-handler/http", Default: firefox, Source: userFile},
			"text/html":             {MimeType: "text/html", Default: chromium, Source: userFile},
			"application/xhtml+xml": {MimeType: "application/xhtml+xml", Default: chromium, Source: userFile},
		},
		extMimes: map[string]string{
			".pdf": "application/pdf",
		},
		knownMimes: map[string][]string{
			"image/": {"image/png", "image/jpeg"},
		},
	}

	// Role + shadowing note
	t.Run("role with shadow note", func(t *testing.T) {
		t.Parallel()
		root, stdout, stderr := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "get", "pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("get pdf failed: %v", err)
		}
		for _, want := range []string{"target: pdf (application/pdf)", "default: Zathura (org.pwmt.zathura.desktop)", "fallbacks: org.gnome.Evince.desktop", "file: ~/.config/mimeapps.list"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("stdout missing %q:\n%s", want, stdout.String())
			}
		}
		if !strings.Contains(stderr.String(), "overridden by desktop-specific config ~/.config/sway-mimeapps.list") {
			t.Errorf("expected shadow note on stderr, got: %q", stderr.String())
		}
	})

	// Layer 1 rejects MIME/ext/scheme/wildcard and points to `conf default-apps mime`.
	for _, target := range []string{"application/pdf", ".pdf", "mailto:", "https://", "image/*"} {
		t.Run("layer1_rejects_"+target, func(t *testing.T) {
			t.Parallel()
			root, _, _ := newTestRoot(t, b, "mimeapps", nil)
			root.SetArgs([]string{"default-apps", "role", "get", target})
			err := root.Execute()
			if err == nil {
				t.Fatalf("expected error for MIME target %q on Layer 1", target)
			}
			want := "conf default-apps mime get " + target
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		})
	}

	// Layer 2 rejects built-in roles and points to `conf default-apps`.
	for _, role := range []string{"pdf", "BROWSER"} {
		t.Run("layer2_rejects_role_"+role, func(t *testing.T) {
			t.Parallel()
			root, _, _ := newTestRoot(t, b, "mimeapps", nil)
			root.SetArgs([]string{"default-apps", "mime", "get", role})
			err := root.Execute()
			if err == nil {
				t.Fatalf("expected error for role %q on Layer 2", role)
			}
			want := "conf default-apps role get " + strings.ToLower(role)
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		})
	}

	// Extension (Layer 2)
	t.Run("extension target", func(t *testing.T) {
		t.Parallel()
		root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"--json", "default-apps", "mime", "get", ".pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime get .pdf failed: %v", err)
		}
		var res map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal get JSON: %v", err)
		}
		for _, key := range []string{"target", "kind", "resolved_mimes", "consistent", "default", "fallbacks", "source", "shadowed_by", "entries"} {
			if _, ok := res[key]; !ok {
				t.Errorf("missing JSON key %q in %v", key, res)
			}
		}
		if res["kind"] != "extension" {
			t.Errorf("kind = %v, want extension", res["kind"])
		}
	})

	// Scheme targets (mailto: with missing app note, https://)
	t.Run("scheme mailto missing app", func(t *testing.T) {
		t.Parallel()
		root, stdout, stderr := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "get", "mailto:"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime get mailto: failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "gone.desktop (missing)") {
			t.Errorf("expected missing app in stdout:\n%s", stdout.String())
		}
		if !strings.Contains(stderr.String(), `desktop entry "gone.desktop" is not installed`) {
			t.Errorf("expected missing app note on stderr, got: %q", stderr.String())
		}
	})

	t.Run("scheme https://", func(t *testing.T) {
		t.Parallel()
		root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "get", "https://"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime get https:// failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "Firefox (firefox.desktop)") {
			t.Errorf("unexpected stdout:\n%s", stdout.String())
		}
	})

	// Wildcard target
	t.Run("wildcard image/*", func(t *testing.T) {
		t.Parallel()
		root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"--json", "default-apps", "mime", "get", "image/*"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime get image/* failed: %v", err)
		}
		var res struct {
			Kind          string   `json:"kind"`
			ResolvedMimes []string `json:"resolved_mimes"`
			Consistent    bool     `json:"consistent"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Kind != "wildcard" || !res.Consistent || len(res.ResolvedMimes) != 2 {
			t.Errorf("unexpected wildcard result: %+v", res)
		}
	})

	// Exact MIME target
	t.Run("exact mime", func(t *testing.T) {
		t.Parallel()
		root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "get", "APPLICATION/PDF"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime get APPLICATION/PDF failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "target: application/pdf") {
			t.Errorf("unexpected stdout:\n%s", stdout.String())
		}
	})

	// Mixed multi-MIME role
	t.Run("mixed role", func(t *testing.T) {
		t.Parallel()
		root, stdout, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "get", "browser"})
		if err := root.Execute(); err != nil {
			t.Fatalf("get browser failed: %v", err)
		}
		for _, want := range []string{"default: mixed", "MIME TYPE", "x-scheme-handler/http", "text/html", "firefox.desktop", "chromium.desktop"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("mixed role output missing %q:\n%s", want, stdout.String())
			}
		}
	})

	// Unknown role suggestions (Layer 1)
	t.Run("unknown role suggestions", func(t *testing.T) {
		t.Parallel()
		root, _, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "get", "browsr"})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected error for unknown role")
		}
		for _, want := range []string{"did you mean:", "browser", "valid roles:"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	// Unknown MIME target explains accepted formats (Layer 2)
	t.Run("invalid mime format message", func(t *testing.T) {
		t.Parallel()
		root, _, _ := newTestRoot(t, b, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "get", "notamimetype"})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected error for invalid MIME target")
		}
		for _, want := range []string{".ext", "scheme:", "type/*", "type/subtype"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	// Invalid targets (Layer 2)
	for _, bad := range []string{"://", "123:", ".", ".bad/ext", "/*", "video/*", "/pdf", "text/", "a/b/c"} {
		t.Run("invalid_"+bad, func(t *testing.T) {
			t.Parallel()
			root, _, _ := newTestRoot(t, b, "mimeapps", nil)
			root.SetArgs([]string{"default-apps", "mime", "get", bad})
			if err := root.Execute(); err == nil {
				t.Errorf("expected error for invalid target %q", bad)
			}
		})
	}
}

func TestSetAppResolutionAndFlags(t *testing.T) {
	t.Parallel()
	cfg, err := config.ParseString(`
[aliases.default_apps]
myzen = "app.zen_browser.zen.desktop"
`)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		query  string
		wantID string
	}{
		{name: "alias", query: "myzen", wantID: "app.zen_browser.zen.desktop"},
		{name: "exact desktop id case-insensitive", query: "FIREFOX.DESKTOP", wantID: "firefox.desktop"},
		{name: "id without .desktop suffix", query: "firefox", wantID: "firefox.desktop"},
		{name: "reverse-dns leaf", query: "zathura", wantID: "org.pwmt.zathura.desktop"},
		{name: "exact Name case-insensitive", query: "document viewer", wantID: "org.gnome.Evince.desktop"},
		{name: "TryExec binary basename", query: "mpv-bin", wantID: "mpv.desktop"},
		{name: "Exec first token quoted basename", query: "chromium", wantID: "chromium.desktop"},
		{name: "unique substring", query: "Media Player", wantID: "mpv.desktop"},
		{name: "NoDisplay tie break prefers visible app", query: "viewer", wantID: "org.example.viewer.desktop"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := &basicBackend{installed: sampleInstalled()}
			root, stdout, _ := newTestRoot(t, b, "mimeapps", cfg)
			root.SetArgs([]string{"default-apps", "role", "set", "pdf", tc.query})
			if err := root.Execute(); err != nil {
				t.Fatalf("set pdf %q failed: %v", tc.query, err)
			}
			if len(b.setCalls) != 1 || len(b.setCalls[0].desktopIDs) != 1 || b.setCalls[0].desktopIDs[0] != tc.wantID {
				t.Fatalf("setCalls = %+v, want [%s]", b.setCalls, tc.wantID)
			}
			if !strings.Contains(stdout.String(), tc.wantID) {
				t.Errorf("stdout %q missing %q", stdout.String(), tc.wantID)
			}
		})
	}

	// Ambiguous match error lists candidates
	t.Run("ambiguous match", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "pdf", "reader"})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected ambiguity error")
		}
		for _, want := range []string{"ambiguous", "Bar Reader (com.bar.reader.desktop)", "Foo Reader (org.foo.reader.desktop)"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	// Typo suggestions
	t.Run("typo suggestions", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "browser", "firfox"})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected not-found error")
		}
		if !strings.Contains(err.Error(), "did you mean:") || !strings.Contains(err.Error(), "Firefox (firefox.desktop)") {
			t.Errorf("expected Firefox suggestion in error: %q", err.Error())
		}
	})

	// --force requires .desktop suffix
	t.Run("force without .desktop errors", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "--force", "pdf", "customapp"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), ".desktop") {
			t.Fatalf("expected .desktop requirement error, got: %v", err)
		}
	})

	t.Run("force with .desktop succeeds", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "--force", "pdf", "custom.app.desktop"})
		if err := root.Execute(); err != nil {
			t.Fatalf("set --force failed: %v", err)
		}
		if len(b.setCalls) != 1 || b.setCalls[0].desktopIDs[0] != "custom.app.desktop" {
			t.Fatalf("unexpected setCalls: %+v", b.setCalls)
		}
	})

	// Fallbacks + deduplication + MimeTypes mismatch note + shadow warning
	t.Run("fallbacks dedup mime note and shadow warning", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{
			installed: sampleInstalled(),
			defaults: map[string]domain.MimeDefault{
				"application/pdf": {
					MimeType:   "application/pdf",
					ShadowedBy: "/etc/xdg/sway-mimeapps.list",
				},
			},
		}
		root, stdout, stderr := newTestRoot(t, b, "mimeapps", cfg)
		// mpv does not advertise application/pdf; duplicate zathura should be deduped.
		root.SetArgs([]string{"default-apps", "role", "set", "pdf", "mpv", "zathura", "org.pwmt.zathura.desktop", "evince"})
		if err := root.Execute(); err != nil {
			t.Fatalf("set with fallbacks failed: %v", err)
		}
		wantIDs := []string{"mpv.desktop", "org.pwmt.zathura.desktop", "org.gnome.Evince.desktop"}
		if len(b.setCalls) != 1 || !slices.Equal(b.setCalls[0].desktopIDs, wantIDs) {
			t.Fatalf("desktopIDs = %v, want %v", b.setCalls, wantIDs)
		}
		if !strings.Contains(stdout.String(), "fallbacks: org.pwmt.zathura.desktop, org.gnome.Evince.desktop") {
			t.Errorf("stdout missing fallbacks:\n%s", stdout.String())
		}
		if !strings.Contains(stderr.String(), "does not advertise support for application/pdf") {
			t.Errorf("expected MimeType mismatch note on stderr, got: %q", stderr.String())
		}
		if !strings.Contains(stderr.String(), "overridden by desktop-specific config /etc/xdg/sway-mimeapps.list") {
			t.Errorf("expected shadow warning on stderr, got: %q", stderr.String())
		}
	})

	// --dry-run (text & JSON) does not call SetDefault
	t.Run("dry run JSON and text", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, stdout, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "--dry-run", "browser", "firefox", "chromium"})
		if err := root.Execute(); err != nil {
			t.Fatalf("set --dry-run failed: %v", err)
		}
		if len(b.setCalls) != 0 {
			t.Fatalf("expected 0 SetDefault calls on --dry-run, got %d", len(b.setCalls))
		}
		if !strings.Contains(stdout.String(), "would set browser -> Firefox (firefox.desktop)") {
			t.Errorf("unexpected dry-run stdout:\n%s", stdout.String())
		}

		root, stdout, stderr := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"--json", "default-apps", "role", "set", "--dry-run", "pdf", "mpv"})
		if err := root.Execute(); err != nil {
			t.Fatalf("set --dry-run --json failed: %v", err)
		}
		if stderr.Len() != 0 {
			t.Errorf("expected no stderr notes in --json mode, got: %q", stderr.String())
		}
		var res struct {
			Target        string            `json:"target"`
			ResolvedMimes []string          `json:"resolved_mimes"`
			Default       domain.DesktopApp `json:"default"`
			DryRun        bool              `json:"dry_run"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal set JSON: %v\n%s", err, stdout.String())
		}
		if !res.DryRun || res.Default.ID != "mpv.desktop" || len(res.ResolvedMimes) != 1 {
			t.Errorf("unexpected set JSON result: %+v", res)
		}
	})

	// Layer 1 set rejects MIME target; Layer 2 set rejects role
	t.Run("layer1 set rejects mime", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "role", "set", "application/pdf", "zathura"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "conf default-apps mime set application/pdf") {
			t.Fatalf("expected hint for mime set, got: %v", err)
		}
	})

	t.Run("layer2 set rejects role", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "mime", "set", "pdf", "zathura"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "conf default-apps role set pdf") {
			t.Fatalf("expected hint for role set, got: %v", err)
		}
	})

	// Layer 2 mime set works
	t.Run("layer2 mime set", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{
			installed: sampleInstalled(),
			extMimes:  map[string]string{".pdf": "application/pdf"},
		}
		root, _, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"default-apps", "mime", "set", ".pdf", "zathura"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime set .pdf failed: %v", err)
		}
		if len(b.setCalls) != 1 || b.setCalls[0].mime != "application/pdf" || b.setCalls[0].desktopIDs[0] != "org.pwmt.zathura.desktop" {
			t.Fatalf("unexpected setCalls: %+v", b.setCalls)
		}
	})

	// Non-dry-run --json
	t.Run("set JSON", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{installed: sampleInstalled()}
		root, stdout, _ := newTestRoot(t, b, "mimeapps", cfg)
		root.SetArgs([]string{"--json", "default-apps", "role", "set", "--desktop", "KDE", "pdf", "zathura", "evince"})
		if err := root.Execute(); err != nil {
			t.Fatalf("set --json failed: %v", err)
		}
		if len(b.setCalls) != 1 || b.setCalls[0].desktop != "KDE" {
			t.Fatalf("unexpected setCalls: %+v", b.setCalls)
		}
		var res struct {
			Desktop   string   `json:"desktop"`
			Fallbacks []string `json:"fallbacks"`
			DryRun    bool     `json:"dry_run"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.DryRun || res.Desktop != "KDE" || !slices.Equal(res.Fallbacks, []string{"org.gnome.Evince.desktop"}) {
			t.Errorf("unexpected set JSON: %+v", res)
		}
	})
}

func TestUnsetCommand(t *testing.T) {
	t.Parallel()
	// Error when backend is not DefaultAppsManager
	t.Run("non-manager backend errors", func(t *testing.T) {
		t.Parallel()
		basic := &basicBackend{}
		root, _, _ := newTestRoot(t, basic, "xdg-mime", nil)
		root.SetArgs([]string{"default-apps", "role", "unset", "pdf"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "--backend mimeapps") {
			t.Fatalf("expected manager error mentioning --backend mimeapps, got: %v", err)
		}
	})

	// Removes entries
	t.Run("removes entries", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{
			basicBackend: &basicBackend{},
			unsetMap: map[string]bool{
				"x-scheme-handler/http":  true,
				"x-scheme-handler/https": true,
				"text/html":              false,
				"application/xhtml+xml":  false,
			},
		}
		root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "unset", "browser"})
		if err := root.Execute(); err != nil {
			t.Fatalf("unset browser failed: %v", err)
		}
		if len(mgr.unsetCalls) != 4 {
			t.Fatalf("expected 4 UnsetDefault calls, got %d", len(mgr.unsetCalls))
		}
		if !strings.Contains(stdout.String(), "unset browser (x-scheme-handler/http, x-scheme-handler/https)") {
			t.Errorf("unexpected stdout: %q", stdout.String())
		}
	})

	// Already unset
	t.Run("already unset", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{
			basicBackend: &basicBackend{},
			unsetMap:     map[string]bool{},
		}
		root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "unset", "pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("unset pdf failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "already unset: pdf") {
			t.Errorf("unexpected stdout: %q", stdout.String())
		}
	})

	// --dry-run does not call UnsetDefault
	t.Run("dry run", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{
			basicBackend: &basicBackend{},
			configured: []domain.MimeDefault{
				{MimeType: "application/pdf"},
			},
		}
		root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "unset", "--dry-run", "pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("unset --dry-run failed: %v", err)
		}
		if len(mgr.unsetCalls) != 0 {
			t.Fatalf("expected 0 UnsetDefault calls on --dry-run, got %d", len(mgr.unsetCalls))
		}
		if !strings.Contains(stdout.String(), "would unset pdf (application/pdf)") {
			t.Errorf("unexpected stdout: %q", stdout.String())
		}
	})

	// Layer 1 unset rejects MIME target; Layer 2 unset rejects role
	t.Run("layer1 unset rejects mime", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{basicBackend: &basicBackend{}}
		root, _, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "role", "unset", "application/pdf"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "conf default-apps mime unset application/pdf") {
			t.Fatalf("expected hint for mime unset, got: %v", err)
		}
	})

	t.Run("layer2 unset rejects role", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{basicBackend: &basicBackend{}}
		root, _, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "unset", "pdf"})
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "conf default-apps role unset pdf") {
			t.Fatalf("expected hint for role unset, got: %v", err)
		}
	})

	// Layer 2 mime unset removes entry
	t.Run("layer2 mime unset", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{
			basicBackend: &basicBackend{},
			unsetMap:     map[string]bool{"application/pdf": true},
		}
		root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"default-apps", "mime", "unset", "application/pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("mime unset failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "unset application/pdf (application/pdf)") {
			t.Errorf("unexpected stdout: %q", stdout.String())
		}
	})

	// --json output
	t.Run("json output", func(t *testing.T) {
		t.Parallel()
		mgr := &managerBackend{
			basicBackend: &basicBackend{},
			unsetMap:     map[string]bool{"application/pdf": true},
		}
		root, stdout, _ := newTestRoot(t, mgr, "mimeapps", nil)
		root.SetArgs([]string{"--json", "default-apps", "role", "unset", "pdf"})
		if err := root.Execute(); err != nil {
			t.Fatalf("unset --json failed: %v", err)
		}
		var res struct {
			Target        string   `json:"target"`
			ResolvedMimes []string `json:"resolved_mimes"`
			Removed       []string `json:"removed"`
			DryRun        bool     `json:"dry_run"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal unset JSON: %v\n%s", err, stdout.String())
		}
		if res.Target != "pdf" || res.DryRun || !slices.Equal(res.ResolvedMimes, []string{"application/pdf"}) || !slices.Equal(res.Removed, []string{"application/pdf"}) {
			t.Errorf("unexpected unset JSON: %+v", res)
		}
	})
}

func TestHelpAvoidsJargon(t *testing.T) {
	t.Parallel()
	jargon := []string{"sink", "source", "dpms", "xset", "xkb", "xinput", "autorandr", "daemon"}
	helpCmds := [][]string{
		{"default-apps", "--help"},
		{"default-apps", "role", "--help"},
		{"default-apps", "role", "list", "--help"},
		{"default-apps", "role", "get", "--help"},
		{"default-apps", "role", "set", "--help"},
		{"default-apps", "role", "unset", "--help"},
		{"default-apps", "mime", "--help"},
		{"default-apps", "mime", "list", "--help"},
		{"default-apps", "mime", "get", "--help"},
		{"default-apps", "mime", "set", "--help"},
		{"default-apps", "mime", "unset", "--help"},
	}
	for _, args := range helpCmds {
		root, stdout, stderr := newTestRoot(t, &basicBackend{}, "mimeapps", nil)
		root.SetOut(stdout)
		root.SetErr(stderr)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v) failed: %v", args, err)
		}
		combined := strings.ToLower(stdout.String() + "\n" + stderr.String())
		for _, word := range jargon {
			if strings.Contains(combined, word) {
				t.Errorf("help for %v contains forbidden jargon %q:\n%s", args, word, stdout.String())
			}
		}
	}
}
