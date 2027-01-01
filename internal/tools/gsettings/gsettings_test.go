package gsettings_test

import (
	"errors"
	"testing"

	"conf/internal/registry"
	"conf/internal/tools/gsettings"
)

type stub struct {
	out     string
	err     error
	missing bool
}

func (s stub) Run(string, ...string) (string, error) { return s.out, s.err }

func (s stub) LookPath(name string) (string, error) {
	if s.missing {
		return "", errors.New("not found")
	}
	return name, nil
}

func TestProbe(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		r    stub
		want registry.FailKind
	}{
		"ok":        {stub{out: "a.b\na.b.c\n"}, ""},
		"no schema": {stub{out: "a.b.c\n"}, registry.KindNotApplicable},
		"missing":   {stub{missing: true}, registry.KindMissing},
		"broken":    {stub{err: errors.New("boom")}, registry.KindUnavailable},
	} {
		if res := gsettings.New(tc.r).Probe("a.b"); res.OK != (tc.want == "") || res.Kind != tc.want {
			t.Errorf("%s: probe = %+v, want kind %q", name, res, tc.want)
		}
	}
}

func TestReadValues(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"'Adwaita'\n":  "Adwaita",
		`"it's"`:       "it's",
		`'a\\b \'"c"'`: `a\b '"c"`,
		"''":           "",
		"plain":        "plain",
	} {
		if got, err := gsettings.New(stub{out: raw}).String("s", "k"); err != nil || got != want {
			t.Errorf("String(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if n, err := gsettings.New(stub{out: "uint32 300\n"}).Int("s", "k"); err != nil || n != 300 {
		t.Errorf("Int = %d, %v", n, err)
	}
	if on, err := gsettings.New(stub{out: "true\n"}).Bool("s", "k"); err != nil || !on {
		t.Errorf("Bool = %v, %v", on, err)
	}
	if _, err := gsettings.New(stub{out: "\n"}).Int("s", "k"); err == nil {
		t.Error("Int accepted empty output")
	}
}
