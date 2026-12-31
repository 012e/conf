package wifi

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"conf/internal/domain"
)

const (
	iwdSectionSecurity = "[Security]"
	eapFieldIdentity   = "identity"
	eapFieldPassword   = "password"
	eapPhase2MSCHAPV2  = "MSCHAPV2"
)

func iwdNetworkFilename(ssid string) (string, error) {
	if ssid == "" {
		return "", errors.New("SSID cannot be empty")
	}
	allSafe := true
	for i := 0; i < len(ssid); i++ {
		c := ssid[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' && c != ' ' {
			allSafe = false
			break
		}
	}
	if allSafe {
		return ssid, nil
	}
	return "=" + hex.EncodeToString([]byte(ssid)), nil
}

func (b *iwdBackend) storageDirectory() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.storageDir != "" {
		return b.storageDir
	}
	return defaultIWDStorageDir
}

func (b *iwdBackend) ReadNetworkPassphrase(_ context.Context, ssid string) (string, error) {
	encoded, err := iwdNetworkFilename(ssid)
	if err != nil {
		return "", err
	}
	p := filepath.Join(b.storageDirectory(), encoded+".psk")
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return "", fmt.Errorf("permission denied reading %s (run as root or with sudo to share networks)", p)
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("network credentials not found at %s", p)
		}
		return "", fmt.Errorf("read %s: %w", p, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "Passphrase="); ok {
			return after, nil
		}
	}
	return "", fmt.Errorf("no plaintext Passphrase found in %s", p)
}

func (b *iwdBackend) SaveEnterpriseProfile(_ context.Context, profile domain.WifiEnterpriseProfile) error {
	encoded, err := iwdNetworkFilename(profile.SSID)
	if err != nil {
		return err
	}
	content, err := FormatEnterpriseProfile(profile, os.Stat)
	if err != nil {
		return err
	}
	p := filepath.Join(b.storageDirectory(), encoded+".8021x")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("permission denied writing %s (run as root or with sudo to configure WPA Enterprise networks)", p)
		}
		return fmt.Errorf("write %s: %w", p, err)
	}
	return nil
}

func validateSingleLine(label, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%s cannot contain newlines", label)
	}
	return nil
}

func validateCertPath(label, p string, required bool, statFn func(string) (os.FileInfo, error)) error {
	if p == "" {
		if required {
			return fmt.Errorf("%s is required", label)
		}
		return nil
	}
	if err := validateSingleLine(label, p); err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%s must be an absolute path", label)
	}
	if statFn == nil {
		statFn = os.Stat
	}
	if _, err := statFn(p); err != nil {
		return fmt.Errorf("%s does not exist: %s", label, p)
	}
	return nil
}

