package background_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/backends/background"
	"conf/internal/domain"
)

type cosmicBgRunner struct{}

func (cosmicBgRunner) Run(name string, _ ...string) (string, error) {
	if name != "cosmic-randr" {
		return "", errors.New("unexpected " + name)
	}
	return "output \"DP-1\" enabled=#true {\n  modes {\n  }\n}\noutput \"HDMI-A-1\" enabled=#true {\n}\n", nil
}
func (cosmicBgRunner) LookPath(name string) (string, error) { return name, nil }

func cosmicBgTest(t *testing.T) (domain.Background, string) {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_DIRS": t.TempDir(), "XDG_CURRENT_DESKTOP": "COSMIC"}
	f := background.CosmicFactoryWithEnv(cosmicBgRunner{}, func(k string) string { return env[k] })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	return b, filepath.Join(home, ".config/cosmic")
}

func cosmicBgFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCosmicBackground(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		opts    domain.BackgroundSetOptions
		want    []domain.BackgroundEntry
		wantErr bool
	}{
		{
			name: "image",
			opts: domain.BackgroundSetOptions{Path: `/tmp/a "b".png`},
			want: []domain.BackgroundEntry{{Path: `/tmp/a "b".png`, Mode: domain.BackgroundModeFill}},
		},
		{
			name: "fit with color",
			opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeFit, Color: "#102030"},
			want: []domain.BackgroundEntry{{Path: "/a.png", Mode: domain.BackgroundModeFit, Color: "#102030"}},
		},
		{
			name: "color",
			opts: domain.BackgroundSetOptions{Color: "#ff8000", Mode: domain.BackgroundModeFill},
			want: []domain.BackgroundEntry{{Color: "#ff8000"}},
		},
		{
			name: "one output",
			opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeStretch, Output: "DP-1"},
			want: []domain.BackgroundEntry{
				{Path: "/old.png", Mode: domain.BackgroundModeFill},
				{Output: "DP-1", Path: "/a.png", Mode: domain.BackgroundModeStretch},
			},
		},
		{name: "unknown output", opts: domain.BackgroundSetOptions{Path: "/a.png", Output: "DP-9"}, wantErr: true},
		{name: "tile", opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeTile}, wantErr: true},
		{name: "color with fill", opts: domain.BackgroundSetOptions{Path: "/a.png", Color: "#000000"}, wantErr: true},
		{name: "nothing", wantErr: true},
	}
	old := "(\n    output: \"all\",\n    source: Path(\"/old.png\"),\n    rotation_frequency: 7,\n    future: Some((1, 2)),\n    scaling_mode: Zoom,\n)"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, dir := cosmicBgTest(t)
			shared := filepath.Join(dir, "com.system76.CosmicBackground/v1")
			cosmicBgFile(t, filepath.Join(shared, "all"), old)
			_, err := b.SetBackground(tt.opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SetBackground error = %v", err)
			}
			if tt.wantErr {
				if entries, _ := os.ReadDir(shared); len(entries) != 1 {
					t.Error("rejected request wrote files")
				}
				return
			}
			st, err := b.GetBackground()
			if err != nil || !slices.Equal(st.Entries, tt.want) {
				t.Errorf("GetBackground = %+v, %v", st.Entries, err)
			}
			key := "all"
			if tt.opts.Output != "" {
				key = "output." + tt.opts.Output
			}
			data, _ := os.ReadFile(filepath.Join(shared, key))
			for _, keep := range []string{"rotation_frequency: 7,", "future: Some((1, 2)),"} {
				if !strings.Contains(string(data), keep) {
					t.Errorf("entry lost %q: %s", keep, data)
				}
			}
		})
	}
}

func TestCosmicBackgroundPerMode(t *testing.T) {
	t.Parallel()
	b, dir := cosmicBgTest(t)
	dark := filepath.Join(dir, "com.system76.CosmicBackground.Dark/v1")
	light := filepath.Join(dir, "com.system76.CosmicBackground.Light/v1")
	cosmicBgFile(t, filepath.Join(dark, "all"), `(output: "all", source: Path("/dark.png"))`)
	cosmicBgFile(t, filepath.Join(light, "all"), `(output: "all", source: Path("/light.png"))`)
	cosmicBgFile(t, filepath.Join(dir, "com.system76.CosmicTheme.Mode/v1/is_dark"), "false")

	st, err := b.GetBackground()
	if err != nil || len(st.Entries) != 1 || st.Entries[0].Path != "/light.png" {
		t.Fatalf("light mode = %+v, %v", st, err)
	}
	// A stale per-output entry must not come back with a later per-output write.
	cosmicBgFile(t, filepath.Join(dark, "backgrounds"), `["HDMI-A-1"]`)
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: "/new.png", Output: "DP-1"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dark, light} {
		list, _ := os.ReadFile(filepath.Join(d, "backgrounds"))
		same, _ := os.ReadFile(filepath.Join(d, "same-on-all"))
		entry, _ := os.ReadFile(filepath.Join(d, "output.DP-1"))
		if string(list) != `["DP-1"]` || string(same) != "false" || !strings.Contains(string(entry), `"/new.png"`) {
			t.Errorf("%s: %q %q %q", d, list, same, entry)
		}
	}
	cosmicBgFile(t, filepath.Join(light, "all"), "garbage")
	if _, err := b.GetBackground(); err == nil {
		t.Error("GetBackground accepted a broken entry")
	}
}
