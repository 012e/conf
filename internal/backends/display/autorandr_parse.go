package display

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	lidGlob = "/proc/acpi/button/lid/*/state"

	reOutputHead  = regexp.MustCompile(`^(\S+)\s+(connected|disconnected|unknown connection)(.*)$`)
	reGeometry    = regexp.MustCompile(`^(\d+)x(\d+)\+(-?\d+)\+(-?\d+)\s*`)
	reXID         = regexp.MustCompile(`^\(0x[0-9a-fA-F]+\)\s*`)
	reRotate      = regexp.MustCompile(`^(normal|left|right|inverted)\b\s*`)
	reReflect     = regexp.MustCompile(`^(X and Y|X|Y)\s+axis\b\s*`)
	rePanning     = regexp.MustCompile(`\bpanning\s+(\d+x\d+\+\d+\+\d+)`)
	reTracking    = regexp.MustCompile(`\btracking\s+(\d+x\d+\+\d+\+\d+)`)
	reBorder      = regexp.MustCompile(`\bborder\s+((?:\d+/){3}\d+)`)
	reModeClock   = regexp.MustCompile(`clock\s+([0-9.]+)Hz`)
	reHexOnly     = regexp.MustCompile(`^[0-9a-fA-F]+$`)
	reLaptopPanel = regexp.MustCompile(`^(eDP|LVDS)(-?[0-9]+)*$`)
	reFuzzyOutput = regexp.MustCompile(`(card[0-9]+|-)`)
	reTransformID = regexp.MustCompile(`^1\.0+,0\.0+,0\.0+,0\.0+,1\.0+,0\.0+,0\.0+,0\.0+,1\.0+$`)
)

// isClosedLid returns true when a laptop internal output matches a closed ACPI lid switch.
func isClosedLid(output string) bool {
	if !reLaptopPanel.MatchString(output) {
		return false
	}
	lids, err := filepath.Glob(lidGlob)
	if err != nil || len(lids) != 1 {
		return false
	}
	data, err := os.ReadFile(lids[0])
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "close")
}

type parsedOutput struct {
	name          string
	connected     bool
	hasGeometry   bool
	width         string
	height        string
	rotate        string
	edid          string
	edidChunks    []string
	opts          map[string]string
	transformRows []string
	currentMode   string
	wantCurrentV  bool
}

func (p *parsedOutput) finalize() *XrandrOutput {
	opts := make(map[string]string, len(p.opts)+4)
	for k, v := range p.opts {
		opts[k] = v
	}
	edid := ""
	if p.connected {
		if len(p.edidChunks) > 0 {
			edid = strings.ToLower(strings.Join(p.edidChunks, ""))
		} else {
			edid = edidUnavailablePrefix + p.name
		}
	}
	if !p.hasGeometry {
		opts = map[string]string{"off": ""}
	} else {
		if p.currentMode != "" {
			opts["mode"] = p.currentMode
		} else if p.width != "" && p.height != "" {
			if p.rotate == "left" || p.rotate == "right" {
				opts["mode"] = p.height + "x" + p.width
			} else {
				opts["mode"] = p.width + "x" + p.height
			}
		}
		if len(p.transformRows) == 3 {
			vals := strings.Fields(strings.Join(p.transformRows, " "))
			if len(vals) == 9 {
				joined := strings.Join(vals, ",")
				if !reTransformID.MatchString(joined) {
					opts["transform"] = joined
				}
			}
		}
	}
	return NewXrandrOutput(p.name, edid, opts)
}

// ParseXrandrVerbose parses the output of `xrandr -q --verbose` into XrandrOutput records.
func ParseXrandrVerbose(out string, ignoreLid bool) (map[string]*XrandrOutput, error) {
	return parseXrandrVerboseWithLid(out, ignoreLid, isClosedLid)
}

func parseXrandrVerboseWithLid(out string, ignoreLid bool, lidClosed func(string) bool) (map[string]*XrandrOutput, error) {
	outputs, _, err := parseXrandrVerboseOrdered(out, ignoreLid, lidClosed)
	return outputs, err
}

