package display

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const wlrRandrBackendName = "wlr-randr"

// wlrTransforms are indexed by wl_output transform.
var wlrTransforms = []string{"normal", "90", "180", "270", "flipped", "flipped-90", "flipped-180", "flipped-270"}

type wlrOutput struct {
	Name    string    `json:"name"`
	Make    string    `json:"make"`
	Model   string    `json:"model"`
	Serial  string    `json:"serial"`
	Enabled bool      `json:"enabled"`
	Modes   []wlrMode `json:"modes"`
	// The fields below are present for enabled outputs only.
	Position struct {
		X int `json:"x"`
		Y int `json:"y"`
	} `json:"position"`
	Transform string  `json:"transform"`
	Scale     float64 `json:"scale"`
}

type wlrMode struct {
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Refresh   float64 `json:"refresh"`
	Preferred bool    `json:"preferred"`
	Current   bool    `json:"current"`
}

// WlrRandrFactory returns the display factory for wlr-output-management compositors.
func WlrRandrFactory(r execx.Runner) registry.Factory[domain.Display] {
	return WlrRandrFactoryWithEnv(r, os.Getenv)
}

// WlrRandrFactoryWithEnv is WlrRandrFactory with a custom environment lookup.
func WlrRandrFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	driver := wlrDriver{r: r}
	return registry.Factory[domain.Display]{
		Name:     wlrRandrBackendName,
		Priority: 90,
		Probe: func() registry.ProbeResult {
			if !desktop.IsWayland(getenv) {
				return registry.NotApplicable("not a Wayland session")
			}
			if desktop.Is(getenv, "gnome", "kde") {
				return registry.NotApplicable("GNOME and KDE do not support wlr-output-management")
			}
			if ok, _ := execx.HasCommand(r, wlrRandrBackendName); !ok {
				return registry.Missing(wlrRandrBackendName)
			}
			if _, err := driver.outputs(); err != nil {
				return registry.Unreachable(wlrRandrBackendName, err.Error())
			}
			return registry.OK("Wayland compositor with wlr-output-management")
		},
		New: func() (domain.Display, error) {
			return newLayoutBackend(wlrRandrBackendName, driver, getenv), nil
		},
	}
}

type wlrDriver struct {
	r execx.Runner
}

func (d wlrDriver) outputs() ([]wlrOutput, error) {
	out, err := d.r.Run(wlrRandrBackendName, "--json")
	if err != nil {
		return nil, err
	}
	var outputs []wlrOutput
	if err := json.Unmarshal([]byte(out), &outputs); err != nil {
		return nil, fmt.Errorf("parse wlr-randr JSON: %w", err)
	}
	return outputs, nil
}

// wlrRotation drops the flip, which domain.DisplayScreen cannot express.
func wlrRotation(transform string) string {
	return wlRotations[max(0, slices.Index(wlrTransforms, transform))%4]
}

func (d wlrDriver) query() (displayState, error) {
	outputs, err := d.outputs()
	if err != nil {
		return displayState{}, err
	}
	st := displayState{scaled: true}
	for _, o := range outputs {
		m := monitor{
			id: monitorID{Make: o.Make, Model: o.Model, Serial: o.Serial},
			screen: domain.DisplayScreen{
				Name: o.Name, Enabled: o.Enabled, Rotate: wlrRotation(o.Transform), Scale: 1,
			},
		}
		if o.Enabled {
			m.screen.X, m.screen.Y, m.screen.Scale = o.Position.X, o.Position.Y, o.Scale
		}
		for _, mode := range o.Modes {
			m.modes = append(m.modes, videoMode{
				width: mode.Width, height: mode.Height, refresh: mode.Refresh,
				current: mode.Current, preferred: mode.Preferred,
			})
		}
		// An enabled output without a current mode runs a custom one; do not guess it.
		custom := o.Enabled && !slices.ContainsFunc(m.modes, func(v videoMode) bool { return v.current })
		if mode, err := pickMode(m.modes, 0, 0, ""); err == nil && !custom {
			m.screen.Width, m.screen.Height, m.screen.Refresh = mode.width, mode.height, mode.rate()
		}
		st.monitors = append(st.monitors, m)
	}
	st.apply = func(targets []target) error {
		_, err := d.r.Run(wlrRandrBackendName, wlrArgs(outputs, targets)...)
		return err
	}
	return st, nil
}

// wlrArgs builds one wlr-randr invocation, which the compositor applies atomically.
func wlrArgs(outputs []wlrOutput, targets []target) []string {
	var args []string
	for _, t := range targets {
		args = append(args, "--output", t.Name)
		if !t.Enabled {
			args = append(args, "--off")
			continue
		}
		args = append(args, "--on")
		if t.mode.width > 0 {
			mode := fmt.Sprintf("%dx%d", t.mode.width, t.mode.height)
			if t.mode.refresh > 0 {
				// wlr-randr compares in millihertz.
				mode += "@" + strconv.FormatFloat(t.mode.refresh, 'f', 3, 64) + "Hz"
			}
			args = append(args, "--mode", mode)
		}
		transform := wlrTransforms[slices.Index(wlRotations[:], t.Rotate)]
		i := slices.IndexFunc(outputs, func(o wlrOutput) bool { return o.Name == t.Name })
		if i >= 0 && strings.HasPrefix(outputs[i].Transform, "flipped") && wlrRotation(outputs[i].Transform) == t.Rotate {
			transform = outputs[i].Transform
		}
		args = append(args,
			"--pos", fmt.Sprintf("%d,%d", t.X, t.Y),
			"--transform", transform,
			"--scale", strconv.FormatFloat(t.Scale, 'f', -1, 64))
	}
	return args
}
