package cursor_test

import (
	"os"
	"path/filepath"
	"testing"

	"conf/internal/backends/cursor"
	"conf/internal/domain"
	"conf/internal/registry"
)

func TestCosmic(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_DIRS": t.TempDir(), "XDG_CURRENT_DESKTOP": "COSMIC", "XCURSOR_THEME": "Pop"}
	f := cursor.CosmicFactoryWithEnv(func(k string) string { return env[k] }, func() (string, error) { return home, nil })
	if res := f.Probe(); res.Kind != registry.KindNotApplicable {
		t.Fatalf("Probe before 1.12 = %+v", res)
	}
	if err := os.MkdirAll(filepath.Join(home, ".config/cosmic/com.system76.CosmicBackground.Dark/v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.GetCursor()
	if err != nil || st.Theme != "Pop" || st.Size != 24 {
		t.Fatalf("GetCursor = %+v, %v", st, err)
	}
	file := filepath.Join(home, ".config/cosmic/com.system76.CosmicComp/v1/cursor_size")
	if st, err = b.SetCursor(domain.CursorSetOptions{Size: 48, DryRun: true}); err != nil || st.Size != 48 {
		t.Errorf("dry run = %+v, %v", st, err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("dry run wrote")
	}
	if st, err = b.SetCursor(domain.CursorSetOptions{Theme: "Pop", Size: 32}); err != nil || st.Size != 32 {
		t.Fatalf("SetCursor = %+v, %v", st, err)
	}
	if data, _ := os.ReadFile(file); string(data) != "Some(32)" {
		t.Errorf("file = %q", data)
	}
	for _, opts := range []domain.CursorSetOptions{{Theme: "Adwaita"}, {Size: 9999}} {
		if _, err := b.SetCursor(opts); err == nil {
			t.Errorf("SetCursor(%+v) succeeded", opts)
		}
	}
	if err := os.WriteFile(file, []byte("big"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.GetCursor(); err == nil {
		t.Error("GetCursor accepted a bad value")
	}
}
