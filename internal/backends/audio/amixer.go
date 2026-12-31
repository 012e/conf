package audio

import (
	"fmt"
	"regexp"
	"strconv"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	amixerBackendName = "amixer"
	amixerMasterCtrl  = "Master"
)

var (
	reAmixerPct  = regexp.MustCompile(`\[(\d+)%\]`)
	reAmixerMute = regexp.MustCompile(`\[(on|off)\]`)
)

// AmixerFactory returns the registry factory for raw ALSA amixer fallback.
func AmixerFactory(r execx.Runner) registry.Factory[domain.Audio] {
	return registry.Factory[domain.Audio]{
		Name:     amixerBackendName,
		Priority: 40,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, amixerBackendName); !ok {
				return registry.Fail("amixer not found in PATH")
			}
			if _, err := r.Run(amixerBackendName, "sget", amixerMasterCtrl); err != nil {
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

var _ domain.Audio = (*amixerBackend)(nil)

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
	out, err := b.r.Run(amixerBackendName, "sget", amixerMasterCtrl)
	if err != nil {
		return domain.AudioStatus{}, err
	}
	vol, muted, err := parseAmixer(out)
	if err != nil {
		return domain.AudioStatus{}, err
	}
	return domain.AudioStatus{
		Backend: amixerBackendName,
		Volume:  vol,
		Muted:   muted,
		Sink: &domain.AudioDevice{
			Name:        amixerMasterCtrl,
			Description: "ALSA Master",
			Volume:      vol,
			Muted:       muted,
			Default:     true,
		},
	}, nil
}

func (b *amixerBackend) SetVolume(percent int) (int, error) {
	if err := validateVolumePercent(percent); err != nil {
		return 0, err
	}
	arg := fmt.Sprintf("%d%%", percent)
	out, err := b.r.Run(amixerBackendName, "sset", amixerMasterCtrl, arg)
	if err != nil {
		return 0, err
	}
	vol, _, err := parseAmixer(out)
	return vol, err
}

func (b *amixerBackend) AdjustVolume(delta int) (int, error) {
	var arg string
	if delta >= 0 {
		arg = fmt.Sprintf("%d%%+", delta)
	} else {
		arg = fmt.Sprintf("%d%%-", -delta)
	}
	out, err := b.r.Run(amixerBackendName, "sset", amixerMasterCtrl, arg)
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
	arg := muteModeToggle
	switch norm {
	case "1":
		arg = "mute"
	case "0":
		arg = "unmute"
	}
	out, err := b.r.Run(amixerBackendName, "sset", amixerMasterCtrl, arg)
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
