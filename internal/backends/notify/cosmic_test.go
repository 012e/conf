package notify_test

import (
	"testing"

	"conf/internal/backends/notify"
)

func TestCosmic(t *testing.T) {
	t.Parallel()
	env := map[string]string{"HOME": t.TempDir(), "XDG_DATA_DIRS": t.TempDir(), "XDG_CURRENT_DESKTOP": "COSMIC"}
	f := notify.CosmicFactory(func(k string) string { return env[k] })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.Status(); err != nil || st.Paused {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	for _, tt := range []struct {
		mode    string
		want    bool
		wantErr bool
	}{{mode: "on", want: true}, {mode: "toggle"}, {mode: "pause", want: true}, {mode: "resume"}, {mode: "maybe", wantErr: true}} {
		got, err := b.SetPaused(tt.mode)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("SetPaused(%q) = %v, %v", tt.mode, got, err)
		}
	}
	if b.CloseAll() == nil {
		t.Error("CloseAll succeeded")
	}
	if res := notify.CosmicFactory(func(string) string { return "" }).Probe(); res.OK {
		t.Error("Probe passed outside COSMIC")
	}
}
