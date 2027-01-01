package xfconf

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeRunner struct {
	out   map[string]string
	err   map[string]error
	calls []string
}

func (f *fakeRunner) Run(_ string, args ...string) (string, error) {
	key := strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if err := f.err[key]; err != nil {
		return "", err
	}
	return f.out[key], nil
}

func (f *fakeRunner) LookPath(name string) (string, error) { return name, nil }

func TestRead(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	r := &fakeRunner{
		out: map[string]string{
			"-c ch -p /n":   "15\n",
			"-c ch -p /b":   "false\n",
			"-c ch -p /a":   "Wert ist ein Feld:\n\n0.5\n1.0\n",
			"-c ch -l":      "/n\n/b\n/a\n/broken\n",
			"-c ch -p /bad": "x\n",
		},
		err: map[string]error{"-c ch -p /unset": boom, "-c ch -p /broken": boom},
	}
	c := New(r)
	if n, err := c.Int("ch", "/n", 1); n != 15 || err != nil {
		t.Errorf("Int = %d, %v", n, err)
	}
	if b, err := c.Bool("ch", "/b", true); b || err != nil {
		t.Errorf("Bool = %v, %v", b, err)
	}
	if a, err := c.Array("ch", "/a"); !reflect.DeepEqual(a, []string{"0.5", "1.0"}) || err != nil {
		t.Errorf("Array = %q, %v", a, err)
	}
	if s, err := c.String("ch", "/unset", "def"); s != "def" || err != nil {
		t.Errorf("unset String = %q, %v", s, err)
	}
	if _, err := c.String("ch", "/broken", "def"); !errors.Is(err, boom) {
		t.Errorf("failing read of an existing property = %v, want %v", err, boom)
	}
	if _, err := c.Int("ch", "/bad", 0); err == nil {
		t.Error("Int accepted text")
	}
}

func TestSet(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	c := New(r)
	if err := errors.Join(
		c.SetString("ch", "/s", "-x"),
		c.SetUint("ch", "/u", 3),
		c.SetDoubles("ch", "/d", []float64{0.5, 1}),
	); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-c ch -p /s -n -t string --set=-x",
		"-c ch -p /u -n -t uint --set=3",
		"-c ch -p /d -n -a -t double --set=0.5 -t double --set=1",
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %q, want %q", r.calls, want)
	}
}
