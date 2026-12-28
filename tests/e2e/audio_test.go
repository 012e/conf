//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
	"conf/internal/registry"
)

func TestAudioPactlFullFlow(t *testing.T) {
	requireTool(t, "pactl")
	if err := exec.Command("pactl", "info").Run(); err != nil {
		t.Skipf("PulseAudio/pipewire-pulse server not reachable: %v", err)
	}

	_, env := isolatedConfigOpts(t)
	base := []string{"audio", "--backend", "pactl"}
	baseJSON := []string{"--json", "audio", "--backend", "pactl"}

	// Output list / get
	sinks := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "list"), env...).Stdout)
	if len(sinks) == 0 {
		t.Fatal("expected at least one pactl sink")
	}
	origSink := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "get"), env...).Stdout)
	origVol := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = runConf(t, append(base, "output", "set", origSink.Name), env...)
		_ = runConf(t, append(base, "volume", "set", intStr(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = runConf(t, append(base, "mute", mode), env...)
	})

	// Volume absolute, up, down
	v50 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "50%"), env...).Stdout)
	if v50["volume"] != 50 {
		t.Fatalf("volume set 50%% = %d, want 50", v50["volume"])
	}
	v60 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "up", "10%"), env...).Stdout)
	if v60["volume"] != 60 {
		t.Fatalf("volume up 10%% = %d, want 60", v60["volume"])
	}
	v45 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "down", "15%"), env...).Stdout)
	if v45["volume"] != 45 {
		t.Fatalf("volume down 15%% = %d, want 45", v45["volume"])
	}
	volText := mustRunConf(t, append(base, "volume", "get"), env...)
	if strings.TrimSpace(volText.Stdout) != "45%" {
		t.Errorf("volume get text = %q, want 45%%", volText.Stdout)
	}

	// Mute on / toggle / off
	mOn := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !mOn["muted"] {
		t.Fatalf("expected muted=true after mute on")
	}
	mTog := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "toggle"), env...).Stdout)
	if mTog["muted"] {
		t.Fatalf("expected muted=false after mute toggle")
	}
	mOff := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !mOff["muted"] {
		t.Fatalf("expected muted=true after second mute on")
	}
	mustRunConf(t, append(base, "mute", "off"), env...)
	mGet := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)
	if mGet["muted"] {
		t.Fatalf("expected muted=false after mute off")
	}

	// Switching output sinks (when >= 2 sinks exist, e.g. e2e_speakers + e2e_headphones)
	if len(sinks) >= 2 {
		other := ""
		for _, s := range sinks {
			if s.Name != origSink.Name {
				other = s.Name
				break
			}
		}
		switched := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "set", other), env...).Stdout)
		if switched.Name != other || !switched.Default {
			t.Fatalf("output set %q returned %+v", other, switched)
		}
		cur := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "get"), env...).Stdout)
		if cur.Name != other {
			t.Fatalf("output get after switch = %q, want %q", cur.Name, other)
		}

		// Alias resolution via config file
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		cfgBody := "[aliases.audio_outputs]\nfav = \"" + origSink.Name + "\"\n"
		if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
			t.Fatal(err)
		}
		aliased := mustJSON[domain.AudioDevice](t, mustRunConf(t, append([]string{"--config", cfgPath}, append(baseJSON, "output", "set", "fav")...), env...).Stdout)
		if aliased.Name != origSink.Name {
			t.Fatalf("alias output set 'fav' = %q, want %q", aliased.Name, origSink.Name)
		}
	}

	// Input sources (skipping *.monitor)
	sources := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "list"), env...).Stdout)
	if len(sources) == 0 {
		t.Skip("no non-monitor PulseAudio sources configured")
	}
	for _, src := range sources {
		if strings.HasSuffix(src.Name, ".monitor") {
			t.Errorf("input list unexpectedly included monitor source %q", src.Name)
		}
	}
	origSrc := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "get"), env...).Stdout)
	t.Cleanup(func() {
		_ = runConf(t, append(base, "input", "set", origSrc.Name), env...)
	})
	if len(sources) >= 2 {
		otherSrc := ""
		for _, s := range sources {
			if s.Name != origSrc.Name {
				otherSrc = s.Name
				break
			}
		}
		sw := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "set", otherSrc), env...).Stdout)
		if sw.Name != otherSrc {
			t.Fatalf("input set %q returned %+v", otherSrc, sw)
		}
		cur := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "get"), env...).Stdout)
		if cur.Name != otherSrc {
			t.Fatalf("input get after switch = %q, want %q", cur.Name, otherSrc)
		}
	}
}

