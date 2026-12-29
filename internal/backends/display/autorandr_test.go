package display

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conf/internal/domain"
)

const (
	// Real 128-byte laptop panel EDID (N156HGA-EA3, serial 0).
	testEDIDLaptop = "00ffffffffffff000daef515000000000c1d0104a52213780228659759548e271e505400000001010101010101010101010101010101363680a0703820403020a60058c110000018000000fe004e3135364847412d4541330a20000000fe00434d4e0a202020202020202020000000fe004e3135364847412d4541330a200006"
	// Real 256-byte external monitor EDID (DELL U2419H, serial text 1C3NT13).
	testEDIDExternal = "00ffffffffffff0010ac5d41574644430d1e010380351e78eeee95a3544c99260f5054a54b00714f8180a9c0d1c00101010101010101023a801871382d40582c45000f282100001e000000ff003143334e5431330a2020202020000000fc0044454c4c205532343139480a20000000fd00384c1e5311000a2020202020200114020322f14f90050403020716010611121513141f23097f078301000065030c001000023a801871382d40582c45000f282100001e011d8018711c1620582c25000f282100009e011d007251d01e206e2855000f282100001e8c0ad08a20e02d10103e96000f28210000180000000000000000000000000000000000000000008d"
)

const sampleXrandrVerboseMobile = `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (0x45) normal (normal left inverted right x axis y axis) 344mm x 193mm
	Identifier: 0x42
	Gamma:      1.0:1.0:1.0
	CRTC:       0
	Transform:  1.000000 0.000000 0.000000
	            0.000000 1.000000 0.000000
	            0.000000 0.000000 1.000000
	           filter: 
	EDID: 
		00ffffffffffff000daef51500000000
		0c1d0104a52213780228659759548e27
		1e505400000001010101010101010101
		010101010101363680a0703820403020
		a60058c110000018000000fe004e3135
		364847412d4541330a20000000fe0043
		4d4e0a202020202020202020000000fe
		004e3135364847412d4541330a200006
	Colorspace: Default 
		supported: Default, BT709_YCC
	max bpc: 12 
		range: (6, 12)
	Broadcast RGB: Automatic 
		supported: Automatic, Full, Limited 16:235
	scaling mode: Full aspect 
		supported: Full, Center, Full aspect
	non-desktop: 0 
		range: (0, 1)
  1920x1080 (0x45) 138.780MHz -HSync -VSync *current +preferred
        h: width  1920 start 1968 end 2000 total 2080 skew    0 clock  66.72KHz
        v: height 1080 start 1090 end 1096 total 1112           clock  60.00Hz
HDMI-1 disconnected (normal left inverted right x axis y axis)
`

const sampleXrandrVerboseDesk = `Screen 0: minimum 320 x 200, current 3840 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+1920+0 (0x45) normal (normal left inverted right x axis y axis) 344mm x 193mm
	Gamma:      1.0:1.0:1.0
	EDID: 
		00ffffffffffff000daef51500000000
		0c1d0104a52213780228659759548e27
		1e505400000001010101010101010101
		010101010101363680a0703820403020
		a60058c110000018000000fe004e3135
		364847412d4541330a20000000fe0043
		4d4e0a202020202020202020000000fe
		004e3135364847412d4541330a200006
	Colorspace: Default 
	max bpc: 12 
	Broadcast RGB: Automatic 
	scaling mode: Full aspect 
	non-desktop: 0 
  1920x1080 (0x45) 138.780MHz -HSync -VSync *current +preferred
        h: width  1920 start 1968 end 2000 total 2080 skew    0 clock  66.72KHz
        v: height 1080 start 1090 end 1096 total 1112           clock  60.00Hz
HDMI-1 connected 1920x1080+0+0 (0x48) normal (normal left inverted right x axis y axis) 527mm x 296mm
	Gamma:      1.0:1.0:1.0
	EDID: 
		00ffffffffffff0010ac5d4157464443
		0d1e010380351e78eeee95a3544c9926
		0f5054a54b00714f8180a9c0d1c00101
		010101010101023a801871382d40582c
		45000f282100001e000000ff00314333
		4e5431330a2020202020000000fc0044
		454c4c205532343139480a20000000fd
		00384c1e5311000a2020202020200114
		020322f14f9005040302071601061112
		1513141f23097f078301000065030c00
		1000023a801871382d40582c45000f28
		2100001e011d8018711c1620582c2500
		0f282100009e011d007251d01e206e28
		55000f282100001e8c0ad08a20e02d10
		103e96000f2821000018000000000000
		00000000000000000000000000000000
		0000000000000000000000000000008d
	Colorspace: Default 
	max bpc: 12 
	Broadcast RGB: Automatic 
	aspect ratio: Automatic 
	audio: auto 
	non-desktop: 0 
  1920x1080 (0x48) 148.500MHz +HSync +VSync *current +preferred
        h: width  1920 start 2008 end 2052 total 2200 skew    0 clock  67.50KHz
        v: height 1080 start 1084 end 1089 total 1125           clock  60.00Hz
`

