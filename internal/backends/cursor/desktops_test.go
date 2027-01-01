package cursor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/xfconf/xfconftest"
)

func TestDesktopCursors(t *testing.T) {
	t.Parallel()
	for _, desk := range []struct {
		name, file, system, want string
		factory                  func(execx.Runner, func(string) string, func() (string, error)) registry.Factory[domain.Cursor]
	}{
		{name: "XFCE", factory: XfceFactoryWithEnv},
		{name: "LXQt", factory: LxqtFactoryWithEnv, file: "lxqt/session.conf",
			system: "[General]\nkeep=1\n[Mouse]\ncursor_theme=old\n", want: "cursor_theme=Adwaita"},
		{name: "LXDE", factory: LxdeFactoryWithEnv, file: "lxsession/LXDE/desktop.conf",
			system: "[GTK]\nsNet/ThemeName=keep\nsGtk/CursorThemeName=old\n", want: "sNet/ThemeName=keep"},
	} {
		t.Run(desk.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			env := map[string]string{"XDG_CURRENT_DESKTOP": desk.name, "XDG_CONFIG_HOME": filepath.Join(dir, "user"), "XDG_CONFIG_DIRS": filepath.Join(dir, "system"), "XDG_DATA_DIRS": dir}
			if desk.file != "" {
				path := filepath.Join(dir, "system", desk.file)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(desk.system), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := &xfconftest.Runner{Owners: []string{"org.lxde.SessionManager"}}
			factory := desk.factory(r, func(k string) string { return env[k] }, func() (string, error) { return dir, nil })
			if res := factory.Probe(); !res.OK {
				t.Fatalf("Probe = %+v", res)
			}
			b, err := factory.New()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.SetCursor(domain.CursorSetOptions{Size: -1, Theme: "Adwaita"}); err == nil {
				t.Error("negative size accepted")
			}
			if _, err := b.SetCursor(domain.CursorSetOptions{Theme: "Adwaita", Size: 32}); err != nil {
				t.Fatal(err)
			}
			st, err := b.GetCursor()
			if err != nil || st.Theme != "Adwaita" || st.Size != 32 {
				t.Fatalf("GetCursor = %+v, %v", st, err)
			}
			if desk.file != "" {
				data, err := os.ReadFile(filepath.Join(dir, "user", desk.file))
				if err != nil || !strings.Contains(string(data), desk.want) {
					t.Errorf("user file = %q, %v; want %q", data, err, desk.want)
				}
			}
			if desk.name == "LXDE" && !slices.ContainsFunc(r.Calls, func(c string) bool { return strings.Contains(c, "ReloadSettingsDaemon") }) {
				t.Errorf("calls = %q, want a reload", r.Calls)
			}
			if desk.name == "XFCE" {
				r.Fail = map[string]error{"xfconf-query -c xsettings -p /Gtk/CursorThemeName -n": errors.New("boom")}
				if _, err := b.SetCursor(domain.CursorSetOptions{Theme: "x"}); err == nil {
					t.Error("write failure ignored")
				}
			}
		})
	}
}
