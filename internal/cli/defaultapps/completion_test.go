package defaultapps_test

import (
	"slices"
	"strings"
	"testing"

	"conf/internal/config"
	"conf/internal/domain"
)

func runComplete(t *testing.T, b domain.DefaultApps, cfg *config.Config, args ...string) ([]string, string) {
	t.Helper()
	root, stdout, stderr := newTestRoot(t, b, "mimeapps", cfg)
	root.SetOut(stdout)
	root.SetErr(stderr)
	full := append([]string{"__complete"}, args...)
	root.SetArgs(full)
	if err := root.Execute(); err != nil {
		t.Fatalf("__complete %v failed: %v\nstderr: %s", args, err, stderr.String())
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	if len(lines) == 0 {
		return nil, ""
	}
	directive := lines[len(lines)-1]
	items := lines[:len(lines)-1]
	if len(items) == 1 && items[0] == "" {
		items = nil
	}
	return items, directive
}

func completionValues(items []string) []string {
	out := make([]string, len(items))
	for i, item := range items {
		val, _, _ := strings.Cut(item, "\t")
		out[i] = val
	}
	return out
}

func TestCompleteRoleGetTarget(t *testing.T) {
	t.Parallel()
	b := &basicBackend{
		knownMimes: map[string][]string{
			"image/": {"image/png", "image/jpeg", "image/webp"},
			"app":    {"application/pdf", "application/zip"},
		},
	}

	t.Run("empty returns built-in roles only", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "role", "get", "")
		vals := completionValues(items)
		for _, want := range []string{"browser", "pdf", "files", "mail", "image", "video", "audio"} {
			if !slices.Contains(vals, want) {
				t.Errorf("expected role %q in completions, got %v", want, vals)
			}
		}
		for _, v := range vals {
			if strings.Contains(v, "/") {
				t.Errorf("unexpected MIME target %q in Layer 1 completions", v)
			}
		}
		if dir != ":4" {
			t.Errorf("expected ShellCompDirectiveNoFileComp (:4), got %q", dir)
		}
	})

	t.Run("prefix filters roles", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "role", "get", "b")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"browser"}) {
			t.Errorf("expected [browser], got %v", vals)
		}
	})

	t.Run("mime prefix returns no MIME types on Layer 1", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "role", "get", "app")
		if len(items) != 0 {
			t.Errorf("expected no items for 'app' on Layer 1, got %v", items)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("slash returns no MIME types on Layer 1", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "role", "get", "image/")
		if len(items) != 0 {
			t.Errorf("expected no items for 'image/' on Layer 1, got %v", items)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("no completion after first arg", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "role", "get", "pdf", "")
		if len(items) != 0 {
			t.Errorf("expected no items after first arg, got %v", items)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})
}

func TestCompleteMimeGetTarget(t *testing.T) {
	t.Parallel()
	b := &basicBackend{
		knownMimes: map[string][]string{
			"":        {"application/pdf", "image/png", "text/plain"},
			"image/":  {"image/png", "image/jpeg", "image/webp"},
			"image/p": {"image/png"},
			"app":     {"application/pdf", "application/zip"},
		},
	}

	t.Run("empty returns known mimes and no built-in roles", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "mime", "get", "")
		vals := completionValues(items)
		for _, want := range []string{"application/pdf", "image/png", "text/plain"} {
			if !slices.Contains(vals, want) {
				t.Errorf("expected %q in completions, got %v", want, vals)
			}
		}
		for _, role := range []string{"browser", "pdf", "files", "mail", "image", "video", "audio"} {
			if slices.Contains(vals, role) {
				t.Errorf("did not expect built-in role %q in Layer 2 completions, got %v", role, vals)
			}
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("slash completes wildcard and known mimes", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "mime", "get", "image/")
		vals := completionValues(items)
		for _, want := range []string{"image/*", "image/png", "image/jpeg", "image/webp"} {
			if !slices.Contains(vals, want) {
				t.Errorf("expected %q in completions, got %v", want, vals)
			}
		}
	})

	t.Run("prefix completes known mimes", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "mime", "get", "app")
		vals := completionValues(items)
		for _, want := range []string{"application/pdf", "application/zip"} {
			if !slices.Contains(vals, want) {
				t.Errorf("expected %q in completions, got %v", want, vals)
			}
		}
	})

	t.Run("dot extension disables file completion with no candidates", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "mime", "get", ".pd")
		if len(items) != 0 {
			t.Errorf("expected no items for .pd, got %v", items)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("no completion after first arg", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "mime", "get", "application/pdf", "")
		if len(items) != 0 {
			t.Errorf("expected no items after first arg, got %v", items)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})
}

