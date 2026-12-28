//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

func TestBluetoothPowerLifecycleAndErrors(t *testing.T) {
	_, base := isolatedConfigOpts(t)
	binDir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "bt-powered")
	if err := os.WriteFile(stateFile, []byte("yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeShim(t, binDir, "bluetoothctl", `#!/bin/sh
state_file="${BT_STATE_FILE:?}"
powered="yes"
if [ -r "$state_file" ]; then
  IFS= read -r powered < "$state_file" || true
fi
case "${1:-}" in
  show)
    if [ "${BT_FAIL_SHOW:-0}" = "1" ]; then
      printf 'No default controller available\n' >&2
      exit 1
    fi
    printf 'Controller AA:BB:CC:DD:EE:FF (public)\n'
    printf '\tName: E2E-Host\n'
    printf '\tPowered: %s\n' "$powered"
    ;;
  power)
    case "${2:-}" in
      on)
        printf 'yes\n' > "$state_file"
        ;;
      off)
        printf 'no\n' > "$state_file"
        ;;
      *)
        printf 'invalid power arg: %s\n' "${2:-}" >&2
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
		withEnv("BT_STATE_FILE", stateFile),
	)

	// Doctor selects bluetoothctl as ACTIVE.
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, env...).Stdout)
	var selected string
	for _, dr := range doc.Domains {
		if dr.Domain == "bluetooth" {
			selected = dr.Selected
		}
	}
	if selected != "bluetoothctl" {
		t.Fatalf("doctor bluetooth selected = %q, want bluetoothctl", selected)
	}

	// Get (JSON and text)
	st := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "get"}, env...).Stdout)
	if st.Backend != "bluetoothctl" || st.Controller != "AA:BB:CC:DD:EE:FF" || st.Name != "E2E-Host" || !st.Powered {
		t.Fatalf("unexpected bluetooth power get JSON: %+v", st)
	}
	txt := mustRunConf(t, []string{"--color=never", "bluetooth", "power", "get"}, env...).Stdout
	if !strings.Contains(txt, "bluetooth:") || !strings.Contains(txt, "on") {
		t.Errorf("unexpected bluetooth power get text: %q", txt)
	}

	// Off -> verify -> On -> verify -> Toggle (off) -> Toggle (on)
	offSt := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "off"}, env...).Stdout)
	if offSt.Powered {
		t.Fatalf("expected powered=false after off")
	}
	if cur := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "get"}, env...).Stdout); cur.Powered {
		t.Fatalf("expected powered=false on get after off")
	}

	onSt := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "on"}, env...).Stdout)
	if !onSt.Powered {
		t.Fatalf("expected powered=true after on")
	}

	tog1 := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "toggle"}, env...).Stdout)
	if tog1.Powered {
		t.Fatalf("expected powered=false after first toggle")
	}
	tog2 := mustJSON[domain.BluetoothStatus](t, mustRunConf(t, []string{"--json", "bluetooth", "power", "toggle"}, env...).Stdout)
	if !tog2.Powered {
		t.Fatalf("expected powered=true after second toggle")
	}

	// Controller unavailable (BT_FAIL_SHOW=1)
	failEnv := append(append([]envOption(nil), env...), withEnv("BT_FAIL_SHOW", "1"))
	docFail := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, failEnv...).Stdout)
	for _, dr := range docFail.Domains {
		if dr.Domain == "bluetooth" {
			if dr.Selected != "" || len(dr.Backends) == 0 || dr.Backends[0].OK {
				t.Errorf("expected bluetooth backend unavailable when BT_FAIL_SHOW=1, got %+v", dr)
			}
		}
	}
	badGet := runConf(t, []string{"--json", "bluetooth", "power", "get"}, failEnv...)
	assertCleanJSONError(t, badGet, 1, "No default controller available")
}
