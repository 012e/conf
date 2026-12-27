package net_test

import (
	"errors"
	"strings"
	"testing"

	"conf/internal/backends/net"
)

type fakeRunner struct {
	bins  map[string]bool
	runFn func(name string, args ...string) (string, error)
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	if f.runFn == nil {
		return "", errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}
	return f.runFn(name, args...)
}

func TestNmcliProbe(t *testing.T) {
	t.Run("missing binary", func(t *testing.T) {
		if res := net.NmcliFactory(&fakeRunner{}).Probe(); res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		f := net.NmcliFactory(&fakeRunner{
			bins: map[string]bool{"nmcli": true},
			runFn: func(name string, args ...string) (string, error) {
				return "", errors.New("NetworkManager not running")
			},
		})
		if res := f.Probe(); res.OK {
			t.Fatalf("expected Probe failure, got %+v", res)
		}
	})

	t.Run("available", func(t *testing.T) {
		f := net.NmcliFactory(&fakeRunner{
			bins: map[string]bool{"nmcli": true},
			runFn: func(name string, args ...string) (string, error) {
				return "connected\n", nil
			},
		})
		if res := f.Probe(); !res.OK {
			t.Fatalf("expected Probe OK, got %+v", res)
		}
	})
}

func TestNmcliStatus(t *testing.T) {
	t.Run("multiple connections and blank lines", func(t *testing.T) {
		r := &fakeRunner{
			bins: map[string]bool{"nmcli": true},
			runFn: func(name string, args ...string) (string, error) {
				return "\nHomeWiFi:802-11-wireless:wlan0\n\nWired connection 1:802-3-ethernet:eth0\n   \nmalformed\n", nil
			},
		}
		b, err := net.NmcliFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		st, err := b.Status()
		if err != nil {
			t.Fatalf("Status(): %v", err)
		}
		if st.Backend != "nmcli" {
			t.Fatalf("unexpected backend: %+v", st)
		}
		if len(st.Active) != 2 {
			t.Fatalf("expected 2 connections, got %d: %+v", len(st.Active), st.Active)
		}
		if st.Active[0].Name != "HomeWiFi" || st.Active[0].Type != "802-11-wireless" || st.Active[0].Device != "wlan0" {
			t.Fatalf("unexpected connection[0]: %+v", st.Active[0])
		}
		if st.Active[1].Name != "Wired connection 1" || st.Active[1].Type != "802-3-ethernet" || st.Active[1].Device != "eth0" {
			t.Fatalf("unexpected connection[1]: %+v", st.Active[1])
		}
	})

	t.Run("error", func(t *testing.T) {
		r := &fakeRunner{
			bins: map[string]bool{"nmcli": true},
			runFn: func(name string, args ...string) (string, error) {
				return "", errors.New("nmcli failed")
			},
		}
		b, err := net.NmcliFactory(r).New()
		if err != nil {
			t.Fatalf("New(): %v", err)
		}
		if _, err := b.Status(); err == nil {
			t.Fatalf("expected error from Status()")
		}
	})
}
