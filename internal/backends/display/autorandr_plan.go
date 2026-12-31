package display

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"conf/internal/execx"
)

var (
	rePanningSize = regexp.MustCompile(`^(\d+)x(\d+)(?:\+(\d+))?(?:\+(\d+))?`)
	reModeSize    = regexp.MustCompile(`(\d{3,})x(\d{3,})`)
)

// MatchProfiles returns profiles matching the currently connected outputs, sorted by closeness descending.
func MatchProfiles(current map[string]*XrandrOutput, profiles []Profile) []Profile {
	type scored struct {
		score   float64
		profile Profile
	}
	var matches []scored
	for _, p := range profiles {
		if len(p.Config) == 0 {
			continue
		}
		ok := true
		minScore := 1.0
		for name, out := range p.Config {
			if out.Fingerprint() == "" {
				continue
			}
			cur, exists := current[name]
			if !exists || !out.FingerprintEquals(cur) {
				ok = false
				break
			}
			s := math.Max(matchAsterisk(out.EDID, cur.EDID), matchAsterisk(cur.EDID, out.EDID))
			if s < minScore {
				minScore = s
			}
		}
		if !ok {
			continue
		}
		// Reject if any connected current output is missing from the profile.
		for name, cur := range current {
			if cur.Fingerprint() == "" {
				continue
			}
			if _, exists := p.Config[name]; !exists {
				ok = false
				break
			}
		}
		if ok {
			matches = append(matches, scored{score: minScore, profile: p})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].profile.Name < matches[j].profile.Name
	})
	out := make([]Profile, len(matches))
	for i, m := range matches {
		out[i] = m.profile
	}
	return out
}

// EqualConfig reports whether current already matches target (ignoring skipOpts and default values).
// If target does not explicitly pin a CRTC, the runtime CRTC index on current is ignored so
// dynamically assigned CRTC numbers don't cause false mismatches.
func EqualConfig(current, target map[string]*XrandrOutput, skipOpts []string) bool {
	skip := makeSkipSet(skipOpts)
	for name, tgt := range target {
		cur, exists := current[name]
		if tgt.isOff() {
			if exists && !cur.isOff() {
				return false
			}
			continue
		}
		if !exists || cur.isOff() || !cur.FingerprintEquals(tgt) {
			return false
		}
		curOpts := cur.filteredOptions(skip)
		tgtOpts := tgt.filteredOptions(skip)
		if _, pinned := tgtOpts["crtc"]; !pinned {
			delete(curOpts, "crtc")
		}
		if !mapsEqual(curOpts, tgtOpts) {
			return false
		}
	}
	for name, cur := range current {
		if cur.isOff() {
			if tgt, exists := target[name]; exists && !tgt.isOff() {
				return false
			}
			continue
		}
		if _, exists := target[name]; !exists {
			return false
		}
	}
	return true
}

func cloneConfig(cfg map[string]*XrandrOutput) map[string]*XrandrOutput {
	cp := make(map[string]*XrandrOutput, len(cfg))
	for k, v := range cfg {
		opts := make(map[string]string, len(v.Options))
		maps.Copy(opts, v.Options)
		cp[k] = &XrandrOutput{
			Name:      v.Name,
			Connected: v.Connected,
			EDID:      v.EDID,
			Serial:    v.Serial,
			Options:   opts,
		}
	}
	return cp
}

// PrepareTargetConfig clones target, adds missing current outputs as off, and prunes outputs that are already off.
func PrepareTargetConfig(current, target map[string]*XrandrOutput) map[string]*XrandrOutput {
	cfg := cloneConfig(target)
	for name, cur := range current {
		if _, exists := cfg[name]; !exists {
			cfg[name] = NewXrandrOutput(name, cur.EDID, map[string]string{xrandrOptOff: ""})
		}
	}
	for name, cur := range current {
		if cur.isOff() {
			if tgt, exists := cfg[name]; exists && tgt.isOff() {
				delete(cfg, name)
			}
		}
	}
	return cfg
}

// ComputeFBSize computes the bounding framebuffer size for the active outputs in cfg.
func ComputeFBSize(cfg map[string]*XrandrOutput) (int, int, bool) {
	var maxW, maxH float64
	for _, o := range cfg {
		if o.isOff() || o.EDID == "" {
			continue
		}
		mode := o.Options["mode"]
		m := reModeSize.FindStringSubmatch(mode)
		if m == nil {
			return 0, 0, false
		}
		w, _ := strconv.ParseFloat(m[1], 64)
		h, _ := strconv.ParseFloat(m[2], 64)

		if tr, ok := o.Options["transform"]; ok {
			parts := strings.Split(tr, ",")
			if len(parts) == 9 {
				var vals [9]float64
				valid := true
				for i, p := range parts {
					v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
					if err != nil {
						valid = false
						break
					}
					vals[i] = v
				}
				if valid {
					denom := vals[6]*w + vals[7]*h + vals[8]
					if denom != 0 {
						nw := (vals[0]*w + vals[1]*h + vals[2]) / denom
						nh := (vals[3]*w + vals[4]*h + vals[5]) / denom
						w, h = nw, nh
					}
				}
			}
		}
		if rot := o.Options["rotate"]; rot == "left" || rot == "right" {
			w, h = h, w
		}
		if pos, ok := o.Options["pos"]; ok {
			if x, y, ok := parseXY(pos); ok {
				w += float64(x)
				h += float64(y)
			}
		}
		if pan, ok := o.Options["panning"]; ok {
			if pm := rePanningSize.FindStringSubmatch(pan); pm != nil {
				pw, _ := strconv.ParseFloat(pm[1], 64)
				ph, _ := strconv.ParseFloat(pm[2], 64)
				px, _ := strconv.ParseFloat(pm[3], 64)
				py, _ := strconv.ParseFloat(pm[4], 64)
				w = pw + px
				h = ph + py
			}
		}
		if w > maxW {
			maxW = w
		}
		if h > maxH {
			maxH = h
		}
	}
	if maxW <= 0 || maxH <= 0 {
		return 0, 0, false
	}
	return int(math.Ceil(maxW)), int(math.Ceil(maxH)), true
}