func parseXrandrVerboseOrdered(out string, ignoreLid bool, lidClosed func(string) bool) (map[string]*XrandrOutput, []string, error) {
	out = strings.ReplaceAll(out, "\r\n", "\n")
	lines := strings.Split(out, "\n")

	outputs := make(map[string]*XrandrOutput)
	var order []string
	var cur *parsedOutput
	inEDID := false
	inTransform := false
	inModes := false

	flush := func() {
		if cur != nil {
			if _, seen := outputs[cur.name]; !seen {
				order = append(order, cur.name)
			}
			outputs[cur.name] = cur.finalize()
			cur = nil
		}
		inEDID = false
		inTransform = false
		inModes = false
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "Screen ") {
			continue
		}
		if m := reOutputHead.FindStringSubmatch(line); m != nil {
			flush()
			cur = &parsedOutput{
				name:      m[1],
				connected: m[2] == "connected",
				opts:      map[string]string{},
			}
			parseOutputHeaderRest(cur, m[3])
			continue
		}
		if cur == nil {
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if inEDID {
			if reHexOnly.MatchString(trimmed) {
				cur.edidChunks = append(cur.edidChunks, trimmed)
				continue
			}
			inEDID = false
		}

		if inTransform {
			fields := strings.Fields(trimmed)
			if len(fields) == 3 && !strings.HasPrefix(trimmed, "filter:") {
				cur.transformRows = append(cur.transformRows, trimmed)
				if len(cur.transformRows) == 3 {
					inTransform = false
				}
				continue
			}
			inTransform = false
		}

		// Mode lines start with spaces (e.g. "  1920x1080 (0x45) ... *current +preferred").
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "\t") {
			if strings.HasPrefix(trimmed, "h:") {
				continue
			}
			if strings.HasPrefix(trimmed, "v:") {
				if cur.wantCurrentV {
					if cm := reModeClock.FindStringSubmatch(trimmed); cm != nil {
						cur.opts["rate"] = cm[1]
					}
					cur.wantCurrentV = false
				}
				continue
			}
			inModes = true
			if strings.Contains(trimmed, "*current") {
				fields := strings.Fields(trimmed)
				if len(fields) > 0 {
					cur.currentMode = fields[0]
					cur.wantCurrentV = true
				}
			}
			continue
		}
		if inModes {
			continue
		}

		// Property lines inside an output section.
		switch {
		case trimmed == "EDID:" || strings.HasPrefix(trimmed, "EDID:"):
			inEDID = true
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "EDID:"))
			if rest != "" && reHexOnly.MatchString(rest) {
				cur.edidChunks = append(cur.edidChunks, rest)
			}
		case strings.HasPrefix(trimmed, "Transform:"):
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "Transform:"))
			cur.transformRows = nil
			if rest != "" {
				cur.transformRows = append(cur.transformRows, rest)
				inTransform = true
			}
		case strings.HasPrefix(trimmed, "filter:"):
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "filter:"))
			if val == "bilinear" || val == "nearest" {
				cur.opts["filter"] = val
			}
		case strings.HasPrefix(trimmed, "Gamma:"):
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Gamma:"))
			if g := invertGamma(val); g != "" {
				cur.opts["gamma"] = g
			}
		case strings.HasPrefix(trimmed, "CRTC:"):
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "CRTC:"))
			if val != "" {
				cur.opts["crtc"] = val
			}
		default:
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				propName := strings.TrimSpace(trimmed[:idx])
				propVal := strings.TrimSpace(trimmed[idx+1:])
				if propVal == "" {
					continue
				}
				for _, known := range supportedProps {
					if propName == known {
						cur.opts["x-prop-"+propConfigKey(known)] = propVal
						break
					}
				}
			}
		}
	}
	flush()

	if len(outputs) == 0 {
		return nil, nil, errors.New("no outputs found in xrandr --verbose output")
	}

	// Treat a closed laptop lid as disconnected only when at least one other output is connected.
	if !ignoreLid && lidClosed != nil {
		connectedCount := 0
		for _, o := range outputs {
			if o.EDID != "" {
				connectedCount++
			}
		}
		if connectedCount > 1 {
			for name, o := range outputs {
				if lidClosed(name) {
					o.EDID = ""
					o.Serial = ""
					o.Connected = false
				}
			}
		}
	}

	return outputs, order, nil
}

