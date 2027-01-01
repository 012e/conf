package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/pkghint"
	"conf/internal/registry"
)

func debianResolver() pkghint.Resolver { return pkghint.FromOSRelease("ID=debian\n") }

func missing(tool string) registry.BackendFailure {
	return registry.BackendFailure{Name: tool, Kind: registry.KindMissing, Tool: tool}
}

func unreachable(tool string) registry.BackendFailure {
	return registry.BackendFailure{Name: tool, Kind: registry.KindUnreachable, Tool: tool}
}

func TestInstallHints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		resolver pkghint.Resolver
		failures []registry.BackendFailure
		want     []string
	}{
		{"missing", debianResolver(), []registry.BackendFailure{missing("wpctl")}, []string{"Install package: wireplumber"}},
		{
			"several missing keep order", debianResolver(),
			[]registry.BackendFailure{missing("wpctl"), missing("pactl")},
			[]string{"Install one of these packages: wireplumber, pulseaudio-utils"},
		},
		{"unreachable", debianResolver(), []registry.BackendFailure{unreachable("iwd")}, []string{"Check that this is installed and running: iwd"}},
		{
			"several unreachable", debianResolver(),
			[]registry.BackendFailure{unreachable("NetworkManager"), unreachable("iwd")},
			[]string{"Check that one of these is installed and running: network-manager, iwd"},
		},
		{
			"mixed", debianResolver(),
			[]registry.BackendFailure{unreachable("upower"), missing("wpctl")},
			[]string{"Install package: wireplumber", "Check that this is installed and running: upower"},
		},
		{
			"dedupe", debianResolver(),
			[]registry.BackendFailure{unreachable("bluetoothd"), missing("bluetoothctl"), missing("bluetoothctl"), unreachable("iwd"), unreachable("iwd")},
			[]string{"Install package: bluez", "Check that this is installed and running: iwd"},
		},
		{
			"no hints", debianResolver(),
			[]registry.BackendFailure{
				{Name: "a", Kind: registry.KindNotApplicable, Reason: "wayland"},
				{Name: "b", Kind: registry.KindUnavailable, Tool: "amixer"},
				{Name: "c", Kind: registry.KindMissing},
			},
			nil,
		},
		{"unknown distro", pkghint.Resolver{}, []registry.BackendFailure{missing("wpctl")}, []string{"Install tool: wpctl"}},
		{
			"unknown distro several", pkghint.Resolver{},
			[]registry.BackendFailure{missing("wpctl"), missing("pactl")},
			[]string{"Install one of these tools: wpctl, pactl"},
		},
		{
			"partly resolved", debianResolver(),
			[]registry.BackendFailure{missing("mystery"), missing("amixer")},
			[]string{"Install one of these packages: mystery, alsa-utils"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := installHints(tt.failures, tt.resolver); !slices.Equal(got, tt.want) {
				t.Fatalf("installHints = %q, want %q", got, tt.want)
			}
		})
	}
}

func powerFactory(name string, priority int, res registry.ProbeResult) registry.Factory[domain.Power] {
	return registry.Factory[domain.Power]{
		Name:     name,
		Priority: priority,
		Probe:    func() registry.ProbeResult { return res },
		New:      func() (domain.Power, error) { return nil, nil },
	}
}

// hintApp builds an App with only a fake power registry and a Debian resolver.
func hintApp(out, errBuf *bytes.Buffer, factories ...registry.Factory[domain.Power]) *App {
	cfg := config.Default()
	cfg.Audit.Enabled = false
	reg := registry.New[domain.Power](domain.DomainPower)
	for _, f := range factories {
		reg.Register(f)
	}
	return &App{
		Env:            &cli.Env{Config: cfg, Stdout: out, Stderr: errBuf, Power: reg},
		DetectPackages: debianResolver,
	}
}

func TestExecuteNoBackendOutput(t *testing.T) {
	t.Parallel()
	const footer = "Run 'conf doctor -v' for details.\n"
	tests := []struct {
		name string
		args []string
		res  registry.ProbeResult
		want string
	}{
		{
			"auto", []string{"power", "profile", "get"}, registry.Missing("wpctl"),
			"conf: power: no available backend\n  - wpctl: wpctl not found in PATH\nInstall package: wireplumber\n" + footer,
		},
		{
			"json", []string{"--json", "power", "profile", "get"}, registry.Missing("wpctl"),
			"conf: power: no available backend\n  - wpctl: wpctl not found in PATH\nInstall package: wireplumber\n" + footer,
		},
		{
			"override", []string{"power", "profile", "--backend", "wpctl", "get"}, registry.Missing("wpctl"),
			"conf: power: backend \"wpctl\" is unavailable: wpctl not found in PATH\nInstall package: wireplumber\n" + footer,
		},
		{
			"no hint", []string{"power", "profile", "get"}, registry.NotApplicable("wrong session"),
			"conf: power: no available backend\n  - wpctl: wrong session\n" + footer,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out, errBuf bytes.Buffer
			a := hintApp(&out, &errBuf, powerFactory("wpctl", 1, tt.res))
			if code := a.Execute(append([]string{"--color=never"}, tt.args...)); code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want empty", out.String())
			}
			if errBuf.String() != tt.want {
				t.Errorf("stderr = %q, want %q", errBuf.String(), tt.want)
			}
		})
	}
}

