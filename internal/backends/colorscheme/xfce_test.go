package colorscheme

import (
	"errors"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
)

// xfceSchemeRunner keeps gsettings keys and answers that Xfce uses a light theme.
type xfceSchemeRunner struct {
	execx.Runner
	values map[string]string
	err    error
}

func (r *xfceSchemeRunner) LookPath(name string) (string, error) {
	if name == "busctl" {
		return "", errors.New("not found")
	}
	return "/usr/bin/" + name, nil
}

func (r *xfceSchemeRunner) Run(name string, args ...string) (string, error) {
	if name == "xfconf-query" {
		if strings.Contains(strings.Join(args, " "), "-l") {
			return "/Net/ThemeName\n", nil
		}
		return "Adwaita\n", nil
	}
	switch args[0] {
	case "list-schemas":
		return gnomeInterfaceSchema + "\norg.x.apps.portal\n", nil
	case "list-keys":
		return colorSchemeKey + "\n", nil
	case "set":
		if r.err != nil {
			return "", r.err
		}
		r.values[args[1]] = args[3]
		return "", nil
	}
	return "'" + r.values[args[1]] + "'\n", nil
}

func TestXfceAndLxdeColorScheme(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		desk     string
		wantXapp string
		warning  bool
	}{
		{desk: "XFCE", wantXapp: "prefer-dark", warning: true},
		{desk: "LXDE"},
	} {
		t.Run(tc.desk, func(t *testing.T) {
			t.Parallel()
			r := &xfceSchemeRunner{values: map[string]string{gnomeInterfaceSchema: "default"}}
			getenv := func(k string) string { return map[string]string{"XDG_CURRENT_DESKTOP": tc.desk}[k] }
			factory := XfceFactoryWithEnv(r, getenv, func(time.Duration) {})
			if tc.desk == "LXDE" {
				factory = LxdeFactoryWithEnv(r, getenv, func(time.Duration) {})
			}
			if res := factory.Probe(); !res.OK {
				t.Fatalf("Probe = %+v", res)
			}
			b, err := factory.New()
			if err != nil {
				t.Fatal(err)
			}
			st, err := b.SetColorScheme(domain.ColorSchemeDark)
			if err != nil || st.Scheme != domain.ColorSchemeDark || r.values["org.x.apps.portal"] != tc.wantXapp {
				t.Fatalf("SetColorScheme = %+v, %v; values %v", st, err, r.values)
			}
			if got := strings.Contains(strings.Join(st.Warnings, "\n"), "theme"); got != tc.warning {
				t.Errorf("warnings = %q", st.Warnings)
			}
			if _, err := b.SetColorScheme("purple"); err == nil {
				t.Error("unknown scheme accepted")
			}
			r.err = errors.New("boom")
			if _, err := b.SetColorScheme(domain.ColorSchemeLight); err == nil {
				t.Error("write failure ignored")
			}
		})
	}
}
