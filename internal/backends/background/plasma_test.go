package background

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
)

// fakePlasma emulates plasmashell's evaluateScript for two screens, DP-1 and HDMI-1.
type fakePlasma struct {
	screens []plasmaScreen
	args    []plasmaArgs // of the write scripts
	ignore  bool         // accept writes without applying them
	fail    error
}

func (p *fakePlasma) run(_ string, cmd ...string) (string, error) {
	if p.fail != nil {
		return "", p.fail
	}
	script := cmd[len(cmd)-1]
	var args plasmaArgs
	if err := json.NewDecoder(strings.NewReader(strings.TrimPrefix(script, "var args = "))).Decode(&args); err != nil {
		return "", err
	}
	target := slices.Index([]string{"DP-1", "HDMI-1"}, args.Output)
	if args.Output == "1" {
		target = 1
	}
	found := args.Output == "" || target >= 0

	var out string
	switch {
	case strings.HasSuffix(script, plasmaReadScript):
		data, err := json.Marshal(plasmaReply{Found: found, Target: target, Screens: p.screens})
		if err != nil {
			return "", err
		}
		out = string(data)
	case !found:
		out = "unknown output " + args.Output
	default:
		p.args = append(p.args, args)
		for i := range p.screens {
			if p.ignore || (args.Output != "" && i != target) {
				continue
			}
			s := &p.screens[i]
			s.Plugin = args.Plugin
			if v, ok := args.Config["Image"].(string); ok {
				s.Image = v
			}
			if v, ok := args.Config["FillMode"].(float64); ok {
				s.FillMode = int(v)
			}
			if v, ok := args.Config["Color"].(string); ok {
				s.Color = v
			}
		}
	}
	data, err := json.Marshal(map[string]any{"type": "s", "data": []string{out}})
	return string(data), err
}

func newFakePlasma(t *testing.T) (*fakePlasma, domain.Background) {
	t.Helper()
	p := &fakePlasma{screens: []plasmaScreen{
		{Screen: 0, Plugin: plasmaImagePlugin, Image: "file:///a.png", FillMode: 2},
		{Screen: 1, Plugin: plasmaImagePlugin, Image: "file:///a.png", FillMode: 2},
	}}
	b, err := PlasmaFactory(&fakeRunner{handler: p.run}).New()
	if err != nil {
		t.Fatal(err)
	}
	return p, b
}

func TestPlasmaSet(t *testing.T) {
	t.Parallel()
	const path = `/tmp/it's "100%" \ #1.png`
	uri := encodeFileURI(path)
	image := func(fillMode float64) map[string]any {
		return map[string]any{"Image": uri, "FillMode": fillMode}
	}
	tests := []struct {
		name   string
		opts   domain.BackgroundSetOptions
		plugin string
		config map[string]any
	}{
		{"default mode", domain.BackgroundSetOptions{Path: path}, plasmaImagePlugin, image(2)},
		{"fill", domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeFill}, plasmaImagePlugin, image(2)},
		{"fit", domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeFit}, plasmaImagePlugin, image(1)},
		{"stretch", domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeStretch}, plasmaImagePlugin, image(0)},
		{"center", domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeCenter}, plasmaImagePlugin, image(6)},
		{"tile", domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeTile}, plasmaImagePlugin, image(3)},
		{
			"letterbox color", domain.BackgroundSetOptions{Path: path, Color: "#112233"}, plasmaImagePlugin,
			map[string]any{"Image": uri, "FillMode": 2.0, "Color": "#112233", "Blur": false},
		},
		{"solid color", domain.BackgroundSetOptions{Color: "#112233"}, plasmaColorPlugin, map[string]any{"Color": "#112233"}},
		{"connector", domain.BackgroundSetOptions{Path: path, Output: "HDMI-1"}, plasmaImagePlugin, image(2)},
		{"screen number", domain.BackgroundSetOptions{Path: path, Output: "1"}, plasmaImagePlugin, image(2)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, b := newFakePlasma(t)
			st, err := b.SetBackground(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.args) != 1 || p.args[0].Plugin != tt.plugin || !maps.Equal(p.args[0].Config, tt.config) {
				t.Errorf("args = %+v, want %s %v", p.args, tt.plugin, tt.config)
			}
			if len(st.Entries) != 1 || st.Entries[0].Path != tt.opts.Path || st.Entries[0].Output != tt.opts.Output {
				t.Errorf("state = %+v", st)
			}
		})
	}
}

