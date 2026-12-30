package cli_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/term"
)

func TestNewBoolSwitchCmd(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestNonNilSliceEmitJSON(t *testing.T) {
	t.Parallel()
	var stdout bytes.Buffer
	env := &cli.Env{Stdout: &stdout}

	if err := env.EmitJSON(cli.NonNilSlice[string](nil)); err != nil {
		t.Fatalf("EmitJSON error: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Fatalf("EmitJSON(NonNilSlice[string](nil)) = %q, want %q", got, "[]")
	}

	in := []string{"a", "b"}
	if got := cli.NonNilSlice(in); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("NonNilSlice(%v) = %v, want original slice", in, got)
	}
}

type negArgsFixture struct {
	root        *cobra.Command
	stdout      *bytes.Buffer
	stderr      *bytes.Buffer
	jsonOut     bool
	colorMode   string
	configPath  string
	backend     string
	seenConfig  string
	seenColor   string
	gotArgs     []string
	ran         bool
	preRunRan   bool
	postRunRan  bool
	preRunError error
}

func newNegArgsFixture(argsValidator cobra.PositionalArgs) *negArgsFixture {
	f := &negArgsFixture{
		stdout:    &bytes.Buffer{},
		stderr:    &bytes.Buffer{},
		colorMode: "auto",
	}
	root := &cobra.Command{
		Use:           "conf",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			f.seenColor = f.colorMode
			f.seenConfig = f.configPath
			if err := term.ValidateColorMode(f.colorMode); err != nil {
				return err
			}
			return f.preRunError
		},
	}
	root.SetOut(f.stdout)
	root.SetErr(f.stderr)
	root.PersistentFlags().BoolVar(&f.jsonOut, "json", false, "Output JSON")
	root.PersistentFlags().StringVar(&f.colorMode, "color", "auto", "Color mode")
	root.PersistentFlags().StringVar(&f.configPath, "config", "", "Config file path")

	setCmd := &cobra.Command{
		Use:   "set <value>",
		Short: "Set a numeric value",
		Args:  argsValidator,
		PreRun: func(_ *cobra.Command, args []string) {
			f.preRunRan = true
			if len(args) > 0 && f.gotArgs == nil {
				f.gotArgs = append([]string(nil), args...)
			}
		},
		RunE: func(_ *cobra.Command, args []string) error {
			f.ran = true
			f.gotArgs = append([]string(nil), args...)
			return nil
		},
		PostRun: func(_ *cobra.Command, _ []string) {
			f.postRunRan = true
		},
	}
	cli.AddBackendFlag(root, &f.backend, "audio")
	cli.AllowNegativeArgs(setCmd)
	root.AddCommand(setCmd)
	f.root = root
	return f
}

