package keyboard

import (
	"fmt"
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "setxkbmap"

// XKBState holds raw state parsed from `setxkbmap -query` (internal to XKB backends).
type XKBState struct {
	Rules   string
	Model   string
	Layout  string
	Variant string
	Options string
}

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
	_ domain.KeyboardLayoutCatalog = (*setxkbmapBackend)(nil)
	_ domain.KeyboardRepeat        = (*setxkbmapBackend)(nil)
	_ domain.KeyboardCapsLock      = (*setxkbmapBackend)(nil)
	_ domain.KeyboardOptions       = (*setxkbmapBackend)(nil)
	_ domain.KeyboardOptionCatalog = (*setxkbmapBackend)(nil)
)

// ParseSetxkbmap parses `setxkbmap -query` output.
func ParseSetxkbmap(out string) XKBState {
	var st XKBState
	for line := range strings.SplitSeq(out, "\n") {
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

func (b *setxkbmapBackend) queryRaw() (XKBState, error) {
	out, err := b.r.Run(backendName, "-query")
	if err != nil {
		return XKBState{}, err
	}
	return ParseSetxkbmap(out), nil
}

// reconcileLiveOptions cross-checks the compiled keymap via xkbcomp so options
// applied directly (or out of sync with _XKB_RULES_NAMES) are still reported
// and preserved across updates.
func (b *setxkbmapBackend) reconcileLiveOptions(st XKBState) XKBState {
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

func (b *setxkbmapBackend) queryState() (XKBState, error) {
	st, err := b.queryRaw()
	if err != nil {
		return XKBState{}, err
	}
	return b.reconcileLiveOptions(st), nil
}

func (b *setxkbmapBackend) GetLayout() (domain.KeyboardLayoutState, error) {
	st, err := b.queryState()
	if err != nil {
		return domain.KeyboardLayoutState{}, err
	}
	return domain.KeyboardLayoutState{
		Backend: backendName,
		Layout:  st.Layout,
		Variant: st.Variant,
	}, nil
}

func (b *setxkbmapBackend) SetLayout(layout, variant string) (domain.KeyboardLayoutState, error) {
	// Read the live state first so layout changes preserve active options even
	// when _XKB_RULES_NAMES is stale.
	cur, _ := b.queryState()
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
		return domain.KeyboardLayoutState{}, err
	}
	return b.GetLayout()
}

func (b *setxkbmapBackend) GetKeyboardOptions() ([]string, error) {
	st, err := b.queryState()
	if err != nil {
		return nil, err
	}
	return SplitOptions(st.Options), nil
}

func (b *setxkbmapBackend) SetKeyboardOptions(options []string) ([]string, error) {
	normalized := SplitOptions(JoinOptions(options))
	args := []string{"-option", ""}
	for _, opt := range normalized {
		args = append(args, "-option", opt)
	}
	if _, err := b.r.Run(backendName, args...); err != nil {
		return nil, err
	}
	return b.GetKeyboardOptions()
}

const (
	optCtrlNoCaps   = "ctrl:nocaps"
	optCtrlSwapCaps = "ctrl:swapcaps"
)

func isCapsLockOption(opt string) bool {
	return strings.HasPrefix(opt, "caps:") || opt == optCtrlNoCaps || opt == optCtrlSwapCaps
}

func capsLockModeFromOptions(opts []string) domain.CapsLockMode {
	for _, opt := range opts {
		switch opt {
		case "caps:swapescape":
			return domain.CapsLockSwapEscape
		case "caps:escape":
			return domain.CapsLockEscape
		case optCtrlNoCaps, "caps:ctrl_modifier":
			return domain.CapsLockCtrl
		case optCtrlSwapCaps:
			return domain.CapsLockSwapCtrl
		case "caps:none":
			return domain.CapsLockDisabled
		}
	}
	return domain.CapsLockDefault
}

func (b *setxkbmapBackend) GetCapsLock() (domain.KeyboardCapsLockState, error) {
	opts, err := b.GetKeyboardOptions()
	if err != nil {
		return domain.KeyboardCapsLockState{}, err
	}
	return domain.KeyboardCapsLockState{
		Backend: backendName,
		Mode:    capsLockModeFromOptions(opts),
	}, nil
}

func (b *setxkbmapBackend) SetCapsLock(mode domain.CapsLockMode) (domain.KeyboardCapsLockState, error) {
	var targetOpt string
	switch mode {
	case domain.CapsLockDefault:
		targetOpt = ""
	case domain.CapsLockEscape:
		targetOpt = "caps:escape"
	case domain.CapsLockSwapEscape:
		targetOpt = "caps:swapescape"
	case domain.CapsLockCtrl:
		targetOpt = optCtrlNoCaps
	case domain.CapsLockSwapCtrl:
		targetOpt = optCtrlSwapCaps
	case domain.CapsLockDisabled:
		targetOpt = "caps:none"
	default:
		return domain.KeyboardCapsLockState{}, fmt.Errorf("invalid capslock mode %q", mode)
	}

	cur, err := b.GetKeyboardOptions()
	if err != nil {
		return domain.KeyboardCapsLockState{}, err
	}
	next := make([]string, 0, len(cur)+1)
	for _, opt := range cur {
		if isCapsLockOption(opt) {
			continue
		}
		next = append(next, opt)
	}
	if targetOpt != "" {
		next = append(next, targetOpt)
	}
	if _, err := b.SetKeyboardOptions(next); err != nil {
		return domain.KeyboardCapsLockState{}, err
	}
	return b.GetCapsLock()
}

func (b *setxkbmapBackend) ListKeyboardLayouts() ([]domain.KeyboardLayout, error) {
	st, err := b.queryState()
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
	st, err := b.queryState()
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
