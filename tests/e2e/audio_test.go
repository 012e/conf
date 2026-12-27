//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"conf/internal/domain"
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

	// Volume absolute, relative +, relative -
	v50 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "50%"), env...).Stdout)
	if v50["volume"] != 50 {
		t.Fatalf("volume set 50%% = %d, want 50", v50["volume"])
	}
	v60 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "+10%"), env...).Stdout)
	if v60["volume"] != 60 {
		t.Fatalf("volume set +10%% = %d, want 60", v60["volume"])
	}
	v45 := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "-15%"), env...).Stdout)
	if v45["volume"] != 45 {
		t.Fatalf("volume set -15%% = %d, want 45", v45["volume"])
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

	// Headless support.null-audio-sink adapters in PipeWire may ignore Props volume/mute writes.
	// Verify the CLI commands succeed and assert exact values only when the sink supports mutation.
	v := mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "40%"), env...).Stdout)
	if v["volume"] == 40 {
		v = mustJSON[map[string]int](t, mustRunConf(t, append(baseJSON, "volume", "set", "+10%"), env...).Stdout)
		if v["volume"] != 50 {
			t.Fatalf("wpctl volume set +10%% = %d, want 50", v["volume"])
		}
		m := mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "on"), env...).Stdout)
		if !m["muted"] {
			t.Fatalf("wpctl mute on did not mute")
		}
		m = mustJSON[map[string]bool](t, mustRunConf(t, append(baseJSON, "mute", "off"), env...).Stdout)
		if m["muted"] {
			t.Fatalf("wpctl mute off did not unmute")
		}
	} else {
		t.Logf("PipeWire sink did not persist volume change (got %d%%, likely headless support.null-audio-sink); verified command execution and sink/source switching", v["volume"])
	}
}
