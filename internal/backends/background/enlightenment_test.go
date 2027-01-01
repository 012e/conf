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
	"conf/internal/registry"
)

type enlightenmentBgRunner struct {
	added []string
	fail  bool
}

func (r *enlightenmentBgRunner) Run(name string, args ...string) (string, error) {
	switch {
	case r.fail:
		return "", errors.New("no such object")
	case name == "xrandr":
		return "Monitors: 2\n 0: +*DP-1\n 1: +HDMI-1\n", nil
	case args[len(args)-1] == "GetVirtualCount":
		return `{"type":"ii","data":[2,1]}`, nil
	}
	if i := slices.Index(args, "Add"); i >= 0 {
		r.added = append(r.added, strings.Join(args[i+2:i+5], ","))
	}
	return "", nil
}
func (r *enlightenmentBgRunner) LookPath(name string) (string, error) { return name, nil }

func TestEnlightenment(t *testing.T) {
	t.Parallel()
	image := filepath.Join(t.TempDir(), "a.JPG")
	if err := os.WriteFile(image, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "Enlightenment", "DISPLAY": ":0", "XDG_STATE_HOME": t.TempDir()}
	r := &enlightenmentBgRunner{}
	f := background.EnlightenmentFactoryWithEnv(r, func(k string) string { return env[k] }, func() (string, error) { return t.TempDir(), nil })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.GetBackground(); err == nil {
		t.Error("Get before Set succeeded")
	}
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: image, Mode: domain.BackgroundModeFill}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"0,0,0", "0,1,0", "1,0,0", "1,1,0"}; !slices.Equal(r.added, want) {
		t.Errorf("added = %q", r.added)
	}
	if st, err := b.GetBackground(); err != nil || len(st.Entries) != 1 || st.Entries[0].Path != image {
		t.Errorf("Get = %+v, %v", st, err)
	}
	for _, opts := range []domain.BackgroundSetOptions{
		{Path: image, Output: "DP-1"},
		{Path: image, Color: "#000000"},
		{Path: image, Mode: domain.BackgroundModeFit},
		{Path: "a.png"},
		{Path: "/tmp/a.mp4"},
		{Path: "/does/not/exist.png"},
		{},
	} {
		if _, err := b.SetBackground(opts); err == nil {
			t.Errorf("SetBackground(%+v) succeeded", opts)
		}
	}
	r.fail = true
	if res := f.Probe(); res.Kind != registry.KindUnreachable {
		t.Errorf("Probe without msgbus = %+v", res)
	}
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: image}); err == nil {
		t.Error("Set ignored a failure")
	}
}
