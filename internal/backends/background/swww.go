package background

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	swwwBackendName = "swww"
	// swww was renamed to awww.
	awwwTool = "awww"
)

// swwwQueryLine matches one output of "query". Newer releases prefix each line with "<namespace>: ".
var swwwQueryLine = regexp.MustCompile(`(?:^|: )([^:\s]+): \d+x\d+, scale: [^,]+, currently displaying: (image|color): (.*)$`)

var _ domain.Background = (*swwwBackend)(nil)

// SwwwFactory returns the registry factory for wlr-layer-shell wallpapers via awww or swww.
func SwwwFactory(r execx.Runner) registry.Factory[domain.Background] {
	return SwwwFactoryWithEnv(r, os.Getenv)
}

// SwwwFactoryWithEnv is SwwwFactory with a custom environment lookup.
func SwwwFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     swwwBackendName,
		Priority: 95,
		Probe: func() registry.ProbeResult {
			if !desktop.IsWayland(getenv) {
				return registry.NotApplicable("not a Wayland session")
			}
			if desktop.Is(getenv, "gnome", "kde", "cosmic") {
				return registry.NotApplicable("this desktop draws its own background")
			}
			tool := swwwClient(r)
			if tool == "" {
				res := registry.Missing(awwwTool)
				res.Reason = "neither awww nor swww found in PATH"
				return res
			}
			if _, err := r.Run(tool, "query"); err != nil {
				return registry.Unreachable(tool, tool+"-daemon must be running: "+err.Error())
			}
			return registry.OK("Wayland session with " + tool)
		},
		New: func() (domain.Background, error) {
			tool := swwwClient(r)
			if tool == "" {
				return nil, errors.New("neither awww nor swww found in PATH")
			}
			return &swwwBackend{r: r, tool: tool}, nil
		},
	}
}

func swwwClient(r execx.Runner) string {
	for _, tool := range []string{awwwTool, swwwBackendName} {
		if ok, _ := execx.HasCommand(r, tool); ok {
			return tool
		}
	}
	return ""
}

type swwwBackend struct {
	r    execx.Runner
	tool string
}

func (b *swwwBackend) GetBackground() (domain.BackgroundState, error) {
	entries, err := b.query()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	return b.state(mergeEntries(entries)), nil
}

// SetBackground leaves transitions to the user's SWWW_TRANSITION* or AWWW_TRANSITION* variables.
// The client does not wait for a transition to finish.
func (b *swwwBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	output := strings.TrimSpace(opts.Output)
	entry := domain.BackgroundEntry{Output: output, Path: opts.Path, Color: opts.Color}
	hex := strings.TrimPrefix(opts.Color, "#")

	var args []string
	switch {
	case opts.Path != "":
		entry.Mode = opts.Mode
		if entry.Mode == "" {
			entry.Mode = domain.BackgroundModeFill
		}
		resize, err := swwwResize(entry.Mode)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		args = []string{"img", opts.Path, "--resize", resize}
		if hex != "" {
			args = append(args, "--fill-color", hex)
		}
	case hex != "":
		args = []string{"clear", hex}
	default:
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}

	if output != "" {
		// "clear" silently ignores unknown outputs.
		entries, err := b.query()
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if !slices.ContainsFunc(entries, func(e domain.BackgroundEntry) bool { return e.Output == output }) {
			return domain.BackgroundState{}, fmt.Errorf("invalid argument: unknown output %q (see %s query)", output, b.tool)
		}
		args = append(args, "--outputs", output)
	}
	if _, err := b.r.Run(b.tool, args...); err != nil {
		return domain.BackgroundState{}, err
	}
	return b.state([]domain.BackgroundEntry{entry}), nil
}

// query lists what each output shows. The daemon does not report the resize mode.
func (b *swwwBackend) query() ([]domain.BackgroundEntry, error) {
	out, err := b.r.Run(b.tool, "query")
	if err != nil {
		return nil, err
	}
	var entries []domain.BackgroundEntry
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		m := swwwQueryLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("unexpected %s query output: %q", b.tool, line)
		}
		e := domain.BackgroundEntry{Output: m[1]}
		if m[2] == "image" {
			e.Path = m[3]
		} else if e.Color, err = domain.NormalizeHexColor(m[3]); err != nil {
			return nil, fmt.Errorf("unexpected %s query output: %q", b.tool, line)
		}
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s query reported no outputs", b.tool)
	}
	return entries, nil
}

func (b *swwwBackend) state(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: swwwBackendName, Entries: entries, Source: b.tool}
}

func swwwResize(mode domain.BackgroundMode) (string, error) {
	switch mode {
	case domain.BackgroundModeFill:
		return "crop", nil
	case domain.BackgroundModeFit:
		return "fit", nil
	case domain.BackgroundModeStretch:
		return "stretch", nil
	case domain.BackgroundModeCenter:
		return "no", nil
	default:
		return "", fmt.Errorf("swww backend does not support %s mode", mode)
	}
}
