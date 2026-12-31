package wifi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"

	"conf/internal/domain"
)

func (b *nmBackend) SaveEnterpriseProfile(ctx context.Context, profile domain.WifiEnterpriseProfile) error {
	settings, err := BuildNMEnterpriseSettings(profile, os.Stat)
	if err != nil {
		return err
	}
	conn, err := b.getConn()
	if err != nil {
		return err
	}

	if existingPath, ok := b.findSavedConnectionBySSID(ctx, conn, profile.SSID); ok {
		return formatNMError(conn.Object(nmBusName, existingPath).CallWithContext(
			ctx, nmConnectionIface+".Update", 0, settings,
		).Err)
	}

	var newPath dbus.ObjectPath
	return formatNMError(conn.Object(nmBusName, nmSettingsPath).CallWithContext(
		ctx, nmSettingsIface+".AddConnection", 0, settings,
	).Store(&newPath))
}

func nmCertFileURI(path string) []byte {
	return []byte("file://" + path + "\x00")
}

func nmPhase2Auth(method string) string {
	switch method {
	case eapPhase2MSCHAPV2, "Tunneled-MSCHAPv2":
		return "mschapv2"
	case "Tunneled-MSCHAP":
		return "mschap"
	case "Tunneled-CHAP":
		return "chap"
	case "Tunneled-PAP":
		return "pap"
	case "SIM":
		return "sim"
	case "GTC":
		return "gtc"
	default:
		return strings.ToLower(method)
	}
}

