package dde_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/registry"
	"conf/internal/tools/dde"
)

type bus struct{ owned string }

func (b bus) Run(_ string, args ...string) (string, error) {
	if args[len(args)-1] == b.owned {
		return `{"type":"b","data":[true]}`, nil
	}
	return `{"type":"b","data":[false]}`, nil
}

func (bus) LookPath(name string) (string, error) {
	if name == "" {
		return "", errors.New("missing")
	}
	return name, nil
}

func TestFindAndProbe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, desktop, owned, want string
		kind                       registry.FailKind
	}{
		{name: "current names", desktop: "DDE", owned: "org.deepin.dde.Power1", want: "org.deepin.dde.Power1"},
		{name: "deepin 20", desktop: "Deepin", owned: "com.deepin.daemon.Power", want: "com.deepin.daemon.Power"},
		{name: "not running", desktop: "DDE", kind: registry.KindUnreachable},
		{name: "other desktop", desktop: "GNOME", owned: "org.deepin.dde.Power1", kind: registry.KindNotApplicable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := bus{owned: tt.owned}
			res := dde.Probe(r, func(string) string { return tt.desktop }, dde.Power)
			if res.OK != (tt.want != "") || res.Kind != tt.kind {
				t.Fatalf("Probe = %+v", res)
			}
			if tt.want != "" {
				ep, err := dde.Find(r, dde.Power)
				if err != nil || !strings.EqualFold(ep.Name, tt.want) {
					t.Errorf("Find = %q, %v", ep.Name, err)
				}
			}
		})
	}
}
