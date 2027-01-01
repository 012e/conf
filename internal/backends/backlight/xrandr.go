package backlight

import (
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	xrandrBackendName   = "xrandr"
	xrandrMaxBrightness = 100
	xrandrPriority      = 60
)

var reXrandrOutputHead = regexp.MustCompile(`^(\S+)\s+(connected|disconnected|unknown connection)(.*)$`)

var _ domain.Backlight = (*xrandrBackend)(nil)

// XrandrBrightnessOutput represents a connected xrandr output with a parsed brightness value.
type XrandrBrightnessOutput struct {
	Name       string
	Primary    bool
	Brightness float64
}

// XrandrFactory returns the registry factory for X11 software brightness control via xrandr.
func XrandrFactory(r execx.Runner, defaultOutput string) registry.Factory[domain.Backlight] {
	return XrandrFactoryWithEnv(r, os.Getenv, defaultOutput)
}

// XrandrFactoryFunc returns the registry factory for X11 software brightness control via xrandr,
// resolving the default output name lazily via defaultOutputFn on each Probe/New call.
func XrandrFactoryFunc(r execx.Runner, defaultOutputFn func() string) registry.Factory[domain.Backlight] {
	return XrandrFactoryWithEnvFunc(r, os.Getenv, defaultOutputFn)
}

// XrandrFactoryWithEnv returns the xrandr backlight factory using the provided environment lookup.
func XrandrFactoryWithEnv(r execx.Runner, getenv func(string) string, defaultOutput string) registry.Factory[domain.Backlight] {
	return XrandrFactoryWithEnvFunc(r, getenv, func() string { return defaultOutput })
}

// XrandrFactoryWithEnvFunc returns the xrandr backlight factory using the provided environment
// lookup and resolving the default output name lazily via defaultOutputFn on each Probe/New call.
func XrandrFactoryWithEnvFunc(r execx.Runner, getenv func(string) string, defaultOutputFn func() string) registry.Factory[domain.Backlight] {
	if r == nil {
		r = execx.Default
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	resolveOutput := func() string {
		if defaultOutputFn == nil {
			return ""
		}
		return strings.TrimSpace(defaultOutputFn())
	}
	return registry.Factory[domain.Backlight]{
		Name:     xrandrBackendName,
		Priority: xrandrPriority,
		Probe: func() registry.ProbeResult {
			if getenv("WAYLAND_DISPLAY") != "" {
				return registry.NotApplicable("Wayland session (xrandr only controls X11/XWayland)")
			}
			if getenv("DISPLAY") == "" {
				return registry.NotApplicable("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, xrandrBackendName); !ok {
				return registry.Missing("xrandr")
			}
			out, err := r.Run(xrandrBackendName, "--verbose")
			if err != nil {
				return registry.Fail("xrandr query failed: " + err.Error())
			}
			target, err := resolveXrandrOutput(out, resolveOutput())
			if err != nil {
				if errors.Is(err, errNoBrightnessOutput) {
					return registry.NotApplicable(err.Error())
				}
				return registry.Fail(err.Error())
			}
			return registry.OK(fmt.Sprintf("xrandr output %s", target.Name))
		},
		New: func() (domain.Backlight, error) {
			return &xrandrBackend{
				r:             r,
				defaultOutput: resolveOutput(),
			}, nil
		},
	}
}

type xrandrBackend struct {
	r             execx.Runner
	defaultOutput string
}

// ParseXrandrBrightness parses `xrandr --verbose` output into active connected outputs
// that report a valid Brightness property.
func ParseXrandrBrightness(out string) []XrandrBrightnessOutput {
	out = strings.ReplaceAll(out, "\r\n", "\n")

	type curOutput struct {
		name          string
		connected     bool
		primary       bool
		brightness    float64
		hasBrightness bool
	}

	var results []XrandrBrightnessOutput
	var cur *curOutput

	flush := func() {
		if cur != nil && cur.connected && cur.hasBrightness {
			results = append(results, XrandrBrightnessOutput{
				Name:       cur.name,
				Primary:    cur.primary,
				Brightness: cur.brightness,
			})
		}
		cur = nil
	}

	for line := range strings.SplitSeq(out, "\n") {
		if m := reXrandrOutputHead.FindStringSubmatch(line); m != nil {
			flush()
			rest := strings.TrimSpace(m[3])
			cur = &curOutput{
				name:      m[1],
				connected: m[2] == "connected",
				primary:   rest == "primary" || strings.HasPrefix(rest, "primary "),
			}
			continue
		}
		if cur == nil || !cur.connected || cur.hasBrightness {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(trimmed, "Brightness:"); ok {
			raw := strings.TrimSpace(after)
			val, err := strconv.ParseFloat(raw, 64)
			if err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) && val >= 0 {
				cur.brightness = val
				cur.hasBrightness = true
			}
		}
	}
	flush()

	return results
}

var errNoBrightnessOutput = errors.New("no active xrandr outputs with brightness support found")

func resolveXrandrOutput(out, defaultOutput string) (XrandrBrightnessOutput, error) {
	outputs := ParseXrandrBrightness(out)
	if defaultOutput != "" {
		for _, o := range outputs {
			if o.Name == defaultOutput {
				return o, nil
			}
		}
		return XrandrBrightnessOutput{}, fmt.Errorf("xrandr output %q not found or inactive", defaultOutput)
	}
	if len(outputs) == 0 {
		return XrandrBrightnessOutput{}, errNoBrightnessOutput
	}
	for _, o := range outputs {
		if o.Primary {
			return o, nil
		}
	}
	return outputs[0], nil
}

func (b *xrandrBackend) GetBrightness() (domain.BrightnessState, error) {
	out, err := b.r.Run(xrandrBackendName, "--verbose")
	if err != nil {
		return domain.BrightnessState{}, fmt.Errorf("xrandr query failed: %w", err)
	}
	target, err := resolveXrandrOutput(out, b.defaultOutput)
	if err != nil {
		return domain.BrightnessState{}, err
	}
	pct := int(math.Round(target.Brightness * xrandrMaxBrightness))
	return domain.BrightnessState{
		Backend: xrandrBackendName,
		Device:  target.Name,
		Percent: pct,
		Raw:     pct,
		Max:     xrandrMaxBrightness,
	}, nil
}

func (b *xrandrBackend) applyBrightness(output string, percent int) (domain.BrightnessState, error) {
	val := fmt.Sprintf("%.2f", float64(percent)/float64(xrandrMaxBrightness))
	if _, err := b.r.Run(xrandrBackendName, "--output", output, "--brightness", val); err != nil {
		return domain.BrightnessState{}, fmt.Errorf("xrandr set brightness failed: %w", err)
	}
	return b.GetBrightness()
}

func (b *xrandrBackend) SetBrightness(percent int) (domain.BrightnessState, error) {
	if err := validateBrightnessPercent(percent); err != nil {
		return domain.BrightnessState{}, err
	}
	cur, err := b.GetBrightness()
	if err != nil {
		return cur, err
	}
	return b.applyBrightness(cur.Device, percent)
}

func (b *xrandrBackend) AdjustBrightness(delta int) (domain.BrightnessState, error) {
	cur, err := b.GetBrightness()
	if err != nil {
		return cur, err
	}
	target, err := ComputeAdjustedBrightness(delta, cur.Raw, cur.Max)
	if err != nil {
		return cur, err
	}
	return b.applyBrightness(cur.Device, target)
}
