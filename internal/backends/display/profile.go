package display

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const edidUnavailablePrefix = "--CONNECTED-BUT-EDID-UNAVAILABLE-"

var supportedProps = []string{
	"Colorspace",
	"max bpc",
	"aspect ratio",
	"Broadcast RGB",
	"audio",
	"non-desktop",
	"TearFree",
	"underscan vborder",
	"underscan hborder",
	"underscan",
	"scaling mode",
}

const (
	xrandrOptOff = "off"
	xrandrNormal = "normal"
)

var (
	propKeyToName = func() map[string]string {
		m := make(map[string]string, len(supportedProps))
		for _, p := range supportedProps {
			m[propConfigKey(p)] = p
		}
		return m
	}()

	defaultXrandrOptions = map[string]string{
		"transform": "1,0,0,0,1,0,0,0,1",
		"panning":   "0x0",
		"reflect":   xrandrNormal,
		"rotate":    xrandrNormal,
		"gamma":     "1.0:1.0:1.0",
	}

	reNonWord = regexp.MustCompile(`\W+`)
)

// XrandrOutput represents a single XRandR output parsed from `xrandr -q --verbose`
// or from a saved profile directory (`config` + `setup`).
type XrandrOutput struct {
	Name      string
	Connected bool
	EDID      string
	Serial    string
	Options   map[string]string
}

// Profile represents a saved monitor layout profile on disk.
type Profile struct {
	Name   string
	Path   string
	Config map[string]*XrandrOutput
}

// NewXrandrOutput constructs an XrandrOutput, extracts its EDID serial, and strips default option values.
func NewXrandrOutput(name, edid string, opts map[string]string) *XrandrOutput {
	cp := make(map[string]string, len(opts))
	maps.Copy(cp, opts)
	o := &XrandrOutput{
		Name:      name,
		Connected: edid != "",
		EDID:      edid,
		Serial:    ParseSerialFromEDID(edid),
		Options:   cp,
	}
	o.normalizeDefaults()
	return o
}

func (o *XrandrOutput) normalizeDefaults() {
	if _, off := o.Options[xrandrOptOff]; off {
		o.Options = map[string]string{xrandrOptOff: ""}
		return
	}
	for k, def := range defaultXrandrOptions {
		if v, ok := o.Options[k]; ok && v == def {
			delete(o.Options, k)
		}
	}
}

func (o *XrandrOutput) isOff() bool {
	_, off := o.Options[xrandrOptOff]
	return off
}

func (o *XrandrOutput) shortEDID() string {
	if len(o.EDID) <= 10 {
		return o.EDID
	}
	return o.EDID[:5] + ".." + o.EDID[len(o.EDID)-5:]
}

// Fingerprint returns the monitor's serial if available, otherwise a shortened EDID.
func (o *XrandrOutput) Fingerprint() string {
	if o.Serial != "" {
		return o.Serial
	}
	return o.shortEDID()
}

// FingerprintEquals compares two outputs by EDID serial when both have one, otherwise by EDID rules.
func (o *XrandrOutput) FingerprintEquals(other *XrandrOutput) bool {
	if o.Serial != "" && other.Serial != "" {
		return o.Serial == other.Serial
	}
	return o.EDIDEquals(other)
}

// EDIDEquals compares EDIDs with support for legacy 32-char MD5 hashes and single-asterisk wildcards.
func (o *XrandrOutput) EDIDEquals(other *XrandrOutput) bool {
	if o.EDID != "" && other.EDID != "" {
		if len(o.EDID) == 32 && len(other.EDID) != 32 && !strings.HasPrefix(other.EDID, edidUnavailablePrefix) {
			if raw, err := hex.DecodeString(other.EDID); err == nil {
				sum := md5.Sum(raw)
				return hex.EncodeToString(sum[:]) == strings.ToLower(o.EDID)
			}
		}
		if len(o.EDID) != 32 && len(other.EDID) == 32 && !strings.HasPrefix(o.EDID, edidUnavailablePrefix) {
			if raw, err := hex.DecodeString(o.EDID); err == nil {
				sum := md5.Sum(raw)
				return hex.EncodeToString(sum[:]) == strings.ToLower(other.EDID)
			}
		}
		if strings.Contains(o.EDID, "*") {
			return matchAsterisk(o.EDID, other.EDID) > 0
		}
		if strings.Contains(other.EDID, "*") {
			return matchAsterisk(other.EDID, o.EDID) > 0
		}
	}
	return o.EDID == other.EDID
}

func (o *XrandrOutput) sortKey() float64 {
	if o.EDID == "" {
		return -2
	}
	if o.isOff() {
		return -1
	}
	if pos, ok := o.Options["pos"]; ok {
		if x, y, ok := parseXY(pos); ok {
			return float64(x) + 10000*float64(y)
		}
	}
	return 0
}

