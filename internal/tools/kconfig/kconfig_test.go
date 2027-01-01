package kconfig_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"conf/internal/tools/kconfig"
)

type recorder struct {
	out  string
	last string

	all     []string
	missing string
}

func (r *recorder) Run(name string, args ...string) (string, error) {
	r.last = name + " " + strings.Join(args, " ")
	r.all = append(r.all, r.last)
	return r.out, nil
}

func (r *recorder) LookPath(name string) (string, error) {
	if name == r.missing {
		return "", errors.New("not found")
	}
	return name, nil
}

func TestCommands(t *testing.T) {
	t.Parallel()
	r := &recorder{out: "7\n", missing: "busctl"}
	g := kconfig.Open(r, "rc").Group("A", "B")
	watched := kconfig.Open(r, "rc").WithNotify().Group("A")

	for _, tc := range []struct {
		run  func() error
		want string
	}{
		{func() error { _, err := g.Int("k", 3); return err }, "kreadconfig6 --file rc --group A --group B --key k --default 3"},
		{func() error { return g.SetInt("k", 3) }, "kwriteconfig6 --file rc --group A --group B --key k --type int 3"},
		{func() error { return g.SetInt("k", -3) }, "kwriteconfig6 --file rc --group A --group B --key k --type int -- -3"},
		{func() error { return watched.SetBool("k", true) }, "kwriteconfig6 --file rc --group A --key k --type bool --notify true"},
		{func() error { return watched.Delete("k") }, "kwriteconfig6 --file rc --group A --key k --delete --notify"},
	} {
		if err := tc.run(); err != nil {
			t.Fatal(err)
		}
		if r.last != tc.want {
			t.Errorf("ran %q\nwant %q", r.last, tc.want)
		}
	}
}

// kwriteconfig6 --notify sometimes exits before its signal is sent.
func TestPlasma6AnnouncesWithBusctl(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if err := kconfig.Open(r, "rc").WithNotify().Group("A").SetBool("k", true); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"kwriteconfig6 --file rc --group A --key k --type bool true",
		"busctl --user emit /rc org.kde.kconfig.notify ConfigChanged a{saay} 1 A 1 1 107",
	}
	if !slices.Equal(r.all, want) {
		t.Errorf("ran %q\nwant %q", r.all, want)
	}
}

func TestPlasma5(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	g := kconfig.Open(r, "rc").ForPlasma(5).WithNotify().Group("A", "B")
	const write = "kwriteconfig5 --file rc --group A --group B --key k "
	const signal = "busctl --user emit /rc org.kde.kconfig.notify ConfigChanged a{saay} 1 A\x1dB 1 1 107"
	for _, tc := range []struct {
		run  func() error
		want []string
	}{
		{func() error { _, err := g.String("k", "d"); return err }, []string{"kreadconfig5 --file rc --group A --group B --key k --default d"}},
		{func() error { return g.SetBool("k", true) }, []string{write + "--type bool true", signal}},
		{func() error { return g.Delete("k") }, []string{write + "--delete", signal}},
	} {
		r.all = nil
		if err := tc.run(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.all, tc.want) {
			t.Errorf("ran %q\nwant %q", r.all, tc.want)
		}
	}
	for plasma, missing := range map[int]string{5: "kwriteconfig5", 6: "kwriteconfig6"} {
		if res := kconfig.Probe(&recorder{missing: missing}, plasma); res.OK {
			t.Errorf("Probe(%d) passed without %s", plasma, missing)
		}
	}
}

func TestBool(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{"true": true, "On": true, "false": false, "no": false} {
		if got, err := kconfig.Open(&recorder{out: raw}, "rc").Group("A").Bool("k", !want); err != nil || got != want {
			t.Errorf("Bool(%q) = %v, %v", raw, got, err)
		}
	}
	if _, err := kconfig.Open(&recorder{out: "maybe"}, "rc").Group("A").Bool("k", false); err == nil {
		t.Error("Bool accepted an invalid value")
	}
}
