package display

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const xrandrBackendName = "xrandr"

var (
	reXrandrOutput = regexp.MustCompile(`^(\S+)\s+(connected|disconnected)\s*(primary)?\s*(\d+x\d+\+\d+\+\d+)?`)
	reXrandrMode   = regexp.MustCompile(`^\s*(\d+x\d+)\s+(?:[^*\n]*\s)?([0-9.]+)\*`)
)

var _ domain.Display = (*xrandrBackend)(nil)

// XrandrFactory returns the registry factory for X11 display control (xrandr and native monitor profiles).
func XrandrFactory(r execx.Runner) registry.Factory[domain.Display] {
	return XrandrFactoryWithEnv(r, os.Getenv)
}

// XrandrFactoryWithEnv returns the X11 display factory using the provided environment lookup.
func XrandrFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Display] {
	if getenv == nil {
		getenv = os.Getenv
	}
	return registry.Factory[domain.Display]{
		Name:     xrandrBackendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if getenv("DISPLAY") == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, xrandrBackendName); !ok {
				return registry.Fail("xrandr not found in PATH")
			}
			if getenv("WAYLAND_DISPLAY") != "" {
				return registry.OK("DISPLAY set (note: WAYLAND_DISPLAY also set, XWayland fallback)")
			}
			return registry.OK("X11 session with xrandr")
		},
		New: func() (domain.Display, error) {
			return &xrandrBackend{
				r:          r,
				profileDir: ProfileDirWithEnv(getenv),
				retryDelay: time.Second,
				lidClosed:  isClosedLid,
			}, nil
		},
	}
}

type xrandrBackend struct {
	r          execx.Runner
	profileDir string
	retryDelay time.Duration
	lidClosed  func(string) bool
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
	out, err := b.r.Run(xrandrBackendName, "--query")
	if err != nil {
		return nil, err
	}
	return ParseXrandrOutputs(out), nil
}

func (b *xrandrBackend) dir() string {
	if b.profileDir != "" {
		return b.profileDir
	}
	return ProfileDir()
}

func (b *xrandrBackend) lidCheck() func(string) bool {
	if b.lidClosed != nil {
		return b.lidClosed
	}
	return isClosedLid
}

func (b *xrandrBackend) queryVerbose(ignoreLid bool) (map[string]*XrandrOutput, error) {
	cur, _, err := b.queryVerboseOrdered(ignoreLid)
	return cur, err
}

func (b *xrandrBackend) queryVerboseOrdered(ignoreLid bool) (map[string]*XrandrOutput, []string, error) {
	out, err := b.r.Run(xrandrBackendName, "-q", "--verbose")
	if err != nil {
		return nil, nil, err
	}
	return parseXrandrVerboseOrdered(out, ignoreLid, b.lidCheck())
}

func toDisplayOutputs(parsed map[string]*XrandrOutput, order []string) []domain.DisplayOutput {
	names := order
	if len(names) == 0 && len(parsed) > 0 {
		names = make([]string, 0, len(parsed))
		for name := range parsed {
			names = append(names, name)
		}
		sort.Strings(names)
	}
	outputs := make([]domain.DisplayOutput, 0, len(names))
	for _, name := range names {
		o, ok := parsed[name]
		if !ok || o == nil {
			continue
		}
		_, primary := o.Options["primary"]
		entry := domain.DisplayOutput{
			Name:      o.Name,
			Connected: o.Connected,
			Primary:   primary,
		}
		if mode := o.Options["mode"]; mode != "" {
			entry.Resolution = mode
		}
		if pos := o.Options["pos"]; pos != "" {
			entry.Position = formatXrandrPosition(pos)
		}
		if rate := o.Options["rate"]; rate != "" {
			entry.Refresh = rate + "Hz"
		}
		outputs = append(outputs, entry)
	}
	return outputs
}

func formatXrandrPosition(pos string) string {
	x, y, ok := parseXY(pos)
	if !ok {
		return pos
	}
	return fmt.Sprintf("%+d%+d", x, y)
}

func (b *xrandrBackend) ListProfiles() ([]string, error) {
	profiles, err := LoadProfiles(b.dir())
	if err != nil {
		return nil, err
	}
	names := make([]string, len(profiles))
	for i, p := range profiles {
		names[i] = p.Name
	}
	return names, nil
}

func (b *xrandrBackend) DetectedProfiles(ignoreLid bool) ([]string, error) {
	cur, err := b.queryVerbose(ignoreLid)
	if err != nil {
		return nil, err
	}
	profiles, err := LoadProfiles(b.dir())
	if err != nil {
		return nil, err
	}
	matched := MatchProfiles(cur, profiles)
	names := make([]string, len(matched))
	for i, p := range matched {
		names[i] = p.Name
	}
	return names, nil
}

