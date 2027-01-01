package background

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/inifile"
)

const (
	lxdeBackendName = "lxde"
	lxdePcmanfm     = "pcmanfm"
	lxdeProfile     = "LXDE"
)

// lxdeModes holds pcmanfm's --wallpaper-mode names.
var lxdeModes = map[domain.BackgroundMode]string{
	domain.BackgroundModeFill:    "crop",
	domain.BackgroundModeFit:     lxFit,
	domain.BackgroundModeStretch: lxStretch,
	domain.BackgroundModeCenter:  lxCenter,
	domain.BackgroundModeTile:    lxTile,
	domain.BackgroundModeSpan:    "screen",
}

// LxdeFactory returns the registry factory for the wallpaper of PCManFM's desktop.
func LxdeFactory(r execx.Runner) registry.Factory[domain.Background] {
	return LxdeFactoryWithEnv(r, os.Getenv, os.UserHomeDir, time.Sleep)
}

// LxdeFactoryWithEnv is LxdeFactory with custom environment, home and poll delay.
func LxdeFactoryWithEnv(r execx.Runner, getenv func(string) string, home func() (string, error), sleep func(time.Duration)) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     lxdeBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if !desktop.Is(getenv, "lxde") {
				return registry.OtherDesktop("not an LXDE session")
			}
			if res := desktop.ProbeX11(getenv, lxdePcmanfm); !res.OK {
				return res
			}
			if ok, _ := execx.HasCommand(r, lxdePcmanfm); !ok {
				return registry.Missing(lxdePcmanfm)
			}
			// Without a running desktop, pcmanfm --set-wallpaper only shows an error dialog.
			socket, err := lxdeSocket(getenv, home)
			if err != nil {
				return registry.Fail(err.Error())
			}
			if _, err := os.Stat(socket); err != nil {
				return registry.Unreachable(lxdePcmanfm, "the PCManFM desktop is not running")
			}
			return registry.OK("PCManFM is running")
		},
		New: func() (domain.Background, error) {
			return &lxdeDesktop{r: r, getenv: getenv, home: home, sleep: sleep}, nil
		},
	}
}

// lxdeSocket is where a running pcmanfm listens.
func lxdeSocket(getenv func(string) string, home func() (string, error)) (string, error) {
	dir := getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		h, err := home()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		dir = filepath.Join(h, ".cache")
	}
	host, number, _ := strings.Cut(getenv("DISPLAY"), ":")
	number, _, _ = strings.Cut(number, ".")
	n, _ := strconv.Atoi(number)
	return filepath.Join(dir, fmt.Sprintf("%s-socket-%s-%d", lxdePcmanfm, host, n)), nil
}

type lxdeDesktop struct {
	r      execx.Runner
	getenv func(string) string
	home   func() (string, error)
	sleep  func(time.Duration)
}

// GetBackground implements domain.Background.
func (b *lxdeDesktop) GetBackground() (domain.BackgroundState, error) {
	dirs, err := inifile.ConfigDirs(b.getenv, b.home)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	profiles := b.profiles()
	for _, profile := range profiles {
		name := filepath.Join(lxdePcmanfm, profile, "desktop-items-0.conf")
		f, err := inifile.Load(filepath.Join(dirs[0], name))
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if _, ok := f.Lookup("*", "wallpaper_mode"); ok {
			return lxdeState(inifile.Stack{f}, "*", name), nil
		}
	}
	// A profile that never saved desktop settings uses the defaults in pcmanfm.conf.
	for _, profile := range profiles {
		name := filepath.Join(lxdePcmanfm, profile, "pcmanfm.conf")
		stack, err := inifile.LoadStack(dirs, name)
		if err != nil {
			return domain.BackgroundState{}, err
		}
		if _, ok := stack.Lookup("desktop", "wallpaper_mode"); ok {
			return lxdeState(stack, "desktop", name), nil
		}
	}
	return domain.BackgroundState{}, errors.New("PCManFM has not saved a desktop wallpaper yet")
}

// SetBackground implements domain.Background.
func (b *lxdeDesktop) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	switch {
	case strings.TrimSpace(opts.Output) != "":
		return domain.BackgroundState{}, errors.New("invalid argument: PCManFM can only change its first monitor, so --output is not supported")
	case opts.Color != "":
		return domain.BackgroundState{}, errors.New("invalid argument: PCManFM cannot set the background color from the command line (use Desktop Preferences)")
	case opts.Path == "":
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path")
	}
	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	name, ok := lxdeModes[mode]
	if !ok {
		return domain.BackgroundState{}, fmt.Errorf("invalid argument: PCManFM does not support %s mode", mode)
	}
	if _, err := b.r.Run(lxdePcmanfm, "--set-wallpaper="+opts.Path, "--wallpaper-mode="+name); err != nil {
		return domain.BackgroundState{}, err
	}
	for i := range lxPollAttempts {
		if i > 0 {
			b.sleep(lxPollInterval)
		}
		st, err := b.GetBackground()
		if err == nil && st.Entries[0].Path == opts.Path && st.Entries[0].Mode == mode {
			return st, nil
		}
	}
	return domain.BackgroundState{}, errors.New("PCManFM did not save the wallpaper: is the file an image and is PCManFM managing the desktop?")
}

// profiles lists the names the running pcmanfm may use, most likely first.
func (b *lxdeDesktop) profiles() []string {
	names := []string{lxdeProfile}
	if s := b.getenv("DESKTOP_SESSION"); s != "" && s != lxdeProfile && !strings.ContainsRune(s, filepath.Separator) {
		names = slices.Insert(names, 0, s)
	}
	return append(names, "default")
}

func lxdeState(stack inifile.Stack, section, source string) domain.BackgroundState {
	value := func(key string) string {
		raw, _ := stack.Lookup(section, key)
		return inifile.KeyDecode(raw)
	}
	var e domain.BackgroundEntry
	if color, err := domain.NormalizeHexColor(lxdeColor(value("desktop_bg"))); err == nil {
		e.Color = color
	}
	if mode := value("wallpaper_mode"); mode != lxColor {
		key := lxWallpaper
		if value("wallpaper_common") == "0" {
			key = "wallpaper0"
		}
		e.Path = value(key)
		for m, name := range lxdeModes {
			if name == mode {
				e.Mode = m
			}
		}
	}
	return domain.BackgroundState{Backend: lxdeBackendName, Entries: []domain.BackgroundEntry{e}, Source: source}
}

// lxdeColor shortens GDK's #rrrrggggbbbb spelling to #rrggbb.
func lxdeColor(s string) string {
	if len(s) == 13 && s[0] == '#' {
		return "#" + s[1:3] + s[5:7] + s[9:11]
	}
	return s
}