func TestParseSerialFromEDID(t *testing.T) {
	t.Parallel()
	if got := ParseSerialFromEDID(testEDIDExternal); got != "1C3NT13" {
		t.Fatalf("expected serial 1C3NT13, got %q", got)
	}
	if got := ParseSerialFromEDID(testEDIDLaptop); got != "" {
		t.Fatalf("expected empty serial for laptop panel, got %q", got)
	}
	if got := ParseSerialFromEDID(edidUnavailablePrefix + "HDMI-1"); got != "" {
		t.Fatalf("expected empty serial for unavailable EDID, got %q", got)
	}
}

func TestParseXrandrVerbose(t *testing.T) {
	t.Parallel()
	outs, err := parseXrandrVerboseWithLid(sampleXrandrVerboseMobile, false, func(string) bool { return false })
	if err != nil {
		t.Fatalf("ParseXrandrVerbose failed: %v", err)
	}
	if len(outs) != 2 {
		t.Fatalf("expected 2 outputs, got %d", len(outs))
	}
	edp := outs["eDP-1"]
	if edp == nil || !edp.Connected || edp.EDID != testEDIDLaptop {
		t.Fatalf("unexpected eDP-1: %+v", edp)
	}
	if edp.Options["mode"] != "1920x1080" || edp.Options["pos"] != "0x0" || edp.Options["rate"] != "60.00" {
		t.Fatalf("unexpected eDP-1 options: %+v", edp.Options)
	}
	if _, ok := edp.Options["primary"]; !ok {
		t.Fatalf("expected primary flag on eDP-1")
	}
	if edp.Options["x-prop-scaling_mode"] != "Full aspect" || edp.Options["x-prop-max_bpc"] != "12" {
		t.Fatalf("missing expected properties: %+v", edp.Options)
	}
	if _, hasRotate := edp.Options["rotate"]; hasRotate {
		t.Fatalf("default rotate should have been normalized out: %+v", edp.Options)
	}
	hdmi := outs["HDMI-1"]
	if hdmi == nil || hdmi.Connected || !hdmi.isOff() {
		t.Fatalf("unexpected HDMI-1: %+v", hdmi)
	}
}

func TestParseXrandrVerboseClosedLid(t *testing.T) {
	t.Parallel()
	// With two connected outputs, closed lid marks eDP-1 as disconnected.
	outs, err := parseXrandrVerboseWithLid(sampleXrandrVerboseDesk, false, func(name string) bool {
		return name == "eDP-1"
	})
	if err != nil {
		t.Fatalf("failed: %v", err)
	}
	if outs["eDP-1"].EDID != "" || outs["eDP-1"].Connected {
		t.Fatalf("expected eDP-1 treated as disconnected when lid closed: %+v", outs["eDP-1"])
	}
	if outs["HDMI-1"].EDID == "" {
		t.Fatalf("expected HDMI-1 still connected")
	}

	// With ignoreLid=true, eDP-1 stays connected.
	outs, err = parseXrandrVerboseWithLid(sampleXrandrVerboseDesk, true, func(string) bool { return true })
	if err != nil {
		t.Fatalf("failed: %v", err)
	}
	if outs["eDP-1"].EDID == "" {
		t.Fatalf("expected eDP-1 kept connected when ignoreLid=true")
	}

	// With only one connected output, closed lid does not disconnect it.
	outs, err = parseXrandrVerboseWithLid(sampleXrandrVerboseMobile, false, func(string) bool { return true })
	if err != nil {
		t.Fatalf("failed: %v", err)
	}
	if outs["eDP-1"].EDID == "" {
		t.Fatalf("expected sole output kept connected even if lid closed")
	}
}