func (b *xrandrBackend) matchActiveProfile(cur map[string]*XrandrOutput) (string, []string) {
	profiles, err := LoadProfiles(b.dir())
	if err != nil {
		return "", []string{fmt.Sprintf("load display profiles: %v", err)}
	}
	for _, p := range MatchProfiles(cur, profiles) {
		if EqualConfig(cur, p.Config, nil) {
			return p.Name, nil
		}
	}
	return "", nil
}

func (b *xrandrBackend) applyLoadedProfile(p Profile, cur map[string]*XrandrOutput, opts domain.DisplayApplyOptions) ([]string, error) {
	target := PrepareTargetConfig(cur, p.Config)
	cmds, err := BuildApplyCommands(target, cur, opts.Skip)
	if err != nil {
		return nil, err
	}
	actions := make([]string, len(cmds))
	for i, argv := range cmds {
		actions[i] = FormatXrandrCommand(argv)
	}
	if opts.DryRun {
		return actions, nil
	}
	for _, argv := range cmds {
		if err := runXrandrWithRetry(context.Background(), b.r, argv, b.retryDelay); err != nil {
			return actions, fmt.Errorf("apply profile %q: %w", p.Name, err)
		}
	}
	return actions, nil
}

func (b *xrandrBackend) ApplyProfile(profile string, opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	profile = strings.TrimSpace(profile)
	p, err := LoadProfile(b.dir(), profile)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	cur, err := b.queryVerbose(opts.IgnoreLid)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	actions, err := b.applyLoadedProfile(p, cur, opts)
	if err != nil {
		return domain.DisplayApplyResult{
			Profile: p.Name,
			Changed: false,
			DryRun:  opts.DryRun,
			Actions: actions,
		}, err
	}
	return domain.DisplayApplyResult{
		Profile: p.Name,
		Changed: true,
		DryRun:  opts.DryRun,
		Actions: actions,
	}, nil
}

func (b *xrandrBackend) AutoProfile(opts domain.DisplayApplyOptions) (domain.DisplayApplyResult, error) {
	cur, err := b.queryVerbose(opts.IgnoreLid)
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	profiles, err := LoadProfiles(b.dir())
	if err != nil {
		return domain.DisplayApplyResult{}, err
	}
	matched := MatchProfiles(cur, profiles)

	var chosen *Profile
	fallback := false
	if len(matched) > 0 {
		chosen = &matched[0]
	} else if def := strings.TrimSpace(opts.DefaultProfile); def != "" {
		p, err := LoadProfile(b.dir(), def)
		if err != nil {
			return domain.DisplayApplyResult{}, fmt.Errorf("default profile %q: %w", def, err)
		}
		chosen = &p
		fallback = true
	}

	if chosen == nil {
		return domain.DisplayApplyResult{Changed: false, DryRun: opts.DryRun}, nil
	}

	if !opts.Force && EqualConfig(cur, chosen.Config, opts.Skip) {
		return domain.DisplayApplyResult{
			Profile:  chosen.Name,
			Changed:  false,
			Fallback: fallback,
			DryRun:   opts.DryRun,
		}, nil
	}

	actions, err := b.applyLoadedProfile(*chosen, cur, opts)
	if err != nil {
		return domain.DisplayApplyResult{
			Profile:  chosen.Name,
			Changed:  false,
			Fallback: fallback,
			DryRun:   opts.DryRun,
			Actions:  actions,
		}, err
	}
	return domain.DisplayApplyResult{
		Profile:  chosen.Name,
		Changed:  true,
		Fallback: fallback,
		DryRun:   opts.DryRun,
		Actions:  actions,
	}, nil
}

func (b *xrandrBackend) SaveProfile(profile string, force, ignoreLid bool) error {
	cur, err := b.queryVerbose(ignoreLid)
	if err != nil {
		return err
	}
	return SaveProfile(b.dir(), strings.TrimSpace(profile), cur, force)
}

func (b *xrandrBackend) RemoveProfile(profile string) error {
	return RemoveProfile(b.dir(), strings.TrimSpace(profile))
}

func (b *xrandrBackend) Status() (domain.DisplayStatus, error) {
	cur, order, err := b.queryVerboseOrdered(false)
	if err != nil {
		outputs, qErr := b.ListOutputs()
		if qErr != nil {
			return domain.DisplayStatus{}, fmt.Errorf("query display status: %w (fallback --query failed: %v)", err, qErr)
		}
		return domain.DisplayStatus{
			Backend:  xrandrBackendName,
			Outputs:  outputs,
			Warnings: []string{fmt.Sprintf("query active profile: %v", err)},
		}, nil
	}
	activeProfile, warnings := b.matchActiveProfile(cur)
	return domain.DisplayStatus{
		Backend:       xrandrBackendName,
		Outputs:       toDisplayOutputs(cur, order),
		ActiveProfile: activeProfile,
		Warnings:      warnings,
	}, nil
}