func TestAudioWpctlIfAvailable(t *testing.T) {
	requireTool(t, "wpctl")
	if err := exec.Command("wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Run(); err != nil {
		t.Skipf("PipeWire/WirePlumber not reachable via wpctl: %v", err)
	}

	_, env := isolatedConfigOpts(t)
	base := []string{"audio", "--backend", "wpctl"}
	baseJSON := []string{"--json", "audio", "--backend", "wpctl"}

	origVol := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = runConf(t, append(base, "volume", "set", intStr(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = runConf(t, append(base, "mute", mode), env...)
	})

	sinks := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "list"), env...).Stdout)
	if len(sinks) == 0 {
		t.Fatalf("expected at least one wpctl sink")
	}
	origSink := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "get"), env...).Stdout)
	t.Cleanup(func() {
		_ = runConf(t, append(base, "output", "set", origSink.Name), env...)
	})

	if len(sinks) >= 2 {
		other := ""
		for _, s := range sinks {
			if s.Name != origSink.Name {
				other = s.Name
				break
			}
		}
		switched := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "set", other), env...).Stdout)
		if switched.Name != other || !switched.Default {
			t.Fatalf("wpctl output set %q returned %+v", other, switched)
		}
		cur := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "get"), env...).Stdout)
		if cur.Name != other {
			t.Fatalf("wpctl output get after switch = %q, want %q", cur.Name, other)
		}
	}

	sources := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "list"), env...).Stdout)
	if len(sources) >= 2 {
		origSrc := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "get"), env...).Stdout)
		t.Cleanup(func() {
			_ = runConf(t, append(base, "input", "set", origSrc.Name), env...)
		})
		otherSrc := ""
		for _, s := range sources {
			if s.Name != origSrc.Name {
				otherSrc = s.Name
				break
			}
		}
		sw := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "set", otherSrc), env...).Stdout)
		if sw.Name != otherSrc {
			t.Fatalf("wpctl input set %q returned %+v", otherSrc, sw)
		}
		cur := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "get"), env...).Stdout)
		if cur.Name != otherSrc {
			t.Fatalf("wpctl input get after switch = %q, want %q", cur.Name, otherSrc)
		}
	}

	// Volume set, up, down, and mute on / toggle / off against live PipeWire/WirePlumber.
	v := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "40%"), env...).Stdout)
	if v["volume"] != 40 {
		t.Fatalf("wpctl volume set 40%% = %d, want 40", v["volume"])
	}
	v = mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "up", "10%"), env...).Stdout)
	if v["volume"] != 50 {
		t.Fatalf("wpctl volume up 10%% = %d, want 50", v["volume"])
	}
	v = mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "down", "15%"), env...).Stdout)
	if v["volume"] != 35 {
		t.Fatalf("wpctl volume down 15%% = %d, want 35", v["volume"])
	}
	m := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
	if !m["muted"] {
		t.Fatalf("wpctl mute on did not mute")
	}
	m = mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "toggle"), env...).Stdout)
	if m["muted"] {
		t.Fatalf("wpctl mute toggle did not unmute")
	}
	mustRunConf(t, append(base, "mute", "on"), env...)
	m = mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "off"), env...).Stdout)
	if m["muted"] {
		t.Fatalf("wpctl mute off did not unmute")
	}
}