func (o *XrandrOutput) filteredOptions(skip map[string]bool) map[string]string {
	out := make(map[string]string, len(o.Options))
	skipProps := skip["set"]
	for k, v := range o.Options {
		if skip[k] {
			continue
		}
		if skipProps && strings.HasPrefix(k, "x-prop-") {
			continue
		}
		out[k] = v
	}
	return out
}

func (o *XrandrOutput) optionsWithDefaults(skip map[string]bool) map[string]string {
	if o.isOff() {
		return map[string]string{xrandrOptOff: ""}
	}
	out := make(map[string]string, len(defaultXrandrOptions)+len(o.Options))
	maps.Copy(out, defaultXrandrOptions)
	maps.Copy(out, o.Options)
	skipProps := skip["set"]
	for k := range out {
		if skip[k] || (skipProps && strings.HasPrefix(k, "x-prop-")) {
			delete(out, k)
		}
	}
	return out
}

// OptionVector builds the `xrandr` command-line arguments for this output.
func (o *XrandrOutput) OptionVector(skip map[string]bool) []string {
	opts := o.optionsWithDefaults(skip)
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	args := []string{"--output", o.Name}
	for _, k := range keys {
		v := opts[k]
		switch {
		case strings.HasPrefix(k, "x-prop-"):
			propName, ok := propKeyToName[strings.TrimPrefix(k, "x-prop-")]
			if !ok {
				continue
			}
			args = append(args, "--set", propName)
		case strings.HasPrefix(k, "x-"):
			continue
		default:
			args = append(args, "--"+k)
		}
		if v != "" {
			args = append(args, v)
		}
	}
	return args
}

// OptionString formats the output block for a profile `config` file.
func (o *XrandrOutput) OptionString(skip map[string]bool) string {
	opts := o.filteredOptions(skip)
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	lines := make([]string, 0, 1+len(keys))
	lines = append(lines, "output "+o.Name)
	for _, k := range keys {
		if v := opts[k]; v != "" {
			lines = append(lines, k+" "+v)
		} else {
			lines = append(lines, k)
		}
	}
	return strings.Join(lines, "\n")
}

func propConfigKey(name string) string {
	return reNonWord.ReplaceAllString(strings.ToLower(name), "_")
}

func matchAsterisk(pattern, data string) float64 {
	if !strings.Contains(pattern, "*") {
		if pattern == data {
			return 1
		}
		return 0
	}
	parts := strings.Split(pattern, "*")
	if len(parts) != 2 {
		return 0
	}
	if !strings.HasPrefix(data, parts[0]) || !strings.HasSuffix(data, parts[1]) {
		return 0
	}
	return float64(len(pattern)) / float64(len(data)+1)
}

func parseXY(s string) (int, int, bool) {
	parts := strings.SplitN(s, "x", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	x, err1 := strconv.Atoi(parts[0])
	y, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return x, y, true
}

// ParseSerialFromEDID extracts the monitor serial string or numeric serial from a hex EDID block.
func ParseSerialFromEDID(edidHex string) string {
	if edidHex == "" || strings.Contains(edidHex, edidUnavailablePrefix) || strings.Contains(edidHex, "*") {
		return ""
	}
	raw, err := hex.DecodeString(edidHex)
	if err != nil || len(raw) < 128 || len(raw)%128 != 0 {
		return ""
	}
	header := []byte{0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00}
	for i, b := range header {
		if raw[i] != b {
			return ""
		}
	}
	for off := 0; off < len(raw); off += 128 {
		var sum byte
		for _, b := range raw[off : off+128] {
			sum += b
		}
		if sum != 0 {
			return ""
		}
	}
	for _, off := range []int{54, 72, 90, 108} {
		desc := raw[off : off+18]
		if desc[0] == 0x00 && desc[1] == 0x00 && desc[3] == 0xff {
			text := desc[5:]
			if idx := bytes.IndexByte(text, 0x0a); idx >= 0 {
				text = text[:idx]
			}
			if s := strings.TrimSpace(string(text)); s != "" {
				return s
			}
		}
	}
	if serialNo := binary.LittleEndian.Uint32(raw[12:16]); serialNo != 0 {
		return fmt.Sprintf("0x%x", serialNo)
	}
	return ""
}

// ProfileDir returns the directory storing saved monitor profiles.
// It honors AUTORANDR_PROFILE_FOLDER and XDG_CONFIG_HOME for drop-in compatibility.
func ProfileDir() string {
	return ProfileDirWithEnv(os.Getenv)
}

// ProfileDirWithEnv returns the directory storing saved monitor profiles using getenv.
// It honors AUTORANDR_PROFILE_FOLDER and XDG_CONFIG_HOME for drop-in compatibility.
func ProfileDirWithEnv(getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if d := strings.TrimSpace(getenv("AUTORANDR_PROFILE_FOLDER")); d != "" {
		return d
	}
	if xdg := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "autorandr")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", "autorandr")
	}
	return filepath.Join(home, ".config", "autorandr")
}

