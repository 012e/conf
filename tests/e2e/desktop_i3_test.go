//go:build e2e

package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/tests/testkit"
)

const idleSleepUnit = "conf-idle-sleep.service"

func i3Spec(string) desktopSpec {
	return desktopSpec{
		backends: map[string]string{
			"background":   "feh",
			"cursor":       "xcursor",
			"color-scheme": "gsettings",
			"notify":       "dunstctl",
			"display":      "xrandr",
			"session":      "xset",
			"screen-off":   "xset",
			"sleep":        "xautolock",
		},
		services: []string{"org.freedesktop.Notifications"},
		read: map[string]reader{
			setWallpaper: fehWallpaper,
			setCursor:    xrdbCursor,
			setColorScheme: func(t *testing.T) string {
				t.Helper()
				return gsettingsValue(t, gnomeInterface, "color-scheme")
			},
			setPortal:    portalColorScheme,
			setScreenOff: xsetScreenOff,
			setSleep: func(t *testing.T) string {
				t.Helper()
				sec := strconv.Itoa(idleServiceSec(t, "sleep"))
				return sec + "/" + sec
			},
			setAutoLock: xsetAutoLock,
			setNotifications: func(t *testing.T) string {
				t.Helper()
				return strings.TrimSpace(testkit.MustRunTool(t, "dunstctl", "is-paused"))
			},
			setDisplay: xrandrLayout,
		},
		unsupported: map[string]string{
			seeSleep: "xautolock counts whole minutes, too slow for every pull request; " +
				"TestI3NoSuspendWhenLockerFails suspends with xautolock -locknow",
		},
		colorSchemes: map[domain.ColorSchemePreference]string{
			domain.ColorSchemeDark:  "'prefer-dark'",
			domain.ColorSchemeLight: "'prefer-light'",
		},
		paused:       "true",
		resumed:      "false",
		canClear:     true,
		cursorTheme:  gnomeCursorTheme,
		screenOffSec: 7200,
		sleepSec:     3600, // the most that xautolock accepts
		autoLockSec:  3000,
		moveMonitor: func(t *testing.T, _ string, _ testkit.EnvOption) {
			t.Helper()
			// The session starts with the second monitor on the right.
			testkit.MustRunTool(t, "xrandr", "--output", "Virtual-2", "--below", "Virtual-1")
		},
		// xset only blanks the screen; xss-lock starts the locker.
		lockArgs: []string{"--backend", "xss-lock"},
		locked:   processRuns("i3lock"),
	}
}

// fehWallpaper reads the script that feh writes to restore the wallpaper.
func fehWallpaper(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".fehbg"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), " ", "%20")
}

var reXrdbCursor = regexp.MustCompile(`(?m)^Xcursor\.(theme|size):\s*(\S+)$`)

// xrdbCursor reads the resources that X programs take their cursor from.
func xrdbCursor(t *testing.T) string {
	t.Helper()
	values := map[string]string{}
	for _, m := range reXrdbCursor.FindAllStringSubmatch(testkit.MustRunTool(t, "xrdb", "-query"), -1) {
		values[m[1]] = m[2]
	}
	return values["theme"] + " " + values["size"]
}

var reDPMSOff = regexp.MustCompile(`Off:\s*(\d+)`)

func xsetScreenOff(t *testing.T) string {
	t.Helper()
	out := testkit.MustRunTool(t, "xset", "q")
	sec := "0"
	if m := reDPMSOff.FindStringSubmatch(out); m != nil && strings.Contains(out, "DPMS is Enabled") {
		sec = m[1]
	}
	return sec + "/" + sec
}

var reXrandrScreen = regexp.MustCompile(`(?m)^(\S+) connected (?:primary )?\d+x\d+\+(\d+)\+(\d+)`)

func xrandrLayout(t *testing.T) string {
	t.Helper()
	var screens []string
	for _, m := range reXrandrScreen.FindAllStringSubmatch(testkit.MustRunTool(t, "xrandr", "--query"), -1) {
		screens = append(screens, m[1]+"@"+m[2]+","+m[3])
	}
	slices.Sort(screens)
	return strings.Join(screens, " ")
}

