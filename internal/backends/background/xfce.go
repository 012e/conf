package background

import (
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/xfconf"
)

const (
	xfceBackendName    = "xfce"
	xfceDesktopChannel = "xfce4-desktop"
	xfceBackdrop       = "/backdrop/screen0/monitor"

	xfceStyleSpan    = 6
	xfceStyleDefault = 5
	// color-style 0 is a solid color; 3, the default, draws none.
	xfceSolidColor = 0
	xfceNoColor    = 3
)

// xfceStyles holds xfdesktop's image-style numbers.
var xfceStyles = map[domain.BackgroundMode]int{
	domain.BackgroundModeCenter:  1,
	domain.BackgroundModeTile:    2,
	domain.BackgroundModeStretch: 3,
	domain.BackgroundModeFit:     4,
	domain.BackgroundModeFill:    xfceStyleDefault,
	domain.BackgroundModeSpan:    xfceStyleSpan,
}

// XfceFactory returns the registry factory for xfdesktop backdrops.
func XfceFactory(r execx.Runner) registry.Factory[domain.Background] {
	return XfceFactoryWithEnv(r, os.Getenv)
}

// XfceFactoryWithEnv is XfceFactory with a custom environment lookup.
func XfceFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     xfceBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "xfce") {
				return registry.OtherDesktop("not an Xfce session")
			}
			if res := xfconf.Probe(r); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, "xfdesktop"); !ok {
				return registry.Missing("xfdesktop")
			}
			return registry.OK("Xfce session with xfdesktop")
		},
		New: func() (domain.Background, error) {
			return &xfceDesktop{r: r, c: xfconf.New(r), getenv: getenv}, nil
		},
	}
}

type xfceDesktop struct {
	r      execx.Runner
	c      xfconf.Client
	getenv func(string) string
}

// xfceConfig is the monitor and workspace layout of the backdrop properties.
type xfceConfig struct {
	monitors   []string
	workspaces []int // every workspace to write
	shown      int   // the workspace to read
}

// GetBackground implements domain.Background.
func (b *xfceDesktop) GetBackground() (domain.BackgroundState, error) {
	cfg, err := b.config()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	entries := make([]domain.BackgroundEntry, 0, len(cfg.monitors))
	for _, m := range cfg.monitors {
		e, err := b.entry(m, cfg.shown)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		entries = append(entries, e)
	}
	return xfceState(mergeEntries(entries)), nil
}

// SetBackground implements domain.Background.
func (b *xfceDesktop) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	if opts.Path == "" && opts.Color == "" {
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}
	entry := domain.BackgroundEntry{Output: strings.TrimSpace(opts.Output), Path: opts.Path, Color: opts.Color}
	style := 0
	if opts.Path != "" {
		entry.Mode = opts.Mode
		if entry.Mode == "" {
			entry.Mode = domain.BackgroundModeFill
		}
		var ok bool
		if style, ok = xfceStyles[entry.Mode]; !ok {
			return domain.BackgroundState{}, fmt.Errorf("invalid argument: Xfce does not support %s mode", entry.Mode)
		}
	}
	var rgba []float64
	if opts.Color != "" {
		var err error
		if rgba, err = xfceRGBA(opts.Color); err != nil {
			return domain.BackgroundState{}, err
		}
	}
	cfg, err := b.config()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	targets := cfg.monitors
	if entry.Output != "" {
		name := xfceMonitorName(entry.Output)
		if !slices.Contains(cfg.monitors, name) {
			return domain.BackgroundState{}, fmt.Errorf("invalid argument: unknown output %q (have %s)", entry.Output, strings.Join(cfg.monitors, ", "))
		}
		// xfdesktop spans when the first monitor says so, whatever the others say.
		first, err := b.entry(cfg.monitors[0], cfg.shown)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if style == xfceStyleSpan || first.Mode == domain.BackgroundModeSpan {
			return domain.BackgroundState{}, errors.New("invalid argument: a spanned wallpaper covers every monitor, so --output cannot be used with it")
		}
		targets = []string{name}
	}
	for _, m := range targets {
		for _, ws := range cfg.workspaces {
			if err := b.write(xfcePrefix(m, ws), opts.Path, style, rgba); err != nil {
				return domain.BackgroundState{}, err
			}
		}
	}
	for _, m := range targets {
		got, err := b.entry(m, cfg.shown)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if opts.Path != "" && (got.Path != opts.Path || got.Mode != entry.Mode) || opts.Color != "" && got.Color != opts.Color {
			return domain.BackgroundState{}, fmt.Errorf("xfconf kept the previous backdrop of monitor %s", m)
		}
	}
	return xfceState([]domain.BackgroundEntry{entry}), nil
}

