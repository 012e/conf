package cli_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli"
)

func TestNewBoolSwitchCmd(t *testing.T) {
	var calls []string
	cmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "demo",
		Short:   "Toggle demo state",
		GetDesc: "Get demo state",
		OnDesc:  "Turn demo on",
		OffDesc: "Turn demo off",
		TogDesc: "Toggle demo",
		Get: func() error {
			calls = append(calls, "get")
			return nil
		},
		Set: func(mode string) error {
			calls = append(calls, mode)
			return nil
		},
	})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"get"}, want: "get"},
		{args: []string{"on"}, want: "on"},
		{args: []string{"off"}, want: "off"},
		{args: []string{"toggle"}, want: "toggle"},
	} {
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("args %v unexpected error: %v", tc.args, err)
		}
		if got := calls[len(calls)-1]; got != tc.want {
			t.Fatalf("args %v called %q, want %q", tc.args, got, tc.want)
		}
	}

	for _, sub := range []string{"get", "on", "off", "toggle"} {
		cmd.SetArgs([]string{sub, "extra"})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("subcommand %q accepted unexpected positional argument", sub)
		}
	}
}

func TestEnvOutputAndWarnings(t *testing.T) {
	var stdout, stderr bytes.Buffer
	env := &cli.Env{
		Stdout:    &stdout,
		Stderr:    &stderr,
		ColorMode: "never",
	}

	env.PrintWarnings([]string{"first warning"})
	if !strings.Contains(stderr.String(), "warning: first warning") {
		t.Fatalf("stderr = %q, want warning message", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	env.JSONOutput = true
	env.PrintWarnings([]string{"suppressed"})
	if stderr.Len() != 0 {
		t.Fatalf("expected no warnings in JSON mode, got stderr %q", stderr.String())
	}

	payload := map[string]int{"value": 42}
	if err := env.EmitJSON(payload); err != nil {
		t.Fatalf("EmitJSON error: %v", err)
	}
	var decoded map[string]int
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("EmitJSON produced invalid JSON %q: %v", stdout.String(), err)
	}
	if decoded["value"] != 42 {
		t.Fatalf("decoded value = %d, want 42", decoded["value"])
	}
}
