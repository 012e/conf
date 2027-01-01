package personalization_test

import (
	"encoding/json"
	"strings"
	"testing"

	"conf/internal/cli/personalization"
	"conf/internal/domain"
	"conf/internal/registry"
)

type stubColorScheme struct {
	state domain.ColorSchemeState
}

func (s *stubColorScheme) GetColorScheme() (domain.ColorSchemeState, error) { return s.state, nil }
func (s *stubColorScheme) SetColorScheme(pref domain.ColorSchemePreference) (domain.ColorSchemeState, error) {
	s.state.Scheme = pref
	return s.state, nil
}

func TestColorSchemeCommands(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		args    []string
		json    bool
		want    domain.ColorSchemePreference
		wantOut string
		wantErr string
	}{
		{name: "get", args: []string{"get"}, want: "light", wantOut: "light\n"},
		{name: "set", args: []string{"set", "DARK"}, want: "dark", wantOut: "dark\n"},
		{name: "set json", args: []string{"set", "default"}, json: true, want: "default"},
		{name: "bad value skips detection", args: []string{"set", "blue", "--backend", "nope"}, want: "light", wantErr: "invalid argument: "},
		{name: "no value", args: []string{"set"}, want: "light", wantErr: "accepts 1 arg"},
		{name: "unknown backend", args: []string{"get", "--backend", "nope"}, want: "light", wantErr: "unknown backend"},
		{name: "complete values", args: []string{"__complete", "set", "d"}, want: "light", wantOut: "dark\ndefault\n:4\n"},
		{name: "complete backends", args: []string{"__complete", "get", "--backend", ""}, want: "light", wantOut: "stub-scheme\n:4\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := &stubColorScheme{state: domain.ColorSchemeState{Backend: "stub-scheme", Scheme: "light", Warnings: []string{"careful"}}}
			env, out, errOut := newTestEnv(nil, &stubBG{}, &stubCursor{})
			env.JSONOutput = tc.json
			env.ColorScheme = registry.New[domain.ColorScheme](domain.DomainColorScheme)
			env.ColorScheme.Register(registry.Factory[domain.ColorScheme]{
				Name:  "stub-scheme",
				Probe: func() registry.ProbeResult { return registry.OK("ready") },
				New:   func() (domain.ColorScheme, error) { return stub, nil },
			})

			cmd := personalization.New(env)
			args := append([]string{"color-scheme"}, tc.args...)
			if tc.args[0] == "__complete" {
				args = append([]string{"__complete", "color-scheme"}, tc.args[1:]...)
			}
			cmd.SetArgs(args)
			cmd.SetOut(out)
			cmd.SetErr(errOut)
			err := cmd.Execute()

			if stub.state.Scheme != tc.want {
				t.Errorf("scheme = %q, want %q", stub.state.Scheme, tc.want)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.json {
				var st domain.ColorSchemeState
				if err := json.Unmarshal(out.Bytes(), &st); err != nil {
					t.Fatal(err)
				}
				if st.Scheme != tc.want || len(st.Warnings) != 1 || errOut.Len() != 0 {
					t.Errorf("state = %+v, stderr = %q", st, errOut)
				}
				return
			}
			if out.String() != tc.wantOut {
				t.Errorf("stdout = %q, want %q", out, tc.wantOut)
			}
			if args[0] != "__complete" && !strings.Contains(errOut.String(), "careful") {
				t.Errorf("stderr = %q, want warning", errOut)
			}
		})
	}
}
