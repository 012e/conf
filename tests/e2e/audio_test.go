//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
	"conf/tests/testkit"
)

func TestAudioPactlFullFlow(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &audioDaemonMu)
	requireTool(t, "pactl")
	err := exec.CommandContext(t.Context(), "pactl", "info").Run()
	requireOrSkip(t, err == nil, "PulseAudio/pipewire-pulse server not reachable: %v", err)

	_, env := testkit.IsolatedConfigOpts(t)
	base := []string{"audio", "--backend", "pactl"}
	baseJSON := []string{"--json", "audio", "--backend", "pactl"}

	// Speaker list / get
	sinks := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "list"), env...).Stdout)
	if len(sinks) == 0 {
		t.Fatal("expected at least one pactl sink")
	}
	origSink := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "get"), env...).Stdout)
	origVol := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "speaker", "set", origSink.Name), env...)
		_ = testkit.RunConf(t, append(base, "volume", "set", strconv.Itoa(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = testkit.RunConf(t, append(base, "mute", mode), env...)
	})

	// Volume absolute, up, down
	v50 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "set", "50%"), env...).Stdout)
	if v50["volume"] != 50 {
		t.Fatalf("volume set 50%% = %d, want 50", v50["volume"])
	}
	v60 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "up", "10%"), env...).Stdout)
	if v60["volume"] != 60 {
		t.Fatalf("volume up 10%% = %d, want 60", v60["volume"])
	}
	v45 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "down", "15%"), env...).Stdout)
	if v45["volume"] != 45 {
		t.Fatalf("volume down 15%% = %d, want 45", v45["volume"])
	}
	volText := testkit.MustRunConf(t, append(base, "volume", "get"), env...)
	if strings.TrimSpace(volText.Stdout) != "45%" {
		t.Errorf("volume get text = %q, want 45%%", volText.Stdout)
	}

	// Mute on / toggle / off
	mOn := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !mOn["muted"] {
		t.Fatalf("expected muted=true after mute on")
	}
	mTog := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "toggle"), env...).Stdout)
	if mTog["muted"] {
		t.Fatalf("expected muted=false after mute toggle")
	}
	mOff := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !mOff["muted"] {
		t.Fatalf("expected muted=true after second mute on")
	}
	testkit.MustRunConf(t, append(base, "mute", "off"), env...)
	mGet := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)
	if mGet["muted"] {
		t.Fatalf("expected muted=false after mute off")
	}

	// Switching output sinks (when >= 2 sinks exist, e.g. e2e_speakers + e2e_headphones)
	requireOrSkip(t, len(sinks) >= 2, "expected at least 2 pactl sinks for switching, got %d", len(sinks))
	other := ""
	for _, s := range sinks {
		if s.Name != origSink.Name {
			other = s.Name
			break
		}
	}
	switched := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "set", other), env...).Stdout)
	if switched.Name != other || !switched.Default {
		t.Fatalf("speaker set %q returned %+v", other, switched)
	}
	cur := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "get"), env...).Stdout)
	if cur.Name != other {
		t.Fatalf("speaker get after switch = %q, want %q", cur.Name, other)
	}

	// Alias resolution via config file
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	cfgBody := "[aliases.audio_outputs]\nfav = \"" + origSink.Name + "\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	aliased := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append([]string{"--config", cfgPath}, append(baseJSON, "speaker", "set", "fav")...), env...).Stdout)
	if aliased.Name != origSink.Name {
		t.Fatalf("alias speaker set 'fav' = %q, want %q", aliased.Name, origSink.Name)
	}

	// Mic sources (skipping *.monitor)
	sources := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "list"), env...).Stdout)
	requireOrSkip(t, len(sources) > 0, "no non-monitor PulseAudio sources configured")
	for _, src := range sources {
		if strings.HasSuffix(src.Name, ".monitor") {
			t.Errorf("mic list unexpectedly included monitor source %q", src.Name)
		}
	}
	origSrc := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "get"), env...).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "mic", "set", origSrc.Name), env...)
	})
	requireOrSkip(t, len(sources) >= 2, "expected at least 2 pactl sources for switching, got %d", len(sources))
	otherSrc := ""
	for _, s := range sources {
		if s.Name != origSrc.Name {
			otherSrc = s.Name
			break
		}
	}
	sw := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "set", otherSrc), env...).Stdout)
	if sw.Name != otherSrc {
		t.Fatalf("mic set %q returned %+v", otherSrc, sw)
	}
	cur = testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "get"), env...).Stdout)
	if cur.Name != otherSrc {
		t.Fatalf("mic get after switch = %q, want %q", cur.Name, otherSrc)
	}
}