var reIdleTimeout = regexp.MustCompile(` (-time|timeout) (\d+) `)

// idleServiceSec asks systemd for the timeout that a conf idle service runs with, and
// returns 0 if it does not run.
func idleServiceSec(t *testing.T, name string) int {
	t.Helper()
	out := testkit.MustRunTool(t, "systemctl", "--user", "show", "-p", "ActiveState", "-p", "ExecStart",
		"conf-idle-"+name+".service")
	if !slices.Contains(strings.Split(out, "\n"), "ActiveState=active") {
		return 0
	}
	m := reIdleTimeout.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no timeout in the %s service:\n%s", name, out)
	}
	sec, err := strconv.Atoi(m[2])
	if err != nil {
		t.Fatal(err)
	}
	// xautolock counts minutes, swayidle seconds.
	if m[1] == "-time" {
		sec *= 60
	}
	return sec
}

func processRuns(name string) func(t *testing.T) bool {
	return func(t *testing.T) bool {
		t.Helper()
		return exec.CommandContext(t.Context(), "pgrep", "-x", name).Run() == nil
	}
}

// notificationServer asks the owner of the notification service who it is.
func notificationServer(t *testing.T) string {
	t.Helper()
	return testkit.MustRunTool(t, "busctl", "--user", "call", "org.freedesktop.Notifications",
		"/org/freedesktop/Notifications", "org.freedesktop.Notifications", "GetServerInformation")
}

// The image also has SwayNotificationCenter, which D-Bus could start instead.
func TestI3NotificationDaemonIsDunst(t *testing.T) {
	requireDesktop(t, "i3")
	if got := notificationServer(t); !strings.Contains(got, `"dunst"`) {
		t.Fatalf("notification server = %s, want dunst", got)
	}
}

// i3SleepTest prepares a test of the sleep service and returns the reader of its timeout.
func i3SleepTest(t *testing.T) reader {
	t.Helper()
	spec := requireDesktop(t, "i3")
	restoreIdleOnCleanup(t, setSleep)
	return spec.reader(t, setSleep)
}

func sleepSetArgs(value string) []string {
	return []string{"--json", "session", "idle", setSleep, "set", value}
}

func idleUnitPath(t *testing.T, unit string) string {
	t.Helper()
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(config, "systemd", "user", unit)
}

// fakeTool puts a shell script called name in front of the real tool in conf's PATH.
func fakeTool(t *testing.T, name, script string) testkit.EnvOption {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return testkit.WithEnv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func unitState(t *testing.T, unit string) string {
	t.Helper()
	return strings.TrimSpace(testkit.MustRunTool(t, "systemctl", "--user", "show", "-p", "ActiveState", "--value", unit))
}

func TestI3IdleServiceSurvivesSessionRestart(t *testing.T) {
	read := i3SleepTest(t)
	testkit.MustRunConf(t, sleepSetArgs("3600"))
	waitDesktop(t, "sleep", read, equals("3600/3600"))

	testkit.MustRunTool(t, "systemctl", "--user", "daemon-reload")
	waitDesktop(t, "sleep", read, equals("3600/3600"))

	// graphical-session.target refuses a manual restart. It stops and starts with the
	// target of the i3 session, which the VM image defines.
	const session = "conf-e2e-i3.target"
	start := func() { testkit.MustRunTool(t, "systemctl", "--user", "start", session) }
	t.Cleanup(start)
	testkit.MustRunTool(t, "systemctl", "--user", "stop", session)
	testkit.WaitForCondition(t, "the session and the idle service to stop", 10*time.Second, func() bool {
		return unitState(t, "graphical-session.target") == "inactive" && unitState(t, idleSleepUnit) == "inactive"
	})
	start()
	waitDesktop(t, "sleep", read, equals("3600/3600"))
}

func TestI3IdleServiceRestoredWhenNewOneFails(t *testing.T) {
	read := i3SleepTest(t)
	testkit.MustRunConf(t, sleepSetArgs("3600"))
	path := idleUnitPath(t, idleSleepUnit)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	res := testkit.RunConf(t, sleepSetArgs("1800"), fakeTool(t, "xautolock", "exit 1"))
	testkit.AssertCleanJSONError(t, res, 1, "did not stay running")

	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("unit after a failed change (%v):\n%s\nwant:\n%s", err, after, before)
	}
	waitDesktop(t, "sleep", read, equals("3600/3600"))
	testkit.MustRunTool(t, "systemctl", "--user", "is-enabled", idleSleepUnit)
}

