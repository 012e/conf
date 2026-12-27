package display

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

var (
	reXrandrOutput = regexp.MustCompile(`^(\S+)\s+(connected|disconnected)\s*(primary)?\s*(\d+x\d+\+\d+\+\d+)?`)
	reXrandrMode   = regexp.MustCompile(`^\s*(\d+x\d+)\s+([0-9.]+)\*`)
	reDPMSLine     = regexp.MustCompile(`Standby:\s*(\d+)\s+Suspend:\s*(\d+)\s+Off:\s*(\d+)`)
	reSSTimeout    = regexp.MustCompile(`timeout:\s*(\d+)`)
)

// XrandrFactory returns the registry factory for X11 display control (xrandr, autorandr, xset, sysfs backlight).
func XrandrFactory(r execx.Runner, defaultBacklight string) registry.Factory[domain.Display] {
	return registry.Factory[domain.Display]{
		Name:     "xrandr",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if os.Getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, "xrandr"); !ok {
				return registry.Fail("xrandr not found in PATH")
			}
			if os.Getenv("WAYLAND_DISPLAY") != "" {
				return registry.OK("DISPLAY set (note: WAYLAND_DISPLAY also set, XWayland fallback)")
			}
			return registry.OK("X11 session with xrandr")
		},
		New: func() (domain.Display, error) {
			return &xrandrBackend{r: r, backlightDev: defaultBacklight}, nil
		},
	}
}

type xrandrBackend struct {
	r            execx.Runner
	backlightDev string
}

// ParseXrandrOutputs parses `xrandr --query` output into DisplayOutput entries.
func ParseXrandrOutputs(out string) []domain.DisplayOutput {
	var outputs []domain.DisplayOutput
	currentIdx := -1

	for _, line := range strings.Split(out, "\n") {
		if m := reXrandrOutput.FindStringSubmatch(line); m != nil {
			o := domain.DisplayOutput{
				Name:      m[1],
				Connected: m[2] == "connected",
				Primary:   m[3] == "primary",
			}
			if m[4] != "" {
				if idx := strings.Index(m[4], "+"); idx > 0 {
					o.Resolution = m[4][:idx]
					o.Position = m[4][idx:]
				}
			}
			outputs = append(outputs, o)
			currentIdx = len(outputs) - 1
			continue
		}
		if currentIdx >= 0 {
			if m := reXrandrMode.FindStringSubmatch(line); m != nil {
				if outputs[currentIdx].Resolution == "" {
					outputs[currentIdx].Resolution = m[1]
				}
				outputs[currentIdx].Refresh = m[2] + "Hz"
			}
		}
	}
	return outputs
}

func (b *xrandrBackend) ListOutputs() ([]domain.DisplayOutput, error) {
	out, err := b.r.Run("xrandr", "--query")
	if err != nil {
		return nil, err
	}
	return ParseXrandrOutputs(out), nil
}

func (b *xrandrBackend) ListProfiles() ([]string, error) {
	if ok, _ := execx.HasCommand(b.r, "autorandr"); !ok {
		return nil, fmt.Errorf("autorandr not installed")
	}
	out, err := b.r.Run("autorandr", "--list")
	if err != nil {
		return nil, err
	}
	var profiles []string
	for _, line := range strings.Split(out, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			profiles = append(profiles, p)
		}
	}
	return profiles, nil
}

func (b *xrandrBackend) currentProfile() string {
	if ok, _ := execx.HasCommand(b.r, "autorandr"); !ok {
		return ""
	}
	out, err := b.r.Run("autorandr", "--current")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (b *xrandrBackend) ApplyProfile(profile string) error {
	if ok, _ := execx.HasCommand(b.r, "autorandr"); !ok {
		return fmt.Errorf("autorandr not installed")
	}
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return fmt.Errorf("profile name is required")
	}
	_, err := b.r.Run("autorandr", "--load", profile)
	return err
}

// ParseDPMS extracts DPMS and screensaver state from `xset q`.
func ParseDPMS(out string) domain.DPMSState {
	var st domain.DPMSState
	inSS := false
	inDPMS := false

	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "Screen Saver:"):
			inSS, inDPMS = true, false
		case strings.HasPrefix(t, "DPMS ("):
			inSS, inDPMS = false, true
		case inSS:
			if m := reSSTimeout.FindStringSubmatch(t); m != nil {
				v, _ := strconv.Atoi(m[1])
				st.ScreenSaver = v > 0
			}
		case inDPMS:
			if m := reDPMSLine.FindStringSubmatch(t); m != nil {
				st.StandbySec, _ = strconv.Atoi(m[1])
				st.SuspendSec, _ = strconv.Atoi(m[2])
				st.OffSec, _ = strconv.Atoi(m[3])
			} else if strings.Contains(t, "DPMS is Enabled") {
				st.Enabled = true
			} else if strings.Contains(t, "DPMS is Disabled") {
				st.Enabled = false
			} else if strings.HasPrefix(t, "Monitor is ") {
				st.Monitor = strings.TrimPrefix(t, "Monitor is ")
			}
		}
	}
	return st
}

func (b *xrandrBackend) GetDPMS() (domain.DPMSState, error) {
	if ok, _ := execx.HasCommand(b.r, "xset"); !ok {
		return domain.DPMSState{}, fmt.Errorf("xset not found in PATH")
	}
	out, err := b.r.Run("xset", "q")
	if err != nil {
		return domain.DPMSState{}, err
	}
	return ParseDPMS(out), nil
}

