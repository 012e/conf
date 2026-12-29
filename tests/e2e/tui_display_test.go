//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/audit"
	"conf/internal/backends/backlight"
	"conf/internal/domain"
)

func TestTUIDisplayTabLifecycle(t *testing.T) {
	t.Parallel()
	lockExclusive(t, &xvfbDisplayMu)
	requireEnv(t, "DISPLAY")
	requireTool(t, "xrandr")

	_, base := isolatedConfigOpts(t)
	sysfsBase := t.TempDir()
	intelDir := writeSysfsBacklightDevice(t, sysfsBase, "intel_backlight", "500", "1000")
	env := append(append([]envOption(nil), base...),
		withEnv("CONF_BACKENDS_BACKLIGHT", "sysfs"),
		withEnv(backlight.EnvBacklightSysfsDir, sysfsBase),
		withEnv("CONF_DEFAULTS_BACKLIGHT", "intel_backlight"),
	)

	s := startTUI(t, []string{"tui", "--tab", "display"}, withTUIEnv(env...))
	s.WaitForAll(defaultTUITimeout, "50%", "intel_backlight", "Monitors & Layout (xrandr)")

	// Brightness adjustments via keyboard (focused section starts on Brightness).
	s.SendText("l")
	s.WaitFor("55%", defaultTUITimeout)
	s.SendText("L")
	s.WaitFor("65%", defaultTUITimeout)
	s.SendText("h")
	s.WaitForAll(defaultTUITimeout, "60%", "brightness: 60%")

	rawBytes, err := os.ReadFile(filepath.Join(intelDir, "brightness"))
	if err != nil {
		t.Fatalf("read sysfs brightness: %v", err)
	}
	if got := strings.TrimSpace(string(rawBytes)); got != "600" {
		t.Fatalf("sysfs brightness = %q, want %q", got, "600")
	}

	// Move focus: Brightness -> Monitors & Layout -> Profiles.
	s.PressTab()
	s.PressTab()

	// Save modal.
	s.SendText("s")
	s.WaitFor("Save profile:", defaultTUITimeout)
	s.SendText("e2e-tui-desk")
	s.WaitFor("Save profile: e2e-tui-desk", defaultTUITimeout)
	s.PressEnter()
	s.WaitForAll(defaultTUITimeout, "saved profile", "▸ e2e-tui-desk")

	profs := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(profs) != 1 || profs[0] != "e2e-tui-desk" {
		t.Fatalf("profile list after save = %v, want [e2e-tui-desk]", profs)
	}

	// Overwrite modal.
	s.SendText("s")
	s.WaitFor("Save profile:", defaultTUITimeout)
	s.SendText("e2e-tui-desk")
	s.WaitFor("Save profile: e2e-tui-desk", defaultTUITimeout)
	s.PressEnter()
	s.WaitFor("Overwrite", defaultTUITimeout)
	s.SendText("y")
	s.WaitForAbsent("Overwrite", defaultTUITimeout)
	s.WaitFor("saved profile", defaultTUITimeout)

	// Apply profile.
	s.PressEnter()
	s.WaitFor("applied profile", defaultTUITimeout)

	// Auto profile.
	s.SendText("u")
	s.WaitForFunc("auto profile status", defaultTUITimeout, func(screen string) bool {
		return strings.Contains(screen, "already active") || strings.Contains(screen, "auto-applied")
	})

	// Delete modal: cancel then confirm.
	s.SendText("d")
	s.WaitFor("Remove profile", defaultTUITimeout)
	s.SendText("n")
	s.WaitForAbsent("Remove profile", defaultTUITimeout)
	s.WaitFor("e2e-tui-desk", defaultTUITimeout)

	s.SendText("d")
	s.WaitFor("Remove profile", defaultTUITimeout)
	s.SendText("y")
	s.WaitForAll(defaultTUITimeout, "removed profile", "no saved profiles")

	emptyProfs := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "display", "profile", "list"}, env...).Stdout)
	if len(emptyProfs) != 0 {
		t.Fatalf("profile list after delete = %v, want empty", emptyProfs)
	}

	// Embedded arrange mode from Monitors & Layout section.
	s.PressShiftTab()
	s.SendText("a")
	s.WaitFor("display arrange", defaultTUITimeout)
	s.PressEsc()
	s.WaitForAbsent("display arrange", defaultTUITimeout)
	s.WaitFor("Monitors & Layout", defaultTUITimeout)

	s.SendText("q")
	s.MustExitZero(defaultTUITimeout)
}