func TestParseXrandrVerboseTransformAndGamma(t *testing.T) {
	t.Parallel()
	sample := `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected 1920x1080+0+0 (0x45) left (normal left inverted right x axis y axis) 344mm x 193mm
	Gamma:      2.0:2.0:1.0
	Transform:  0.500000 0.000000 0.000000
	            0.000000 0.500000 0.000000
	            0.000000 0.000000 1.000000
	           filter: bilinear
	EDID: 
		` + testEDIDLaptop + `
  1920x1080 (0x45) 138.780MHz *current
        h: width  1920 start 1968 end 2000 total 2080 skew    0 clock  66.72KHz
        v: height 1080 start 1090 end 1096 total 1112           clock  60.00Hz
`
	outs, err := parseXrandrVerboseWithLid(sample, true, nil)
	if err != nil {
		t.Fatalf("failed: %v", err)
	}
	edp := outs["eDP-1"]
	if edp.Options["rotate"] != "left" {
		t.Fatalf("expected rotate=left, got %q", edp.Options["rotate"])
	}
	if edp.Options["gamma"] != "0.5:0.5:1.0" {
		t.Fatalf("expected gamma=0.5:0.5:1.0, got %q", edp.Options["gamma"])
	}
	if edp.Options["transform"] != "0.500000,0.000000,0.000000,0.000000,0.500000,0.000000,0.000000,0.000000,1.000000" {
		t.Fatalf("unexpected transform: %q", edp.Options["transform"])
	}
	if edp.Options["filter"] != "bilinear" {
		t.Fatalf("expected filter=bilinear, got %q", edp.Options["filter"])
	}
}

func TestProfileRoundTripAndSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mobileOuts, err := parseXrandrVerboseWithLid(sampleXrandrVerboseMobile, true, nil)
	if err != nil {
		t.Fatalf("parse mobile: %v", err)
	}
	if err := SaveProfile(dir, "mobile", mobileOuts, false); err != nil {
		t.Fatalf("SaveProfile mobile: %v", err)
	}
	// Saving again without force must fail.
	if err := SaveProfile(dir, "mobile", mobileOuts, false); err == nil {
		t.Fatalf("expected overwrite error without force")
	}
	// Overwriting with force succeeds.
	if err := SaveProfile(dir, "mobile", mobileOuts, true); err != nil {
		t.Fatalf("SaveProfile force failed: %v", err)
	}
	// Create symlink default -> mobile.
	if err := os.Symlink("mobile", filepath.Join(dir, "default")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	profiles, err := LoadProfiles(dir)
	if err != nil {
		t.Fatalf("LoadProfiles: %v", err)
	}
	if len(profiles) != 1 || profiles[0].Name != "mobile" {
		t.Fatalf("expected only [mobile] (no symlink dup), got %+v", profiles)
	}
	def, err := LoadProfile(dir, "default")
	if err != nil {
		t.Fatalf("LoadProfile default: %v", err)
	}
	if def.Name != "mobile" {
		t.Fatalf("expected symlink resolved name mobile, got %q", def.Name)
	}
	if !EqualConfig(mobileOuts, def.Config, []string{"crtc"}) {
		t.Fatalf("round-trip mismatch:\ncur=%+v\nloaded=%+v", mobileOuts["eDP-1"].Options, def.Config["eDP-1"].Options)
	}
	// When target doesn't pin crtc, runtime crtc must not cause a false mismatch.
	delete(def.Config["eDP-1"].Options, "crtc")
	if !EqualConfig(mobileOuts, def.Config, nil) {
		t.Fatalf("expected unpinned crtc on target to match current crtc")
	}
	// When target explicitly pins a different crtc, it must mismatch.
	def.Config["eDP-1"].Options["crtc"] = "2"
	if EqualConfig(mobileOuts, def.Config, nil) {
		t.Fatalf("expected mismatched pinned crtc to return false")
	}
}

