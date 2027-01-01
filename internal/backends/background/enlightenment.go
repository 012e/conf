package background

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

const (
	enlightenmentName = "enlightenment"
	// enlightenmentBus is Enlightenment's session bus name; its msgbus module serves the
	// desktop interfaces.
	enlightenmentBus  = "org.enlightenment.wm.service"
	enlightenmentPath = "/org/enlightenment/wm/RemoteObject"
)

// enlightenmentImages are the files Enlightenment draws as pictures; it plays others as video.
var enlightenmentImages = []string{".bmp", ".edj", ".gif", ".jpeg", ".jpg", ".png"}

var _ domain.Background = (*enlightenmentBackend)(nil)

// EnlightenmentFactory returns the registry factory for Enlightenment wallpapers on X11.
func EnlightenmentFactory(r execx.Runner) registry.Factory[domain.Background] {
	return EnlightenmentFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// EnlightenmentFactoryWithEnv is EnlightenmentFactory with custom environment and home lookups.
func EnlightenmentFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Background] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Background]{
		Name:     enlightenmentName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(env.getenv, "Enlightenment") {
				return registry.OtherDesktop("not an Enlightenment session")
			}
			if res := desktop.ProbeX11(env.getenv, "xrandr"); !res.OK {
				return res
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			// xrandr tells how many screens to set.
			if ok, _ := execx.HasCommand(r, "xrandr"); !ok {
				return registry.Missing("xrandr")
			}
			if _, _, err := enlightenmentDesks(r); err != nil {
				return registry.Unreachable("enlightenment", "enable Enlightenment's msgbus (IPC) module: "+err.Error())
			}
			return registry.OK("Enlightenment session")
		},
		New: func() (domain.Background, error) {
			return &enlightenmentBackend{r: r, env: env}, nil
		},
	}
}

// enlightenmentDesks returns the size of the virtual desktop grid.
func enlightenmentDesks(r execx.Runner) (x, y int, err error) {
	reply, err := busctl.User(r, enlightenmentBus, enlightenmentPath, "org.enlightenment.wm.Desktop").Reply("GetVirtualCount")
	if err != nil {
		return 0, 0, err
	}
	if len(reply) != 2 {
		return 0, 0, errors.New("unexpected reply to GetVirtualCount")
	}
	if err := errors.Join(json.Unmarshal(reply[0], &x), json.Unmarshal(reply[1], &y)); err != nil {
		return 0, 0, fmt.Errorf("decode GetVirtualCount: %w", err)
	}
	return x, y, nil
}

type enlightenmentBackend struct {
	r   execx.Runner
	env bgEnv
}

// GetBackground reports what conf set last. Enlightenment's own listing method is broken:
// it appends four values to a five-value D-Bus struct, so it must not be called.
func (b *enlightenmentBackend) GetBackground() (domain.BackgroundState, error) {
	path, err := b.env.stateFilePath()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	saved, err := loadStateFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.BackgroundState{}, err
	}
	if saved.Backend != enlightenmentName {
		return domain.BackgroundState{}, errors.New("enlightenment cannot report its wallpaper, and conf has not set one yet")
	}
	return enlightenmentState(saved.Entries), nil
}

func (b *enlightenmentBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	switch {
	case strings.TrimSpace(opts.Output) != "":
		return domain.BackgroundState{}, errors.New("enlightenment backend sets all screens at once; --output is not supported")
	case opts.Color != "":
		return domain.BackgroundState{}, errors.New("enlightenment has no background color setting")
	case opts.Path == "":
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path")
	case opts.Mode != "" && opts.Mode != domain.BackgroundModeFill:
		return domain.BackgroundState{}, fmt.Errorf("enlightenment backend does not support %s mode", opts.Mode)
	case !slices.Contains(enlightenmentImages, strings.ToLower(filepath.Ext(opts.Path))):
		return domain.BackgroundState{}, fmt.Errorf("invalid argument: Enlightenment needs a file ending in %s", strings.Join(enlightenmentImages, ", "))
	case !filepath.IsAbs(opts.Path):
		return domain.BackgroundState{}, errors.New("invalid argument: the image path must be absolute")
	}
	if _, err := os.Stat(opts.Path); err != nil {
		return domain.BackgroundState{}, fmt.Errorf("invalid argument: %w", err)
	}
	screens, err := b.screens()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	columns, rows, err := enlightenmentDesks(b.r)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	// An entry for an exact screen and desk wins over any the user made in Enlightenment.
	bg := busctl.User(b.r, enlightenmentBus, enlightenmentPath, "org.enlightenment.wm.Desktop.Background")
	for screen := range screens {
		for x := range columns {
			for y := range rows {
				if err := bg.Call("Add", "iiis", strconv.Itoa(screen), strconv.Itoa(x), strconv.Itoa(y), opts.Path); err != nil {
					return domain.BackgroundState{}, err
				}
			}
		}
	}
	entry := domain.BackgroundEntry{Path: opts.Path, Mode: domain.BackgroundModeFill}
	state, err := b.env.stateFilePath()
	if err == nil {
		err = saveStateEntry(state, enlightenmentName, entry)
	}
	if err != nil {
		return domain.BackgroundState{}, fmt.Errorf("wallpaper set, but not remembered: %w", err)
	}
	return enlightenmentState([]domain.BackgroundEntry{entry}), nil
}

// screens counts the monitors, which Enlightenment numbers from 0.
func (b *enlightenmentBackend) screens() (int, error) {
	out, err := b.r.Run("xrandr", "--listmonitors")
	if err != nil {
		return 0, err
	}
	line, _, _ := strings.Cut(out, "\n")
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Monitors:")))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("unexpected xrandr --listmonitors output %q", line)
	}
	return n, nil
}

func enlightenmentState(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: enlightenmentName, Entries: entries, Source: "last set by conf"}
}
