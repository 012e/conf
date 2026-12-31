package wifi

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/domain"
)

func TestReadRFKillState(t *testing.T) {
	t.Parallel()

	if got := readRFKillState(filepath.Join(t.TempDir(), "missing")); got != domain.WifiRFKillUnknown {
		t.Fatalf("missing dir = %q, want unknown", got)
	}

	makeEntry := func(dir, name, typ, state string) {
		t.Helper()
		sub := filepath.Join(dir, name)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "type"), []byte(typ+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "state"), []byte(state+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d1 := t.TempDir()
	makeEntry(d1, "rfkill0", "bluetooth", "0")
	if got := readRFKillState(d1); got != domain.WifiRFKillUnknown {
		t.Errorf("bluetooth-only = %q, want unknown", got)
	}

	d2 := t.TempDir()
	makeEntry(d2, "rfkill0", "wlan", "1")
	if got := readRFKillState(d2); got != domain.WifiRFKillUnblocked {
		t.Errorf("unblocked = %q, want unblocked", got)
	}

	d3 := t.TempDir()
	makeEntry(d3, "rfkill0", "wlan", "0")
	if got := readRFKillState(d3); got != domain.WifiRFKillSoftBlocked {
		t.Errorf("soft-blocked = %q, want soft-blocked", got)
	}

	d4 := t.TempDir()
	makeEntry(d4, "rfkill0", "wlan", "0")
	makeEntry(d4, "rfkill1", "wlan", "2")
	if got := readRFKillState(d4); got != domain.WifiRFKillHardBlocked {
		t.Errorf("hard-blocked = %q, want hard-blocked", got)
	}
}

func TestRenderQRCode(t *testing.T) {
	t.Parallel()

	payload := domain.FormatWifiQRPayload("Home", "secret123")
	uni, err := renderQRCode(payload, false)
	if err != nil || len(uni) == 0 {
		t.Fatalf("unicode QR failed: len=%d err=%v", len(uni), err)
	}
	ascii, err := renderQRCode(payload, true)
	if err != nil || len(ascii) == 0 {
		t.Fatalf("ascii QR failed: len=%d err=%v", len(ascii), err)
	}
	if len(ascii) <= len(uni) {
		t.Errorf("expected unicode half-blocks (%d lines) shorter than ascii (%d lines)", len(uni), len(ascii))
	}
	for _, line := range ascii {
		for _, ch := range line {
			if ch != '#' && ch != ' ' {
				t.Fatalf("unexpected ascii QR char %q", ch)
			}
		}
	}
}

func TestEnterpriseFormAllMethods(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	for _, f := range []string{ca, cert, key} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	form := newEnterpriseForm("Corp", os.Stat)
	// Cycle through all 5 methods.
	seen := map[domain.WifiEAPMethod]bool{form.method(): true}
	for range 4 {
		form.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
		seen[form.method()] = true
	}
	for _, m := range eapMethods {
		if !seen[m] {
			t.Errorf("did not visit method %s", m)
		}
	}

	// TLS validation rejects relative and missing paths, accepts real files.
	form.setMethod(domain.WifiEAPTLS)
	if form.validate() {
		t.Fatal("expected empty TLS form to fail validation")
	}
	form.setFieldValue("ca_cert", "rel.pem")
	form.setFieldValue("identity", "alice")
	form.setFieldValue("client_cert", filepath.Join(dir, "missing.pem"))
	form.setFieldValue("client_key", key)
	if form.validate() {
		t.Fatal("expected invalid TLS paths to fail")
	}
	form.setFieldValue("ca_cert", ca)
	form.setFieldValue("client_cert", cert)
	if !form.validate() {
		t.Fatal("expected valid TLS form to pass")
	}

	// TTLS phase2 choice cycling.
	form.setMethod(domain.WifiEAPTTLS)
	form.focus = 6 // phase2_method
	form.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if got := form.fieldValue("phase2_method"); got != "Tunneled-CHAP" {
		t.Errorf("TTLS phase2 = %q, want Tunneled-CHAP", got)
	}

	// Secret masking toggle.
	if form.showSecrets {
		t.Fatal("expected secrets hidden initially")
	}
	form.handleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	if !form.showSecrets {
		t.Fatal("expected Ctrl+T to reveal secrets")
	}
}
