package background_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"conf/internal/backends/background"
	"conf/internal/domain"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepin(t *testing.T) {
	t.Parallel()
	image := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(image, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	shown := map[string]string{"DP-1": "file:///old.jpg", "HDMI-1": "file:///old.jpg"}
	bus := &ddetest.Bus{OnCall: func(_, method string, args []string) (any, error) {
		switch method {
		case "ListOutputNames":
			return []string{"DP-1", "HDMI-1"}, nil
		case "GetCurrentWorkspaceBackgroundForMonitor":
			return shown[args[1]], nil
		case "SetMonitorBackground":
			if filepath.Base(args[2]) == "a.png" {
				// The copy Deepin makes is named after the MD5 sum of "abc".
				shown[args[1]] = "file:///var/cache/900150983cd24fb0d6963f7d28e17f72.png"
			}
		}
		return nil, nil
	}}
	f := background.DeepinFactoryWithEnv(bus, func(string) string { return "DDE" }, func(time.Duration) {})
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.GetBackground(); err != nil || len(st.Entries) != 1 || st.Entries[0].Path != "/old.jpg" {
		t.Fatalf("Get = %+v, %v", st, err)
	}
	if _, err := b.SetBackground(domain.BackgroundSetOptions{Path: image, Output: "DP-1"}); err != nil {
		t.Fatal(err)
	}
	if st, err := b.GetBackground(); err != nil || len(st.Entries) != 2 {
		t.Fatalf("Get after one output = %+v, %v", st, err)
	}
	bad := filepath.Join(t.TempDir(), "b.png")
	if err := os.WriteFile(bad, []byte("rejected"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []domain.BackgroundSetOptions{
		{Path: bad},
		{Path: image, Output: "VGA-9"},
		{Path: image, Color: "#000000"},
		{Path: image, Mode: domain.BackgroundModeTile},
		{Path: "/does/not/exist"},
		{},
	} {
		if _, err := b.SetBackground(opts); err == nil {
			t.Errorf("SetBackground(%+v) succeeded", opts)
		}
	}
}
