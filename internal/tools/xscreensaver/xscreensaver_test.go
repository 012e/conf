package xscreensaver

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fakeRunner struct{ err error }

func (f fakeRunner) Run(string, ...string) (string, error) { return "", f.err }
func (f fakeRunner) LookPath(name string) (string, error)  { return name, nil }

func TestProbe(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, desktop, display string
		err                    error
		want                   bool
	}{
		{name: "running", desktop: "LXDE", display: ":0", want: true},
		{name: "stopped", desktop: "LXDE", display: ":0", err: errors.New("no")},
		{name: "gnome", desktop: "GNOME", display: ":0"},
		{name: "no display", desktop: "LXDE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"XDG_CURRENT_DESKTOP": tc.desktop, "DISPLAY": tc.display}
			got := Probe(fakeRunner{tc.err}, func(k string) string { return env[k] })
			if got.OK != tc.want {
				t.Errorf("Probe = %+v, want OK %v", got, tc.want)
			}
		})
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	defaults := filepath.Join(dir, "defaults")
	user := filepath.Join(dir, ".xscreensaver")
	for path, content := range map[string]string{
		defaults: "*timeout:\t0:10:00\n*lock:\tFalse\n",
		user:     "# kept\nmode:\trandom\nprograms: \\\n  a -root \\n\\\n\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home := func() (string, error) { return dir, nil }
	c, err := load(home, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if sec, err := c.Seconds("timeout", 0); sec != 600 || err != nil {
		t.Errorf("default timeout = %d, %v", sec, err)
	}
	c.Set("timeout", Duration(3660))
	c.Set("mode", "off")
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(user)
	if err != nil {
		t.Fatal(err)
	}
	const want = "# kept\nmode:\toff\nprograms: \\\n  a -root \\n\\\n\ntimeout:\t1:01:00\n"
	if string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
}

// XScreenSaver compares modification times in whole seconds.
func TestSaveChangesModTimeWithinASecond(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, ".xscreensaver")
	var last int64
	for i := range 3 {
		c, err := load(func() (string, error) { return dir, nil }, filepath.Join(dir, "none"))
		if err != nil {
			t.Fatal(err)
		}
		c.Set("timeout", Duration(60+i))
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.ModTime().Unix(); got <= last {
			t.Errorf("save %d: modification time %d, want later than %d", i, got, last)
		} else {
			last = got
		}
	}
}