// write changes one backdrop. A color without an image hides the image.
func (b *xfceDesktop) write(prefix, path string, style int, rgba []float64) error {
	if rgba != nil {
		if err := b.c.SetDoubles(xfceDesktopChannel, prefix+"rgba1", rgba); err != nil {
			return err
		}
		if err := b.c.SetInt(xfceDesktopChannel, prefix+"color-style", xfceSolidColor); err != nil {
			return err
		}
	}
	if path != "" {
		if err := b.c.SetString(xfceDesktopChannel, prefix+"last-image", path); err != nil {
			return err
		}
	}
	return b.c.SetInt(xfceDesktopChannel, prefix+"image-style", style)
}

func (b *xfceDesktop) entry(monitor string, ws int) (domain.BackgroundEntry, error) {
	prefix := xfcePrefix(monitor, ws)
	e := domain.BackgroundEntry{Output: monitor}
	style, err := b.c.Int(xfceDesktopChannel, prefix+"image-style", xfceStyleDefault)
	if err != nil {
		return e, err
	}
	if style != 0 {
		if e.Path, err = b.c.String(xfceDesktopChannel, prefix+"last-image", ""); err != nil {
			return e, err
		}
		for mode, n := range xfceStyles {
			if n == style {
				e.Mode = mode
			}
		}
	}
	colorStyle, err := b.c.Int(xfceDesktopChannel, prefix+"color-style", xfceNoColor)
	if err != nil || colorStyle != xfceSolidColor {
		return e, err
	}
	rgba, err := b.c.Array(xfceDesktopChannel, prefix+"rgba1")
	if err != nil {
		return e, err
	}
	e.Color = xfceHex(rgba)
	return e, nil
}

func (b *xfceDesktop) config() (xfceConfig, error) {
	var cfg xfceConfig
	props, err := b.c.List(xfceDesktopChannel)
	if err != nil {
		return cfg, err
	}
	var stored []string
	for _, p := range props {
		rest, ok := strings.CutPrefix(p, xfceBackdrop)
		if !ok {
			continue
		}
		monitor, rest, _ := strings.Cut(rest, "/")
		if !slices.Contains(stored, monitor) {
			stored = append(stored, monitor)
		}
		rest, ok = strings.CutPrefix(rest, "workspace")
		if !ok {
			continue
		}
		number, _, _ := strings.Cut(rest, "/")
		if n, err := strconv.Atoi(number); err == nil && !slices.Contains(cfg.workspaces, n) {
			cfg.workspaces = append(cfg.workspaces, n)
		}
	}

	// Connected monitors are only known on X11; elsewhere use the ones xfdesktop has saved.
	if !desktop.IsWayland(b.getenv) {
		if out, err := b.r.Run("xrandr", "--listmonitors"); err == nil {
			for line := range strings.Lines(out) {
				if fields := strings.Fields(line); len(fields) >= 4 {
					cfg.monitors = append(cfg.monitors, xfceMonitorName(fields[len(fields)-1]))
				}
			}
		}
	}
	if len(cfg.monitors) == 0 {
		cfg.monitors = stored
	}
	if len(cfg.monitors) == 0 {
		return cfg, errors.New("no Xfce monitor found: xfdesktop has not saved a backdrop yet")
	}

	count, err := b.c.Int("xfwm4", "/general/workspace_count", 4)
	if err != nil {
		return cfg, err
	}
	for n := range count {
		if !slices.Contains(cfg.workspaces, n) {
			cfg.workspaces = append(cfg.workspaces, n)
		}
	}
	single, err := b.c.Bool(xfceDesktopChannel, "/backdrop/single-workspace-mode", false)
	if err != nil {
		return cfg, err
	}
	if single {
		if cfg.shown, err = b.c.Int(xfceDesktopChannel, "/backdrop/single-workspace-number", 0); err != nil {
			return cfg, err
		}
		if !slices.Contains(cfg.workspaces, cfg.shown) {
			cfg.workspaces = append(cfg.workspaces, cfg.shown)
		}
	}
	slices.Sort(cfg.workspaces)
	return cfg, nil
}

// xfceMonitorName turns a connector name into the spelling used in property names.
func xfceMonitorName(output string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case unicode.IsSpace(c):
			return -1
		case c < 128 && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("_-:.,[]{}<>", c)):
			return c
		}
		return '_'
	}, output)
}

func xfcePrefix(monitor string, ws int) string {
	return fmt.Sprintf("%s%s/workspace%d/", xfceBackdrop, monitor, ws)
}

func xfceRGBA(color string) ([]float64, error) {
	n, err := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 32)
	if err != nil || len(color) != 7 {
		return nil, fmt.Errorf("invalid argument: color must be #rrggbb (got %q)", color)
	}
	return []float64{float64(n>>16) / 255, float64(n>>8&0xff) / 255, float64(n&0xff) / 255, 1}, nil
}

func xfceHex(rgba []string) string {
	if len(rgba) < 3 {
		return ""
	}
	var c [3]int
	for i := range c {
		v, err := strconv.ParseFloat(strings.Replace(rgba[i], ",", ".", 1), 64)
		if err != nil {
			return ""
		}
		c[i] = int(math.Round(min(max(v, 0), 1) * 255))
	}
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
}

func xfceState(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: xfceBackendName, Entries: entries, Source: xfceDesktopChannel}
}
