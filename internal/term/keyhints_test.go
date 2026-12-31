package term_test

import (
	"io"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/colorprofile"

	"conf/internal/term"
)

func TestRenderKeyHints(t *testing.T) {
	t.Parallel()
	plain := term.Plain()
	zero := term.Palette{}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace", in: "   \t  ", want: ""},
		{
			name: "middle dot separator",
			in:   "j/k move · enter/tab focus · q quit",
			want: "j/k move • enter/tab focus • q quit",
		},
		{
			name: "bullet separator",
			in:   "j/k move • R refresh • q quit",
			want: "j/k move • R refresh • q quit",
		},
		{
			name: "double space separator and multi-word desc",
			in:   "tab section  s stop scan  o toggle power  0-999999",
			want: "tab section • s stop scan • o toggle power • 0-999999",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := term.RenderKeyHints(tc.in, plain); got != tc.want {
				t.Fatalf("plain: got %q, want %q", got, tc.want)
			}
			if got := term.RenderKeyHints(tc.in, zero); got != tc.want {
				t.Fatalf("zero palette: got %q, want %q", got, tc.want)
			}
		})
	}

	colorPal := term.NewPaletteWithProfile(io.Discard, colorprofile.TrueColor)
	got := term.RenderKeyHints("j/k move · s stop scan  0-999999", colorPal)
	wantColored := colorPal.Accent("j/k") + colorPal.Dim(" move") +
		colorPal.Dim(" • ") +
		colorPal.Accent("s") + colorPal.Dim(" stop scan") +
		colorPal.Dim(" • ") +
		colorPal.Accent("0-999999")
	if got != wantColored {
		t.Fatalf("colored mismatch:\ngot:  %q\nwant: %q", got, wantColored)
	}
	if stripped := ansi.Strip(got); stripped != "j/k move • s stop scan • 0-999999" {
		t.Fatalf("stripped mismatch: got %q", stripped)
	}
	if colorPal.Accent("j/k") == colorPal.Dim("j/k") {
		t.Fatal("expected Accent and Dim styles to be distinct in TrueColor")
	}
}
