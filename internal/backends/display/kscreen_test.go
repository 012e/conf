package display

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conf/internal/domain"
)

const kscreenFixture = `kscreen.xcb.helper: some warning {ignored}
{
  "features": 11,
  "outputs": [
    {"name": "eDP-1", "connected": true, "enabled": true, "currentModeId": "1", "preferredModes": ["1"], "priority": 2,
     "modes": [{"id": "1", "refreshRate": 60.0010, "size": {"width": 1920, "height": 1080}}],
     "pos": {"x": 0, "y": 0}, "rotation": 1, "scale": 1.25, "sizeMM": {"width": 344, "height": 193}},
    {"name": "DP-1", "connected": true, "enabled": true, "currentModeId": "3", "preferredModes": ["2"], "priority": 1,
     "modes": [{"id": "2", "refreshRate": 59.95, "size": {"width": 2560, "height": 1440}},
               {"id": "3", "refreshRate": 143.998, "size": {"width": 2560, "height": 1440}}],
     "pos": {"x": 1536, "y": 0}, "rotation": 8, "scale": 1, "sizeMM": {"width": 597, "height": 336}},
    {"name": "HDMI-1", "connected": false, "enabled": false, "currentModeId": "", "modes": [], "rotation": 1, "scale": 1}
  ]
}`

func TestParseKscreen(t *testing.T) {
	t.Parallel()
	for _, out := range []string{"", "qt: no display\n", "{broken"} {
		if _, err := parseKscreen(out); err == nil {
			t.Errorf("parseKscreen(%q) succeeded", out)
		}
	}
}

func TestKscreenLayout(t *testing.T) {
	t.Parallel()
	for _, wayland := range []bool{true, false} {
		d := kscreenDriver{r: &toolRunner{json: kscreenFixture}, wayland: wayland, drmDir: t.TempDir()}
		st, err := d.query()
		if err != nil {
			t.Fatal(err)
		}
		scale := 0.0
		if wayland {
			scale = 1.25
		}
		want := domain.DisplayScreen{Name: "eDP-1", Enabled: true, Width: 1920, Height: 1080, Refresh: "60.00", Rotate: "normal", Scale: scale}
		screens := st.screens()
		if len(screens) != 2 || screens[0] != want {
			t.Fatalf("wayland=%v screens = %+v", wayland, screens)
		}
		if !screens[1].Primary || screens[1].Rotate != "right" || screens[1].X != 1536 {
			t.Fatalf("DP-1 = %+v", screens[1])
		}
		if !slices.Equal(st.disconnected, []string{"HDMI-1"}) {
			t.Fatalf("disconnected = %v", st.disconnected)
		}
	}
}

func TestKscreenApply(t *testing.T) {
	t.Parallel()
	applied := strings.NewReplacer(
		`"priority": 2`, `"priority": 1`, `"priority": 1,`, `"priority": 2,`, `"rotation": 8`, `"rotation": 2`,
	).Replace(kscreenFixture)
	tests := []struct {
		name     string
		after    string
		writeOut string
		writeErr error
		wantErr  string
	}{
		{name: "applied", after: applied},
		{name: "silently ignored", wantErr: "did not apply"},
		{name: "reported failure", writeOut: "applying config failed! bad mode\n", wantErr: "bad mode"},
		{name: "exit status", writeErr: errors.New("exit status 9"), wantErr: "exit status 9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &toolRunner{json: kscreenFixture, after: tc.after, writeOut: tc.writeOut, writeErr: tc.writeErr}
			b := &layoutBackend{
				driver:    kscreenDriver{r: r, wayland: true, drmDir: t.TempDir()},
				lidClosed: func(string) bool { return false },
			}
			screens, err := b.GetLayout(false)
			if err != nil {
				t.Fatal(err)
			}
			screens[0].Primary, screens[1].Primary, screens[1].Rotate = true, false, "left"
			err = b.ApplyLayout(screens, false)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("ApplyLayout = %v, want %q", err, tc.wantErr)
			}
			want := "output.eDP-1.enable output.eDP-1.mode.1 output.eDP-1.position.0,0 output.eDP-1.rotation.none output.eDP-1.scale.1.25 " +
				"output.DP-1.enable output.DP-1.mode.3 output.DP-1.position.1536,0 output.DP-1.rotation.left output.DP-1.scale.1 " +
				"output.eDP-1.priority.1 output.DP-1.priority.2"
			if got := strings.Join(r.writes[0], " "); got != want {
				t.Fatalf("args = %s\nwant %s", got, want)
			}
		})
	}
}

func TestKscreenIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	port := filepath.Join(dir, "card1-HDMI-A-1")
	if err := os.MkdirAll(port, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(port, "edid"), []byte("edid bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := kscreenDriver{drmDir: dir}
	if id := d.identity(kscreenOutput{Name: "HDMI-1"}); id.EDID == "" {
		t.Fatalf("EDID not found: %+v", id)
	}
	if id := d.identity(kscreenOutput{Name: "DP-1", SizeMM: kscreenSize{600, 340}}); id != (monitorID{Model: "600x340mm"}) {
		t.Fatalf("fallback identity = %+v", id)
	}
}

// libkscreen before 5.27 reports and takes a primary flag instead of priorities.
func TestKscreenPrimaryFlag(t *testing.T) {
	t.Parallel()
	old := strings.NewReplacer(`"priority": 2`, `"primary": false`, `"priority": 1,`, `"primary": true,`).Replace(kscreenFixture)
	after := strings.NewReplacer(`"primary": false`, `"primary": true`, `"primary": true`, `"primary": false`).Replace(old)
	r := &toolRunner{json: old, after: after}
	d := kscreenDriver{r: r, wayland: true, drmDir: t.TempDir()}
	b := &layoutBackend{driver: d, lidClosed: func(string) bool { return false }}
	screens, err := b.GetLayout(false)
	if err != nil {
		t.Fatal(err)
	}
	if screens[0].Primary || !screens[1].Primary {
		t.Fatalf("screens = %+v", screens)
	}
	screens[0].Primary, screens[1].Primary = true, false
	if err := b.ApplyLayout(screens, false); err != nil {
		t.Fatal(err)
	}
	args := r.writes[0]
	if !slices.Contains(args, "output.eDP-1.primary") || slices.ContainsFunc(args, func(a string) bool {
		return strings.Contains(a, ".priority.") || a == "output.DP-1.primary"
	}) {
		t.Errorf("args = %q", args)
	}
}

func TestKscreenProbe(t *testing.T) {
	t.Parallel()
	env := map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "KDE_SESSION_VERSION": "6"}
	getenv := func(k string) string { return env[k] }
	if res := KscreenFactoryWithEnv(&toolRunner{}, getenv).Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	if res := KscreenFactoryWithEnv(&toolRunner{}, func(string) string { return "" }).Probe(); res.OK {
		t.Fatalf("Probe outside KDE = %+v", res)
	}
}
