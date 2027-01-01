package busctl_test

import (
	"strings"
	"testing"

	"conf/internal/tools/busctl"
)

type recorder struct {
	last string
}

func (r *recorder) Run(name string, args ...string) (string, error) {
	r.last = name + " " + strings.Join(args, " ")
	return "", nil
}

func (r *recorder) LookPath(name string) (string, error) { return name, nil }

func TestObject(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	o := busctl.System(r, "svc", "/p", "if.ace")

	check := func(want string) {
		t.Helper()
		if r.last != want {
			t.Errorf("ran %q, want %q", r.last, want)
		}
	}
	if err := o.Call("Do", "s", "x"); err != nil {
		t.Fatal(err)
	}
	check("busctl call svc /p if.ace Do s x")
	if err := o.Call("Move", "nn", "-1", "0"); err != nil {
		t.Fatal(err)
	}
	check("busctl -- call svc /p if.ace Move nn -1 0")
	if _, err := o.Properties("A", "B"); err != nil {
		t.Fatal(err)
	}
	check("busctl get-property svc /p if.ace A B")
}