func TestPlasmaSetErrors(t *testing.T) {
	t.Parallel()
	image := domain.BackgroundSetOptions{Path: "/tmp/a.png"}
	tests := []struct {
		name  string
		opts  domain.BackgroundSetOptions
		setup func(*fakePlasma)
		want  string
	}{
		{"nothing", domain.BackgroundSetOptions{}, nil, "specify an image"},
		{"span", domain.BackgroundSetOptions{Path: "/tmp/a.png", Mode: domain.BackgroundModeSpan}, nil, "does not support span"},
		{"unknown output", domain.BackgroundSetOptions{Path: "/tmp/a.png", Output: "DP-9"}, nil, "unknown output DP-9"},
		{"write ignored", image, func(p *fakePlasma) { p.ignore = true }, "did not apply"},
		{"no screens", image, func(p *fakePlasma) { p.screens = nil }, "no screen"},
		{
			"script error", image,
			func(p *fakePlasma) {
				p.fail = errors.New("busctl call var args: exit status 1: Call failed: Widgets are locked")
			},
			"rejected the script: Widgets are locked",
		},
		{"other failure", image, func(p *fakePlasma) { p.fail = errors.New("timed out") }, "timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, b := newFakePlasma(t)
			if tt.setup != nil {
				tt.setup(p)
			}
			if _, err := b.SetBackground(tt.opts); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPlasmaProbeVersions(t *testing.T) {
	t.Parallel()
	for version, ok := range map[string]bool{"4": false, "5": true, "6": true} {
		env := map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": version}
		factory := PlasmaFactoryWithEnv(&fakeRunner{bins: map[string]bool{"busctl": true}}, func(k string) string { return env[k] })
		if res := factory.Probe(); res.OK != ok {
			t.Errorf("Plasma %s: probe = %+v", version, res)
		}
	}
}

func TestPlasmaGet(t *testing.T) {
	t.Parallel()
	same := plasmaScreen{Plugin: plasmaImagePlugin, Image: "file:///tmp/my%20wall.png", FillMode: 6, Color: "17,34,51"}
	other := same
	other.Screen = 1
	solid := plasmaScreen{Screen: 1, Plugin: plasmaColorPlugin, Image: "file:///stale.png", Color: "#ff112233"}
	image := domain.BackgroundEntry{Path: "/tmp/my wall.png", Mode: domain.BackgroundModeCenter, Color: "#112233"}
	first, second := image, domain.BackgroundEntry{Output: "1", Color: "#112233"}
	first.Output = "0"

	tests := []struct {
		name    string
		screens []plasmaScreen
		want    []domain.BackgroundEntry
	}{
		{"screens agree", []plasmaScreen{same, other}, []domain.BackgroundEntry{image}},
		{"screens differ", []plasmaScreen{same, solid}, []domain.BackgroundEntry{first, second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, b := newFakePlasma(t)
			p.screens = tt.screens
			st, err := b.GetBackground()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(st.Entries, tt.want) {
				t.Errorf("entries = %+v, want %+v", st.Entries, tt.want)
			}
		})
	}
}

func TestParsePlasmaColor(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"#1E1E2E": "#1e1e2e", "#ff1e1e2e": "#1e1e2e", "30,30,46": "#1e1e2e", "30,30,46,255": "#1e1e2e",
		"": "", "300,0,0": "", "red": "",
	} {
		if got := parsePlasmaColor(raw); got != want {
			t.Errorf("parsePlasmaColor(%q) = %q, want %q", raw, got, want)
		}
	}
}