func TestAudioPactlMatchingAliasesAndErrors(t *testing.T) {
	requireTool(t, "pactl")
	if err := exec.Command("pactl", "info").Run(); err != nil {
		t.Skipf("PulseAudio/pipewire-pulse server not reachable: %v", err)
	}

	_, env := isolatedConfigOpts(t)
	base := []string{"audio", "--backend", "pactl"}
	baseJSON := []string{"--json", "audio", "--backend", "pactl"}

	origSink := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "get"), env...).Stdout)
	origVol := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "get"), env...).Stdout)["volume"]
	origMute := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "get"), env...).Stdout)["muted"]
	sinks := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "list"), env...).Stdout)
	sources := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "list"), env...).Stdout)

	var origSrc string
	if len(sources) > 0 {
		origSrc = mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "get"), env...).Stdout).Name
	}

	t.Cleanup(func() {
		_ = runConf(t, append(base, "output", "set", origSink.Name), env...)
		if origSrc != "" {
			_ = runConf(t, append(base, "input", "set", origSrc), env...)
		}
		_ = runConf(t, append(base, "volume", "set", intStr(origVol)+"%"), env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = runConf(t, append(base, "mute", mode), env...)
	})

	// Ratio volume format (0.5 -> 50%) and invalid volume spec.
	vRatio := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "0.5"), env...).Stdout)
	if vRatio["volume"] != 50 {
		t.Fatalf("volume set 0.5 = %d, want 50", vRatio["volume"])
	}
	badVol := runConf(t, append(baseJSON, "volume", "set", "loud"), env...)
	assertCleanJSONError(t, badVol, 1, "")
	badRelPlus := runConf(t, append(baseJSON, "volume", "set", "+10%"), env...)
	assertCleanJSONError(t, badRelPlus, 1, "relative adjustments are not supported")
	badRelMinus := runConf(t, append(baseJSON, "volume", "set", "-10%"), env...)
	assertCleanJSONError(t, badRelMinus, 2, "unknown shorthand flag")

	// Text output headers for output list and input list.
	outListTxt := mustRunConf(t, append(base, "output", "list"), env...).Stdout
	for _, col := range []string{"ID", "VOL", "DEVICE", "NAME", origSink.Name} {
		if !strings.Contains(outListTxt, col) {
			t.Errorf("output list text missing %q:\n%s", col, outListTxt)
		}
	}

	if len(sinks) >= 2 {
		// Substring/description matching for e2e_headphones.
		swOut := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "output", "set", "Headphones"), env...).Stdout)
		if !strings.Contains(strings.ToLower(swOut.Description+swOut.Name), "headphone") {
			t.Fatalf("substring output set Headphones returned %+v", swOut)
		}

		// Ambiguous query fails cleanly.
		amb := runConf(t, append(baseJSON, "output", "set", "e2e_"), env...)
		assertCleanJSONError(t, amb, 1, "ambiguous")
	}

	// Unknown device fails cleanly.
	unk := runConf(t, append(baseJSON, "output", "set", "no-such-sink-xyz"), env...)
	assertCleanJSONError(t, unk, 1, "")

	if len(sources) >= 2 {
		inListTxt := mustRunConf(t, append(base, "input", "list"), env...).Stdout
		for _, col := range []string{"ID", "VOL", "DEVICE", "NAME", origSrc} {
			if !strings.Contains(inListTxt, col) {
				t.Errorf("input list text missing %q:\n%s", col, inListTxt)
			}
		}

		swIn := mustJSON[domain.AudioDevice](t, mustRunConf(t, append(baseJSON, "input", "set", "Mic_B"), env...).Stdout)
		if !strings.Contains(strings.ToLower(swIn.Description+swIn.Name), "mic_b") {
			t.Fatalf("substring input set Mic_B returned %+v", swIn)
		}

		// [aliases.audio_inputs] resolution via config file.
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		cfgBody := "[aliases.audio_inputs]\nmainmic = \"" + origSrc + "\"\n"
		if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
			t.Fatal(err)
		}
		aliased := mustJSON[domain.AudioDevice](t, mustRunConf(t, append([]string{"--config", cfgPath}, append(baseJSON, "input", "set", "mainmic")...), env...).Stdout)
		if aliased.Name != origSrc {
			t.Fatalf("alias input set mainmic = %q, want %q", aliased.Name, origSrc)
		}
	}
}

