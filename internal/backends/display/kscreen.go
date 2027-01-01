package display

import (
	"cmp"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	kscreenBackendName = "kscreen"
	kscreenTool        = "kscreen-doctor"
	drmDir             = "/sys/class/drm"
)

// kscreenRotations maps KScreen::Output::Rotation; the flipped values are higher bits.
var kscreenRotations = map[int]string{1: xrandrNormal, 2: rotateLeft, 4: rotateInverted, 8: rotateRight}

// kscreenRotationArgs are the names kscreen-doctor takes.
var kscreenRotationArgs = map[string]string{
	xrandrNormal: "none", rotateLeft: rotateLeft, rotateInverted: rotateInverted, rotateRight: rotateRight,
}

type kscreenConfig struct {
	Outputs []kscreenOutput `json:"outputs"`
}

type kscreenOutput struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// Enabled is omitted for outputs that cannot be disabled.
	Enabled        *bool         `json:"enabled"`
	CurrentModeID  string        `json:"currentModeId"`
	PreferredModes []string      `json:"preferredModes"`
	Modes          []kscreenMode `json:"modes"`
	Pos            struct {
		X int `json:"x"`
		Y int `json:"y"`
	} `json:"pos"`
	Rotation int     `json:"rotation"`
	Scale    float64 `json:"scale"`
	Priority int     `json:"priority"`
	// Primary is reported instead of Priority before Plasma 5.27.
	Primary *bool       `json:"primary"`
	SizeMM  kscreenSize `json:"sizeMM"`
	// ReplicationSource is the id of the mirrored output, or 0.
	ReplicationSource int `json:"replicationSource"`
}

type kscreenSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type kscreenMode struct {
	ID          string      `json:"id"`
	RefreshRate float64     `json:"refreshRate"`
	Size        kscreenSize `json:"size"`
}

// KscreenFactory returns the display factory for KDE Plasma, on both X11 and Wayland.
func KscreenFactory(r execx.Runner) registry.Factory[domain.Display] {
	return KscreenFactoryWithEnv(r, os.Getenv)
}

// KscreenFactoryWithEnv is KscreenFactory with a custom environment lookup.
func KscreenFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Display]{
		Name:     kscreenBackendName,
		Priority: 105,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(getenv); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, kscreenTool); !ok {
				return registry.Missing(kscreenTool)
			}
			return registry.OK(fmt.Sprintf("KDE Plasma %d session with kscreen-doctor", desktop.PlasmaVersion(getenv, r.LookPath)))
		},
		New: func() (domain.Display, error) {
			driver := kscreenDriver{r: r, wayland: desktop.IsWayland(getenv), drmDir: drmDir}
			return newLayoutBackend(kscreenBackendName, driver, getenv), nil
		},
	}
}

type kscreenDriver struct {
	r       execx.Runner
	wayland bool
	drmDir  string
}

// parseKscreen skips any log lines kscreen-doctor prints before the JSON document.
func parseKscreen(out string) (kscreenConfig, error) {
	start := 0
	if !strings.HasPrefix(out, "{") {
		if start = strings.Index(out, "\n{"); start < 0 {
			return kscreenConfig{}, errors.New("kscreen-doctor -j printed no JSON")
		}
	}
	var c kscreenConfig
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&c); err != nil {
		return kscreenConfig{}, fmt.Errorf("parse kscreen-doctor JSON: %w", err)
	}
	return c, nil
}

// identity reads the EDID from sysfs, because kscreen-doctor does not report it.
func (d kscreenDriver) identity(o kscreenOutput) monitorID {
	// X11 drivers often call the kernel's HDMI-A-1 connector HDMI-1.
	for _, name := range []string{o.Name, strings.Replace(o.Name, "HDMI-", "HDMI-A-", 1)} {
		paths, err := filepath.Glob(filepath.Join(d.drmDir, "card*-"+name, "edid"))
		if err != nil {
			continue
		}
		for _, path := range paths {
			if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
				sum := md5.Sum(raw)
				return monitorID{EDID: hex.EncodeToString(sum[:]), Serial: ParseSerialFromEDID(hex.EncodeToString(raw))}
			}
		}
	}
	if o.SizeMM.Width <= 0 {
		return monitorID{}
	}
	return monitorID{Model: fmt.Sprintf("%dx%dmm", o.SizeMM.Width, o.SizeMM.Height)}
}

