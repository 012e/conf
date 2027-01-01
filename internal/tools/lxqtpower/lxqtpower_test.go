package lxqtpower

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	c, err := Load(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ActionTime(AC); got != 900 {
		t.Errorf("ActionTime = %d, want 900", got)
	}
	if c.Action(Battery) != ActionSuspend || c.ScreenOffTime(AC) != 0 || c.WatcherEnabled() {
		t.Errorf("defaults: action %d, screen off %d", c.Action(Battery), c.ScreenOffTime(AC))
	}
	c.SetActionTime(AC, 900)
	c.SetScreenOffTime(Battery, 125)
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
	c, err = Load(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ScreenOffTime(Battery); got != 125 {
		t.Errorf("ScreenOffTime = %d, want 125", got)
	}
}