func TestAllowNegativeArgs(t *testing.T) {
	t.Parallel()
	t.Run("basic negative values", func(t *testing.T) {
		t.Parallel()
		for _, val := range []string{"-5%", "-10", "-0.5", "-1", "-12.5%", "-0"} {
			f := newNegArgsFixture(cobra.ExactArgs(1))
			f.root.SetArgs([]string{"set", val})
			if err := f.root.Execute(); err != nil {
				t.Fatalf("set %s unexpected error: %v", val, err)
			}
			if !f.ran || !f.preRunRan || !f.postRunRan {
				t.Fatalf("set %s hooks ran: pre=%v run=%v post=%v, want all true", val, f.preRunRan, f.ran, f.postRunRan)
			}
			if len(f.gotArgs) != 1 || f.gotArgs[0] != val {
				t.Fatalf("set %s got args %v, want [%s]", val, f.gotArgs, val)
			}
		}
	})

	t.Run("flags before after and before subcommand", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			args    []string
			wantArg string
			wantJS  bool
			wantBE  string
		}{
			{name: "flag after neg", args: []string{"set", "-5%", "--json"}, wantArg: "-5%", wantJS: true},
			{name: "flag before subcmd", args: []string{"--json", "set", "-5%"}, wantArg: "-5%", wantJS: true},
			{name: "flag before neg", args: []string{"set", "--json", "-5%"}, wantArg: "-5%", wantJS: true},
			{name: "backend flag before neg", args: []string{"set", "--backend", "pactl", "-5%"}, wantArg: "-5%", wantBE: "pactl"},
			{name: "backend flag after neg", args: []string{"set", "-5%", "--backend", "pactl"}, wantArg: "-5%", wantBE: "pactl"},
			{name: "double dash before neg", args: []string{"set", "--", "-5%"}, wantArg: "-5%"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				f := newNegArgsFixture(cobra.ExactArgs(1))
				f.root.SetArgs(tc.args)
				if err := f.root.Execute(); err != nil {
					t.Fatalf("args %v unexpected error: %v", tc.args, err)
				}
				if !f.ran || len(f.gotArgs) != 1 || f.gotArgs[0] != tc.wantArg {
					t.Fatalf("args %v got args %v (ran=%v), want [%s]", tc.args, f.gotArgs, f.ran, tc.wantArg)
				}
				if f.jsonOut != tc.wantJS {
					t.Fatalf("args %v json=%v, want %v", tc.args, f.jsonOut, tc.wantJS)
				}
				if f.backend != tc.wantBE {
					t.Fatalf("args %v backend=%q, want %q", tc.args, f.backend, tc.wantBE)
				}
			})
		}
	})

	t.Run("help flags show help and skip RunE", func(t *testing.T) {
		t.Parallel()
		for _, helpFlag := range []string{"-h", "--help"} {
			f := newNegArgsFixture(cobra.ExactArgs(1))
			f.root.SetArgs([]string{"set", helpFlag})
			if err := f.root.Execute(); err != nil {
				t.Fatalf("set %s unexpected error: %v", helpFlag, err)
			}
			if f.ran {
				t.Fatalf("set %s should not execute RunE", helpFlag)
			}
			if !strings.Contains(f.stdout.String(), "Set a numeric value") {
				t.Fatalf("set %s stdout = %q, want help output", helpFlag, f.stdout.String())
			}
		}
	})

	t.Run("unknown shorthand flag still errors", func(t *testing.T) {
		t.Parallel()
		f := newNegArgsFixture(cobra.ExactArgs(1))
		f.root.SetArgs([]string{"set", "-x"})
		err := f.root.Execute()
		if err == nil || !strings.Contains(err.Error(), "unknown shorthand flag") {
			t.Fatalf("set -x error = %v, want unknown shorthand flag", err)
		}
		if f.ran {
			t.Fatalf("set -x should not execute RunE")
		}
	})

	t.Run("wrong arg count still fails Args validation", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{
			{"set"},
			{"set", "-5%", "-10%"},
			{"set", "--backend", "-5%"}, // -5% consumed as value of --backend
		} {
			f := newNegArgsFixture(cobra.ExactArgs(1))
			f.root.SetArgs(args)
			if err := f.root.Execute(); err == nil {
				t.Fatalf("args %v expected Args validation error, got nil", args)
			}
			if f.ran {
				t.Fatalf("args %v should not execute RunE", args)
			}
		}
	})

	t.Run("persistent flags parsed before PersistentPreRunE", func(t *testing.T) {
		t.Parallel()
		f := newNegArgsFixture(cobra.ExactArgs(1))
		f.root.SetArgs([]string{"set", "-5%", "--config", "/tmp/custom.toml", "--color", "never"})
		if err := f.root.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.seenConfig != "/tmp/custom.toml" {
			t.Fatalf("PersistentPreRunE saw config %q, want %q", f.seenConfig, "/tmp/custom.toml")
		}
		if f.seenColor != "never" {
			t.Fatalf("PersistentPreRunE saw color %q, want %q", f.seenColor, "never")
		}
		if !f.ran || len(f.gotArgs) != 1 || f.gotArgs[0] != "-5%" {
			t.Fatalf("got args %v (ran=%v), want [-5%%]", f.gotArgs, f.ran)
		}
	})

	t.Run("invalid color fails PersistentPreRunE validation", func(t *testing.T) {
		t.Parallel()
		f := newNegArgsFixture(cobra.ExactArgs(1))
		f.root.SetArgs([]string{"set", "-5%", "--color=invalid"})
		err := f.root.Execute()
		if err == nil {
			t.Fatalf("expected invalid color error, got nil")
		}
		if f.seenColor != "invalid" {
			t.Fatalf("PersistentPreRunE saw color %q, want %q", f.seenColor, "invalid")
		}
		if f.ran {
			t.Fatalf("RunE should not execute when color validation fails")
		}
	})
}
