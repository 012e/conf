package keyboard

import (
	"fmt"
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// SetxkbmapFactory returns the registry factory for X11 keyboard configuration (setxkbmap).
func SetxkbmapFactory(r execx.Runner) registry.Factory[domain.Keyboard] {
	return SetxkbmapFactoryWithEnv(r, os.Getenv)
}

// SetxkbmapFactoryWithEnv returns the registry factory for X11 keyboard configuration using the given env lookup.
func SetxkbmapFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Keyboard] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Keyboard]{
		Name:     "setxkbmap",
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, "setxkbmap"); !ok {
				return registry.Fail("setxkbmap not found in PATH")
			}
			return registry.OK("X11 session with setxkbmap")
		},
		New: func() (domain.Keyboard, error) {
			return &setxkbmapBackend{r: r}, nil
		},
	}
}

type setxkbmapBackend struct {
	r execx.Runner
}

var _ domain.Keyboard = (*setxkbmapBackend)(nil)

// ParseSetxkbmap parses `setxkbmap -query` output.
func ParseSetxkbmap(out string) domain.KeyboardState {
	var st domain.KeyboardState
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "rules":
			st.Rules = v
		case "model":
			st.Model = v
		case "layout":
			st.Layout = v
		case "variant":
			st.Variant = v
		case "options":
			st.Options = v
		}
	}
	return st
}

func (b *setxkbmapBackend) GetKeyboard() (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	out, err := b.r.Run("setxkbmap", "-query")
	if err != nil {
		return domain.KeyboardState{}, err
	}
	return ParseSetxkbmap(out), nil
}

func (b *setxkbmapBackend) SetKeyboardLayout(layout, variant string) (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	args := []string{"-layout", layout}
	if variant != "" {
		args = append(args, "-variant", variant)
	}
	if _, err := b.r.Run("setxkbmap", args...); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}

func (b *setxkbmapBackend) SetKeyboardOptions(options string) (domain.KeyboardState, error) {
	if ok, _ := execx.HasCommand(b.r, "setxkbmap"); !ok {
		return domain.KeyboardState{}, fmt.Errorf("setxkbmap not found in PATH")
	}
	if _, err := b.r.Run("setxkbmap", "-option", "", "-option", options); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}
