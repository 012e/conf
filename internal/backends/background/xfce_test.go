package background

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/tools/xfconf/xfconftest"
)

func TestXfceBackground(t *testing.T) {
	t.Parallel()
	env := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": "XFCE"}[k] }
	monitors := "Monitors: 2\n 0: +*eDP-1 1920/344x1080/194+0+0  eDP-1\n 1: +HDMI-1 1920/527x1080/296+1920+0  HDMI-1\n"
	newRunner := func() *xfconftest.Runner {
		return &xfconftest.Runner{Output: map[string]string{"xrandr --listmonitors": monitors}}
	}
	for _, tc := range []struct {
		name    string
		opts    domain.BackgroundSetOptions
		fail    string
		wantErr string
	}{
		{name: "image", opts: domain.BackgroundSetOptions{Path: "/p/a b.png", Mode: domain.BackgroundModeFit}},
		{name: "color", opts: domain.BackgroundSetOptions{Color: "#1e2e3f", Mode: domain.BackgroundModeFill}},
		{name: "one output", opts: domain.BackgroundSetOptions{Path: "/a.png", Color: "#000000", Output: "HDMI-1"}},
		{name: "span", opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeSpan}},
		{name: "span one output", opts: domain.BackgroundSetOptions{Path: "/a.png", Mode: domain.BackgroundModeSpan, Output: "eDP-1"}, wantErr: "spanned"},
		{name: "unknown output", opts: domain.BackgroundSetOptions{Path: "/a.png", Output: "DP-9"}, wantErr: "unknown output"},
		{name: "nothing", wantErr: "invalid argument"},
		{name: "write fails", opts: domain.BackgroundSetOptions{Path: "/a.png"}, fail: "xfconf-query -c xfce4-desktop -p /backdrop/screen0/monitoreDP-1/workspace0/last-image -n", wantErr: "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRunner()
			if tc.fail != "" {
				r.Fail = map[string]error{tc.fail: errors.New("boom")}
			}
			b, err := XfceFactoryWithEnv(r, env).New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := b.SetBackground(tc.opts)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || len(st.Entries) != 1 {
				t.Fatalf("SetBackground = %+v, %v", st, err)
			}
			got, err := b.GetBackground()
			if err != nil {
				t.Fatal(err)
			}
			last := got.Entries[len(got.Entries)-1]
			if last.Path != tc.opts.Path || last.Color != tc.opts.Color {
				t.Errorf("GetBackground = %+v, want %+v", got.Entries, tc.opts)
			}
		})
	}
}