func TestAudioWpctlIfAvailable(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &audioDaemonMu)
	requireTool(t, "wpctl")
	err := exec.CommandContext(t.Context(), "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Run()
	requireOrSkip(t, err == nil, "PipeWire/WirePlumber not reachable via wpctl: %v", err)

	_, env := testkit.IsolatedConfigOpts(t)
	base := []string{"audio", "--backend", "wpctl"}
	baseJSON := []string{"--json", "audio", "--backend", "wpctl"}

	origVol := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "volume", "set", strconv.Itoa(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = testkit.RunConf(t, append(base, "mute", mode), env...)
	})

	sinks := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "list"), env...).Stdout)
	if len(sinks) == 0 {
		t.Fatalf("expected at least one wpctl sink")
	}
	origSink := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "get"), env...).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "speaker", "set", origSink.Name), env...)
	})

	requireOrSkip(t, len(sinks) >= 2, "expected at least 2 wpctl sinks for switching, got %d", len(sinks))
	other := ""
	for _, s := range sinks {
		if s.Name != origSink.Name {
			other = s.Name
			break
		}
	}
	switched := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "set", other), env...).Stdout)
	if switched.Name != other || !switched.Default {
		t.Fatalf("wpctl speaker set %q returned %+v", other, switched)
	}
	cur := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "get"), env...).Stdout)
	if cur.Name != other {
		t.Fatalf("wpctl speaker get after switch = %q, want %q", cur.Name, other)
	}

	sources := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "list"), env...).Stdout)
	requireOrSkip(t, len(sources) >= 2, "expected at least 2 wpctl sources for switching, got %d", len(sources))
	origSrc := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "get"), env...).Stdout)
	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "mic", "set", origSrc.Name), env...)
	})
	otherSrc := ""
	for _, s := range sources {
		if s.Name != origSrc.Name {
			otherSrc = s.Name
			break
		}
	}
	sw := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "set", otherSrc), env...).Stdout)
	if sw.Name != otherSrc {
		t.Fatalf("wpctl mic set %q returned %+v", otherSrc, sw)
	}
	cur = testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "get"), env...).Stdout)
	if cur.Name != otherSrc {
		t.Fatalf("wpctl mic get after switch = %q, want %q", cur.Name, otherSrc)
	}

	// Volume set, up, down, and mute on / toggle / off against live PipeWire/WirePlumber.
	// Start at 45% rather than WirePlumber's default 40% so set actually mutates the sink.
	v := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "set", "45%"), env...).Stdout)
	if v["volume"] != 45 {
		t.Fatalf("wpctl volume set 45%% = %d, want 45", v["volume"])
	}
	v = testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "up", "10%"), env...).Stdout)
	if v["volume"] != 55 {
		t.Fatalf("wpctl volume up 10%% = %d, want 55", v["volume"])
	}
	v = testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "down", "15%"), env...).Stdout)
	if v["volume"] != 40 {
		t.Fatalf("wpctl volume down 15%% = %d, want 40", v["volume"])
	}
	m := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !m["muted"] {
		t.Fatalf("wpctl mute on did not mute")
	}
	m = testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "toggle"), env...).Stdout)
	if m["muted"] {
		t.Fatalf("wpctl mute toggle did not unmute")
	}
	testkit.MustRunConf(t, append(base, "mute", "on"), env...)
	m = testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "off"), env...).Stdout)
	if m["muted"] {
		t.Fatalf("wpctl mute off did not unmute")
	}
}