func TestEDIDMatchingLegacyMD5AndWildcard(t *testing.T) {
	t.Parallel()
	raw, _ := hex.DecodeString(testEDIDLaptop)
	sum := md5.Sum(raw)
	md5Hex := hex.EncodeToString(sum[:])

	cur := NewXrandrOutput("eDP-1", testEDIDLaptop, map[string]string{"mode": "1920x1080"})
	legacy := NewXrandrOutput("eDP-1", md5Hex, map[string]string{"mode": "1920x1080"})
	if !cur.FingerprintEquals(legacy) {
		t.Fatalf("expected legacy MD5 EDID match")
	}

	wild := NewXrandrOutput("eDP-1", testEDIDLaptop[:16]+"*"+testEDIDLaptop[len(testEDIDLaptop)-8:], map[string]string{"mode": "1920x1080"})
	exactP := Profile{Name: "exact", Config: map[string]*XrandrOutput{"eDP-1": cur}}
	wildP := Profile{Name: "wild", Config: map[string]*XrandrOutput{"eDP-1": wild}}

	matched := MatchProfiles(map[string]*XrandrOutput{"eDP-1": cur}, []Profile{wildP, exactP})
	if len(matched) != 2 || matched[0].Name != "exact" || matched[1].Name != "wild" {
		t.Fatalf("expected [exact wild], got %+v", matched)
	}
}

func TestValidateAndPreSave(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, " lead"} {
		if err := ValidateProfileName(bad); err == nil {
			t.Errorf("expected error for invalid profile name %q", bad)
		}
	}
	badCfg := map[string]*XrandrOutput{
		"HDMI-1": NewXrandrOutput("HDMI-1", "", map[string]string{"mode": "1920x1080"}),
	}
	if err := CheckPreSave(badCfg); err == nil {
		t.Fatalf("expected CheckPreSave error for disconnected active output")
	}
}

func TestComputeFBSizeAndBuildApplyCommands(t *testing.T) {
	t.Parallel()
	desk, _ := parseXrandrVerboseWithLid(sampleXrandrVerboseDesk, true, nil)
	w, h, ok := ComputeFBSize(desk)
	if !ok || w != 3840 || h != 1080 {
		t.Fatalf("expected fb 3840x1080, got %dx%d ok=%v", w, h, ok)
	}

	// Rotated vertical monitor.
	rot := map[string]*XrandrOutput{
		"DP-1": NewXrandrOutput("DP-1", testEDIDExternal, map[string]string{"mode": "1920x1080", "rotate": "left", "pos": "0x0"}),
	}
	w, h, ok = ComputeFBSize(rot)
	if !ok || w != 1080 || h != 1920 {
		t.Fatalf("expected rotated fb 1080x1920, got %dx%d ok=%v", w, h, ok)
	}

	// Transition desk -> mobile: HDMI-1 must be disabled first, eDP-1 applied, final --fb 1920x1080.
	mobile, _ := parseXrandrVerboseWithLid(sampleXrandrVerboseMobile, true, nil)
	target := PrepareTargetConfig(desk, mobile)
	cmds, err := BuildApplyCommands(target, desk, []string{"crtc"})
	if err != nil {
		t.Fatalf("BuildApplyCommands failed: %v", err)
	}
	if len(cmds) < 2 {
		t.Fatalf("expected multiple commands, got %v", cmds)
	}
	first := strings.Join(cmds[0], " ")
	if !strings.Contains(first, "--fb 1920x1080") || !strings.Contains(first, "--output HDMI-1 --off") {
		t.Fatalf("expected HDMI-1 disabled with --fb 1920x1080 first, got %q", first)
	}
	last := strings.Join(cmds[len(cmds)-1], " ")
	if last != "--fb 1920x1080" {
		t.Fatalf("expected trailing --fb 1920x1080, got %q", last)
	}
}

