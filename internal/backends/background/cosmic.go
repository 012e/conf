package background

import (
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/cosmicconfig"
)

const (
	cosmicBackendName  = "cosmic"
	cosmicBgComponent  = "com.system76.CosmicBackground"
	cosmicRandrTool    = "cosmic-randr"
	cosmicAllKey       = "all"
	cosmicSameOnAllKey = "same-on-all"
	cosmicOutputsKey   = "backgrounds"
	// cosmicNewEntry is the entry to start from when COSMIC has none. Older releases reject
	// unknown fields, so it holds only the ones every release has.
	cosmicNewEntry = `(output: "all", source: Path(""), filter_by_theme: false, rotation_frequency: 3600, filter_method: Lanczos, scaling_mode: Zoom, sampling_method: Alphanumeric)`
)

var _ domain.Background = (*cosmicBackend)(nil)

// CosmicFactory returns the registry factory for COSMIC wallpapers.
func CosmicFactory(r execx.Runner) registry.Factory[domain.Background] {
	return CosmicFactoryWithEnv(r, os.Getenv)
}

// CosmicFactoryWithEnv is CosmicFactory with a custom environment lookup.
func CosmicFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     cosmicBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "COSMIC") {
				return registry.OtherDesktop("not a COSMIC session")
			}
			return registry.OK("COSMIC session")
		},
		New: func() (domain.Background, error) {
			return &cosmicBackend{r: r, getenv: getenv}, nil
		},
	}
}

type cosmicBackend struct {
	r      execx.Runner
	getenv func(string) string
}

// configs returns the background configs to write, the one on screen first. COSMIC 1.12
// and later keep one for dark mode and one for light mode.
func (b *cosmicBackend) configs() ([]cosmicconfig.Component, error) {
	dark := cosmicconfig.Open(b.getenv, cosmicBgComponent+".Dark")
	if !dark.Exists() {
		return []cosmicconfig.Component{cosmicconfig.Open(b.getenv, cosmicBgComponent)}, nil
	}
	configs := []cosmicconfig.Component{dark, cosmicconfig.Open(b.getenv, cosmicBgComponent+".Light")}
	isDark, ok, err := cosmicconfig.Open(b.getenv, "com.system76.CosmicTheme.Mode").Read("is_dark")
	if err != nil {
		return nil, err
	}
	if ok && isDark == "false" {
		slices.Reverse(configs)
	}
	return configs, nil
}

// cosmicSameOnAll reports whether every output shows the "all" entry, COSMIC's default.
func cosmicSameOnAll(c cosmicconfig.Component) (bool, error) {
	raw, ok, err := c.Read(cosmicSameOnAllKey)
	if err != nil || !ok {
		return true, err
	}
	return cosmicconfig.Bool(raw)
}

// cosmicOutputs lists the outputs that have their own entry.
func cosmicOutputs(c cosmicconfig.Component) ([]string, error) {
	raw, ok, err := c.Read(cosmicOutputsKey)
	if err != nil || !ok {
		return nil, err
	}
	items, err := cosmicconfig.List(raw)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i], err = cosmicconfig.Unquote(items[i]); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// cosmicEntry reads the entry stored under key. It returns nil when there is none.
func cosmicEntry(c cosmicconfig.Component, key string) (cosmicconfig.Struct, error) {
	raw, ok, err := c.Read(key)
	if err != nil || !ok {
		return nil, err
	}
	st, err := cosmicconfig.ParseStruct(raw)
	if err != nil {
		return nil, fmt.Errorf("parse COSMIC background %s: %w", key, err)
	}
	return st, nil
}

func (b *cosmicBackend) GetBackground() (domain.BackgroundState, error) {
	configs, err := b.configs()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	c := configs[0]
	same, err := cosmicSameOnAll(c)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	keys := []string{cosmicAllKey}
	if !same {
		outputs, err := cosmicOutputs(c)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		for _, o := range outputs {
			keys = append(keys, "output."+o)
		}
	}
	entries := []domain.BackgroundEntry{}
	for _, key := range keys {
		st, err := cosmicEntry(c, key)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if st != nil {
			output, _ := strings.CutPrefix(key, "output.")
			if key == cosmicAllKey {
				output = ""
			}
			entries = append(entries, cosmicBackgroundEntry(output, st))
		}
	}
	return cosmicState(entries), nil
}

func (b *cosmicBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	output := strings.TrimSpace(opts.Output)
	source, scaling, entry, err := cosmicValues(opts)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	entry.Output = output
	if output != "" {
		if err := b.checkOutput(output); err != nil {
			return domain.BackgroundState{}, err
		}
	}
	configs, err := b.configs()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	key, name := cosmicAllKey, cosmicAllKey
	if output != "" {
		key, name = "output."+output, output
	}
	for _, c := range configs {
		st, err := cosmicEntry(c, key)
		if err == nil && st == nil {
			st, err = cosmicEntry(c, cosmicAllKey)
		}
		if err == nil && st == nil {
			st, err = cosmicconfig.ParseStruct(cosmicNewEntry)
		}
		if err != nil {
			return domain.BackgroundState{}, err
		}
		st = st.Set("output", cosmicconfig.Quote(name)).Set("source", source)
		if scaling != "" {
			st = st.Set("scaling_mode", scaling)
		}
		if err := cosmicWriteEntry(c, output, key, st.String()); err != nil {
			return domain.BackgroundState{}, err
		}
	}
	return cosmicState([]domain.BackgroundEntry{entry}), nil
}