func TestAudioPactlMatchingAliasesAndErrors(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &audioDaemonMu)
	requireTool(t, "pactl")
	err := exec.CommandContext(t.Context(), "pactl", "info").Run()
	requireOrSkip(t, err == nil, "PulseAudio/pipewire-pulse server not reachable: %v", err)

	_, env := testkit.IsolatedConfigOpts(t)
	base := []string{"audio", "--backend", "pactl"}
	baseJSON := []string{"--json", "audio", "--backend", "pactl"}

	origSink := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "get"), env...).Stdout)
	origVol := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	sinks := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "list"), env...).Stdout)
	sources := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "list"), env...).Stdout)

	var origSrc string
	if len(sources) > 0 {
		origSrc = testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "get"), env...).Stdout).Name
	}

	t.Cleanup(func() {
		_ = testkit.RunConf(t, append(base, "speaker", "set", origSink.Name), env...)
		if origSrc != "" {
			_ = testkit.RunConf(t, append(base, "mic", "set", origSrc), env...)
		}
		_ = testkit.RunConf(t, append(base, "volume", "set", strconv.Itoa(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = testkit.RunConf(t, append(base, "mute", mode), env...)
	})

	// Ratio volume format (0.5 -> 50%) and invalid volume spec.
	vRatio := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, append(baseJSON, "volume", "set", "0.5"), env...).Stdout)
	if vRatio["volume"] != 50 {
		t.Fatalf("volume set 0.5 = %d, want 50", vRatio["volume"])
	}
	badVol := testkit.RunConf(t, append(baseJSON, "volume", "set", "loud"), env...)
	testkit.AssertCleanJSONError(t, badVol, 1, "")
	badRelPlus := testkit.RunConf(t, append(baseJSON, "volume", "set", "+10%"), env...)
	testkit.AssertCleanJSONError(t, badRelPlus, 1, "relative adjustments are not supported")
	badRelMinus := testkit.RunConf(t, append(baseJSON, "volume", "set", "-10%"), env...)
	testkit.AssertCleanJSONError(t, badRelMinus, 2, "unknown shorthand flag")

	// Text output headers for speaker list and mic list.
	outListTxt := testkit.MustRunConf(t, append(base, "speaker", "list"), env...).Stdout
	for _, col := range []string{"ID", "VOL", "DEVICE", "NAME", origSink.Name} {
		if !strings.Contains(outListTxt, col) {
			t.Errorf("speaker list text missing %q:\n%s", col, outListTxt)
		}
	}

	requireOrSkip(t, len(sinks) >= 2, "expected at least 2 pactl sinks for matching tests, got %d", len(sinks))
	// Substring/description matching for e2e_headphones.
	swOut := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "speaker", "set", "Headphones"), env...).Stdout)
	if !strings.Contains(strings.ToLower(swOut.Description+swOut.Name), "headphone") {
		t.Fatalf("substring speaker set Headphones returned %+v", swOut)
	}

	// Ambiguous query fails cleanly.
	amb := testkit.RunConf(t, append(baseJSON, "speaker", "set", "e2e_"), env...)
	testkit.AssertCleanJSONError(t, amb, 1, "ambiguous")

	// Unknown device fails cleanly.
	unk := testkit.RunConf(t, append(baseJSON, "speaker", "set", "no-such-sink-xyz"), env...)
	testkit.AssertCleanJSONError(t, unk, 1, "")

	requireOrSkip(t, len(sources) >= 2, "expected at least 2 pactl sources for matching tests, got %d", len(sources))
	inListTxt := testkit.MustRunConf(t, append(base, "mic", "list"), env...).Stdout
	for _, col := range []string{"ID", "VOL", "DEVICE", "NAME", origSrc} {
		if !strings.Contains(inListTxt, col) {
			t.Errorf("mic list text missing %q:\n%s", col, inListTxt)
		}
	}

	swIn := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append(baseJSON, "mic", "set", "Mic_B"), env...).Stdout)
	if !strings.Contains(strings.ToLower(swIn.Description+swIn.Name), "mic_b") {
		t.Fatalf("substring mic set Mic_B returned %+v", swIn)
	}

	// [aliases.audio_inputs] resolution via config file.
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	cfgBody := "[aliases.audio_inputs]\nmainmic = \"" + origSrc + "\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	aliased := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, append([]string{"--config", cfgPath}, append(baseJSON, "mic", "set", "mainmic")...), env...).Stdout)
	if aliased.Name != origSrc {
		t.Fatalf("alias mic set mainmic = %q, want %q", aliased.Name, origSrc)
	}
}