// ValidateProfileName rejects empty names and path traversal attempts.
func ValidateProfileName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("profile name is required")
	}
	if trimmed != name {
		return fmt.Errorf("invalid profile name %q", name)
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	return nil
}

// CheckPreSave verifies that no disconnected output still has an active mode before saving.
func CheckPreSave(cfg map[string]*XrandrOutput) error {
	for _, name := range sortedOutputNames(cfg) {
		o := cfg[name]
		if !o.isOff() && o.EDID == "" {
			return fmt.Errorf("output %q is still active but disconnected; disable it first (xrandr --output %s --off)", name, name)
		}
	}
	return nil
}

// FormatProfileFiles renders the `config` and `setup` file contents for a configuration.
func FormatProfileFiles(cfg map[string]*XrandrOutput) (configText, setupText string) {
	var cfgBlocks []string
	for _, name := range sortedOutputNames(cfg) {
		cfgBlocks = append(cfgBlocks, cfg[name].OptionString(nil))
	}
	configText = strings.Join(cfgBlocks, "\n")
	if configText != "" {
		configText += "\n"
	}

	names := make([]string, 0, len(cfg))
	for name := range cfg {
		names = append(names, name)
	}
	sort.Strings(names)
	var setupLines []string
	for _, name := range names {
		if cfg[name].EDID != "" {
			setupLines = append(setupLines, name+" "+cfg[name].EDID)
		}
	}
	setupText = strings.Join(setupLines, "\n")
	if setupText != "" {
		setupText += "\n"
	}
	return configText, setupText
}

// LoadProfiles reads all non-symlink profile directories containing `config` and `setup`.
func LoadProfiles(dir string) ([]Profile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var profiles []Profile
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		p, err := LoadProfile(dir, e.Name())
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		profiles = append(profiles, p)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].Name < profiles[j].Name
	})
	return profiles, nil
}

type profileNotFoundError struct {
	name string
}

func (e profileNotFoundError) Error() string {
	return fmt.Sprintf("profile %q not found", e.name)
}

func (e profileNotFoundError) Unwrap() error {
	return os.ErrNotExist
}

// LoadProfile reads a single profile by name, following symlinks (e.g. `default -> mobile`).
func LoadProfile(dir, name string) (Profile, error) {
	if err := ValidateProfileName(name); err != nil {
		return Profile{}, err
	}
	pdir := filepath.Join(dir, name)
	resolvedName := name
	if fi, err := os.Lstat(pdir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(pdir)
		if err == nil {
			resolvedName = filepath.Base(target)
		}
	}
	cfgBytes, err := os.ReadFile(filepath.Join(pdir, "config"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Profile{}, profileNotFoundError{name: name}
		}
		return Profile{}, err
	}
	setupBytes, err := os.ReadFile(filepath.Join(pdir, "setup"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Profile{}, profileNotFoundError{name: name}
		}
		return Profile{}, err
	}
	cfg, err := ParseConfigFile(resolvedName, string(cfgBytes), string(setupBytes))
	if err != nil {
		return Profile{}, err
	}
	return Profile{
		Name:   resolvedName,
		Path:   pdir,
		Config: cfg,
	}, nil
}

// SaveProfile writes `config` and `setup` for a named profile under dir.
func SaveProfile(dir, name string, cfg map[string]*XrandrOutput, force bool) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	if err := CheckPreSave(cfg); err != nil {
		return err
	}
	pdir := filepath.Join(dir, name)
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		return err
	}
	cfgPath := filepath.Join(pdir, "config")
	setupPath := filepath.Join(pdir, "setup")
	if !force {
		if _, err := os.Stat(cfgPath); err == nil {
			return fmt.Errorf("profile %q already exists (pass --force to overwrite)", name)
		}
		if _, err := os.Stat(setupPath); err == nil {
			return fmt.Errorf("profile %q already exists (pass --force to overwrite)", name)
		}
	}
	cfgText, setupText := FormatProfileFiles(cfg)
	if err := os.WriteFile(cfgPath, []byte(cfgText), 0o644); err != nil {
		return err
	}
	return os.WriteFile(setupPath, []byte(setupText), 0o644)
}

// RemoveProfile deletes a saved profile directory (or symlink) under dir.
func RemoveProfile(dir, name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	pdir := filepath.Join(dir, name)
	if _, err := os.Lstat(pdir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("profile %q not found", name)
		}
		return err
	}
	// Other backends keep their own profile in the same directory; leave it in place.
	if _, err := os.Stat(filepath.Join(pdir, layoutFile)); err == nil {
		return removeAutorandrFiles(pdir, name)
	}
	return os.RemoveAll(pdir)
}

func removeAutorandrFiles(pdir, name string) error {
	removed := false
	for _, file := range []string{"config", "setup"} {
		err := os.Remove(filepath.Join(pdir, file))
		if err == nil {
			removed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if !removed {
		return profileNotFoundError{name: name}
	}
	return nil
}
