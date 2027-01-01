package idleservice_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"conf/internal/tools/idleservice"
	"conf/internal/tools/idleservice/idleservicetest"
)

const unit = "conf-idle-sleep.service"

func setup(t *testing.T) (idleservice.Manager, *idleservicetest.Systemd, string) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"XDG_CONFIG_HOME": dir, "DISPLAY": ":0", "XAUTHORITY": "/tmp/xauth"}
	f := idleservicetest.New()
	m := idleservice.New(f, func(k string) string { return env[k] }).WithSleep(func(time.Duration) {})
	return m, f, filepath.Join(dir, "systemd", "user")
}

func service(sec int) idleservice.Service {
	return idleservice.Service{
		Name: idleservice.Sleep, Description: "suspend when idle", Tool: "xidlehook", Locker: "slock", TimeoutSec: sec,
		Exec: []string{"/usr/bin/xidlehook", "--timer", "60", `a "b" $(id -u) 50% \x`, ""},
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStartStateRemove(t *testing.T) {
	t.Parallel()
	m, f, dir := setup(t)
	if st, err := m.State(idleservice.Sleep); err != nil || st.Exists {
		t.Fatalf("missing unit: %+v, %v", st, err)
	}
	if err := m.Start(service(600)); err != nil {
		t.Fatal(err)
	}
	st, err := m.State(idleservice.Sleep)
	if err != nil || !st.Running() || st.TimeoutSec != 600 || st.Tool != "xidlehook" || st.Locker != "slock" {
		t.Fatalf("state = %+v, %v", st, err)
	}
	text := read(t, filepath.Join(dir, unit))
	for _, want := range []string{
		`ExecStart=/usr/bin/xidlehook --timer 60 "a \"b\" $$(id -u) 50%% \\x" ""`,
		"ConditionEnvironment=DISPLAY\n", "KillMode=process\n", "[X-Conf]\nManaged=conf\n", `*:GNOME:*|*:KDE:*`,
		"WantedBy=graphical-session.target conf-idle.target\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("unit lacks %q:\n%s", want, text)
		}
	}
	if !slices.Contains(f.Calls, "systemctl --user import-environment DISPLAY XAUTHORITY") {
		t.Errorf("only set variables must be imported: %q", f.Calls)
	}
	if !strings.Contains(read(t, filepath.Join(dir, idleservice.Target)), "Managed=conf") {
		t.Error("target not written")
	}
	if err := m.Remove(idleservice.Sleep); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, unit)); !os.IsNotExist(err) || f.Active[unit] || f.Enabled[unit] {
		t.Errorf("not removed: %v", err)
	}
	if err := m.Remove(idleservice.Sleep); err != nil {
		t.Errorf("removing twice: %v", err)
	}
}

func TestStartFailureRestores(t *testing.T) {
	t.Parallel()
	m, f, dir := setup(t)
	f.Crash = true
	f.Output["journalctl"] = "cannot open display\n"
	err := m.Start(service(60))
	if err == nil || !strings.Contains(err.Error(), "exit status 1") || !strings.Contains(err.Error(), "cannot open display") {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(filepath.Join(dir, unit)); !os.IsNotExist(serr) || f.Enabled[unit] {
		t.Fatalf("a new unit must be removed again: %v", serr)
	}

	f.Crash = false
	if err := m.Start(service(60)); err != nil {
		t.Fatal(err)
	}
	before := read(t, filepath.Join(dir, unit))
	f.Fail["restart"] = true
	if err := m.Start(service(120)); err == nil {
		t.Fatal("expected restart failure")
	}
	if got := read(t, filepath.Join(dir, unit)); got != before || !f.Enabled[unit] {
		t.Fatalf("previous unit not restored:\n%s", got)
	}
}

func TestForeignUnitUntouched(t *testing.T) {
	t.Parallel()
	for name, create := range map[string]func(path string) error{
		"file":   func(path string) error { return os.WriteFile(path, []byte("[Service]\n"), 0o600) },
		"masked": func(path string) error { return os.Symlink("/dev/null", path) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, f, dir := setup(t)
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := create(filepath.Join(dir, unit)); err != nil {
				t.Fatal(err)
			}
			_, stateErr := m.State(idleservice.Sleep)
			for _, err := range []error{stateErr, m.Start(service(60)), m.Remove(idleservice.Sleep), m.Disable(idleservice.Sleep)} {
				if err == nil || !strings.Contains(err.Error(), "did not create") {
					t.Errorf("err = %v", err)
				}
			}
			if len(f.Calls) != 0 {
				t.Errorf("systemctl ran: %q", f.Calls)
			}
		})
	}
}

func TestUnmanagedAndProbe(t *testing.T) {
	t.Parallel()
	m, f, _ := setup(t)
	f.Active[unit] = true // MainPID 100
	f.Procs = map[string]string{"xidlehook": "100\n", "xautolock": "7\n"}
	got := m.Unmanaged("xidlehook", "xautolock", "hypridle")
	if len(got) != 1 || !strings.Contains(got[0], "xautolock") {
		t.Errorf("warnings = %q", got)
	}
	if !m.Probe().OK {
		t.Error("probe failed")
	}
	f.NoManager = true
	if m.Probe().OK {
		t.Error("probe passed without a user manager")
	}
}

// The rendered unit must be accepted by the installed systemd, including the X- section.
func TestUnitVerifies(t *testing.T) {
	t.Parallel()
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("systemd-analyze not installed")
	}
	m, _, dir := setup(t)
	s := service(60)
	s.Exec[0] = "/bin/true"
	if err := m.Start(s); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), analyze, "--user", "--man=no", "--recursive-errors=no", "verify", filepath.Join(dir, unit))
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil && strings.Contains(string(out), "Failed to initialize") {
		t.Skipf("systemd-analyze cannot run here: %s", out)
	}
	if err != nil || strings.Contains(string(out), unit) {
		t.Fatalf("verify: %v\n%s", err, out)
	}
}
