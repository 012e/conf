package audio

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	wpctlBackendName      = "wpctl"
	wpctlDefaultSink      = "@DEFAULT_AUDIO_SINK@"
	wpctlVolumeLimit      = "1.5"
	wpctlMutationAttempts = 3
	wpctlSettleAttempts   = 10
	wpctlSettleRetryWait  = 50 * time.Millisecond
)

var (
	reWpctlVol  = regexp.MustCompile(`Volume:\s*([0-9.]+)(\s+\[MUTED\])?`)
	reWpctlNode = regexp.MustCompile(`^(\*?)\s*(\d+)\.\s+(.*?)(?:\s+\[vol:\s*([0-9.]+)(\s+MUTED)?\])?$`)
)

// WpctlFactory returns the registry factory for WirePlumber/PipeWire's wpctl backend.
func WpctlFactory(r execx.Runner) registry.Factory[domain.Audio] {
	return registry.Factory[domain.Audio]{
		Name:     wpctlBackendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, wpctlBackendName); !ok {
				return registry.Fail("wpctl not found in PATH")
			}
			if _, err := r.Run(wpctlBackendName, "get-volume", wpctlDefaultSink); err != nil {
				return registry.Fail("wpctl cannot reach PipeWire/WirePlumber: " + err.Error())
			}
			return registry.OK("wpctl connected to PipeWire/WirePlumber")
		},
		New: func() (domain.Audio, error) {
			return &wpctlBackend{r: r}, nil
		},
	}
}

type wpctlBackend struct {
	r execx.Runner
}

var (
	_ domain.Audio         = (*wpctlBackend)(nil)
	_ domain.AudioSwitcher = (*wpctlBackend)(nil)
)

func (b *wpctlBackend) getVolume() (int, bool, error) {
	out, err := b.r.Run(wpctlBackendName, "get-volume", wpctlDefaultSink)
	if err != nil {
		return 0, false, err
	}
	return ParseWpctlVolume(out)
}

// ParseWpctlVolume parses output such as "Volume: 0.60" or "Volume: 0.60 [MUTED]".
func ParseWpctlVolume(out string) (int, bool, error) {
	m := reWpctlVol.FindStringSubmatch(strings.TrimSpace(out))
	if m == nil {
		return 0, false, fmt.Errorf("unexpected wpctl volume output: %q", strings.TrimSpace(out))
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false, err
	}
	return int(math.Round(f * 100)), strings.Contains(m[2], "MUTED"), nil
}

// ParseWpctlStatus extracts sink or source entries from `wpctl status` output.
func ParseWpctlStatus(out, section string) []domain.AudioDevice {
	var devices []domain.AudioDevice
	inAudio := false
	inTarget := false

	for raw := range strings.SplitSeq(out, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "Audio" {
			inAudio = true
			inTarget = false
			continue
		}
		if inAudio && (trimmed == "Video" || trimmed == "Settings") {
			break
		}
		if !inAudio {
			continue
		}

		clean := strings.TrimLeft(trimmed, "│├└─ ")
		clean = strings.TrimSpace(clean)
		if before, ok := strings.CutSuffix(clean, ":"); ok {
			inTarget = strings.EqualFold(before, section)
			continue
		}
		if !inTarget || clean == "" {
			continue
		}

		m := reWpctlNode.FindStringSubmatch(clean)
		if m == nil {
			continue
		}
		vol := 0
		if m[4] != "" {
			if f, err := strconv.ParseFloat(m[4], 64); err == nil {
				vol = int(math.Round(f * 100))
			}
		}
		devices = append(devices, domain.AudioDevice{
			ID:          m[2],
			Name:        m[2],
			Description: strings.TrimSpace(m[3]),
			Volume:      vol,
			Muted:       strings.Contains(m[5], "MUTED"),
			Default:     m[1] == "*",
		})
	}
	return devices
}

func (b *wpctlBackend) enrichNodeName(dev *domain.AudioDevice) {
	out, err := b.r.Run(wpctlBackendName, "inspect", dev.ID)
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*"))
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "node.name ="); ok {
			dev.Name = strings.Trim(strings.TrimSpace(after), `"`)
		} else if after, ok := strings.CutPrefix(line, "node.description ="); ok {
			desc := strings.Trim(strings.TrimSpace(after), `"`)
			if desc != "" {
				dev.Description = desc
			}
		}
	}
}

func (b *wpctlBackend) listSection(section string) ([]domain.AudioDevice, error) {
	out, err := b.r.Run(wpctlBackendName, "status")
	if err != nil {
		return nil, err
	}
	devs := ParseWpctlStatus(out, section)
	for i := range devs {
		b.enrichNodeName(&devs[i])
	}
	return devs, nil
}

func (b *wpctlBackend) ListSinks() ([]domain.AudioDevice, error) {
	return b.listSection("Sinks")
}

func (b *wpctlBackend) ListSources() ([]domain.AudioDevice, error) {
	return b.listSection("Sources")
}