func TestAudioAmixerLifecycleAndFallback(t *testing.T) {
	t.Parallel()
	skipInVM(t)
	lockResource(t, &audioDaemonMu)
	requireTool(t, "amixer")
	amixerPath, err := exec.LookPath("amixer")
	requireOrSkip(t, err == nil, "amixer not found in PATH: %v", err)
	err = exec.CommandContext(t.Context(), "amixer", "sget", "Master").Run()
	requireOrSkip(t, err == nil, "ALSA Master control not reachable via amixer: %v", err)

	_, env := testkit.IsolatedConfigOpts(t)

	// Capture initial state and restore on cleanup.
	origVol := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "get"}, env...).Stdout)["volume"]
	origMute := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "get"}, env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = testkit.RunConf(t, []string{"audio", "--backend", "amixer", "volume", "set", strconv.Itoa(origVol) + "%"}, env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = testkit.RunConf(t, []string{"audio", "--backend", "amixer", "mute", mode}, env...)
	})

	// Volume set/up/down with real amixer --backend amixer.
	v65 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "set", "65%"}, env...).Stdout)
	if v65["volume"] != 65 {
		t.Fatalf("amixer volume set 65%% = %d, want 65", v65["volume"])
	}
	v75 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "up", "10%"}, env...).Stdout)
	if v75["volume"] != 75 {
		t.Fatalf("amixer volume up 10%% = %d, want 75", v75["volume"])
	}
	v60 := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "down", "15%"}, env...).Stdout)
	if v60["volume"] != 60 {
		t.Fatalf("amixer volume down 15%% = %d, want 60", v60["volume"])
	}

	// Mute on / toggle / off.
	if m := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "on"}, env...).Stdout); !m["muted"] {
		t.Fatalf("amixer mute on failed")
	}
	if m := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "toggle"}, env...).Stdout); m["muted"] {
		t.Fatalf("amixer mute toggle failed")
	}
	testkit.MustRunConf(t, []string{"audio", "--backend", "amixer", "mute", "on"}, env...)
	if m := testkit.MustJSON[map[string]bool](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "off"}, env...).Stdout); m["muted"] {
		t.Fatalf("amixer mute off failed")
	}

	// Speaker list / get.
	sinks := testkit.MustJSON[[]domain.AudioDevice](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "speaker", "list"}, env...).Stdout)
	if len(sinks) != 1 || sinks[0].Name != "Master" {
		t.Fatalf("amixer speaker list = %+v, want [Master]", sinks)
	}
	outGet := testkit.MustJSON[domain.AudioDevice](t, testkit.MustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "speaker", "get"}, env...).Stdout)
	if outGet.Name != "Master" {
		t.Fatalf("amixer speaker get = %+v, want Master", outGet)
	}

	// Unsupported switcher ops fail cleanly in JSON mode.
	for _, args := range [][]string{
		{"--json", "audio", "--backend", "amixer", "speaker", "set", "foo"},
		{"--json", "audio", "--backend", "amixer", "mic", "list"},
		{"--json", "audio", "--backend", "amixer", "mic", "get"},
		{"--json", "audio", "--backend", "amixer", "mic", "set", "foo"},
	} {
		r := testkit.RunConf(t, args, env...)
		testkit.AssertCleanJSONError(t, r, 1, "does not support switching devices or listing microphones")
	}

	// Auto-fallback to real amixer when wpctl and pactl are absent from PATH.
	fallbackBin := t.TempDir()
	if err := os.Symlink(amixerPath, filepath.Join(fallbackBin, "amixer")); err != nil {
		t.Fatal(err)
	}
	fallbackEnv := testkit.ExtendEnv(env, testkit.WithEnv("PATH", fallbackBin))
	doc := testkit.MustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, testkit.MustRunConf(t, []string{"--json", "doctor"}, fallbackEnv...).Stdout)
	for _, dr := range doc.Domains {
		if dr.Domain == "audio" && dr.Selected != "amixer" {
			t.Fatalf("expected auto-fallback audio selected=amixer, got %q", dr.Selected)
		}
	}
	autoVol := testkit.MustJSON[map[string]int](t, testkit.MustRunConf(t, []string{"--json", "audio", "volume", "get"}, fallbackEnv...).Stdout)
	if autoVol["volume"] != 60 {
		t.Fatalf("auto-fallback audio volume get = %d, want 60", autoVol["volume"])
	}
}
