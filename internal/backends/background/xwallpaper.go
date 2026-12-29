package background

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const xwallpaperBackendName = "xwallpaper"

var (
	_ domain.Background         = (*xwallpaperBackend)(nil)
	_ domain.BackgroundRestorer = (*xwallpaperBackend)(nil)
)

// XwallpaperFactory returns the registry factory for setting X11 wallpapers via xwallpaper.
func XwallpaperFactory(r execx.Runner) registry.Factory[domain.Background] {
	return XwallpaperFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// XwallpaperFactoryWithEnv returns the xwallpaper background factory using custom env and home lookup functions.
func XwallpaperFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Background] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Background]{
		Name:     xwallpaperBackendName,
		Priority: 80,
		Probe: func() registry.ProbeResult {
			if env.getenv(envDisplay) == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, xwallpaperBackendName); !ok {
				return registry.Fail("xwallpaper not found in PATH")
			}
			return registry.OK("X11 session with xwallpaper")
		},
		New: func() (domain.Background, error) {
			return &xwallpaperBackend{r: r, env: env}, nil
		},
	}
}

type xwallpaperBackend struct {
	r   execx.Runner
	env bgEnv
}

func (b *xwallpaperBackend) GetBackground() (domain.BackgroundState, error) {
	statePath, err := b.env.stateFilePath()
	if err == nil {
		if st, err := loadStateFile(statePath); err == nil && len(st.Entries) > 0 {
			return domain.BackgroundState{
				Backend: xwallpaperBackendName,
				Entries: st.Entries,
				Source:  statePath,
			}, nil
		}
	}
	return domain.BackgroundState{
		Backend: xwallpaperBackendName,
		Entries: []domain.BackgroundEntry{},
	}, nil
}

func (b *xwallpaperBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	output := strings.TrimSpace(opts.Output)

	if opts.Path == "" && opts.Color != "" {
		if output != "" {
			return domain.BackgroundState{}, errors.New("solid background color cannot be scoped to a single output")
		}
		if err := applySolidColorX11(b.r, opts.Color); err != nil {
			return domain.BackgroundState{}, err
		}
		entry := domain.BackgroundEntry{Color: opts.Color}
		source := ""
		if opts.Save {
			if statePath, err := b.env.stateFilePath(); err == nil {
				if err := saveStateEntry(statePath, xwallpaperBackendName, entry); err != nil {
					return domain.BackgroundState{}, err
				}
				source = statePath
			}
		}
		return domain.BackgroundState{
			Backend: xwallpaperBackendName,
			Entries: []domain.BackgroundEntry{entry},
			Source:  source,
		}, nil
	}

	if opts.Path == "" {
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}

	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	modeFlag, err := xwallpaperFlagForMode(mode)
	if err != nil {
		return domain.BackgroundState{}, err
	}

	var args []string
	if output != "" {
		args = append(args, "--output", output)
	}
	args = append(args, modeFlag, opts.Path)

	if _, err := b.r.Run(xwallpaperBackendName, args...); err != nil {
		return domain.BackgroundState{}, err
	}

	entry := domain.BackgroundEntry{
		Output: output,
		Path:   opts.Path,
		Color:  opts.Color,
		Mode:   mode,
	}
	entries := []domain.BackgroundEntry{entry}
	source := ""
	if opts.Save {
		if statePath, err := b.env.stateFilePath(); err == nil {
			if err := saveStateEntry(statePath, xwallpaperBackendName, entry); err != nil {
				return domain.BackgroundState{}, err
			}
			source = statePath
			if st, err := loadStateFile(statePath); err == nil && len(st.Entries) > 0 {
				entries = st.Entries
			}
		}
	}
	return domain.BackgroundState{
		Backend: xwallpaperBackendName,
		Entries: entries,
		Source:  source,
	}, nil
}

func (b *xwallpaperBackend) RestoreBackground() (domain.BackgroundState, error) {
	statePath, err := b.env.stateFilePath()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	ps, err := loadStateFile(statePath)
	if err != nil || len(ps.Entries) == 0 {
		return domain.BackgroundState{}, errors.New("no saved background found to restore")
	}

	applied := make([]domain.BackgroundEntry, 0, len(ps.Entries))
	for _, e := range ps.Entries {
		if _, err := b.SetBackground(domain.BackgroundSetOptions{
			Path:   e.Path,
			Color:  e.Color,
			Mode:   e.Mode,
			Output: e.Output,
			Save:   false,
		}); err != nil {
			return domain.BackgroundState{}, err
		}
		applied = append(applied, e)
	}
	return domain.BackgroundState{
		Backend: xwallpaperBackendName,
		Entries: applied,
		Source:  statePath,
	}, nil
}

func xwallpaperFlagForMode(mode domain.BackgroundMode) (string, error) {
	switch mode {
	case domain.BackgroundModeFill:
		return "--zoom", nil
	case domain.BackgroundModeFit:
		return "--maximize", nil
	case domain.BackgroundModeStretch:
		return "--stretch", nil
	case domain.BackgroundModeCenter:
		return "--center", nil
	case domain.BackgroundModeTile:
		return "--tile", nil
	case domain.BackgroundModeSpan:
		return "", errors.New("xwallpaper backend does not support span mode (try --backend feh)")
	default:
		return "", fmt.Errorf("invalid argument: unknown background mode %q", mode)
	}
}