// FormatEnterpriseProfile validates profile and renders its iwd .8021x file contents.
func FormatEnterpriseProfile(profile domain.WifiEnterpriseProfile, statFn func(string) (os.FileInfo, error)) (string, error) {
	if statFn == nil {
		statFn = os.Stat
	}
	for _, field := range []struct {
		label string
		val   string
	}{
		{eapFieldIdentity, profile.Identity},
		{eapFieldPassword, profile.Password},
		{"server domain mask", profile.ServerDomainMask},
		{"key passphrase", profile.KeyPassphrase},
		{"phase2 identity", profile.Phase2Identity},
		{"phase2 password", profile.Phase2Password},
	} {
		if err := validateSingleLine(field.label, field.val); err != nil {
			return "", err
		}
	}

	var lines []string
	switch profile.Method {
	case domain.WifiEAPTLS:
		if err := validateCertPath("CA cert", profile.CACert, true, statFn); err != nil {
			return "", err
		}
		if strings.TrimSpace(profile.Identity) == "" {
			return "", errors.New("identity is required")
		}
		if err := validateCertPath("client cert", profile.ClientCert, true, statFn); err != nil {
			return "", err
		}
		if err := validateCertPath("client key", profile.ClientKey, true, statFn); err != nil {
			return "", err
		}
		lines = []string{
			iwdSectionSecurity,
			"EAP-Method=TLS",
			"EAP-TLS-CACert=" + profile.CACert,
			"EAP-Identity=" + profile.Identity,
			"EAP-TLS-ClientCert=" + profile.ClientCert,
			"EAP-TLS-ClientKey=" + profile.ClientKey,
		}
		if profile.KeyPassphrase != "" {
			lines = append(lines, "EAP-TLS-ClientKeyPassphrase="+profile.KeyPassphrase)
		}

	case domain.WifiEAPTTLS:
		if strings.TrimSpace(profile.Identity) == "" {
			return "", errors.New("identity is required")
		}
		if err := validateCertPath("CA cert", profile.CACert, false, statFn); err != nil {
			return "", err
		}
		if err := validateCertPath("client cert", profile.ClientCert, false, statFn); err != nil {
			return "", err
		}
		if err := validateCertPath("client key", profile.ClientKey, false, statFn); err != nil {
			return "", err
		}
		p2m := profile.Phase2Method
		if p2m == "" {
			p2m = eapPhase2MSCHAPV2
		}
		if !isValidTTLSPhase2(p2m) {
			return "", fmt.Errorf("unsupported TTLS phase2 method: %q", p2m)
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return "", errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return "", errors.New("phase2 password is required")
		}
		lines = []string{
			iwdSectionSecurity,
			"EAP-Method=TTLS",
			"EAP-Identity=" + profile.Identity,
		}
		if profile.ServerDomainMask != "" {
			lines = append(lines, "EAP-TTLS-ServerDomainMask="+profile.ServerDomainMask)
		}
		if profile.CACert != "" {
			lines = append(lines, "EAP-TTLS-CACert="+profile.CACert)
		}
		if profile.ClientCert != "" {
			lines = append(lines, "EAP-TTLS-ClientCert="+profile.ClientCert)
		}
		if profile.ClientKey != "" {
			lines = append(lines, "EAP-TTLS-ClientKey="+profile.ClientKey)
		}
		if profile.KeyPassphrase != "" {
			lines = append(lines, "EAP-TTLS-ClientKeyPassphrase="+profile.KeyPassphrase)
		}
		lines = append(lines,
			"EAP-TTLS-Phase2-Method="+p2m,
			"EAP-TTLS-Phase2-Identity="+profile.Phase2Identity,
			"EAP-TTLS-Phase2-Password="+profile.Phase2Password,
		)

	case domain.WifiEAPPEAP:
		if strings.TrimSpace(profile.Identity) == "" {
			return "", errors.New("identity is required")
		}
		if err := validateCertPath("CA cert", profile.CACert, false, statFn); err != nil {
			return "", err
		}
		if err := validateCertPath("client cert", profile.ClientCert, false, statFn); err != nil {
			return "", err
		}
		if err := validateCertPath("client key", profile.ClientKey, false, statFn); err != nil {
			return "", err
		}
		p2m := profile.Phase2Method
		if p2m == "" {
			p2m = eapPhase2MSCHAPV2
		}
		if !isValidPEAPPhase2(p2m) {
			return "", fmt.Errorf("unsupported PEAP phase2 method: %q", p2m)
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return "", errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return "", errors.New("phase2 password is required")
		}
		lines = []string{
			iwdSectionSecurity,
			"EAP-Method=PEAP",
			"EAP-Identity=" + profile.Identity,
		}
		if profile.ServerDomainMask != "" {
			lines = append(lines, "EAP-PEAP-ServerDomainMask="+profile.ServerDomainMask)
		}
		if profile.CACert != "" {
			lines = append(lines, "EAP-PEAP-CACert="+profile.CACert)
		}
		if profile.ClientCert != "" {
			lines = append(lines, "EAP-PEAP-ClientCert="+profile.ClientCert)
		}
		if profile.ClientKey != "" {
			lines = append(lines, "EAP-PEAP-ClientKey="+profile.ClientKey)
		}
		if profile.KeyPassphrase != "" {
			lines = append(lines, "EAP-PEAP-ClientKeyPassphrase="+profile.KeyPassphrase)
		}
		lines = append(lines,
			"EAP-PEAP-Phase2-Method="+p2m,
			"EAP-PEAP-Phase2-Identity="+profile.Phase2Identity,
			"EAP-PEAP-Phase2-Password="+profile.Phase2Password,
		)

	case domain.WifiEAPPWD:
		if strings.TrimSpace(profile.Identity) == "" {
			return "", errors.New("identity is required")
		}
		if strings.TrimSpace(profile.Password) == "" {
			return "", errors.New("password is required")
		}
		lines = []string{
			iwdSectionSecurity,
			"EAP-Method=PWD",
			"EAP-Identity=" + profile.Identity,
			"EAP-Password=" + profile.Password,
		}

	case domain.WifiEAPEduroam:
		if strings.TrimSpace(profile.Identity) == "" {
			return "", errors.New("identity is required")
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return "", errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return "", errors.New("phase2 password is required")
		}
		lines = []string{
			iwdSectionSecurity,
			"EAP-Method=PEAP",
			"EAP-Identity=" + profile.Identity,
			"EAP-PEAP-Phase2-Method=MSCHAPV2",
			"EAP-PEAP-Phase2-Identity=" + profile.Phase2Identity,
			"EAP-PEAP-Phase2-Password=" + profile.Phase2Password,
		}

	default:
		return "", fmt.Errorf("unsupported EAP method: %q", profile.Method)
	}

	lines = append(lines, "", "[Settings]", "AutoConnect=true", "")
	return strings.Join(lines, "\n"), nil
}

func isValidTTLSPhase2(method string) bool {
	switch method {
	case eapPhase2MSCHAPV2, "Tunneled-CHAP", "Tunneled-MSCHAP", "Tunneled-MSCHAPv2", "Tunneled-PAP":
		return true
	default:
		return false
	}
}

func isValidPEAPPhase2(method string) bool {
	switch method {
	case eapPhase2MSCHAPV2, "SIM", "GTC":
		return true
	default:
		return false
	}
}