func TestAudioAmixerLifecycleAndFallback(t *testing.T) {
	requireTool(t, "amixer")
	amixerPath, err := exec.LookPath("amixer")
	if err != nil {
		t.Skipf("amixer not found in PATH: %v", err)
	}
	if err := exec.Command("amixer", "sget", "Master").Run(); err != nil {
		t.Skipf("ALSA Master control not reachable via amixer: %v", err)
	}

	_, env := isolatedConfigOpts(t)

	// Capture initial state and restore on cleanup.
	origVol := mustJSON[map[string]int](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "get"}, env...).Stdout)["volume"]
	origMute := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "get"}, env...).Stdout)["muted"]
	t.Cleanup(func() {
		_ = runConf(t, []string{"audio", "--backend", "amixer", "volume", "set", intStr(origVol) + "%"}, env...)
		mode := "off"
		if origMute {
			mode = "on"
		}
		_ = runConf(t, []string{"audio", "--backend", "amixer", "mute", mode}, env...)
	})

	// Volume set/up/down with real amixer --backend amixer.
	v65 := mustJSON[map[string]int](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "set", "65%"}, env...).Stdout)
	if v65["volume"] != 65 {
		t.Fatalf("amixer volume set 65%% = %d, want 65", v65["volume"])
	}
	v75 := mustJSON[map[string]int](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "up", "10%"}, env...).Stdout)
	if v75["volume"] != 75 {
		t.Fatalf("amixer volume up 10%% = %d, want 75", v75["volume"])
	}
	v60 := mustJSON[map[string]int](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "volume", "down", "15%"}, env...).Stdout)
	if v60["volume"] != 60 {
		t.Fatalf("amixer volume down 15%% = %d, want 60", v60["volume"])
	}

	// Mute on / toggle / off.
	if m := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "on"}, env...).Stdout); !m["muted"] {
		t.Fatalf("amixer mute on failed")
	}
	if m := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "toggle"}, env...).Stdout); m["muted"] {
		t.Fatalf("amixer mute toggle failed")
	}
	mustRunConf(t, []string{"audio", "--backend", "amixer", "mute", "on"}, env...)
	if m := mustJSON[map[string]bool](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "mute", "off"}, env...).Stdout); m["muted"] {
		t.Fatalf("amixer mute off failed")
	}

	// Output list / get.
	sinks := mustJSON[[]domain.AudioDevice](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "output", "list"}, env...).Stdout)
	if len(sinks) != 1 || sinks[0].Name != "Master" {
		t.Fatalf("amixer output list = %+v, want [Master]", sinks)
	}
	outGet := mustJSON[domain.AudioDevice](t, mustRunConf(t, []string{"--json", "audio", "--backend", "amixer", "output", "get"}, env...).Stdout)
	if outGet.Name != "Master" {
		t.Fatalf("amixer output get = %+v, want Master", outGet)
	}

	// Unsupported switcher ops fail cleanly in JSON mode.
	for _, args := range [][]string{
		{"--json", "audio", "--backend", "amixer", "output", "set", "foo"},
		{"--json", "audio", "--backend", "amixer", "input", "list"},
		{"--json", "audio", "--backend", "amixer", "input", "get"},
		{"--json", "audio", "--backend", "amixer", "input", "set", "foo"},
	} {
		r := runConf(t, args, env...)
		assertCleanJSONError(t, r, 1, "does not support switching devices or listing inputs")
	}

	// Auto-fallback to real amixer when wpctl and pactl are absent from PATH.
	fallbackBin := t.TempDir()
	if err := os.Symlink(amixerPath, filepath.Join(fallbackBin, "amixer")); err != nil {
		t.Fatal(err)
	}
	fallbackEnv := append(append([]envOption(nil), env...), withEnv("PATH", fallbackBin))
	doc := mustJSON[struct {
		Domains []registry.DomainReport `json:"domains"`
	}](t, mustRunConf(t, []string{"--json", "doctor"}, fallbackEnv...).Stdout)
	for _, dr := range doc.Domains {
		if dr.Domain == "audio" && dr.Selected != "amixer" {
			t.Fatalf("expected auto-fallback audio selected=amixer, got %q", dr.Selected)
		}
	}
	autoVol := mustJSON[map[string]int](t, mustRunConf(t, []string{"--json", "audio", "volume", "get"}, fallbackEnv...).Stdout)
	if autoVol["volume"] != 60 {
		t.Fatalf("auto-fallback audio volume get = %d, want 60", autoVol["volume"])
	}
}
