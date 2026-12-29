package keyboard

import (
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "setxkbmap"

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
		Name:     backendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Fail("setxkbmap not found in PATH")
			}
			return registry.OK("X11 session with setxkbmap")
		},
		New: func() (domain.Keyboard, error) {
			return &setxkbmapBackend{r: r, getenv: getenv, rulesDir: defaultXKBRulesDir}, nil
		},
	}
}

type setxkbmapBackend struct {
	r        execx.Runner
	getenv   func(string) string
	rulesDir string
}

var (
	_ domain.Keyboard              = (*setxkbmapBackend)(nil)
	_ domain.KeyboardOptionCatalog = (*setxkbmapBackend)(nil)
	_ domain.KeyboardLayoutCatalog = (*setxkbmapBackend)(nil)
	_ domain.KeyboardRepeat        = (*setxkbmapBackend)(nil)
)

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
			st.Options = JoinOptions([]string{v})
		}
	}
	return st
}

func (b *setxkbmapBackend) queryRaw() (domain.KeyboardState, error) {
	out, err := b.r.Run(backendName, "-query")
	if err != nil {
		return domain.KeyboardState{}, err
	}
	st := ParseSetxkbmap(out)
	st.Backend = backendName
	return st, nil
}

// reconcileLiveOptions cross-checks the compiled keymap via xkbcomp so options
// applied directly (or out of sync with _XKB_RULES_NAMES) are still reported
// and preserved across updates.
func (b *setxkbmapBackend) reconcileLiveOptions(st domain.KeyboardState) domain.KeyboardState {
	if b.getenv == nil {
		return st
	}
	display := b.getenv("DISPLAY")
	if display == "" {
		return st
	}
	out, err := b.r.Run("xkbcomp", "-xkb", display, "-")
	if err != nil || out == "" {
		return st
	}
	catalog, _ := LoadOptionCatalog(b.rulesDir, st.Rules)
	symMap, err := LoadSymbolMap(b.rulesDir, st.Rules, catalog)
	if err != nil || len(symMap) == 0 {
		return st
	}
	live := ParseActiveSymbols(out, symMap)
	st.Options = JoinOptions(live)
	return st
}

func (b *setxkbmapBackend) GetKeyboard() (domain.KeyboardState, error) {
	st, err := b.queryRaw()
	if err != nil {
		return domain.KeyboardState{}, err
	}
	return b.reconcileLiveOptions(st), nil
}

func (b *setxkbmapBackend) SetKeyboardLayout(layout, variant string) (domain.KeyboardState, error) {
	// Read the live state first so layout changes preserve active options even
	// when _XKB_RULES_NAMES is stale.
	cur, _ := b.GetKeyboard()
	args := []string{"-layout", layout}
	if variant != "" {
		args = append(args, "-variant", variant)
	}
	if opts := SplitOptions(cur.Options); len(opts) > 0 {
		args = append(args, "-option", "")
		for _, opt := range opts {
			args = append(args, "-option", opt)
		}
	}
	if _, err := b.r.Run(backendName, args...); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}

func (b *setxkbmapBackend) SetKeyboardOptions(options string) (domain.KeyboardState, error) {
	args := []string{"-option", ""}
	for _, opt := range SplitOptions(options) {
		args = append(args, "-option", opt)
	}
	if _, err := b.r.Run(backendName, args...); err != nil {
		return domain.KeyboardState{}, err
	}
	return b.GetKeyboard()
}

func (b *setxkbmapBackend) ListKeyboardLayouts() ([]domain.KeyboardLayout, error) {
	st, err := b.GetKeyboard()
	if err != nil {
		return nil, err
	}
	catalog, err := LoadLayoutCatalog(b.rulesDir, st.Rules)
	if err != nil {
		return nil, err
	}
	layouts := strings.Split(st.Layout, ",")
	variants := strings.Split(st.Variant, ",")
	activeLayout := map[string]bool{}
	activePair := map[string]bool{}
	for i, rawLayout := range layouts {
		l := strings.TrimSpace(rawLayout)
		if l == "" {
			continue
		}
		activeLayout[l] = true
		v := ""
		if i < len(variants) {
			v = strings.TrimSpace(variants[i])
		}
		if v != "" {
			activePair[l+":"+v] = true
		}
	}
	for i := range catalog {
		if !activeLayout[catalog[i].Name] {
			continue
		}
		catalog[i].Active = true
		for j := range catalog[i].Variants {
			if activePair[catalog[i].Name+":"+catalog[i].Variants[j].Name] {
				catalog[i].Variants[j].Active = true
			}
		}
	}
	return catalog, nil
}

func (b *setxkbmapBackend) ListKeyboardOptions() ([]domain.KeyboardOption, error) {
	st, err := b.GetKeyboard()
	if err != nil {
		return nil, err
	}
	catalog, err := LoadOptionCatalog(b.rulesDir, st.Rules)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool)
	for _, opt := range SplitOptions(st.Options) {
		active[opt] = true
	}
	for i := range catalog {
		catalog[i].Active = active[catalog[i].Name]
	}
	return catalog, nil
}
