package session

import (
	"os"
	"path/filepath"
	"testing"

	"conf/internal/tools/xscreensaver"
)

type xscreensaverRunner struct{}

func (xscreensaverRunner) Run(string, ...string) (string, error) { return "", nil }
func (xscreensaverRunner) LookPath(name string) (string, error)  { return name, nil }

// A disabled XScreenSaver still locks after timeout + lockTimeout if its lock option is on.
func TestXscreensaverOffPostponesLock(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lock, delay, off, on string
	}{
		{name: "no delay", lock: "True", delay: "0:00:00", off: "1000:00:00", on: "0:00:00"},
		{name: "keeps the delay", lock: "True", delay: "0:05:00", off: "1000:05:00", on: "0:05:00"},
		{name: "cut by xscreensaver-settings", lock: "True", delay: "12:00:00", off: "12:00:00", on: "0:00:00"},
		{name: "lock option off", lock: "False", delay: "0:05:00", off: "0:05:00", on: "0:05:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			home := func() (string, error) { return dir, nil }
			content := "mode:\tblank\ntimeout:\t0:10:00\nlock:\t" + tc.lock + "\nlockTimeout:\t" + tc.delay + "\n"
			if err := os.WriteFile(filepath.Join(dir, ".xscreensaver"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			b, err := XscreensaverFactoryWithEnv(xscreensaverRunner{}, os.Getenv, home).New()
			if err != nil {
				t.Fatal(err)
			}
			// Twice each, because the second change must not move the delay again.
			for _, step := range []struct{ mode, want string }{
				{"off", tc.off}, {"off", tc.off}, {"on", tc.on}, {"on", tc.on},
			} {
				if _, err := b.SetScreenSaver(step.mode); err != nil {
					t.Fatal(err)
				}
				c, err := xscreensaver.Load(home)
				if err != nil {
					t.Fatal(err)
				}
				if got := c.String("lockTimeout", ""); got != step.want {
					t.Errorf("after %s: lockTimeout = %s, want %s", step.mode, got, step.want)
				}
				if got := c.String("lock", ""); got != tc.lock {
					t.Errorf("after %s: lock = %s, want %s", step.mode, got, tc.lock)
				}
			}
		})
	}
}