func TestCompleteSet(t *testing.T) {
	t.Parallel()
	b := &basicBackend{
		installed: []domain.DesktopApp{
			{ID: "firefox.desktop", Name: "Firefox", Exec: "firefox %u", MimeTypes: []string{"text/html", "x-scheme-handler/http", "x-scheme-handler/https"}},
			{ID: "chromium.desktop", Name: "Chromium", Exec: "chromium %U", MimeTypes: []string{"text/html", "x-scheme-handler/https"}},
			{ID: "hidden-browser.desktop", Name: "Hidden Browser", NoDisplay: true, MimeTypes: []string{"text/html"}},
			{ID: "org.pwmt.zathura.desktop", Name: "Zathura", Exec: "zathura %U", MimeTypes: []string{"application/pdf"}},
			{ID: "mpv.desktop", Name: "mpv", Exec: "mpv %U", MimeTypes: []string{"video/mp4"}},
		},
		knownMimes: map[string][]string{
			"app": {"application/pdf"},
		},
	}

	t.Run("layer1 arg 0 completes roles only", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "role", "set", "p")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"pdf"}) {
			t.Errorf("expected [pdf], got %v", vals)
		}
	})

	t.Run("layer2 arg 0 completes mimes only", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "mime", "set", "app")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"application/pdf"}) {
			t.Errorf("expected [application/pdf], got %v", vals)
		}
	})

	t.Run("layer1 arg 1 prioritizes visible apps advertising target mime", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "role", "set", "browser", "")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"chromium.desktop", "firefox.desktop"}) {
			t.Errorf("expected [chromium.desktop firefox.desktop], got %v", vals)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("layer2 arg 1 prioritizes visible apps advertising mime target", func(t *testing.T) {
		t.Parallel()
		items, dir := runComplete(t, b, nil, "default-apps", "mime", "set", "application/pdf", "")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"org.pwmt.zathura.desktop"}) {
			t.Errorf("expected [org.pwmt.zathura.desktop], got %v", vals)
		}
		if dir != ":4" {
			t.Errorf("expected :4, got %q", dir)
		}
	})

	t.Run("arg 1 falls back to other installed apps when prefix does not match advertising apps", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "role", "set", "pdf", "mp")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"mpv.desktop"}) {
			t.Errorf("expected [mpv.desktop], got %v", vals)
		}
	})

	t.Run("arg 1 matches reverse-DNS leaf", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "role", "set", "pdf", "zat")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"org.pwmt.zathura.desktop"}) {
			t.Errorf("expected [org.pwmt.zathura.desktop], got %v", vals)
		}
	})

	t.Run("arg 2 excludes already chosen app including short name", func(t *testing.T) {
		t.Parallel()
		items, _ := runComplete(t, b, nil, "default-apps", "role", "set", "browser", "firefox", "")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"chromium.desktop"}) {
			t.Errorf("expected [chromium.desktop], got %v", vals)
		}
	})

	t.Run("includes configured aliases", func(t *testing.T) {
		t.Parallel()
		cfg := config.Default()
		cfg.Aliases["default_apps"] = map[string]string{"reader": "org.pwmt.zathura.desktop"}
		items, _ := runComplete(t, b, cfg, "default-apps", "role", "set", "pdf", "read")
		vals := completionValues(items)
		if !slices.Contains(vals, "reader") {
			t.Errorf("expected alias reader in completions, got %v", vals)
		}
	})
}