func TestI3IdleServiceLeavesForeignUnit(t *testing.T) {
	i3SleepTest(t)
	testkit.MustRunConf(t, sleepSetArgs("never"))

	path := idleUnitPath(t, idleSleepUnit)
	foreign := []byte("[Service]\nExecStart=/bin/true\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, foreign, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
		testkit.MustRunTool(t, "systemctl", "--user", "daemon-reload")
	})

	for _, value := range []string{"3600", "never"} {
		res := testkit.RunConf(t, sleepSetArgs(value))
		testkit.AssertCleanJSONError(t, res, 1, "conf did not create it")
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, foreign) {
			t.Fatalf("sleep set %s changed the unit (%v):\n%s", value, err, got)
		}
	}
}

// The locker is a script here, so that the test decides whether it locks. xautolock
// -locknow makes the service run it at once.
func TestI3NoSuspendWhenLockerFails(t *testing.T) {
	i3SleepTest(t)
	fakeSuspend(t)

	dir := t.TempDir()
	status, calls := filepath.Join(dir, "status"), filepath.Join(dir, "calls")
	locker := fakeTool(t, "i3lock", "echo locked >>"+calls+"\nexit \"$(cat "+status+")\"")
	setStatus := func(code string) {
		t.Helper()
		if err := os.WriteFile(status, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runs := func() int {
		t.Helper()
		data, err := os.ReadFile(calls)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
	lockNow := func() {
		t.Helper()
		before := runs()
		var asked time.Time
		testkit.WaitForCondition(t, "the locker to run", 20*time.Second, func() bool {
			if runs() > before {
				return true
			}
			// xautolock ignores the request while it still waits for the previous locker, and
			// checks on that once a second, so ask again only after a pause.
			if time.Since(asked) > 3*time.Second {
				testkit.MustRunTool(t, "xautolock", "-locknow")
				asked = time.Now()
			}
			return false
		})
	}
	suspended := func() bool {
		_, err := os.Stat(suspendMarker)
		return err == nil
	}
	testkit.MustRunConf(t, sleepSetArgs("3600"), locker)

	// With a locker that works it suspends, so a missing marker below means something.
	setStatus("0")
	lockNow()
	testkit.WaitForCondition(t, "a suspend", 20*time.Second, suspended)
	// A second request may still be on its way to the locker.
	time.Sleep(3 * time.Second)
	testkit.MustRunTool(t, "sudo", "rm", suspendMarker)

	setStatus("1")
	lockNow()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if suspended() {
			t.Fatal("the computer suspended although the locker failed")
		}
	}
}

// A PATH with only the tools that conf needs hides the lockers without uninstalling them.
func TestI3WarnsWithoutScreenLocker(t *testing.T) {
	i3SleepTest(t)
	dir := t.TempDir()
	for _, tool := range []string{"journalctl", "pgrep", "systemctl", "xautolock", "xset", "xss-lock"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	env := testkit.WithEnv("PATH", dir)

	for _, args := range [][]string{sleepSetArgs("3600"), {"--json", "session", "idle", setSleep, "get"}} {
		got := testkit.MustJSON[domain.IdleTimeouts](t, testkit.MustRunConf(t, args, env).Stdout)
		warnings := strings.Join(got.Warnings, "\n")
		if !strings.Contains(warnings, "no screen locker was found") {
			t.Errorf("%q warnings = %q, want one about the missing locker", args, warnings)
		}
	}
	res := testkit.RunConf(t, []string{"--json", "session", "screensaver", "--backend", "xss-lock", "set", "300"}, env)
	testkit.AssertCleanJSONError(t, res, 1, "no screen locker is installed")
}