func (d kscreenDriver) query() (displayState, error) {
	out, err := d.r.Run(kscreenTool, "-j")
	if err != nil {
		return displayState{}, err
	}
	config, err := parseKscreen(out)
	if err != nil {
		return displayState{}, err
	}
	st := displayState{scaled: d.wayland, hasPrimary: true}
	for _, o := range config.Outputs {
		if !o.Connected {
			st.disconnected = append(st.disconnected, o.Name)
			continue
		}
		m := monitor{
			id: d.identity(o),
			screen: domain.DisplayScreen{
				Name: o.Name, X: o.Pos.X, Y: o.Pos.Y,
				Rotate: cmp.Or(kscreenRotations[o.Rotation], xrandrNormal),
			},
		}
		for _, mode := range o.Modes {
			m.modes = append(m.modes, videoMode{
				id: mode.ID, width: mode.Size.Width, height: mode.Size.Height, refresh: mode.RefreshRate,
				current:   mode.ID == o.CurrentModeID,
				preferred: slices.Contains(o.PreferredModes, mode.ID),
			})
		}
		m.screen.Enabled = o.CurrentModeID != ""
		if o.Enabled != nil {
			m.screen.Enabled = *o.Enabled
		}
		primary := o.Priority == 1
		if o.Primary != nil {
			primary = *o.Primary
		}
		m.screen.Primary = m.screen.Enabled && primary
		if d.wayland {
			m.screen.Scale = o.Scale
		}
		if mode, err := pickMode(m.modes, 0, 0, ""); err == nil {
			m.screen.Width, m.screen.Height, m.screen.Refresh = mode.width, mode.height, mode.rate()
		}
		st.monitors = append(st.monitors, m)
	}
	st.apply = func(targets []target) error { return d.apply(config, targets) }
	return st, nil
}

// kscreenArgs builds one kscreen-doctor invocation for the whole layout.
func kscreenArgs(config kscreenConfig, targets []target) []string {
	current := make(map[string]kscreenOutput, len(config.Outputs))
	for _, o := range config.Outputs {
		current[o.Name] = o
	}
	var args []string
	var enabled []target
	for _, t := range targets {
		prefix := "output." + t.Name + "."
		if !t.Enabled {
			args = append(args, prefix+"disable")
			continue
		}
		enabled = append(enabled, t)
		args = append(args, prefix+"enable")
		if t.mode.id != "" {
			args = append(args, prefix+"mode."+t.mode.id)
		}
		args = append(args, fmt.Sprintf("%sposition.%d,%d", prefix, t.X, t.Y))
		// A flipped rotation reads as normal; leave it unless the caller rotated.
		if _, plain := kscreenRotations[current[t.Name].Rotation]; plain || t.Rotate != xrandrNormal {
			args = append(args, prefix+"rotation."+kscreenRotationArgs[t.Rotate])
		}
		if t.Scale > 0 {
			args = append(args, prefix+"scale."+strconv.FormatFloat(t.Scale, 'f', -1, 64))
		}
	}
	// Plasma before 5.27 has one primary flag instead of priorities.
	if slices.ContainsFunc(config.Outputs, func(o kscreenOutput) bool { return o.Primary != nil }) {
		for _, t := range enabled {
			if t.Primary {
				args = append(args, "output."+t.Name+".primary")
			}
		}
		return args
	}
	// KScreen renumbers on every change, so priorities go last and in ascending order.
	rank := func(t target) (int, int) {
		primary := 1
		if t.Primary {
			primary = 0
		}
		return primary, cmp.Or(current[t.Name].Priority, len(targets)+1)
	}
	slices.SortStableFunc(enabled, func(a, b target) int {
		ap, an := rank(a)
		bp, bn := rank(b)
		return cmp.Or(cmp.Compare(ap, bp), cmp.Compare(an, bn))
	})
	for i, t := range enabled {
		args = append(args, fmt.Sprintf("output.%s.priority.%d", t.Name, i+1))
	}
	return args
}

func mirrors(config kscreenConfig, name string) bool {
	return slices.ContainsFunc(config.Outputs, func(o kscreenOutput) bool {
		return o.Name == name && o.ReplicationSource != 0
	})
}

func (d kscreenDriver) apply(config kscreenConfig, targets []target) error {
	out, err := d.r.Run(kscreenTool, kscreenArgs(config, targets)...)
	if err != nil {
		return err
	}
	// kscreen-doctor exits 0 even when applying fails, so check its output and the result.
	if _, reason, failed := strings.Cut(out, "applying config failed!"); failed {
		return fmt.Errorf("kscreen-doctor could not apply the layout: %s", strings.TrimSpace(reason))
	}
	st, err := d.query()
	if err != nil {
		return fmt.Errorf("verify layout: %w", err)
	}
	for _, t := range targets {
		i := slices.IndexFunc(st.monitors, func(m monitor) bool { return m.screen.Name == t.Name })
		if i >= 0 && mirrors(config, t.Name) {
			// KWin places a replica itself, so only its mode can be checked.
			s := st.monitors[i].screen
			t.X, t.Y, t.Scale, t.Rotate = s.X, s.Y, s.Scale, s.Rotate
		}
		if i < 0 || !st.matches(st.monitors[i].screen, t) {
			return fmt.Errorf("KScreen did not apply the requested settings to %s", t.Name)
		}
	}
	return nil
}