// BuildNMEnterpriseSettings validates profile and builds a NetworkManager 802.1X
// connection settings dictionary suitable for AddConnection or Update.
func BuildNMEnterpriseSettings(profile domain.WifiEnterpriseProfile, statFn func(string) (os.FileInfo, error)) (map[string]map[string]dbus.Variant, error) {
	if statFn == nil {
		statFn = os.Stat
	}
	if strings.TrimSpace(profile.SSID) == "" {
		return nil, errors.New("SSID cannot be empty")
	}
	for _, field := range []struct {
		label string
		val   string
	}{
		{"SSID", profile.SSID},
		{eapFieldIdentity, profile.Identity},
		{eapFieldPassword, profile.Password},
		{"server domain mask", profile.ServerDomainMask},
		{"key passphrase", profile.KeyPassphrase},
		{"phase2 identity", profile.Phase2Identity},
		{"phase2 password", profile.Phase2Password},
	} {
		if err := validateSingleLine(field.label, field.val); err != nil {
			return nil, err
		}
	}

	eapSec := make(map[string]dbus.Variant)
	switch profile.Method {
	case domain.WifiEAPTLS:
		if err := validateCertPath("CA cert", profile.CACert, true, statFn); err != nil {
			return nil, err
		}
		if strings.TrimSpace(profile.Identity) == "" {
			return nil, errors.New("identity is required")
		}
		if err := validateCertPath("client cert", profile.ClientCert, true, statFn); err != nil {
			return nil, err
		}
		if err := validateCertPath("client key", profile.ClientKey, true, statFn); err != nil {
			return nil, err
		}
		eapSec["eap"] = dbus.MakeVariant([]string{"tls"})
		eapSec[eapFieldIdentity] = dbus.MakeVariant(profile.Identity)
		eapSec["ca-cert"] = dbus.MakeVariant(nmCertFileURI(profile.CACert))
		eapSec["client-cert"] = dbus.MakeVariant(nmCertFileURI(profile.ClientCert))
		eapSec["private-key"] = dbus.MakeVariant(nmCertFileURI(profile.ClientKey))
		if profile.KeyPassphrase != "" {
			eapSec["private-key-password"] = dbus.MakeVariant(profile.KeyPassphrase)
		}

	case domain.WifiEAPTTLS:
		if strings.TrimSpace(profile.Identity) == "" {
			return nil, errors.New("identity is required")
		}
		if err := validateCertPath("CA cert", profile.CACert, false, statFn); err != nil {
			return nil, err
		}
		if err := validateCertPath("client cert", profile.ClientCert, false, statFn); err != nil {
			return nil, err
		}
		if err := validateCertPath("client key", profile.ClientKey, false, statFn); err != nil {
			return nil, err
		}
		p2m := profile.Phase2Method
		if p2m == "" {
			p2m = eapPhase2MSCHAPV2
		}
		if !isValidTTLSPhase2(p2m) {
			return nil, fmt.Errorf("unsupported TTLS phase2 method: %q", p2m)
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return nil, errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return nil, errors.New("phase2 password is required")
		}
		eapSec["eap"] = dbus.MakeVariant([]string{"ttls"})
		eapSec["anonymous-identity"] = dbus.MakeVariant(profile.Identity)
		eapSec[eapFieldIdentity] = dbus.MakeVariant(profile.Phase2Identity)
		eapSec[eapFieldPassword] = dbus.MakeVariant(profile.Phase2Password)
		eapSec["phase2-auth"] = dbus.MakeVariant(nmPhase2Auth(p2m))
		if profile.ServerDomainMask != "" {
			eapSec["domain-suffix-match"] = dbus.MakeVariant(profile.ServerDomainMask)
		}
		if profile.CACert != "" {
			eapSec["ca-cert"] = dbus.MakeVariant(nmCertFileURI(profile.CACert))
		}
		if profile.ClientCert != "" {
			eapSec["client-cert"] = dbus.MakeVariant(nmCertFileURI(profile.ClientCert))
		}
		if profile.ClientKey != "" {
			eapSec["private-key"] = dbus.MakeVariant(nmCertFileURI(profile.ClientKey))
		}
		if profile.KeyPassphrase != "" {
			eapSec["private-key-password"] = dbus.MakeVariant(profile.KeyPassphrase)
		}

	case domain.WifiEAPPEAP:
		if strings.TrimSpace(profile.Identity) == "" {
			return nil, errors.New("identity is required")
		}
		if err := validateCertPath("CA cert", profile.CACert, false, statFn); err != nil {
			return nil, err
		}
		if err := validateCertPath("client cert", profile.ClientCert, false, statFn); err != nil {
			return nil, err
		}
		if err := validateCertPath("client key", profile.ClientKey, false, statFn); err != nil {
			return nil, err
		}
		p2m := profile.Phase2Method
		if p2m == "" {
			p2m = eapPhase2MSCHAPV2
		}
		if !isValidPEAPPhase2(p2m) {
			return nil, fmt.Errorf("unsupported PEAP phase2 method: %q", p2m)
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return nil, errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return nil, errors.New("phase2 password is required")
		}
		eapSec["eap"] = dbus.MakeVariant([]string{"peap"})
		eapSec["anonymous-identity"] = dbus.MakeVariant(profile.Identity)
		eapSec[eapFieldIdentity] = dbus.MakeVariant(profile.Phase2Identity)
		eapSec[eapFieldPassword] = dbus.MakeVariant(profile.Phase2Password)
		eapSec["phase2-auth"] = dbus.MakeVariant(nmPhase2Auth(p2m))
		if profile.ServerDomainMask != "" {
			eapSec["domain-suffix-match"] = dbus.MakeVariant(profile.ServerDomainMask)
		}
		if profile.CACert != "" {
			eapSec["ca-cert"] = dbus.MakeVariant(nmCertFileURI(profile.CACert))
		}
		if profile.ClientCert != "" {
			eapSec["client-cert"] = dbus.MakeVariant(nmCertFileURI(profile.ClientCert))
		}
		if profile.ClientKey != "" {
			eapSec["private-key"] = dbus.MakeVariant(nmCertFileURI(profile.ClientKey))
		}
		if profile.KeyPassphrase != "" {
			eapSec["private-key-password"] = dbus.MakeVariant(profile.KeyPassphrase)
		}

	case domain.WifiEAPPWD:
		if strings.TrimSpace(profile.Identity) == "" {
			return nil, errors.New("identity is required")
		}
		if strings.TrimSpace(profile.Password) == "" {
			return nil, errors.New("password is required")
		}
		eapSec["eap"] = dbus.MakeVariant([]string{"pwd"})
		eapSec[eapFieldIdentity] = dbus.MakeVariant(profile.Identity)
		eapSec[eapFieldPassword] = dbus.MakeVariant(profile.Password)

	case domain.WifiEAPEduroam:
		if strings.TrimSpace(profile.Identity) == "" {
			return nil, errors.New("identity is required")
		}
		if strings.TrimSpace(profile.Phase2Identity) == "" {
			return nil, errors.New("phase2 identity is required")
		}
		if strings.TrimSpace(profile.Phase2Password) == "" {
			return nil, errors.New("phase2 password is required")
		}
		eapSec["eap"] = dbus.MakeVariant([]string{"peap"})
		eapSec["anonymous-identity"] = dbus.MakeVariant(profile.Identity)
		eapSec[eapFieldIdentity] = dbus.MakeVariant(profile.Phase2Identity)
		eapSec[eapFieldPassword] = dbus.MakeVariant(profile.Phase2Password)
		eapSec["phase2-auth"] = dbus.MakeVariant("mschapv2")

	default:
		return nil, fmt.Errorf("unsupported EAP method: %q", profile.Method)
	}

	return map[string]map[string]dbus.Variant{
		nmSecConnection: {
			"id":          dbus.MakeVariant(profile.SSID),
			nmKeyType:     dbus.MakeVariant(nmSecWireless),
			"autoconnect": dbus.MakeVariant(true),
		},
		nmSecWireless: {
			nmKeySSID: dbus.MakeVariant([]byte(profile.SSID)),
			nmKeyMode: dbus.MakeVariant("infrastructure"),
		},
		nmSecWirelessSecurity: {
			nmKeyMgmt: dbus.MakeVariant("wpa-eap"),
		},
		nmSec8021x: eapSec,
	}, nil
}