type fakeRunner struct {
	verboseOut string
	calls      [][]string
	failOnce   bool
	failedOnce bool
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "xrandr" && len(args) == 2 && args[0] == "-q" && args[1] == "--verbose" {
		return f.verboseOut, nil
	}
	if f.failOnce && !f.failedOnce {
		f.failedOnce = true
		return "", errors.New("transient xrandr error")
	}
	return "", nil
}

func TestBackendAutoSaveApplyRemoveAndRetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	r := &fakeRunner{verboseOut: sampleXrandrVerboseMobile}
	b := &xrandrBackend{
		r:          r,
		profileDir: dir,
		retryDelay: 0,
	}

	if err := b.SaveProfile("mobile", false, false); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	names, err := b.ListProfiles()
	if err != nil || len(names) != 1 || names[0] != "mobile" {
		t.Fatalf("ListProfiles: %v %v", names, err)
	}
	detected, err := b.DetectedProfiles(false)
	if err != nil || len(detected) != 1 || detected[0] != "mobile" {
		t.Fatalf("DetectedProfiles: %v %v", detected, err)
	}

	// Already matching: auto skips without calling applying xrandr commands.
	res, err := b.AutoProfile(domain.DisplayApplyOptions{Skip: []string{"crtc"}})
	if err != nil || res.Profile != "mobile" || res.Changed {
		t.Fatalf("expected unchanged mobile, got %+v err=%v", res, err)
	}

	// Switching to desk with no desk profile falls back to default symlink.
	if err := os.Symlink("mobile", filepath.Join(dir, "default")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	r.verboseOut = sampleXrandrVerboseDesk
	res, err = b.AutoProfile(domain.DisplayApplyOptions{DefaultProfile: "default", DryRun: true, Skip: []string{"crtc"}})
	if err != nil || res.Profile != "mobile" || !res.Fallback || !res.Changed || len(res.Actions) == 0 {
		t.Fatalf("expected dry-run fallback to mobile, got %+v err=%v", res, err)
	}

	// Explicit apply retries transient xrandr error once and succeeds.
	r.failOnce = true
	r.failedOnce = false
	r.calls = nil
	if _, err := b.ApplyProfile("mobile", domain.DisplayApplyOptions{Skip: []string{"crtc"}}); err != nil {
		t.Fatalf("expected ApplyProfile to succeed on retry, got %v", err)
	}
	if !r.failedOnce {
		t.Fatalf("expected transient failure to have been triggered")
	}

	if err := b.RemoveProfile("mobile"); err != nil {
		t.Fatalf("RemoveProfile: %v", err)
	}
	if err := b.RemoveProfile("mobile"); err == nil {
		t.Fatalf("expected error removing missing profile")
	}
}

func TestLoadProfileNotFoundMessage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := LoadProfile(dir, "missing")
	if err == nil {
		t.Fatal("expected error loading missing profile")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected error to wrap os.ErrNotExist, got: %v", err)
	}
	if got := err.Error(); got != `profile "missing" not found` {
		t.Fatalf("error = %q, want %q", got, `profile "missing" not found`)
	}
}

func TestRunXrandrWithRetryCancelDuringWait(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{failOnce: true}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err := runXrandrWithRetry(ctx, r, []string{"--fb", "1920x1080"}, 5*time.Second)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("expected prompt cancellation during retry wait, took %v", elapsed)
	}
	if len(r.calls) != 1 {
		t.Fatalf("expected no retry after cancel, got %d calls", len(r.calls))
	}
}

type statusRunner struct {
	queryOut   string
	queryErr   error
	verboseOut string
	verboseErr error
	calls      [][]string
}

