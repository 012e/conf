//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/registry"
)

func TestPowerProfileLifecycleAndErrors(t *testing.T) {
	t.Parallel()
	_, base := isolatedConfigOpts(t)
	binDir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "power-profile")
	if err := os.WriteFile(stateFile, []byte("balanced\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeShim(t, binDir, "powerprofilesctl", `#!/bin/sh
state_file="${POWER_STATE_FILE:?}"
cur="balanced"
if [ -r "$state_file" ]; then
  IFS= read -r cur < "$state_file" || true
fi
case "${1:-}" in
  get)
    if [ "${POWER_FAIL_GET:-0}" = "1" ]; then
      printf 'power-profiles-daemon unavailable\n' >&2
      exit 1
    fi
    printf '%s\n' "$cur"
    ;;
  list)
    if [ "${POWER_FAIL_LIST:-0}" = "1" ]; then
      printf 'failed to list profiles\n' >&2
      exit 1
    fi
    for p in performance balanced power-saver; do
      if [ "$p" = "$cur" ]; then
        printf '* %s:\n' "$p"
      else
        printf '  %s:\n' "$p"
      fi
      printf '    CpuDriver: intel_pstate\n\n'
    done
    ;;
  set)
    target="${2:-}"
    case "$target" in
      performance|balanced|power-saver)
        printf '%s\n' "$target" > "$state_file"
        ;;
      *)
        printf 'invalid profile: %s\n' "$target" >&2
        exit 1
        ;;
    esac
    ;;
  *)
    printf 'unexpected command: %s\n' "${1:-}" >&2
    exit 1
    ;;
esac
`)

	env := append(append([]envOption(nil), base...),
		withPrependedPath(binDir),
		withEnv("POWER_STATE_FILE", stateFile),
	)

	// Doctor selects powerprofilesctl as ACTIVE.
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "power" {
			selected = dr.Selected
		}
	}
	if selected != "powerprofilesctl" {
		t.Fatalf("doctor power selected = %q, want powerprofilesctl", selected)
	}

	// List (JSON and text)
	profs := mustJSON[[]string](t, mustRunConf(t, []string{"--json", "power", "profile", "list"}, env...).Stdout)
	if len(profs) != 3 || profs[0] != "performance" || profs[1] != "balanced" || profs[2] != "power-saver" {
		t.Fatalf("power profile list = %v, want [performance balanced power-saver]", profs)
	}
	listText := mustRunConf(t, []string{"--color=never", "power", "profile", "list"}, env...).Stdout
	if !strings.Contains(listText, "* balanced") {
		t.Errorf("expected '* balanced' in list text:\n%s", listText)
	}

	// Get (JSON and text)
	got := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "power", "profile", "get"}, env...).Stdout)
	if got["profile"] != "balanced" {
		t.Fatalf("power profile get = %v, want balanced", got)
	}
	if txt := strings.TrimSpace(mustRunConf(t, []string{"--color=never", "power", "profile", "get"}, env...).Stdout); txt != "balanced" {
		t.Errorf("power profile get text = %q, want balanced", txt)
	}

	// Set performance & power-saver and verify persistence.
	setPerf := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "power", "profile", "set", "performance"}, env...).Stdout)
	if setPerf["profile"] != "performance" {
		t.Fatalf("set performance = %v", setPerf)
	}
	getPerf := mustJSON[map[string]string](t, mustRunConf(t, []string{"--json", "power", "profile", "get"}, env...).Stdout)
	if getPerf["profile"] != "performance" {
		t.Fatalf("get after set performance = %v", getPerf)
	}
	setSaverTxt := strings.TrimSpace(mustRunConf(t, []string{"--color=never", "power", "profile", "set", "power-saver"}, env...).Stdout)
	if setSaverTxt != "power-saver" {
		t.Errorf("set power-saver text = %q, want power-saver", setSaverTxt)
	}

	// Invalid profile fails cleanly.
	badSet := runConf(t, []string{"--json", "power", "profile", "set", "turbo"}, env...)
	assertCleanJSONError(t, badSet, 1, "invalid profile")

	// Partial failure (POWER_FAIL_LIST=1): list fails, get succeeds with warning.
	failListEnv := append(append([]envOption(nil), env...), withEnv("POWER_FAIL_LIST", "1"))
	badList := runConf(t, []string{"--json", "power", "profile", "list"}, failListEnv...)
	assertCleanJSONError(t, badList, 1, "failed to list profiles")

	getPartial := mustRunConf(t, []string{"--color=never", "power", "profile", "get"}, failListEnv...)
	if strings.TrimSpace(getPartial.Stdout) != "power-saver" {
		t.Errorf("partial failure get stdout = %q, want power-saver", getPartial.Stdout)
	}
	if !strings.Contains(getPartial.Stderr, "warning:") {
		t.Errorf("expected warning on stderr when list fails during get, got %q", getPartial.Stderr)
	}

	// Daemon unavailable (POWER_FAIL_GET=1): doctor marks OK=false, get fails cleanly.
	failGetEnv := append(append([]envOption(nil), env...), withEnv("POWER_FAIL_GET", "1"))
	docFail := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, failGetEnv...).Stdout)
	for _, dr := range docFail.Domains {
		if dr.Domain == "power" {
			if dr.Selected != "" || len(dr.Backends) == 0 || dr.Backends[0].OK {
				t.Errorf("expected power backend unavailable when POWER_FAIL_GET=1, got %+v", dr)
			}
		}
	}
	badGet := runConf(t, []string{"--json", "power", "profile", "get"}, failGetEnv...)
	assertCleanJSONError(t, badGet, 1, "power-profiles-daemon unavailable")
}