func parseOutputHeaderRest(cur *parsedOutput, rest string) {
	s := strings.TrimSpace(rest)
	if strings.HasPrefix(s, "primary ") || s == "primary" {
		cur.opts["primary"] = ""
		s = strings.TrimSpace(strings.TrimPrefix(s, "primary"))
	}
	if m := reGeometry.FindStringSubmatch(s); m != nil {
		cur.hasGeometry = true
		cur.width = m[1]
		cur.height = m[2]
		cur.opts["pos"] = m[3] + "x" + m[4]
		s = s[len(m[0]):]

		if xm := reXID.FindStringSubmatch(s); xm != nil {
			s = s[len(xm[0]):]
		}
		if rm := reRotate.FindStringSubmatch(s); rm != nil {
			cur.rotate = rm[1]
			cur.opts["rotate"] = rm[1]
			s = s[len(rm[0]):]
		}
		if fm := reReflect.FindStringSubmatch(s); fm != nil {
			switch fm[1] {
			case "X":
				cur.opts["reflect"] = "x"
			case "Y":
				cur.opts["reflect"] = "y"
			case "X and Y":
				cur.opts["reflect"] = "xy"
			}
		}
	}
	if pm := rePanning.FindStringSubmatch(rest); pm != nil {
		pan := pm[1]
		if tm := reTracking.FindStringSubmatch(rest); tm != nil {
			pan += "/" + tm[1]
			if bm := reBorder.FindStringSubmatch(rest); bm != nil {
				pan += "/" + bm[1]
			}
		}
		cur.opts["panning"] = pan
	}
}

func invertGamma(raw string) string {
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return ""
	}
	out := make([]string, 3)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return ""
		}
		var inv float64
		if v == 0 {
			inv = 1e-10
		} else {
			inv = math.Round((1.0/v)*1000) / 1000
			if inv < 1e-10 {
				inv = 1e-10
			}
		}
		if inv == 1.0 {
			out[i] = "1.0"
		} else {
			out[i] = strconv.FormatFloat(inv, 'f', -1, 64)
		}
	}
	return strings.Join(out, ":")
}

// ParseConfigFile parses a profile's `config` and `setup` contents into XrandrOutputs.
func ParseConfigFile(profileName, configText, setupText string) (map[string]*XrandrOutput, error) {
	edids := make(map[string]string)
	for _, line := range strings.Split(setupText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			edids[fields[0]] = fields[1]
		}
	}

	fuzzyMap := make(map[string]string, len(edids))
	for k, v := range edids {
		fuzzyMap[reFuzzyOutput.ReplaceAllString(k, "")] = v
	}

	var blocks [][]string
	var cur []string
	for _, line := range strings.Split(configText, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "output ") {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
			}
			cur = []string{t}
		} else if len(cur) > 0 {
			cur = append(cur, t)
		}
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}

	cfg := make(map[string]*XrandrOutput, len(blocks))
	for _, block := range blocks {
		opts := make(map[string]string)
		for _, line := range block {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Fields(line)
			key := parts[0]
			val := ""
			if len(parts) > 1 {
				val = strings.TrimSpace(line[len(key):])
			}
			opts[key] = val
		}
		outName := opts["output"]
		delete(opts, "output")
		if outName == "" {
			continue
		}
		edid, ok := edids[outName]
		if !ok {
			if fedid, fok := fuzzyMap[reFuzzyOutput.ReplaceAllString(outName, "")]; fok {
				edid = fedid
			} else if _, off := opts["off"]; !off {
				return nil, fmt.Errorf("profile %q: missing EDID for active output %q in setup file", profileName, outName)
			}
		}
		if edid == "" {
			continue
		}
		cfg[outName] = NewXrandrOutput(outName, edid, opts)
	}
	return cfg, nil
}
