package busctl_test

import (
	"strings"
	"testing"

	"conf/internal/tools/busctl"
)

type recorder struct {
	out  string
	last string
}

func (r *recorder) Run(name string, args ...string) (string, error) {
	r.last = name + " " + strings.Join(args, " ")
	return r.out, nil
}

func (r *recorder) LookPath(name string) (string, error) { return name, nil }

func TestObject(t *testing.T) {
	t.Parallel()
	r := &recorder{out: `{"type":"s","data":["hello"]}`}
	o := busctl.User(r, "svc", "/p", "if.ace")

	if err := o.Call("Do", "s", "x"); err != nil {
		t.Fatal(err)
	}
	if want := "busctl --user call svc /p if.ace Do s x"; r.last != want {
		t.Errorf("Call ran %q, want %q", r.last, want)
	}

	var got string
	if err := o.Query(&got, "Get"); err != nil || got != "hello" {
		t.Errorf("Query = %q, %v", got, err)
	}
	if want := "busctl --user --json=short call svc /p if.ace Get"; r.last != want {
		t.Errorf("Query ran %q, want %q", r.last, want)
	}

	r.out = `{"type":"b","data":[true]}`
	if owned, err := busctl.HasOwner(r, "svc"); err != nil || !owned {
		t.Errorf("HasOwner = %v, %v", owned, err)
	}

	if err := busctl.EmitUser(r, "/p", "if.ace", "Sig", "i", "1"); err != nil {
		t.Fatal(err)
	}
	if want := "busctl --user emit /p if.ace Sig i 1"; r.last != want {
		t.Errorf("EmitUser ran %q, want %q", r.last, want)
	}

	if _, err := busctl.System(r, "svc", "/p", "if.ace").Properties("A", "B"); err != nil {
		t.Fatal(err)
	}
	if want := "busctl get-property svc /p if.ace A B"; r.last != want {
		t.Errorf("Properties ran %q, want %q", r.last, want)
	}

	r.out = `{"type":"","data":[]}`
	if err := o.Query(&got, "Get"); err == nil {
		t.Error("Query accepted an empty reply")
	}
}

func TestProperty(t *testing.T) {
	t.Parallel()
	r := &recorder{out: `{"type":"i","data":600}`}
	o := busctl.User(r, "svc", "/p", "if.ace")

	var got int
	if err := o.Get(&got, "Delay"); err != nil || got != 600 {
		t.Errorf("Get = %d, %v", got, err)
	}
	if want := "busctl --user --json=short get-property svc /p if.ace Delay"; r.last != want {
		t.Errorf("Get ran %q, want %q", r.last, want)
	}
	if err := o.Set("Delay", "i", "60"); err != nil {
		t.Fatal(err)
	}
	if want := "busctl --user set-property svc /p if.ace Delay i 60"; r.last != want {
		t.Errorf("Set ran %q, want %q", r.last, want)
	}
	if err := o.Call("Move", "nn", "-1", "0"); err != nil {
		t.Fatal(err)
	}
	if want := "busctl --user -- call svc /p if.ace Move nn -1 0"; r.last != want {
		t.Errorf("Call ran %q, want %q", r.last, want)
	}
}
