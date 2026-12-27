package audio

import (
	"fmt"
	"regexp"
	"strconv"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

var (
	reAmixerPct  = regexp.MustCompile(`\[(\d+)%\]`)
	reAmixerMute = regexp.MustCompile(`\[(on|off)\]`)
)

// AmixerFactory returns the registry factory for raw ALSA amixer fallback.
func AmixerFactory(r execx.Runner) registry.Factory[domain.Audio] {
	return registry.Factory[domain.Audio]{
		Name:     "amixer",
		Priority: 40,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, "amixer"); !ok {
				return registry.Fail("amixer not found in PATH")
			}
			if _, err := r.Run("amixer", "sget", "Master"); err != nil {
				return registry.Fail("amixer cannot read Master control: " + err.Error())
			}
			return registry.OK("amixer Master control available")
		},
		New: func() (domain.Audio, error) {
			return &amixerBackend{r: r}, nil
		},
	}
}

type amixerBackend struct {
	r execx.Runner
}

func parseAmixer(out string) (int, bool, error) {
	pm := reAmixerPct.FindStringSubmatch(out)
	if pm == nil {
		return 0, false, fmt.Errorf("could not parse amixer volume")
	}
	vol, err := strconv.Atoi(pm[1])
	if err != nil {
		return 0, false, err
	}
	muted := false
	if mm := reAmixerMute.FindStringSubmatch(out); mm != nil {
		muted = mm[1] == "off"
	}
	return vol, muted, nil
}

func (b *amixerBackend) Status() (domain.AudioStatus, error) {
	out, err := b.r.Run("amixer", "sget", "Master")
	if err != nil {
		return domain.AudioStatus{}, err
	}
	vol, muted, err := parseAmixer(out)
	if err != nil {
		return domain.AudioStatus{}, err
	}
	return domain.AudioStatus{
		Backend: "amixer",
		Volume:  vol,
		Muted:   muted,
		Sink: &domain.AudioDevice{
			Name:        "Master",
			Description: "ALSA Master",
			Volume:      vol,
			Muted:       muted,
			Default:     true,
		},
	}, nil
}

func (b *amixerBackend) SetVolume(spec string) (int, error) {
	vs, err := ParseVolumeSpec(spec)
	if err != nil {
		return 0, err
	}
	var arg string
	if vs.Relative {
		if vs.Percent >= 0 {
			arg = fmt.Sprintf("%d%%+", vs.Percent)
		} else {
			arg = fmt.Sprintf("%d%%-", -vs.Percent)
		}
	} else {
		arg = fmt.Sprintf("%d%%", vs.Percent)
	}
	out, err := b.r.Run("amixer", "sset", "Master", arg)
	if err != nil {
		return 0, err
	}
	vol, _, err := parseAmixer(out)
	return vol, err
}

func (b *amixerBackend) SetMute(mode string) (bool, error) {
	norm, err := NormalizeMuteMode(mode)
	if err != nil {
		return false, err
	}
	arg := "toggle"
	if norm == "1" {
		arg = "mute"
	} else if norm == "0" {
		arg = "unmute"
	}
	out, err := b.r.Run("amixer", "sset", "Master", arg)
	if err != nil {
		return false, err
	}
	_, muted, err := parseAmixer(out)
	return muted, err
}

func (b *amixerBackend) ListSinks() ([]domain.AudioDevice, error) {
	st, err := b.Status()
	if err != nil {
		return nil, err
	}
	return []domain.AudioDevice{*st.Sink}, nil
}

func (b *amixerBackend) ListSources() ([]domain.AudioDevice, error) {
	return nil, fmt.Errorf("amixer backend does not support listing sources; use wpctl or pactl")
}

func (b *amixerBackend) SetDefaultSink(_ string) (domain.AudioDevice, error) {
	return domain.AudioDevice{}, fmt.Errorf("amixer backend does not support switching default sinks; use wpctl or pactl")
}

func (b *amixerBackend) SetDefaultSource(_ string) (domain.AudioDevice, error) {
	return domain.AudioDevice{}, fmt.Errorf("amixer backend does not support switching default sources; use wpctl or pactl")
}