// cosmicWriteEntry saves an entry and makes cosmic-bg use it.
func cosmicWriteEntry(c cosmicconfig.Component, output, key, value string) error {
	if err := c.Write(key, value); err != nil {
		return err
	}
	if output == "" {
		return c.Write(cosmicSameOnAllKey, "true")
	}
	same, err := cosmicSameOnAll(c)
	if err != nil {
		return err
	}
	var outputs []string
	// Entries left from before "same on all" was chosen must not come back.
	if !same {
		if outputs, err = cosmicOutputs(c); err != nil {
			return err
		}
	}
	if !slices.Contains(outputs, output) {
		outputs = append(outputs, output)
	}
	quoted := make([]string, len(outputs))
	for i, o := range outputs {
		quoted[i] = cosmicconfig.Quote(o)
	}
	if err := c.Write(cosmicOutputsKey, "["+strings.Join(quoted, ", ")+"]"); err != nil {
		return err
	}
	return c.Write(cosmicSameOnAllKey, "false")
}

// checkOutput rejects unknown names, which COSMIC would store and silently ignore.
func (b *cosmicBackend) checkOutput(name string) error {
	out, err := b.r.Run(cosmicRandrTool, "list", "--kdl")
	if err != nil {
		return fmt.Errorf("list outputs: %w", err)
	}
	var names []string
	for line := range strings.Lines(out) {
		if rest, ok := strings.CutPrefix(line, `output "`); ok {
			n, _, _ := strings.Cut(rest, `"`)
			names = append(names, n)
		}
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("invalid argument: unknown output %q (connected: %s)", name, strings.Join(names, ", "))
	}
	return nil
}

// cosmicValues returns the RON source and scaling mode for a request; an empty scaling
// mode keeps the current one.
func cosmicValues(opts domain.BackgroundSetOptions) (source, scaling string, entry domain.BackgroundEntry, err error) {
	entry = domain.BackgroundEntry{Path: opts.Path, Color: opts.Color}
	rgb := "(0.0, 0.0, 0.0)"
	if opts.Color != "" {
		if rgb, err = cosmicRGB(opts.Color); err != nil {
			return "", "", entry, err
		}
	}
	if opts.Path == "" {
		if opts.Color == "" {
			return "", "", entry, errors.New("invalid argument: specify an image path or --bg-color")
		}
		return "Color(Single(" + rgb + "))", "", entry, nil
	}
	entry.Mode = opts.Mode
	if entry.Mode == "" {
		entry.Mode = domain.BackgroundModeFill
	}
	switch entry.Mode {
	case domain.BackgroundModeFill:
		scaling = "Zoom"
	case domain.BackgroundModeStretch:
		scaling = "Stretch"
	case domain.BackgroundModeFit:
		scaling = "Fit(" + rgb + ")"
	default:
		return "", "", entry, fmt.Errorf("cosmic backend does not support %s mode", entry.Mode)
	}
	if opts.Color != "" && entry.Mode != domain.BackgroundModeFit {
		return "", "", entry, errors.New("invalid argument: COSMIC shows a background color around an image only with --mode fit")
	}
	return "Path(" + cosmicconfig.Quote(opts.Path) + ")", scaling, entry, nil
}

// cosmicRGB converts #rrggbb to COSMIC's tuple of fractions.
func cosmicRGB(color string) (string, error) {
	hex, err := domain.NormalizeHexColor(color)
	if err != nil {
		return "", err
	}
	parts := make([]string, 3)
	for i := range parts {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return "", err
		}
		parts[i] = strconv.FormatFloat(float64(n)/255, 'f', 6, 64)
	}
	return "(" + strings.Join(parts, ", ") + ")", nil
}

// cosmicHex is the inverse of cosmicRGB, returning "" for anything else.
func cosmicHex(tuple string) string {
	parts, err := cosmicconfig.Tuple(tuple)
	if err != nil || len(parts) != 3 {
		return ""
	}
	var rgb [3]int
	for i, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || f < 0 || f > 1 {
			return ""
		}
		rgb[i] = int(math.Round(f * 255))
	}
	return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
}

func cosmicBackgroundEntry(output string, st cosmicconfig.Struct) domain.BackgroundEntry {
	e := domain.BackgroundEntry{Output: output}
	source := st.Get("source")
	if color, ok := cosmicconfig.Unwrap(source, "Color"); ok {
		if single, ok := cosmicconfig.Unwrap(color, "Single"); ok {
			e.Color = cosmicHex(single)
		}
		return e
	}
	if path, ok := cosmicconfig.Unwrap(source, "Path"); ok {
		// An unreadable path is left empty rather than failing the whole listing.
		e.Path, _ = cosmicconfig.Unquote(path)
	}
	switch scaling := st.Get("scaling_mode"); scaling {
	case "", "Zoom":
		e.Mode = domain.BackgroundModeFill
	case "Stretch":
		e.Mode = domain.BackgroundModeStretch
	default:
		if color, ok := cosmicconfig.Unwrap(scaling, "Fit"); ok {
			e.Mode, e.Color = domain.BackgroundModeFit, cosmicHex(color)
		}
	}
	return e
}

func cosmicState(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: cosmicBackendName, Entries: entries, Source: "cosmic-config"}
}
