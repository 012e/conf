package wifi

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"conf/internal/domain"
)

const (
	labelCACert         = "CA Cert"
	labelIdentity       = "Identity"
	labelClientCert     = "Client Cert"
	labelClientKey      = "Client Key"
	labelKeyPassphrase  = "Key Passphrase"
	labelPhase2Identity = "Phase2 Identity"
	labelPhase2Password = "Phase2 Password"

	eapKeyCACert         = "ca_cert"
	eapKeyIdentity       = "identity"
	eapKeyClientCert     = "client_cert"
	eapKeyClientKey      = "client_key"
	eapKeyKeyPassphrase  = "key_passphrase"
	eapKeyPhase2Identity = "phase2_identity"
	eapKeyPhase2Password = "phase2_password"
)

var (
	eapMethods = []domain.WifiEAPMethod{
		domain.WifiEAPTLS,
		domain.WifiEAPTTLS,
		domain.WifiEAPPEAP,
		domain.WifiEAPPWD,
		domain.WifiEAPEduroam,
	}
	ttlsPhase2Methods = []string{
		"MSCHAPV2",
		"Tunneled-CHAP",
		"Tunneled-MSCHAP",
		"Tunneled-MSCHAPv2",
		"Tunneled-PAP",
	}
	peapPhase2Methods = []string{
		"MSCHAPV2",
		"SIM",
		"GTC",
	}
)

type eapField struct {
	key      string
	label    string
	value    string
	err      string
	required bool
	isPath   bool
	secret   bool
	choices  []string
}

type enterpriseForm struct {
	ssid        string
	methodIdx   int
	focus       int // -1 = method selector, 0..len(fields)-1 = field, len(fields) = Apply button
	fields      []eapField
	showSecrets bool
	statFn      func(string) (os.FileInfo, error)
}

func newEnterpriseForm(ssid string, statFn func(string) (os.FileInfo, error)) *enterpriseForm {
	if statFn == nil {
		statFn = os.Stat
	}
	f := &enterpriseForm{
		ssid:      ssid,
		methodIdx: 0,
		focus:     -1,
		statFn:    statFn,
	}
	f.rebuildFields()
	return f
}

func (f *enterpriseForm) method() domain.WifiEAPMethod {
	return eapMethods[wrapIndex(f.methodIdx, len(eapMethods))]
}

func (f *enterpriseForm) setMethod(m domain.WifiEAPMethod) {
	for i, cand := range eapMethods {
		if cand == m {
			f.methodIdx = i
			f.rebuildFields()
			return
		}
	}
}

func (f *enterpriseForm) rebuildFields() {
	switch f.method() {
	case domain.WifiEAPTLS:
		f.fields = []eapField{
			{key: eapKeyCACert, label: labelCACert, required: true, isPath: true},
			{key: eapKeyIdentity, label: labelIdentity, required: true},
			{key: eapKeyClientCert, label: labelClientCert, required: true, isPath: true},
			{key: eapKeyClientKey, label: labelClientKey, required: true, isPath: true},
			{key: eapKeyKeyPassphrase, label: labelKeyPassphrase, secret: true},
		}
	case domain.WifiEAPTTLS:
		f.fields = []eapField{
			{key: eapKeyIdentity, label: labelIdentity, required: true},
			{key: "server_domain_mask", label: "Server Domain"},
			{key: eapKeyCACert, label: labelCACert, isPath: true},
			{key: eapKeyClientCert, label: labelClientCert, isPath: true},
			{key: eapKeyClientKey, label: labelClientKey, isPath: true},
			{key: eapKeyKeyPassphrase, label: labelKeyPassphrase, secret: true},
			{key: "phase2_method", label: "Phase2 Method", value: ttlsPhase2Methods[0], choices: ttlsPhase2Methods},
			{key: eapKeyPhase2Identity, label: labelPhase2Identity, required: true},
			{key: eapKeyPhase2Password, label: labelPhase2Password, required: true, secret: true},
		}
	case domain.WifiEAPPEAP:
		f.fields = []eapField{
			{key: eapKeyIdentity, label: labelIdentity, required: true},
			{key: "server_domain_mask", label: "Server Domain"},
			{key: eapKeyCACert, label: labelCACert, isPath: true},
			{key: eapKeyClientCert, label: labelClientCert, isPath: true},
			{key: eapKeyClientKey, label: labelClientKey, isPath: true},
			{key: eapKeyKeyPassphrase, label: labelKeyPassphrase, secret: true},
			{key: "phase2_method", label: "Phase2 Method", value: peapPhase2Methods[0], choices: peapPhase2Methods},
			{key: eapKeyPhase2Identity, label: labelPhase2Identity, required: true},
			{key: eapKeyPhase2Password, label: labelPhase2Password, required: true, secret: true},
		}
	case domain.WifiEAPPWD:
		f.fields = []eapField{
			{key: eapKeyIdentity, label: labelIdentity, required: true},
			{key: "password", label: "Password", required: true, secret: true},
		}
	case domain.WifiEAPEduroam:
		f.fields = []eapField{
			{key: eapKeyIdentity, label: labelIdentity, required: true},
			{key: eapKeyPhase2Identity, label: labelPhase2Identity, required: true},
			{key: eapKeyPhase2Password, label: labelPhase2Password, required: true, secret: true},
		}
	}
	if f.focus > len(f.fields) {
		f.focus = len(f.fields)
	}
}

