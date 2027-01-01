package background

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/dde"
)

const (
	deepinBackendName  = "deepin"
	deepinPollAttempts = 20
	deepinPollInterval = 100 * time.Millisecond
)

var _ domain.Background = (*deepinBackend)(nil)

// DeepinFactory returns the registry factory for Deepin wallpapers.
func DeepinFactory(r execx.Runner) registry.Factory[domain.Background] {
	return DeepinFactoryWithEnv(r, os.Getenv, time.Sleep)
}

// DeepinFactoryWithEnv is DeepinFactory with a custom environment lookup and poll delay.
func DeepinFactoryWithEnv(r execx.Runner, getenv func(string) string, sleep func(time.Duration)) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     deepinBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := dde.Probe(r, getenv, dde.Appearance); !res.OK {
				return res
			}
			return dde.Probe(r, getenv, dde.Display)
		},
		New: func() (domain.Background, error) {
			appearance, err := dde.Find(r, dde.Appearance)
			if err != nil {
				return nil, err
			}
			display, err := dde.Find(r, dde.Display)
			if err != nil {
				return nil, err
			}
			return &deepinBackend{appearance: appearance, display: display, sleep: sleep}, nil
		},
	}
}

type deepinBackend struct {
	appearance, display dde.Endpoint
	sleep               func(time.Duration)
}

func (b *deepinBackend) outputs() ([]string, error) {
	var names []string
	if err := b.display.Query(&names, "ListOutputNames"); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("deepin reports no monitors")
	}
	return names, nil
}

// wallpaper returns the file shown on a monitor in the current workspace.
func (b *deepinBackend) wallpaper(output string) (string, error) {
	var uri string
	err := b.appearance.Query(&uri, "GetCurrentWorkspaceBackgroundForMonitor", "s", output)
	return decodeFileURI(uri), err
}

func (b *deepinBackend) GetBackground() (domain.BackgroundState, error) {
	outputs, err := b.outputs()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	entries := make([]domain.BackgroundEntry, 0, len(outputs))
	for _, o := range outputs {
		path, err := b.wallpaper(o)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		entries = append(entries, domain.BackgroundEntry{Output: o, Path: path, Mode: domain.BackgroundModeFill})
	}
	return deepinState(mergeEntries(entries)), nil
}

func (b *deepinBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	switch {
	case opts.Color != "":
		return domain.BackgroundState{}, errors.New("deepin has no background color setting")
	case opts.Path == "":
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path")
	case opts.Mode != "" && opts.Mode != domain.BackgroundModeFill:
		return domain.BackgroundState{}, fmt.Errorf("deepin backend does not support %s mode", opts.Mode)
	}
	image, err := os.ReadFile(opts.Path)
	if err != nil {
		return domain.BackgroundState{}, fmt.Errorf("invalid argument: %w", err)
	}
	outputs, err := b.outputs()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	output := strings.TrimSpace(opts.Output)
	if output != "" {
		if !slices.Contains(outputs, output) {
			return domain.BackgroundState{}, fmt.Errorf("invalid argument: unknown output %q (connected: %s)", output, strings.Join(outputs, ", "))
		}
		outputs = []string{output}
	}
	// Deepin shows a copy of the image that it names after the content's MD5 sum.
	sum := md5.Sum(image)
	copyName := hex.EncodeToString(sum[:])
	for _, o := range outputs {
		if err := b.appearance.Call("SetMonitorBackground", "ss", o, opts.Path); err != nil {
			return domain.BackgroundState{}, err
		}
		if err := b.verify(o, opts.Path, copyName); err != nil {
			return domain.BackgroundState{}, err
		}
	}
	return deepinState([]domain.BackgroundEntry{{Output: output, Path: opts.Path, Mode: domain.BackgroundModeFill}}), nil
}

// verify waits for the change, which the service applies after it has replied.
func (b *deepinBackend) verify(output, path, copyName string) error {
	for i := 0; ; i++ {
		got, err := b.wallpaper(output)
		if err != nil {
			return err
		}
		if got == path || strings.TrimSuffix(filepath.Base(got), filepath.Ext(got)) == copyName {
			return nil
		}
		if i == deepinPollAttempts {
			return fmt.Errorf("deepin did not apply the wallpaper to %s; it rejects files that are not images and refuses changes while the wallpaper is locked", output)
		}
		b.sleep(deepinPollInterval)
	}
}

func deepinState(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: deepinBackendName, Entries: entries, Source: "dde-appearance"}
}
