package background

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
	"conf/internal/tools/inifile"
)

const (
	lxqtBackendName = "lxqt"
	lxqtPcmanfm     = "pcmanfm-qt"
	lxqtSettings    = lxqtPcmanfm + "/lxqt/settings.conf"

	// pcmanfm and pcmanfm-qt may save a moment after the command returns.
	lxPollAttempts = 20
	lxPollInterval = 100 * time.Millisecond
)

// Mode and key names that pcmanfm and pcmanfm-qt share.
const (
	lxFit       = "fit"
	lxStretch   = "stretch"
	lxCenter    = "center"
	lxTile      = "tile"
	lxColor     = "color"
	lxWallpaper = "wallpaper"
	lxZoom      = "zoom"
	lxNone      = "none"
)

// lxqtModes holds pcmanfm-qt's --wallpaper-mode names.
var lxqtModes = map[domain.BackgroundMode]string{
	domain.BackgroundModeFill:    lxZoom,
	domain.BackgroundModeFit:     lxFit,
	domain.BackgroundModeStretch: lxStretch,
	domain.BackgroundModeCenter:  lxCenter,
	domain.BackgroundModeTile:    lxTile,
}

// LxqtFactory returns the registry factory for the wallpaper of pcmanfm-qt's desktop.
func LxqtFactory(r execx.Runner) registry.Factory[domain.Background] {
	return LxqtFactoryWithEnv(r, os.Getenv, os.UserHomeDir, time.Sleep)
}

// LxqtFactoryWithEnv is LxqtFactory with custom environment, home and poll delay.
func LxqtFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error), sleep func(time.Duration)) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     lxqtBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "lxqt") {
				return registry.OtherDesktop("not an LXQt session")
			}
			if ok, _ := execx.HasCommand(r, lxqtPcmanfm); !ok {
				return registry.Missing(lxqtPcmanfm)
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			if owned, err := busctl.HasOwner(r, "org.pcmanfm.PCManFM"); err != nil || !owned {
				return registry.Unreachable(lxqtPcmanfm, "the PCManFM-Qt desktop is not running")
			}
			return registry.OK("PCManFM-Qt is running")
		},
		New: func() (domain.Background, error) {
			return &lxqtDesktop{r: r, getenv: getenv, home: home, sleep: sleep}, nil
		},
	}
}

type lxqtDesktop struct {
	r      execx.Runner
	getenv func(string) string
	home   func() (string, error)
	sleep  func(time.Duration)
}

// GetBackground implements domain.Background.
func (b *lxqtDesktop) GetBackground() (domain.BackgroundState, error) {
	dirs, err := inifile.ConfigDirs(b.getenv, b.home)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	stack, err := inifile.LoadStack(dirs, lxqtSettings)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	value := func(key string) string {
		raw, _ := stack.Lookup("Desktop", key)
		return inifile.QtDecode(raw)
	}
	var e domain.BackgroundEntry
	if color, err := domain.NormalizeHexColor(value("BgColor")); err == nil {
		e.Color = color
	}
	if mode := value("WallpaperMode"); mode != "" && mode != lxColor && mode != lxNone {
		e.Path = value("Wallpaper")
		for m, name := range lxqtModes {
			if name == mode {
				e.Mode = m
			}
		}
	}
	return domain.BackgroundState{Backend: lxqtBackendName, Entries: []domain.BackgroundEntry{e}, Source: lxqtSettings}, nil
}

// SetBackground implements domain.Background.
func (b *lxqtDesktop) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	switch {
	case strings.TrimSpace(opts.Output) != "":
		return domain.BackgroundState{}, errors.New("invalid argument: LXQt sets one wallpaper for all monitors, so --output is not supported")
	case opts.Color != "":
		return domain.BackgroundState{}, errors.New("invalid argument: PCManFM-Qt cannot set the background color from the command line (use its Desktop Preferences)")
	case opts.Path == "":
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path")
	}
	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	name, ok := lxqtModes[mode]
	if !ok {
		return domain.BackgroundState{}, fmt.Errorf("invalid argument: PCManFM-Qt does not support %s mode", mode)
	}
	if _, err := b.r.Run(lxqtPcmanfm, "--set-wallpaper="+opts.Path, "--wallpaper-mode="+name); err != nil {
		return domain.BackgroundState{}, err
	}
	for i := range lxPollAttempts {
		if i > 0 {
			b.sleep(lxPollInterval)
		}
		st, err := b.GetBackground()
		if err != nil {
			return st, err
		}
		if st.Entries[0].Path == opts.Path && st.Entries[0].Mode == mode {
			return st, nil
		}
	}
	return domain.BackgroundState{}, errors.New("PCManFM-Qt did not save the wallpaper: is the file an image and is PCManFM-Qt managing the desktop?")
}
