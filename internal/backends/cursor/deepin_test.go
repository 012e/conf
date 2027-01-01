package cursor_test

import (
	"testing"
	"time"

	"conf/internal/backends/cursor"
	"conf/internal/domain"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepin(t *testing.T) {
	t.Parallel()
	bus := &ddetest.Bus{Props: map[string]any{"CursorTheme": "bloom", "CursorSize": 24}}
	bus.OnCall = func(_, _ string, args []string) (any, error) {
		if args[2] != "missing" {
			bus.Props["CursorTheme"] = args[2]
			bus.Props["CursorSize"] = 32 // the nearest size of the new theme
		}
		return nil, nil
	}
	f := cursor.DeepinFactoryWithEnv(bus, func(string) string { return "DDE" }, func() (string, error) { return t.TempDir(), nil }, func(time.Duration) {})
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.SetCursor(domain.CursorSetOptions{Theme: "x", DryRun: true}); err != nil || st.Theme != "x" || len(bus.Calls) != 0 {
		t.Fatalf("dry run = %+v, %v", st, err)
	}
	if st, err := b.SetCursor(domain.CursorSetOptions{Theme: "Adwaita", Size: 48}); err != nil || st.Theme != "Adwaita" || st.Size != 48 {
		t.Fatalf("theme and size = %+v, %v", st, err)
	}
	if st, err := b.SetCursor(domain.CursorSetOptions{Theme: "bloom"}); err != nil || st.Size != 32 {
		t.Fatalf("theme only = %+v, %v", st, err)
	}
	for _, opts := range []domain.CursorSetOptions{{Theme: "missing"}, {Size: 9999}} {
		if _, err := b.SetCursor(opts); err == nil {
			t.Errorf("SetCursor(%+v) succeeded", opts)
		}
	}
}