func (b *wpctlBackend) Status() (domain.AudioStatus, error) {
	vol, muted, err := b.getVolume()
	if err != nil {
		return domain.AudioStatus{}, err
	}
	st := domain.AudioStatus{
		Backend: wpctlBackendName,
		Volume:  vol,
		Muted:   muted,
	}
	out, err := b.r.Run(wpctlBackendName, "status")
	if err != nil {
		st.Warnings = append(st.Warnings, "wpctl status: "+err.Error())
		return st, nil //nolint:nilerr // gracefully degrade wpctl status failures into non-fatal Status.Warnings
	}
	sinks := ParseWpctlStatus(out, "Sinks")
	for i := range sinks {
		if sinks[i].Default {
			s := sinks[i]
			b.enrichNodeName(&s)
			s.Volume = vol
			s.Muted = muted
			st.Sink = &s
			break
		}
	}
	sources := ParseWpctlStatus(out, "Sources")
	for i := range sources {
		if sources[i].Default {
			src := sources[i]
			b.enrichNodeName(&src)
			st.Source = &src
			break
		}
	}
	return st, nil
}

// runAndWaitVolume executes a wpctl mutation and polls `wpctl get-volume`
// because `wpctl set-volume` / `wpctl set-mute` exit as soon as the PipeWire
// param request is queued, before PipeWire's audio thread flushes the updated
// state. If the first attempt never settles (e.g. a dropped or overwritten
// route update), it retries the mutation once.
func (b *wpctlBackend) runAndWaitVolume(run func() error, settled func(vol int, muted bool) bool) (int, bool, error) {
	var (
		vol   int
		muted bool
		err   error
	)
	for range wpctlMutationAttempts {
		if err := run(); err != nil {
			return 0, false, err
		}
		for i := range wpctlSettleAttempts {
			vol, muted, err = b.getVolume()
			if err != nil {
				return 0, false, err
			}
			if settled == nil || settled(vol, muted) {
				return vol, muted, nil
			}
			if i+1 < wpctlSettleAttempts {
				time.Sleep(wpctlSettleRetryWait)
			}
		}
	}
	return vol, muted, nil
}

func (b *wpctlBackend) SetVolume(percent int) (int, error) {
	if err := validateVolumePercent(percent); err != nil {
		return 0, err
	}
	arg := fmt.Sprintf("%d%%", percent)
	vol, _, err := b.runAndWaitVolume(func() error {
		_, err := b.r.Run(wpctlBackendName, "set-volume", "-l", wpctlVolumeLimit, wpctlDefaultSink, arg)
		return err
	}, func(v int, _ bool) bool {
		return v == percent
	})
	return vol, err
}

func (b *wpctlBackend) AdjustVolume(delta int) (int, error) {
	beforeVol, _, beforeErr := b.getVolume()
	var arg string
	if delta >= 0 {
		arg = fmt.Sprintf("%d%%+", delta)
	} else {
		arg = fmt.Sprintf("%d%%-", -delta)
	}
	want := min(domain.MaxVolumePercent, max(0, beforeVol+delta))
	var settled func(int, bool) bool
	if beforeErr == nil && delta != 0 && want != beforeVol {
		settled = func(v int, _ bool) bool {
			return v != beforeVol
		}
	}
	vol, _, err := b.runAndWaitVolume(func() error {
		_, err := b.r.Run(wpctlBackendName, "set-volume", "-l", wpctlVolumeLimit, wpctlDefaultSink, arg)
		return err
	}, settled)
	return vol, err
}

func (b *wpctlBackend) SetMute(mode string) (bool, error) {
	norm, err := NormalizeMuteMode(mode)
	if err != nil {
		return false, err
	}
	var (
		beforeMuted bool
		beforeErr   error
	)
	if norm == muteModeToggle {
		_, beforeMuted, beforeErr = b.getVolume()
	}
	var settled func(int, bool) bool
	switch norm {
	case "1":
		settled = func(_ int, m bool) bool { return m }
	case "0":
		settled = func(_ int, m bool) bool { return !m }
	case muteModeToggle:
		if beforeErr == nil {
			settled = func(_ int, m bool) bool { return m != beforeMuted }
		}
	}
	_, muted, err := b.runAndWaitVolume(func() error {
		_, err := b.r.Run(wpctlBackendName, "set-mute", wpctlDefaultSink, norm)
		return err
	}, settled)
	return muted, err
}

func (b *wpctlBackend) SetDefaultSink(query string) (domain.AudioDevice, error) {
	sinks, err := b.ListSinks()
	if err != nil {
		return domain.AudioDevice{}, err
	}
	dev, err := MatchDevice(sinks, query)
	if err != nil {
		return domain.AudioDevice{}, err
	}
	if _, err := b.r.Run(wpctlBackendName, "set-default", dev.ID); err != nil {
		return domain.AudioDevice{}, err
	}
	dev.Default = true
	return dev, nil
}

func (b *wpctlBackend) SetDefaultSource(query string) (domain.AudioDevice, error) {
	sources, err := b.ListSources()
	if err != nil {
		return domain.AudioDevice{}, err
	}
	dev, err := MatchDevice(sources, query)
	if err != nil {
		return domain.AudioDevice{}, err
	}
	if _, err := b.r.Run(wpctlBackendName, "set-default", dev.ID); err != nil {
		return domain.AudioDevice{}, err
	}
	dev.Default = true
	return dev, nil
}