func (s *statusRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func (s *statusRunner) Run(name string, args ...string) (string, error) {
	s.calls = append(s.calls, append([]string{name}, args...))
	if name == "xrandr" && len(args) == 1 && args[0] == "--query" {
		return s.queryOut, s.queryErr
	}
	if name == "xrandr" && len(args) == 2 && args[0] == "-q" && args[1] == "--verbose" {
		return s.verboseOut, s.verboseErr
	}
	return "", nil
}

func TestXrandrStatusSingleVerboseCall(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	desk, err := parseXrandrVerboseWithLid(sampleXrandrVerboseDesk, true, nil)
	if err != nil {
		t.Fatalf("parse desk: %v", err)
	}
	if err := SaveProfile(dir, "desk", desk, false); err != nil {
		t.Fatalf("SaveProfile desk: %v", err)
	}

	r := &fakeRunner{verboseOut: sampleXrandrVerboseDesk}
	b := &xrandrBackend{
		r:          r,
		profileDir: dir,
		lidClosed:  func(string) bool { return false },
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("expected exactly 1 xrandr call, got %d: %v", len(r.calls), r.calls)
	}
	if got := strings.Join(r.calls[0], " "); got != "xrandr -q --verbose" {
		t.Fatalf("expected 'xrandr -q --verbose', got %q", got)
	}
	if st.ActiveProfile != "desk" {
		t.Fatalf("expected active profile desk, got %q (warnings=%v)", st.ActiveProfile, st.Warnings)
	}
	if len(st.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %+v", st.Warnings)
	}
	if len(st.Outputs) != 2 {
		t.Fatalf("expected 2 outputs, got %d: %+v", len(st.Outputs), st.Outputs)
	}

	want := []domain.DisplayOutput{
		{
			Name:       "eDP-1",
			Connected:  true,
			Primary:    true,
			Resolution: "1920x1080",
			Position:   "+1920+0",
			Refresh:    "60.00Hz",
		},
		{
			Name:       "HDMI-1",
			Connected:  true,
			Primary:    false,
			Resolution: "1920x1080",
			Position:   "+0+0",
			Refresh:    "60.00Hz",
		},
	}
	for i, w := range want {
		if st.Outputs[i] != w {
			t.Fatalf("output[%d] = %+v, want %+v", i, st.Outputs[i], w)
		}
	}
}

func TestXrandrStatusSingleVerboseCallDisconnectedAndLidClosed(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{verboseOut: sampleXrandrVerboseMobile}
	b := &xrandrBackend{
		r:          r,
		profileDir: t.TempDir(),
		lidClosed:  func(string) bool { return false },
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("expected 1 xrandr call, got %d: %v", len(r.calls), r.calls)
	}
	if len(st.Outputs) != 2 {
		t.Fatalf("expected 2 outputs, got %d", len(st.Outputs))
	}
	if st.Outputs[1] != (domain.DisplayOutput{Name: "HDMI-1", Connected: false}) {
		t.Fatalf("unexpected disconnected output: %+v", st.Outputs[1])
	}

	// Verify injected lidClosed is honored in Status().
	r2 := &fakeRunner{verboseOut: sampleXrandrVerboseDesk}
	b2 := &xrandrBackend{
		r:          r2,
		profileDir: t.TempDir(),
		lidClosed:  func(name string) bool { return name == "eDP-1" },
	}
	st2, err := b2.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(r2.calls) != 1 {
		t.Fatalf("expected 1 xrandr call, got %d: %v", len(r2.calls), r2.calls)
	}
	if st2.Outputs[0].Connected {
		t.Fatalf("expected eDP-1 disconnected when lidClosed returns true: %+v", st2.Outputs[0])
	}
	if !st2.Outputs[1].Connected {
		t.Fatalf("expected HDMI-1 still connected: %+v", st2.Outputs[1])
	}
}

func TestFormatXrandrPosition(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"0x0":       "+0+0",
		"1920x0":    "+1920+0",
		"-1920x0":   "-1920+0",
		"1920x-100": "+1920-100",
		"invalid":   "invalid",
	}
	for in, want := range cases {
		if got := formatXrandrPosition(in); got != want {
			t.Errorf("formatXrandrPosition(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestXrandrStatusRecordsWarnings(t *testing.T) {
	t.Parallel()
	query := `Screen 0: minimum 320 x 200, current 1920 x 1080, maximum 16384 x 16384
eDP-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 344mm x 193mm
   1920x1080     60.00*+
`
	b := &xrandrBackend{
		r:          &statusRunner{queryOut: query, verboseErr: errors.New("verbose failed")},
		profileDir: t.TempDir(),
	}
	st, err := b.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "verbose failed") {
		t.Fatalf("expected verbose failure warning, got %+v", st.Warnings)
	}
	if len(st.Outputs) != 1 || st.Outputs[0].Name != "eDP-1" || st.Outputs[0].Refresh != "60.00Hz" {
		t.Fatalf("unexpected fallback outputs: %+v", st.Outputs)
	}

	// Unparseable verbose output also falls back to --query with a warning.
	bParse := &xrandrBackend{
		r:          &statusRunner{queryOut: query, verboseOut: "not valid xrandr output"},
		profileDir: t.TempDir(),
	}
	stParse, err := bParse.Status()
	if err != nil {
		t.Fatalf("Status fallback on parse error failed: %v", err)
	}
	if len(stParse.Warnings) != 1 || !strings.Contains(stParse.Warnings[0], "no outputs found") {
		t.Fatalf("expected verbose parse warning, got %+v", stParse.Warnings)
	}

	// When both verbose and fallback --query fail, return an error.
	bBoth := &xrandrBackend{
		r:          &statusRunner{verboseErr: errors.New("verbose down"), queryErr: errors.New("query down")},
		profileDir: t.TempDir(),
	}
	if _, err := bBoth.Status(); err == nil || !strings.Contains(err.Error(), "verbose down") || !strings.Contains(err.Error(), "query down") {
		t.Fatalf("expected combined error when both commands fail, got %v", err)
	}
}

func TestProfileDirWithEnv(t *testing.T) {
	t.Setenv("AUTORANDR_PROFILE_FOLDER", "/process/autorandr")
	t.Setenv("XDG_CONFIG_HOME", "/process/xdg")

	gotCustom := ProfileDirWithEnv(func(k string) string {
		if k == "AUTORANDR_PROFILE_FOLDER" {
			return "  /injected/profiles  "
		}
		return "/injected/xdg"
	})
	if gotCustom != "/injected/profiles" {
		t.Fatalf("expected /injected/profiles, got %q", gotCustom)
	}

	gotXDG := ProfileDirWithEnv(func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return "/injected/xdg"
		}
		return ""
	})
	if gotXDG != filepath.Join("/injected/xdg", "autorandr") {
		t.Fatalf("expected /injected/xdg/autorandr, got %q", gotXDG)
	}
}