func TestTUIDisplayArrangeStandaloneAndMultiMonitor(t *testing.T) {
	t.Parallel()
	t.Run("real_xvfb", func(t *testing.T) {
		t.Parallel()
		lockShared(t, &xvfbDisplayMu)
		requireEnv(t, "DISPLAY")
		requireTool(t, "xrandr")
		_, env := isolatedConfigOpts(t)

		screens := mustJSON[[]domain.DisplayScreen](t, mustRunConf(t, []string{"--json", "display", "arrange"}, env...).Stdout)
		if len(screens) == 0 {
			t.Fatal("expected at least one connected screen from conf --json display arrange")
		}

		s := startTUI(t, []string{"display", "arrange"}, withTUIEnv(env...))
		s.WaitForAll(defaultTUITimeout, "display arrange", screens[0].Name)
		s.SendText("q")
		s.MustExitZero(defaultTUITimeout)
	})

	t.Run("multi_monitor_shim", func(t *testing.T) {
		t.Parallel()
		_, base := isolatedConfigOpts(t)
		shimDir := t.TempDir()
		logFile := filepath.Join(t.TempDir(), "xrandr.log")

		// Both connected outputs include valid EDID hex blocks because screensFromVerbose
		// skips outputs without EDID.
		shimScript := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--query" ]; then
  cat <<'EOF'
Screen 0: minimum 320 x 200, current 4480 x 1440, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 344mm x 193mm
   1920x1080     60.00*+
DP-1 connected 2560x1440+1920+0 (normal left inverted right x axis y axis) 597mm x 336mm
   2560x1440     59.95*+
DP-2 disconnected (normal left inverted right x axis y axis)
EOF
  exit 0
fi
if [ "$1" = "-q" ] && [ "$2" = "--verbose" ]; then
  cat <<'EOF'
Screen 0: minimum 320 x 200, current 4480 x 1440, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (0x45) normal (normal left inverted right x axis y axis) 344mm x 193mm
	EDID: 
		00ffffffffffff0006af3d4000000000
		011a0104a5221378026fb1a7554c9e25
		0c505400000001010101010101010101
		010101010101b43b804a71383440503c
		680058c11000001a0000000000000000
		00000000000000000000000000000000
		00000000000000000000000000000000
		000000000000000000000000000000aa
  1920x1080 (0x45) 138.700MHz -HSync -VSync *current +preferred
        h: width  1920 start 1968 end 2000 total 2080 skew    0 clock  66.68KHz
        v: height 1080 start 1083 end 1088 total 1111           clock  60.00Hz
DP-1 connected 2560x1440+1920+0 (0x46) normal (normal left inverted right x axis y axis) 597mm x 336mm
	EDID: 
		00ffffffffffff0010ac72a0534e3132
		201e0104a53c22783a6fb1a7554c9e25
		0c5054a54b00714f8180a940b300d1c0
		010101010101565e00a0a0a029503020
		350055502100001a000000ff00414243
		4445313233340a202020000000fc0044
		454c4c0a202020202020202000000000
		000000000000000000000000000000bb
  2560x1440 (0x46) 241.500MHz +HSync -VSync *current +preferred
        h: width  2560 start 2608 end 2640 total 2720 skew    0 clock  88.79KHz
        v: height 1440 start 1443 end 1448 total 1481           clock  59.95Hz
DP-2 disconnected (normal left inverted right x axis y axis)
EOF
  exit 0
fi
case " $* " in
  *" --output "*)
    printf '%%s\n' "$*" >> %q
    ;;
esac
exit 0
`, logFile)
		writeShim(t, shimDir, "xrandr", shimScript)

		env := append(append([]envOption(nil), base...),
			withPrependedPath(shimDir),
			withEnv("DISPLAY", ":99"),
			withoutEnv("WAYLAND_DISPLAY"),
			withEnv("CONF_BACKENDS_DISPLAY", "xrandr"),
		)

		s := startTUI(t, []string{"display", "arrange"}, withTUIEnv(env...))
		s.WaitForAll(defaultTUITimeout, "display arrange", "eDP-1", "DP-1")

		// Select DP-1, rotate right (90°), set as primary.
		s.PressTab()
		s.WaitFor("DP-1 (on)", defaultTUITimeout)
		s.SendText("r")
		s.WaitFor("90°", defaultTUITimeout)
		s.SendText("p")
		s.WaitForFunc("DP-1 primary", defaultTUITimeout, func(screen string) bool {
			return strings.Contains(screen, "DP-1 (on)") && strings.Contains(screen, "primary")
		})

		// Disable DP-1, verify last-screen guard on eDP-1, then re-enable DP-1 via mouse click.
		s.PressSpace()
		s.WaitFor("off: [DP-1]", defaultTUITimeout)
		s.PressTab()
		s.WaitFor("eDP-1 (on)", defaultTUITimeout)
		s.PressSpace()
		s.WaitFor("cannot turn off the last screen", defaultTUITimeout)

		s.ClickText("[DP-1]")
		s.WaitFor("DP-1 (off)", defaultTUITimeout)
		s.PressSpace()
		s.WaitForAbsent("off: [DP-1]", defaultTUITimeout)
		s.WaitFor("DP-1 (on)", defaultTUITimeout)

		// Re-set DP-1 as primary since disabling clears Primary.
		s.SendText("p")
		s.WaitForFunc("DP-1 primary after re-enable", defaultTUITimeout, func(screen string) bool {
			return strings.Contains(screen, "DP-1 (on)") && strings.Contains(screen, "primary")
		})

		// Overlap guard: nudge DP-1 left until OVERLAP appears, verify apply is blocked,
		// then nudge right until OVERLAP clears.
		deadline := time.Now().Add(defaultTUITimeout)
		for !strings.Contains(s.Screen(), "OVERLAP") {
			if time.Now().After(deadline) {
				t.Fatalf("timed out nudging DP-1 left to trigger OVERLAP\n%s", s.dumpScreen())
			}
			s.SendText("h")
			time.Sleep(50 * time.Millisecond)
		}
		s.PressEnter()
		s.WaitFor("screens overlap", defaultTUITimeout)

		deadline = time.Now().Add(defaultTUITimeout)
		for strings.Contains(s.Screen(), "OVERLAP") {
			if time.Now().After(deadline) {
				t.Fatalf("timed out nudging DP-1 right to clear OVERLAP\n%s", s.dumpScreen())
			}
			s.SendText("l")
			time.Sleep(50 * time.Millisecond)
		}

		// Apply & revert.
		s.PressEnter()
		s.WaitFor("Keep this layout?", defaultTUITimeout)
		s.SendText("n")
		s.WaitFor("reverted previous layout", defaultTUITimeout)

		// Apply & confirm.
		s.PressEnter()
		s.WaitFor("Keep this layout?", defaultTUITimeout)
		s.SendText("y")
		s.MustExitZero(defaultTUITimeout)

		// Verify xrandr apply log recorded --output DP-1 and --primary.
		logBytes, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read xrandr log: %v", err)
		}
		logText := string(logBytes)
		if !strings.Contains(logText, "--output DP-1") || !strings.Contains(logText, "--primary") {
			t.Fatalf("xrandr apply log missing --output DP-1 / --primary:\n%s", logText)
		}

		// Verify audit recorded "display arrange".
		entries := mustJSON[[]audit.Entry](t, mustRunConf(t, []string{"--json", "audit", "list"}, env...).Stdout)
		foundAudit := false
		for _, e := range entries {
			if e.Command == "display arrange" {
				foundAudit = true
				break
			}
		}
		if !foundAudit {
			t.Fatalf("expected audit entry with command %q, got: %+v", "display arrange", entries)
		}
	})
}