func (f *enterpriseForm) fieldValue(key string) string {
	for i := range f.fields {
		if f.fields[i].key == key {
			return f.fields[i].value
		}
	}
	return ""
}

func (f *enterpriseForm) setFieldValue(key, val string) {
	for i := range f.fields {
		if f.fields[i].key == key {
			f.fields[i].value = val
			f.fields[i].err = ""
			return
		}
	}
}

func (f *enterpriseForm) moveFocus(delta int) {
	total := len(f.fields) + 2 // method (-1), fields (0..n-1), apply (n)
	pos := f.focus + 1
	pos = wrapIndex(pos+delta, total)
	f.focus = pos - 1
}

func (f *enterpriseForm) validate() bool {
	valid := true
	for i := range f.fields {
		fld := &f.fields[i]
		fld.err = ""
		if len(fld.choices) > 0 {
			continue
		}
		val := fld.value
		if fld.required && strings.TrimSpace(val) == "" {
			fld.err = "Required field."
			valid = false
			continue
		}
		if fld.isPath && val != "" {
			if !filepath.IsAbs(val) {
				fld.err = "The file path should be absolute."
				valid = false
				continue
			}
			if _, err := f.statFn(val); err != nil {
				fld.err = "The file does not exist."
				valid = false
			}
		}
	}
	return valid
}

func (f *enterpriseForm) toProfile() domain.WifiEnterpriseProfile {
	return domain.WifiEnterpriseProfile{
		SSID:             f.ssid,
		Method:           f.method(),
		Identity:         f.fieldValue(eapKeyIdentity),
		Password:         f.fieldValue("password"),
		ServerDomainMask: f.fieldValue("server_domain_mask"),
		CACert:           f.fieldValue(eapKeyCACert),
		ClientCert:       f.fieldValue(eapKeyClientCert),
		ClientKey:        f.fieldValue(eapKeyClientKey),
		KeyPassphrase:    f.fieldValue(eapKeyKeyPassphrase),
		Phase2Method:     f.fieldValue("phase2_method"),
		Phase2Identity:   f.fieldValue(eapKeyPhase2Identity),
		Phase2Password:   f.fieldValue(eapKeyPhase2Password),
	}
}

// handleKey processes a key event and returns submit=true when the user confirms a valid form,
// or cancel=true when the user presses Esc.
func (f *enterpriseForm) handleKey(msg tea.KeyMsg) (submit, cancel bool) {
	switch msg.Type {
	case tea.KeyEsc:
		return false, true
	case tea.KeyTab, tea.KeyDown:
		f.moveFocus(1)
		return false, false
	case tea.KeyShiftTab, tea.KeyUp:
		f.moveFocus(-1)
		return false, false
	case tea.KeyCtrlT, tea.KeyCtrlS:
		f.showSecrets = !f.showSecrets
		return false, false
	case tea.KeyEnter:
		if f.focus == len(f.fields) {
			if f.validate() {
				return true, false
			}
			return false, false
		}
		if f.focus >= 0 && f.focus < len(f.fields) {
			f.validate()
		}
		f.moveFocus(1)
		return false, false
	}

	if f.focus == -1 {
		switch msg.String() {
		case "l", keyRight:
			f.methodIdx = wrapIndex(f.methodIdx+1, len(eapMethods))
			f.rebuildFields()
		case "h", keyLeft:
			f.methodIdx = wrapIndex(f.methodIdx-1, len(eapMethods))
			f.rebuildFields()
		}
		return false, false
	}

	if f.focus < 0 || f.focus >= len(f.fields) {
		return false, false
	}
	fld := &f.fields[f.focus]

	if len(fld.choices) > 0 {
		cur := 0
		for i, c := range fld.choices {
			if c == fld.value {
				cur = i
				break
			}
		}
		switch msg.String() {
		case "l", keyRight:
			fld.value = fld.choices[wrapIndex(cur+1, len(fld.choices))]
		case "h", keyLeft:
			fld.value = fld.choices[wrapIndex(cur-1, len(fld.choices))]
		}
		return false, false
	}

	switch msg.Type {
	case tea.KeyBackspace:
		runes := []rune(fld.value)
		if len(runes) > 0 {
			fld.value = string(runes[:len(runes)-1])
			fld.err = ""
		}
	case tea.KeySpace:
		fld.value += " "
		fld.err = ""
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				fld.value += string(r)
			}
		}
		fld.err = ""
	}
	return false, false
}
