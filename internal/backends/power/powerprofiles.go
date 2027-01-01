package power

import (
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const backendName = "powerprofilesctl"

// PowerProfilesFactory returns the registry factory for power-profiles-daemon (powerprofilesctl).
func PowerProfilesFactory(r execx.Runner) registry.Factory[domain.Power] {
	return registry.Factory[domain.Power]{
		Name:     backendName,
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, backendName); !ok {
				return registry.Missing("powerprofilesctl")
			}
			if _, err := r.Run(backendName, "get"); err != nil {
				return registry.Unreachable("powerprofilesctl", "power-profiles-daemon unavailable: "+err.Error())
			}
			return registry.OK("power-profiles-daemon active")
		},
		New: func() (domain.Power, error) {
			return &powerProfilesBackend{r: r}, nil
		},
	}
}

type powerProfilesBackend struct {
	r execx.Runner
}

var _ domain.Power = (*powerProfilesBackend)(nil)

func (b *powerProfilesBackend) Status() (domain.PowerStatus, error) {
	cur, err := b.r.Run(backendName, "get")
	if err != nil {
		return domain.PowerStatus{}, err
	}
	st := domain.PowerStatus{
		Backend: backendName,
		Profile: strings.TrimSpace(cur),
	}
	if out, err := b.r.Run(backendName, "list"); err != nil {
		st.Warnings = append(st.Warnings, "failed to list power profiles: "+err.Error())
	} else {
		for line := range strings.SplitSeq(out, "\n") {
			t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*"))
			if strings.HasSuffix(t, ":") && !strings.Contains(t, " ") {
				st.Profiles = append(st.Profiles, strings.TrimSuffix(t, ":"))
			}
		}
	}
	return st, nil
}

func (b *powerProfilesBackend) SetProfile(profile string) (string, error) {
	profile = strings.TrimSpace(profile)
	if _, err := b.r.Run(backendName, "set", profile); err != nil {
		return "", err
	}
	cur, err := b.r.Run(backendName, "get")
	if err != nil {
		return profile, err
	}
	return strings.TrimSpace(cur), nil
}