func TestXrandrFactoryWithEnv(t *testing.T) {
	t.Setenv("AUTORANDR_PROFILE_FOLDER", "/process/should-not-use")
	t.Setenv("XDG_CONFIG_HOME", "/process/xdg-should-not-use")

	r := &fakeRunner{}
	noDisplay := XrandrFactoryWithEnv(r, func(string) string { return "" })
	if res := noDisplay.Probe(); res.OK {
		t.Fatalf("expected probe failure without DISPLAY, got %+v", res)
	}
	withDisplay := XrandrFactoryWithEnv(r, func(k string) string {
		switch k {
		case "DISPLAY":
			return ":0"
		case "AUTORANDR_PROFILE_FOLDER":
			return "/custom/autorandr"
		}
		return ""
	})
	if res := withDisplay.Probe(); !res.OK {
		t.Fatalf("expected probe OK with DISPLAY, got %+v", res)
	}
	inst, err := withDisplay.New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	if b := inst.(*xrandrBackend); b.profileDir != "/custom/autorandr" {
		t.Fatalf("expected injected profileDir /custom/autorandr, got %q", b.profileDir)
	}

	withXDG := XrandrFactoryWithEnv(r, func(k string) string {
		switch k {
		case "DISPLAY":
			return ":0"
		case "XDG_CONFIG_HOME":
			return "/custom/xdg"
		}
		return ""
	})
	instXDG, err := withXDG.New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	wantXDG := filepath.Join("/custom/xdg", "autorandr")
	if b := instXDG.(*xrandrBackend); b.profileDir != wantXDG {
		t.Fatalf("expected injected profileDir %q, got %q", wantXDG, b.profileDir)
	}
}
