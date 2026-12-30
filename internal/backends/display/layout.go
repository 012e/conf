package display

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"conf/internal/domain"
)

var _ domain.DisplayArranger = (*xrandrBackend)(nil)

type preferredMode struct {
	mode string
	rate string
}

func parsePreferredModes(out string) map[string]preferredMode {
	out = strings.ReplaceAll(out, "\r\n", "\n")
	res := make(map[string]preferredMode)
	curName := ""
	wantV := ""
	firstMode := ""

	flush := func() {
		if curName != "" {
			pm := res[curName]
			if pm.mode == "" && firstMode != "" {
				pm.mode = firstMode
				res[curName] = pm
			}
		}
		curName = ""
		wantV = ""
		firstMode = ""
	}

	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "Screen ") {
			continue
		}
		if m := reOutputHead.FindStringSubmatch(line); m != nil {
			flush()
			curName = m[1]
			continue
		}
		if curName == "" {
			continue
		}
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "h:") {
			continue
		}
		if strings.HasPrefix(trimmed, "v:") {
			if wantV != "" {
				if cm := reModeClock.FindStringSubmatch(trimmed); cm != nil {
					pm := res[curName]
					if pm.rate == "" || wantV == "preferred" {
						pm.rate = cm[1]
						res[curName] = pm
					}
				}
				wantV = ""
			}
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		if firstMode == "" {
			firstMode = fields[0]
			wantV = "first"
		}
		if strings.Contains(trimmed, "+preferred") {
			pm := res[curName]
			pm.mode = fields[0]
			res[curName] = pm
			wantV = "preferred"
		}
	}
	flush()
	return res
}

func screensFromVerbose(raw string, ignoreLid bool, lidClosed func(string) bool) ([]domain.DisplayScreen, error) {
	parsed, order, err := parseXrandrVerboseOrdered(raw, ignoreLid, lidClosed)
	if err != nil {
		return nil, err
	}
	preferred := parsePreferredModes(raw)

	screens := make([]domain.DisplayScreen, 0, len(order))
	for _, name := range order {
		o := parsed[name]
		if o == nil || !o.Connected || o.EDID == "" {
			continue
		}
		_, primary := o.Options["primary"]
		rot := o.Options["rotate"]
		if rot == "" {
			rot = xrandrNormal
		}
		s := domain.DisplayScreen{
			Name:    o.Name,
			Enabled: !o.isOff(),
			Primary: primary,
			Refresh: o.Options["rate"],
			Rotate:  rot,
		}
		if pos := o.Options["pos"]; pos != "" {
			if x, y, ok := parseXY(pos); ok {
				s.X = x
				s.Y = y
			}
		}
		mode := o.Options["mode"]
		if mode == "" {
			if pm, ok := preferred[name]; ok {
				mode = pm.mode
				if s.Refresh == "" {
					s.Refresh = pm.rate
				}
			}
		}
		if w, h, ok := parseXY(mode); ok {
			s.Width = w
			s.Height = h
		}
		screens = append(screens, s)
	}
	return screens, nil
}

func (b *xrandrBackend) GetLayout(ignoreLid bool) ([]domain.DisplayScreen, error) {
	out, err := b.r.Run(xrandrBackendName, "-q", "--verbose")
	if err != nil {
		return nil, err
	}
	return screensFromVerbose(out, ignoreLid, b.lidCheck())
}

func buildLayoutTarget(cur map[string]*XrandrOutput, screens []domain.DisplayScreen) (map[string]*XrandrOutput, error) {
	if len(screens) == 0 {
		return nil, errors.New("no screens to apply")
	}

	enabledCount := 0
	minX, minY := 0, 0
	firstEnabled := true
	for _, s := range screens {
		if !s.Enabled {
			continue
		}
		enabledCount++
		if firstEnabled {
			minX, minY = s.X, s.Y
			firstEnabled = false
			continue
		}
		if s.X < minX {
			minX = s.X
		}
		if s.Y < minY {
			minY = s.Y
		}
	}
	if enabledCount == 0 {
		return nil, errors.New("at least one screen must remain enabled")
	}

	target := cloneConfig(cur)
	for _, s := range screens {
		o, ok := target[s.Name]
		if !ok {
			return nil, fmt.Errorf("unknown output %q", s.Name)
		}
		if !s.Enabled {
			o.Options = map[string]string{xrandrOptOff: ""}
			continue
		}
		delete(o.Options, xrandrOptOff)
		if s.Width > 0 && s.Height > 0 {
			o.Options["mode"] = fmt.Sprintf("%dx%d", s.Width, s.Height)
		}
		if s.Refresh != "" {
			o.Options["rate"] = strings.TrimSuffix(s.Refresh, "Hz")
		}
		o.Options["pos"] = fmt.Sprintf("%dx%d", s.X-minX, s.Y-minY)
		if s.Rotate == "" || s.Rotate == xrandrNormal {
			delete(o.Options, "rotate")
		} else {
			o.Options["rotate"] = s.Rotate
		}
		if s.Primary {
			o.Options["primary"] = ""
		} else {
			delete(o.Options, "primary")
		}
		o.normalizeDefaults()
	}

	// Ensure no active screen has an uninitialized target state when previously off.
	for name, curOut := range cur {
		if curOut.isOff() {
			if tgt, ok := target[name]; ok && tgt.isOff() {
				delete(target, name)
			}
		}
	}
	return target, nil
}

func (b *xrandrBackend) ApplyLayout(screens []domain.DisplayScreen, ignoreLid bool) error {
	cur, err := b.queryVerbose(ignoreLid)
	if err != nil {
		return err
	}
	target, err := buildLayoutTarget(cur, screens)
	if err != nil {
		return err
	}
	cmds, err := BuildApplyCommands(target, cur, nil)
	if err != nil {
		return err
	}
	for _, argv := range cmds {
		if err := runXrandrWithRetry(context.Background(), b.r, argv, b.retryDelay); err != nil {
			return fmt.Errorf("apply layout: %w", err)
		}
	}
	return nil
}
