package background

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
)

// lxPcmanfmRunner saves what --set-wallpaper asks for, as a running desktop would.
type lxPcmanfmRunner struct {
	execx.Runner
	path, format string
	err          error
	ignore       bool
}

func (r *lxPcmanfmRunner) Run(_ string, args ...string) (string, error) {
	if r.err != nil || r.ignore {
		return "", r.err
	}
	path := strings.TrimPrefix(args[0], "--set-wallpaper=")
	mode := strings.TrimPrefix(args[1], "--wallpaper-mode=")
	content := strings.NewReplacer("{path}", path, "{mode}", mode).Replace(r.format)
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return "", err
	}
	return "", os.WriteFile(r.path, []byte(content), 0o600)
}

func TestPcmanfmBackgrounds(t *testing.T) {
	t.Parallel()
	for _, desk := range []struct {
		name, file, format string
		factory            func(execx.Runner, func(string) string, func() (string, error)) (domain.Background, error)
	}{
		{"lxqt", "pcmanfm-qt/lxqt/settings.conf", "[Desktop]\nWallpaper={path}\nWallpaperMode={mode}\n",
			func(r execx.Runner, getenv func(string) string, home func() (string, error)) (domain.Background, error) {
				return LxqtFactoryWithEnv(r, getenv, home, func(time.Duration) {}).New()
			}},
		{"lxde", "pcmanfm/LXDE/desktop-items-0.conf", "[*]\nwallpaper={path}\nwallpaper_mode={mode}\n",
			func(r execx.Runner, getenv func(string) string, home func() (string, error)) (domain.Background, error) {
				return LxdeFactoryWithEnv(r, getenv, home, func(time.Duration) {}).New()
			}},
	} {
		for _, tc := range []struct {
			name    string
			opts    domain.BackgroundSetOptions
			err     error
			ignore  bool
			wantErr string
		}{
			{name: "fill", opts: domain.BackgroundSetOptions{Path: "/p/a b.png"}},
			{name: "center", opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeCenter}},
			{name: "color", opts: domain.BackgroundSetOptions{Color: "#000000"}, wantErr: "invalid argument"},
			{name: "output", opts: domain.BackgroundSetOptions{Path: "/a.png", Output: "DP-1"}, wantErr: "invalid argument"},
			{name: "command fails", opts: domain.BackgroundSetOptions{Path: "/a.png"}, err: errors.New("boom"), wantErr: "boom"},
			{name: "ignored", opts: domain.BackgroundSetOptions{Path: "/a.png"}, ignore: true, wantErr: "did not save"},
		} {
			t.Run(desk.name+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				env := map[string]string{"XDG_CONFIG_HOME": dir, "XDG_CONFIG_DIRS": dir + "/none"}
				r := &lxPcmanfmRunner{path: filepath.Join(dir, desk.file), format: desk.format, err: tc.err, ignore: tc.ignore}
				b, err := desk.factory(r, func(k string) string { return env[k] }, func() (string, error) { return dir, nil })
				if err != nil {
					t.Fatal(err)
				}
				st, err := b.SetBackground(tc.opts)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("error = %v, want %q", err, tc.wantErr)
					}
					return
				}
				want := tc.opts.Mode
				if want == "" {
					want = domain.BackgroundModeFill
				}
				if err != nil || st.Entries[0].Path != tc.opts.Path || st.Entries[0].Mode != want {
					t.Fatalf("SetBackground = %+v, %v", st, err)
				}
			})
		}
	}
}