func TestPrintErrorKeepsWrappedText(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	a := hintApp(&out, &errBuf)
	a.NoColor = true
	a.printError(fmt.Errorf("apply profile: %w", &registry.NoBackendError{
		Domain:   "power",
		Failures: []registry.BackendFailure{missing("wpctl")},
	}))
	want := "conf: apply profile: power: no available backend (wpctl: )\nInstall package: wireplumber\nRun 'conf doctor -v' for details.\n"
	if errBuf.String() != want {
		t.Errorf("stderr = %q, want %q", errBuf.String(), want)
	}
}

func TestDoctorStatusesAndHints(t *testing.T) {
	t.Parallel()
	factories := []registry.Factory[domain.Power]{
		powerFactory("gone", 4, registry.Missing("wpctl")),
		powerFactory("down", 3, registry.Unreachable("iwd", "no answer")),
		powerFactory("wrong", 2, registry.NotApplicable("wrong session")),
		powerFactory("broken", 1, registry.Fail("broken")),
	}
	run := func(t *testing.T, fs []registry.Factory[domain.Power], args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		a := hintApp(&out, &errBuf, fs...)
		if code := a.Execute(append([]string{"--color=never"}, args...)); code != 0 {
			t.Fatalf("exit code = %d: %s", code, errBuf.String())
		}
		return out.String()
	}

	t.Run("summary", func(t *testing.T) {
		t.Parallel()
		got := run(t, append(slices.Clone(factories), notifyFactory("good", 0, registry.OK("ready"))), "doctor")
		if !strings.Contains(got, "good") {
			t.Errorf("selected tool missing:\n%s", got)
		}
		for _, hidden := range []string{"config:", "PRI", "STATUS", "DETAILS", "gone", "down", "ready"} {
			if strings.Contains(got, hidden) {
				t.Errorf("summary contains %q:\n%s", hidden, got)
			}
		}

		got = run(t, factories, "doctor")
		for _, want := range []string{"none", "notify: install package: dunst\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("summary without a tool missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("verbose", func(t *testing.T) {
		t.Parallel()
		got := run(t, factories, "doctor", "-v")
		for _, want := range []string{
			"missing", "unreachable", "n/a", "unavailable",
			"power: install package: wireplumber\n",
			"power: check that this is installed and running: iwd\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "skip") {
			t.Errorf("output still says skip:\n%s", got)
		}
	})

	t.Run("other desktops share a line", func(t *testing.T) {
		t.Parallel()
		fs := append(slices.Clone(factories),
			powerFactory("kdeonly", 0, registry.OtherDesktop("not a KDE Plasma session")),
			powerFactory("xfceonly", 0, registry.OtherDesktop("not an Xfce session")))
		got := run(t, fs, "doctor", "-v")
		if !strings.Contains(got, "for other desktops: kdeonly, xfceonly") || strings.Contains(got, "not an Xfce session") {
			t.Errorf("rows not folded:\n%s", got)
		}
		if got = run(t, fs, "doctor", "-v", "--backend", "power=xfceonly"); !strings.Contains(got, "not an Xfce session") {
			t.Errorf("a requested backend must show its reason:\n%s", got)
		}
		if got = run(t, fs, "--json", "doctor"); !strings.Contains(got, "not an Xfce session") {
			t.Errorf("JSON must list every backend:\n%s", got)
		}
	})

	t.Run("override limits hints", func(t *testing.T) {
		t.Parallel()
		got := run(t, factories, "doctor", "-v", "--backend", "power=down")
		if strings.Contains(got, "install package") || !strings.Contains(got, "running: iwd\n") {
			t.Errorf("unexpected hints:\n%s", got)
		}
	})

	t.Run("working domain has no hints", func(t *testing.T) {
		t.Parallel()
		got := run(t, append(slices.Clone(factories), powerFactory("good", 0, registry.OK("ready"))), "doctor", "-v")
		if strings.Contains(got, "power: ") {
			t.Errorf("unexpected hints:\n%s", got)
		}
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		var payload struct {
			Domains []registry.DomainReport `json:"domains"`
		}
		got := run(t, factories, "--json", "doctor")
		if err := json.Unmarshal([]byte(got), &payload); err != nil {
			t.Fatalf("decode: %v\n%s", err, got)
		}
		var packages []string
		for _, br := range payload.Domains[0].Backends {
			packages = append(packages, br.Package)
		}
		if want := []string{"wireplumber", "iwd", "", ""}; !slices.Equal(packages, want) {
			t.Errorf("packages = %q, want %q", packages, want)
		}
	})
}