// BuildApplyCommands builds the ordered sequence of `xrandr` argv invocations needed
// to transition cleanly from current to target, preserving CRTC, framebuffer, and top-left invariants.
func BuildApplyCommands(target, current map[string]*XrandrOutput, skipOpts []string) ([][]string, error) {
	skip := makeSkipSet(skipOpts)
	names := sortedOutputNames(target)

	var fbArgs []string
	if w, h, ok := ComputeFBSize(target); ok {
		fbArgs = []string{"--fb", fmt.Sprintf("%dx%d", w, h)}
	}

	var preArgs []string
	var disableOps [][]string
	var enableOps [][]string
	remainActive := 0
	foundTopLeft := false
	foundLeft := false
	foundTop := false

	for _, name := range names {
		out := target[name]
		if out.EDID == "" || out.isOff() {
			disableOps = append(disableOps, out.OptionVector(skip))
			continue
		}
		cur, exists := current[name]
		if !exists {
			return nil, fmt.Errorf("profile configures output %q which is not present in xrandr output", name)
		}
		if !cur.isOff() {
			remainActive++
		}
		vec := out.OptionVector(skip)
		for _, opt := range []struct{ key, off string }{{"transform", "none"}, {"panning", "0x0"}} {
			if _, active := cur.Options[opt.key]; active {
				preArgs = append(preArgs, "--output", name, "--"+opt.key, opt.off)
			} else {
				vec = stripOptionPair(vec, "--"+opt.key, defaultXrandrOptions[opt.key])
			}
		}
		if !foundTopLeft {
			pos := out.Options["pos"]
			if pos == "" {
				pos = "0x0"
			}
			switch {
			case pos == "0x0":
				foundTopLeft = true
				enableOps = append([][]string{vec}, enableOps...)
			case !foundLeft && strings.HasPrefix(pos, "0x"):
				foundLeft = true
				enableOps = append([][]string{vec}, enableOps...)
			case !foundTop && strings.HasSuffix(pos, "x0"):
				foundTop = true
				enableOps = append([][]string{vec}, enableOps...)
			default:
				enableOps = append(enableOps, vec)
			}
		} else {
			enableOps = append(enableOps, vec)
		}
	}

	var cmds [][]string
	if len(preArgs) > 0 {
		cmds = append(cmds, preArgs)
	}

	disableKeep := 1
	if remainActive > 0 {
		disableKeep = 0
	}
	if len(disableOps) > disableKeep {
		argv := append([]string{}, fbArgs...)
		limit := len(disableOps) - disableKeep
		for _, op := range disableOps[:limit] {
			argv = append(argv, op...)
		}
		cmds = append(cmds, argv)
		disableOps = disableOps[limit:]
	}

	if !foundTopLeft && len(disableOps) > 0 && foundTop && foundLeft && len(enableOps) > 0 {
		enableOps = append([][]string{enableOps[0]}, enableOps...)
	}

	ops := make([][]string, 0, len(disableOps)+len(enableOps))
	ops = append(ops, disableOps...)
	ops = append(ops, enableOps...)
	for i := 0; i < len(ops); i += 2 {
		argv := append([]string{}, fbArgs...)
		argv = append(argv, ops[i]...)
		if i+1 < len(ops) {
			argv = append(argv, ops[i+1]...)
		}
		cmds = append(cmds, argv)
	}

	if len(fbArgs) > 0 {
		cmds = append(cmds, append([]string{}, fbArgs...))
	}

	return cmds, nil
}

func runXrandrWithRetry(ctx context.Context, r execx.Runner, args []string, retryDelay time.Duration) error {
	_, err := execx.RunContext(ctx, r, xrandrBackendName, args...)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return err
	}
	if retryDelay > 0 {
		timer := time.NewTimer(retryDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	_, retryErr := execx.RunContext(ctx, r, xrandrBackendName, args...)
	return retryErr
}

// FormatXrandrCommand formats an xrandr invocation for dry-run display.
func FormatXrandrCommand(args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, xrandrBackendName)
	for _, a := range args {
		if strings.ContainsAny(a, " \t\n'\"") {
			parts = append(parts, strconv.Quote(a))
		} else {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}

func sortedOutputNames(cfg map[string]*XrandrOutput) []string {
	names := make([]string, 0, len(cfg))
	for name := range cfg {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		ki, kj := cfg[names[i]].sortKey(), cfg[names[j]].sortKey()
		if ki != kj {
			return ki < kj
		}
		return names[i] < names[j]
	})
	return names
}

func stripOptionPair(vec []string, flag, matchVal string) []string {
	for i := 0; i+1 < len(vec); i++ {
		if vec[i] == flag && vec[i+1] == matchVal {
			out := make([]string, 0, len(vec)-2)
			out = append(out, vec[:i]...)
			out = append(out, vec[i+2:]...)
			return out
		}
	}
	return vec
}

func makeSkipSet(skipOpts []string) map[string]bool {
	if len(skipOpts) == 0 {
		return nil
	}
	s := make(map[string]bool, len(skipOpts))
	for _, o := range skipOpts {
		if t := strings.TrimSpace(o); t != "" {
			s[t] = true
		}
	}
	return s
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}
