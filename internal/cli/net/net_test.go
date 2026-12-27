package net_test

import (
	"bytes"
	"testing"

	"conf/internal/cli"
	"conf/internal/cli/net"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/registry"
)

type fakeNet struct{}

func (fakeNet) Status() (domain.NetStatus, error) {
	return domain.NetStatus{Backend: "fake"}, nil
}

func TestNetStatusRejectsArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	reg := registry.New[domain.Net]("net")
	reg.Register(registry.Factory[domain.Net]{
		Name: "fake",
		New:  func() (domain.Net, error) { return fakeNet{}, nil },
	})
	env := &cli.Env{
		Config:    config.Default(),
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
		Net:       reg,
	}

	cmd := net.New(env)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"status", "extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected net status to reject positional args")
	}
}
