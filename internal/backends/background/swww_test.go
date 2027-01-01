package background

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

const swwwQueryOutput = `: DP-1: 2560x1440, scale: 1, currently displaying: image: /tmp/my "wall" 100%.png
: HDMI-A-1: 1920x1080, scale: 1.5, currently displaying: color: 1E1E2E
`

func TestSwwwProbe(t *testing.T) {
	t.Parallel()
	env := func(k string) string {
		return map[string]string{"WAYLAND_DISPLAY": "wayland-0", "XDG_CURRENT_DESKTOP": "sway"}[k]
	}
	tests := []struct {
		name string
		bins map[string]bool
		fail error
		kind registry.FailKind
		tool string
	}{
		{"missing", map[string]bool{}, nil, registry.KindMissing, "awww"},
		{"daemon down", map[string]bool{"swww": true}, errors.New("no socket"), registry.KindUnreachable, "swww"},
		{"awww preferred", map[string]bool{"swww": true, "awww": true}, errors.New("no socket"), registry.KindUnreachable, "awww"},
		{"ok", map[string]bool{"awww": true}, nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{bins: tt.bins, handler: func(string, ...string) (string, error) { return "", tt.fail }}
			res := SwwwFactoryWithEnv(runner, env).Probe()
			if res.OK != (tt.kind == "") || res.Kind != tt.kind || res.Tool != tt.tool {
				t.Errorf("probe = %+v", res)
			}
		})
	}
}

func newSwww(t *testing.T, query string, fail error) (*fakeRunner, domain.Background) {
	t.Helper()
	runner := &fakeRunner{
		bins: map[string]bool{"swww": true},
		handler: func(_ string, args ...string) (string, error) {
			if args[0] == "query" {
				return query, nil
			}
			return "", fail
		},
	}
	b, err := SwwwFactory(runner).New()
	if err != nil {
		t.Fatal(err)
	}
	return runner, b
}

func TestSwwwSet(t *testing.T) {
	t.Parallel()
	const path = `/tmp/it's a 100% wall.png`
	img := func(resize string) []string { return []string{"img", path, "--resize", resize} }
	tests := []struct {
		name    string
		opts    domain.BackgroundSetOptions
		fail    error
		want    []string
		wantErr string
	}{
		{name: "default mode", opts: domain.BackgroundSetOptions{Path: path}, want: img("crop")},
		{name: "fill", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeFill}, want: img("crop")},
		{name: "fit", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeFit}, want: img("fit")},
		{name: "stretch", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeStretch}, want: img("stretch")},
		{name: "center", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeCenter}, want: img("no")},
		{name: "tile", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeTile}, wantErr: "does not support tile"},
		{name: "span", opts: domain.BackgroundSetOptions{Path: path, Mode: domain.BackgroundModeSpan}, wantErr: "does not support span"},
		{
			name: "fill color and output", opts: domain.BackgroundSetOptions{Path: path, Color: "#112233", Output: "DP-1"},
			want: append(img("crop"), "--fill-color", "112233", "--outputs", "DP-1"),
		},
		{name: "solid color", opts: domain.BackgroundSetOptions{Color: "#112233"}, want: []string{"clear", "112233"}},
		{name: "solid color output", opts: domain.BackgroundSetOptions{Color: "#112233", Output: "HDMI-A-1"}, want: []string{"clear", "112233", "--outputs", "HDMI-A-1"}},
		{name: "unknown output", opts: domain.BackgroundSetOptions{Color: "#112233", Output: "DP-9"}, wantErr: "unknown output"},
		{name: "command failure", opts: domain.BackgroundSetOptions{Path: path}, fail: errors.New("boom"), wantErr: "boom"},
		{name: "nothing", wantErr: "specify an image"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner, b := newSwww(t, swwwQueryOutput, tt.fail)
			_, err := b.SetBackground(tt.opts)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := runner.calls[len(runner.calls)-1]; got.name != "swww" || !slices.Equal(got.args, tt.want) {
				t.Errorf("last call = %+v, want %v", got, tt.want)
			}
		})
	}
}

func TestSwwwGet(t *testing.T) {
	t.Parallel()
	both := []domain.BackgroundEntry{{Output: "DP-1", Path: `/tmp/my "wall" 100%.png`}, {Output: "HDMI-A-1", Color: "#1e1e2e"}}
	tests := []struct {
		name  string
		query string
		want  []domain.BackgroundEntry // nil means an error
	}{
		{"namespaced", swwwQueryOutput, both},
		{"old format", strings.ReplaceAll("\n"+swwwQueryOutput, "\n: ", "\n")[1:], both},
		{
			"outputs agree", "DP-1: 1x1, scale: 1, currently displaying: image: /a b.png\nDP-2: 1x1, scale: 1, currently displaying: image: /a b.png\n",
			[]domain.BackgroundEntry{{Path: "/a b.png"}},
		},
		{"unknown format", "garbage\n", nil},
		{"no outputs", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, b := newSwww(t, tt.query, nil)
			st, err := b.GetBackground()
			if (err != nil) != (tt.want == nil) {
				t.Fatalf("error = %v", err)
			}
			if !slices.Equal(st.Entries, tt.want) {
				t.Errorf("entries = %+v, want %+v", st.Entries, tt.want)
			}
		})
	}
}
