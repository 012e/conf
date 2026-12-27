package net

import (
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

// NmcliFactory returns the registry factory for NetworkManager's nmcli backend.
func NmcliFactory(r execx.Runner) registry.Factory[domain.Net] {
	return registry.Factory[domain.Net]{
		Name:     "nmcli",
		Priority: 100,
		Probe: func() registry.ProbeResult {
			if ok, _ := execx.HasCommand(r, "nmcli"); !ok {
				return registry.Fail("nmcli not found in PATH")
			}
			if _, err := r.Run("nmcli", "-t", "-f", "STATE", "general"); err != nil {
				return registry.Fail("NetworkManager unavailable: " + err.Error())
			}
			return registry.OK("NetworkManager active")
		},
		New: func() (domain.Net, error) {
			return &nmcliBackend{r: r}, nil
		},
	}
}

type nmcliBackend struct {
	r execx.Runner
}

var _ domain.Net = (*nmcliBackend)(nil)

func (b *nmcliBackend) Status() (domain.NetStatus, error) {
	out, err := b.r.Run("nmcli", "-t", "-f", "NAME,TYPE,DEVICE", "con", "show", "--active")
	if err != nil {
		return domain.NetStatus{}, err
	}
	st := domain.NetStatus{Backend: "nmcli"}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) < 3 {
			continue
		}
		st.Active = append(st.Active, domain.NetConnection{
			Name:   parts[0],
			Type:   parts[1],
			Device: parts[2],
		})
	}
	return st, nil
}