// SetDPMS enables or disables DPMS directly (`xset +dpms` / `xset -dpms`).
func (b *xrandrBackend) SetDPMS(mode string) (domain.DPMSState, error) {
	cur, err := b.GetDPMS()
	if err != nil {
		return cur, err
	}
	var arg string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "enable", "enabled":
		arg = "+dpms"
	case "off", "disable", "disabled":
		arg = "-dpms"
	case "", "toggle":
		if cur.Enabled {
			arg = "-dpms"
		} else {
			arg = "+dpms"
		}
	default:
		return cur, fmt.Errorf("invalid dpms mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("xset", arg); err != nil {
		return cur, err
	}
	return b.GetDPMS()
}

// SetScreenSaver enables or disables the X11 screen saver (`xset s on` / `xset s off`).
func (b *xrandrBackend) SetScreenSaver(mode string) (domain.DPMSState, error) {
	cur, err := b.GetDPMS()
	if err != nil {
		return cur, err
	}
	var arg string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "enable", "enabled":
		arg = "on"
	case "off", "disable", "disabled":
		arg = "off"
	case "", "toggle":
		if cur.ScreenSaver {
			arg = "off"
		} else {
			arg = "on"
		}
	default:
		return cur, fmt.Errorf("invalid screensaver mode %q (expected on, off, or toggle)", mode)
	}
	if _, err := b.r.Run("xset", "s", arg); err != nil {
		return cur, err
	}
	return b.GetDPMS()
}

func (b *xrandrBackend) resolveBacklightDir() (string, string, error) {
	const base = "/sys/class/backlight"
	if b.backlightDev != "" {
		dir := filepath.Join(base, b.backlightDev)
		if _, err := os.Stat(dir); err == nil {
			return dir, b.backlightDev, nil
		}
		return "", "", fmt.Errorf("backlight device %q not found under %s", b.backlightDev, base)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", "", fmt.Errorf("no backlight sysfs available: %w", err)
	}
	if len(entries) == 0 {
		return "", "", fmt.Errorf("no backlight devices found under %s", base)
	}
	name := entries[0].Name()
	return filepath.Join(base, name), name, nil
}

func readSysfsInt(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func (b *xrandrBackend) GetBrightness() (domain.BrightnessState, error) {
	dir, name, err := b.resolveBacklightDir()
	if err != nil {
		return domain.BrightnessState{}, err
	}
	cur, err := readSysfsInt(filepath.Join(dir, "brightness"))
	if err != nil {
		return domain.BrightnessState{}, err
	}
	max, err := readSysfsInt(filepath.Join(dir, "max_brightness"))
	if err != nil {
		return domain.BrightnessState{}, err
	}
	pct := 0
	if max > 0 {
		pct = int(math.Round(float64(cur) * 100 / float64(max)))
	}
	return domain.BrightnessState{Device: name, Percent: pct, Raw: cur, Max: max}, nil
}

// ComputeBrightness computes the target raw brightness from a spec like "60%", "+10%", or "-10%".
func ComputeBrightness(spec string, cur, max int) (int, error) {
	s := strings.TrimSpace(spec)
	if s == "" || max <= 0 {
		return 0, fmt.Errorf("invalid brightness spec %q", spec)
	}
	relative := false
	sign := 1
	if strings.HasPrefix(s, "+") {
		relative = true
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		relative = true
		sign = -1
		s = s[1:]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), "%")
	pct, err := strconv.ParseFloat(s, 64)
	if err != nil || pct < 0 {
		return 0, fmt.Errorf("invalid brightness spec %q", spec)
	}
	curPct := float64(cur) * 100 / float64(max)
	targetPct := pct
	if relative {
		targetPct = curPct + float64(sign)*pct
	}
	if targetPct < 1 {
		targetPct = 1
	}
	if targetPct > 100 {
		targetPct = 100
	}
	raw := int(math.Round(targetPct * float64(max) / 100))
	if raw < 1 {
		raw = 1
	}
	if raw > max {
		raw = max
	}
	return raw, nil
}

func (b *xrandrBackend) SetBrightness(spec string) (domain.BrightnessState, error) {
	st, err := b.GetBrightness()
	if err != nil {
		return st, err
	}
	target, err := ComputeBrightness(spec, st.Raw, st.Max)
	if err != nil {
		return st, err
	}
	dir := filepath.Join("/sys/class/backlight", st.Device)
	path := filepath.Join(dir, "brightness")
	if err := os.WriteFile(path, []byte(strconv.Itoa(target)), 0o644); err != nil {
		return st, fmt.Errorf("cannot write %s (%w); install brightnessctl or add a udev rule for backlight write access", path, err)
	}
	return b.GetBrightness()
}

func (b *xrandrBackend) Status() (domain.DisplayStatus, error) {
	outputs, err := b.ListOutputs()
	if err != nil {
		return domain.DisplayStatus{}, err
	}
	st := domain.DisplayStatus{
		Backend:       "xrandr",
		Outputs:       outputs,
		ActiveProfile: b.currentProfile(),
	}
	if dpms, err := b.GetDPMS(); err == nil {
		st.DPMS = &dpms
	}
	if br, err := b.GetBrightness(); err == nil {
		st.Brightness = &br
	}
	return st, nil
}