func TestCompleteUnsetTarget(t *testing.T) {
	t.Parallel()
	firefox := &domain.DesktopApp{ID: "firefox.desktop", Name: "Firefox", Installed: true}
	zathura := &domain.DesktopApp{ID: "zathura.desktop", Name: "Zathura", Installed: true}

	t.Run("layer1 manager backend completes only configured roles", func(t *testing.T) {
		t.Parallel()
		b := &managerBackend{
			basicBackend: &basicBackend{},
			configured: []domain.MimeDefault{
				{MimeType: "application/pdf", Default: zathura},
				{MimeType: "text/html", Default: firefox},
			},
		}
		items, dir := runComplete(t, b, nil, "default-apps", "role", "unset", "")
		vals := completionValues(items)
		for _, want := range []string{"browser", "pdf"} {
			if !slices.Contains(vals, want) {
				t.Errorf("expected %q in completions, got %v", want, vals)
			}
		}
		for _, unwanted := range []string{"video", "application/pdf", "text/html"} {
			if slices.Contains(vals, unwanted) {
				t.Errorf("did not expect %q in Layer 1 unset completions, got %v", unwanted, vals)
			}
		}
		if dir != ":36" { // NoFileComp (4) | KeepOrder (32)
			t.Errorf("expected :36, got %q", dir)
		}
	})

	t.Run("layer2 manager backend completes only configured mimes", func(t *testing.T) {
		t.Parallel()
		b := &managerBackend{
			basicBackend: &basicBackend{},
			configured: []domain.MimeDefault{
				{MimeType: "application/pdf", Default: zathura},
				{MimeType: "text/html", Default: firefox},
			},
		}
		items, dir := runComplete(t, b, nil, "default-apps", "mime", "unset", "")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"application/pdf", "text/html"}) {
			t.Errorf("expected [application/pdf text/html], got %v", vals)
		}
		if dir != ":36" {
			t.Errorf("expected :36, got %q", dir)
		}
	})

	t.Run("manager backend forwards --desktop flag on both layers", func(t *testing.T) {
		t.Parallel()
		b := &managerBackend{
			basicBackend: &basicBackend{},
			configured:   []domain.MimeDefault{{MimeType: "application/pdf", Default: zathura}},
		}
		_, _ = runComplete(t, b, nil, "default-apps", "role", "unset", "--desktop", "sway", "")
		if b.lastDesktop != "sway" {
			t.Errorf("expected lastDesktop=sway for Layer 1 unset, got %q", b.lastDesktop)
		}
		b.lastDesktop = ""
		_, _ = runComplete(t, b, nil, "default-apps", "mime", "unset", "--desktop", "KDE", "")
		if b.lastDesktop != "KDE" {
			t.Errorf("expected lastDesktop=KDE for Layer 2 unset, got %q", b.lastDesktop)
		}
	})

	t.Run("layer1 basic backend falls back to built-in roles", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{}
		items, _ := runComplete(t, b, nil, "default-apps", "role", "unset", "b")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"browser"}) {
			t.Errorf("expected [browser], got %v", vals)
		}
	})

	t.Run("layer2 basic backend falls back to known mimes", func(t *testing.T) {
		t.Parallel()
		b := &basicBackend{
			knownMimes: map[string][]string{
				"app": {"application/pdf"},
			},
		}
		items, _ := runComplete(t, b, nil, "default-apps", "mime", "unset", "app")
		vals := completionValues(items)
		if !slices.Equal(vals, []string{"application/pdf"}) {
			t.Errorf("expected [application/pdf], got %v", vals)
		}
	})
}

func TestCompleteDesktopFlag(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "Hyprland:wlroots")
	b := &basicBackend{}
	cmds := [][]string{
		{"default-apps", "role", "list", "--desktop", ""},
		{"default-apps", "role", "get", "--desktop", ""},
		{"default-apps", "role", "set", "--desktop", ""},
		{"default-apps", "role", "unset", "--desktop", ""},
		{"default-apps", "mime", "list", "--desktop", ""},
		{"default-apps", "mime", "get", "--desktop", ""},
		{"default-apps", "mime", "set", "--desktop", ""},
		{"default-apps", "mime", "unset", "--desktop", ""},
	}
	for _, args := range cmds {
		items, dir := runComplete(t, b, nil, args...)
		if len(items) < 2 || items[0] != "Hyprland" || items[1] != "wlroots" {
			t.Errorf("%v: expected XDG_CURRENT_DESKTOP entries first, got %v", args, items)
		}
		if !slices.Contains(items, "GNOME") || !slices.Contains(items, "KDE") {
			t.Errorf("%v: expected common desktops, got %v", args, items)
		}
		if dir != ":36" {
			t.Errorf("%v: expected :36, got %q", args, dir)
		}
	}
}
