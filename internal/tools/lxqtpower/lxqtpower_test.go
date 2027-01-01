package lxqtpower

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/tools/xfconf/xfconftest"
)

func versionRunner(out string) *xfconftest.Runner {
	return &xfconftest.Runner{Output: map[string]string{"lxqt-powermanagement --version": out}}
}

func TestHasMonitorTime(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]bool{
		"lxqt-powermanagement 2.1.0\nliblxqt   2.4.0\nQt        6.8.2\n": false,
		"lxqt-powermanagement 2.3.0\n":                                   false,
		"lxqt-powermanagement 2.4.0\n":                                   true,
		"lxqt-powermanagement 2.10.1\n":                                  true,
		"lxqt-powermanagement 3.0.0\n":                                   true,
	} {
		c := &Config{r: versionRunner(out)}
		if got, err := c.hasMonitorTime(); err != nil || got != want {
			t.Errorf("%q: hasMonitorTime = %v, %v; want %v", out, got, err, want)
		}
	}
	c := &Config{r: versionRunner("unknown\n")}
	if _, err := c.hasMonitorTime(); err == nil {
		t.Error("no error for an unreadable version")
	}
}

func TestTimes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// idlenessACTime is QTime(0, 15) exactly as Qt writes it.
	const content = "[General]\nidlenessACTime=@Variant(\\0\\0\\0\\xf\\0\\r\\xbb\\xa0)\nidlenessAction=4\nother=1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		return map[string]string{"XDG_CONFIG_HOME": home, "XDG_CONFIG_DIRS": "/nonexistent"}[k]
	}
	r := versionRunner("lxqt-powermanagement 2.4.0\n")
	c, err := Load(r, getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ActionTime(AC); got != 900 {
		t.Errorf("ActionTime = %d, want 900", got)
	}
	if off, err := c.ScreenOffTime(AC); err != nil || off != 0 || c.Action(Battery) != ActionSuspend || c.WatcherEnabled() {
		t.Errorf("defaults: action %d, screen off %d, %v", c.Action(Battery), off, err)
	}
	c.SetActionTime(AC, 900)
	if err := c.SetScreenOffTime(Battery, 125); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), content) {
		t.Errorf("rewriting the same time changed the file: %q", data)
	}
	c, err = Load(r, getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.ScreenOffTime(Battery); err != nil || got != 125 {
		t.Errorf("ScreenOffTime = %d, %v; want 125", got, err)
	}
	// An older daemon ignores the monitor time.
	c.r = versionRunner("lxqt-powermanagement 2.1.0\n")
	if got, err := c.ScreenOffTime(Battery); err != nil || got != 0 {
		t.Errorf("ScreenOffTime before 2.4 = %d, %v; want 0", got, err)
	}
}
