package colorscheme_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"conf/internal/backends/colorscheme"
	"conf/internal/domain"
)

type enlightenmentTestRunner struct{ value string }

func (r *enlightenmentTestRunner) Run(name string, args ...string) (string, error) {
	switch {
	case name != "gsettings":
		return "", errors.New("no portal")
	case slices.Contains(args, "list-schemas"):
		return "org.gnome.desktop.interface\n", nil
	case slices.Contains(args, "list-keys"):
		return "color-scheme\n", nil
	case args[0] == "set":
		r.value = strings.Trim(args[len(args)-1], "'")
		return "", nil
	}
	return "'" + r.value + "'", nil
}
func (r *enlightenmentTestRunner) LookPath(name string) (string, error) { return name, nil }

func TestEnlightenment(t *testing.T) {
	t.Parallel()
	r := &enlightenmentTestRunner{value: "default"}
	current := "Enlightenment"
	f := colorscheme.EnlightenmentFactoryWithEnv(r, func(string) string { return current }, func(time.Duration) {})
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.SetColorScheme(domain.ColorSchemeDark)
	if err != nil || st.Scheme != domain.ColorSchemeDark || st.Backend != "enlightenment" {
		t.Fatalf("Set = %+v, %v", st, err)
	}
	current = "GNOME"
	if res := f.Probe(); res.OK {
		t.Error("Probe passed outside Enlightenment")
	}
}
