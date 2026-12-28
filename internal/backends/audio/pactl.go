package audio

import (
	"fmt"
	"strconv"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const (
	pactlBackendName = "pactl"
	pactlDefaultSink = "@DEFAULT_SINK@"
)

// PactlFactory returns the registry factory for PulseAudio / pipewire-pulse's pactl backend.
func PactlFactory(r execx.Runner) registry.Factory[domain.Audio] {
	return registry.Factory[domain.Audio]{
		Name:     pactlBackendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, pactlBackendName); !ok {
				return registry.Fail("pactl not found in PATH")
			}
			if _, err := r.Run(pactlBackendName, "info"); err != nil {
				return registry.Fail("pactl cannot reach PulseAudio/pipewire-pulse: " + err.Error())
			}
			return registry.OK("pactl connected to PulseAudio server")
		},
		New: func() (domain.Audio, error) {
			return &pactlBackend{r: r}, nil
		},
	}
}

type pactlBackend struct {
	r execx.Runner
}

var (
	_ domain.Audio         = (*pactlBackend)(nil)
	_ domain.AudioSwitcher = (*pactlBackend)(nil)
)

type pactlVolumeChannel struct {
	ValuePercent string `json:"value_percent"`
}

type pactlDevice struct {
	Index       int                           `json:"index"`
	Name        string                        `json:"name"`
	Description string                        `json:"description"`
	Mute        bool                          `json:"mute"`
	Volume      map[string]pactlVolumeChannel `json:"volume"`
}

func parsePactlPercent(chMap map[string]pactlVolumeChannel) int {
	total := 0
	count := 0
	for _, ch := range chMap {
		p := strings.TrimSuffix(strings.TrimSpace(ch.ValuePercent), "%")
		if v, err := strconv.Atoi(p); err == nil {
			total += v
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return total / count
}

func (b *pactlBackend) list(kind, defaultName string, skipMonitors bool) ([]domain.AudioDevice, error) {
	var raw []pactlDevice
	if err := execx.RunJSON(b.r, &raw, pactlBackendName, "--format=json", "list", kind); err != nil {
		return nil, err
	}
	devs := make([]domain.AudioDevice, 0, len(raw))
	for _, d := range raw {
		if skipMonitors && strings.HasSuffix(d.Name, ".monitor") {
			continue
		}
		devs = append(devs, domain.AudioDevice{
			ID:          strconv.Itoa(d.Index),
			Name:        d.Name,
			Description: d.Description,
			Volume:      parsePactlPercent(d.Volume),
			Muted:       d.Mute,
			Default:     d.Name == defaultName,
		})
	}
	return devs, nil
}

func (b *pactlBackend) defaultSinkName() string {
	out, err := b.r.Run(pactlBackendName, "get-default-sink")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (b *pactlBackend) defaultSourceName() string {
	out, err := b.r.Run(pactlBackendName, "get-default-source")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (b *pactlBackend) ListSinks() ([]domain.AudioDevice, error) {
	return b.list("sinks", b.defaultSinkName(), false)
}

func (b *pactlBackend) ListSources() ([]domain.AudioDevice, error) {
	return b.list("sources", b.defaultSourceName(), true)
}

func (b *pactlBackend) Status() (domain.AudioStatus, error) {
	sinks, err := b.ListSinks()
	if err != nil {
		return domain.AudioStatus{}, err
	}
	st := domain.AudioStatus{Backend: pactlBackendName}
	for i := range sinks {
		if sinks[i].Default {
			s := sinks[i]
			st.Sink = &s
			st.Volume = s.Volume
			st.Muted = s.Muted
			break
		}
	}
	if sources, err := b.ListSources(); err != nil {
		st.Warnings = append(st.Warnings, "list sources: "+err.Error())
	} else {
		for i := range sources {
			if sources[i].Default {
				src := sources[i]
				st.Source = &src
				break
			}
		}
	}
	return st, nil
}

func (b *pactlBackend) SetVolume(percent int) (int, error) {
	if err := validateVolumePercent(percent); err != nil {
		return 0, err
	}
	arg := fmt.Sprintf("%d%%", percent)
	if _, err := b.r.Run(pactlBackendName, "set-sink-volume", pactlDefaultSink, arg); err != nil {
		return 0, err
	}
	st, err := b.Status()
	return st.Volume, err
}

func (b *pactlBackend) AdjustVolume(delta int) (int, error) {
	var arg string
	if delta >= 0 {
		arg = fmt.Sprintf("+%d%%", delta)
	} else {
		arg = fmt.Sprintf("-%d%%", -delta)
	}
	if _, err := b.r.Run(pactlBackendName, "set-sink-volume", pactlDefaultSink, arg); err != nil {
		return 0, err
	}
	st, err := b.Status()
	return st.Volume, err
}

func (b *pactlBackend) SetMute(mode string) (bool, error) {
	norm, err := NormalizeMuteMode(mode)
	if err != nil {
		return false, err
	}
	if _, err := b.r.Run(pactlBackendName, "set-sink-mute", pactlDefaultSink, norm); err != nil {
		return false, err
	}
	st, err := b.Status()
	return st.Muted, err
}

func (b *pactlBackend) SetDefaultSink(query string) (domain.AudioDevice, error) {
	sinks, err := b.ListSinks()
	if err != nil {
		return domain.AudioDevice{}, err
	}
	dev, err := MatchDevice(sinks, query)
	if err != nil {
		return domain.AudioDevice{}, err
	}
	if _, err := b.r.Run(pactlBackendName, "set-default-sink", dev.Name); err != nil {
		return domain.AudioDevice{}, err
	}
	dev.Default = true
	return dev, nil
}

func (b *pactlBackend) SetDefaultSource(query string) (domain.AudioDevice, error) {
	sources, err := b.ListSources()
	if err != nil {
		return domain.AudioDevice{}, err
	}
	dev, err := MatchDevice(sources, query)
	if err != nil {
		return domain.AudioDevice{}, err
	}
	if _, err := b.r.Run(pactlBackendName, "set-default-source", dev.Name); err != nil {
		return domain.AudioDevice{}, err
	}
	dev.Default = true
	return dev, nil
}
