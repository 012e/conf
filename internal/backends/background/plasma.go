package background

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"conf/internal/desktop"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/tools/busctl"
)

const (
	plasmaBackendName = "plasma"

	plasmaImagePlugin = "org.kde.image"
	plasmaColorPlugin = "org.kde.color"
)

// plasmaFillModes holds QML Image.fillMode values, which the image plugin stores as FillMode.
var plasmaFillModes = map[domain.BackgroundMode]int{
	domain.BackgroundModeStretch: 0,
	domain.BackgroundModeFit:     1,
	domain.BackgroundModeFill:    2,
	domain.BackgroundModeTile:    3,
	domain.BackgroundModeCenter:  6,
}

// Each script starts with "var args = <JSON>;" so that no value can break out of the code.
// --output takes a connector name, or a screen number as reported by GetBackground.
const plasmaTargetScript = `
var target = -1;
if (args.output !== "") {
    target = /^[0-9]+$/.test(args.output) ? Number(args.output) : screenForConnector(args.output);
}
var found = args.output === "" || (target >= 0 && target < screenCount);
`

const plasmaReadScript = plasmaTargetScript + `
var screens = [];
for (var i = 0; i < screenCount; i++) {
    var d = desktopForScreen(i);
    var plugin = d.wallpaperPlugin;
    d.currentConfigGroup = ["Wallpaper", plugin, "General"];
    screens.push({
        screen: i,
        plugin: plugin,
        image: String(d.readConfig("Image", "")),
        fillMode: Number(d.readConfig("FillMode", 2)),
        color: String(d.readConfig("Color", ""))
    });
}
print(JSON.stringify({found: found, target: target, screens: screens}));
`

// The write script prints nothing on success. Plasma applies a new plugin only after the script ends.
const plasmaWriteScript = plasmaTargetScript + `
if (!found) {
    print("unknown output " + args.output);
} else {
    var all = desktops();
    for (var i = 0; i < all.length; i++) {
        var d = all[i];
        if (target >= 0 && d.screen !== target) {
            continue;
        }
        d.wallpaperPlugin = args.plugin;
        d.currentConfigGroup = ["Wallpaper", args.plugin, "General"];
        for (var key in args.config) {
            d.writeConfig(key, args.config[key]);
        }
    }
}
`

type plasmaArgs struct {
	Output string         `json:"output"`
	Plugin string         `json:"plugin,omitempty"`
	Config map[string]any `json:"config,omitempty"`
}

type plasmaScreen struct {
	Screen   int    `json:"screen"`
	Plugin   string `json:"plugin"`
	Image    string `json:"image"`
	FillMode int    `json:"fillMode"`
	Color    string `json:"color"`
}

type plasmaReply struct {
	Found   bool           `json:"found"`
	Target  int            `json:"target"`
	Screens []plasmaScreen `json:"screens"`
}

var _ domain.Background = (*plasmaBackend)(nil)

// PlasmaFactory returns the registry factory for KDE Plasma wallpapers via plasmashell scripting.
func PlasmaFactory(r execx.Runner) registry.Factory[domain.Background] {
	return PlasmaFactoryWithEnv(r, os.Getenv)
}

// PlasmaFactoryWithEnv is PlasmaFactory with a custom environment lookup.
func PlasmaFactoryWithEnv(r execx.Runner, getenv func(string) string) registry.Factory[domain.Background] {
	return registry.Factory[domain.Background]{
		Name:     plasmaBackendName,
		Priority: 110,
		Probe: func() registry.ProbeResult {
			if res := desktop.ProbePlasma(getenv); !res.OK {
				return res
			}
			if res := busctl.Probe(r); !res.OK {
				return res
			}
			return registry.OK(fmt.Sprintf("KDE Plasma %d session", desktop.PlasmaVersion(getenv, r.LookPath)))
		},
		New: func() (domain.Background, error) {
			return &plasmaBackend{r: r}, nil
		},
	}
}

type plasmaBackend struct {
	r execx.Runner
}

func (b *plasmaBackend) GetBackground() (domain.BackgroundState, error) {
	reply, err := b.read("")
	if err != nil {
		return domain.BackgroundState{}, err
	}
	entries := make([]domain.BackgroundEntry, 0, len(reply.Screens))
	for _, s := range reply.Screens {
		e := domain.BackgroundEntry{Output: strconv.Itoa(s.Screen), Color: parsePlasmaColor(s.Color)}
		if s.Plugin != plasmaColorPlugin {
			e.Path = decodeFileURI(s.Image)
			e.Mode = plasmaMode(s.FillMode)
		}
		entries = append(entries, e)
	}
	return plasmaState(mergeEntries(entries)), nil
}

func (b *plasmaBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	args := plasmaArgs{Output: strings.TrimSpace(opts.Output), Plugin: plasmaColorPlugin, Config: map[string]any{}}
	entry := domain.BackgroundEntry{Output: args.Output, Path: opts.Path, Color: opts.Color}
	if opts.Color != "" {
		args.Config["Color"] = opts.Color
	}
	switch {
	case opts.Path != "":
		entry.Mode = opts.Mode
		if entry.Mode == "" {
			entry.Mode = domain.BackgroundModeFill
		}
		fillMode, ok := plasmaFillModes[entry.Mode]
		if !ok {
			return domain.BackgroundState{}, fmt.Errorf("plasma backend does not support %s mode", entry.Mode)
		}
		args.Plugin = plasmaImagePlugin
		args.Config["Image"] = encodeFileURI(opts.Path)
		args.Config["FillMode"] = fillMode
		if opts.Color != "" {
			// A blurred backdrop would hide the letterbox color.
			args.Config["Blur"] = false
		}
	case opts.Color == "":
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}

	msg, err := b.evaluate(plasmaWriteScript, args)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	if msg = strings.TrimSpace(msg); msg != "" {
		return domain.BackgroundState{}, fmt.Errorf("plasmashell: %s", msg)
	}
	if err := b.verify(args); err != nil {
		return domain.BackgroundState{}, err
	}
	return plasmaState([]domain.BackgroundEntry{entry}), nil
}

// verify reads the targeted screens back, because plasmashell reports no result for a write.
func (b *plasmaBackend) verify(args plasmaArgs) error {
	reply, err := b.read(args.Output)
	if err != nil {
		return fmt.Errorf("verify wallpaper: %w", err)
	}
	checked := 0
	for _, s := range reply.Screens {
		if args.Output != "" && s.Screen != reply.Target {
			continue
		}
		checked++
		ok := s.Plugin == args.Plugin
		if image, set := args.Config["Image"]; set {
			// Compare paths: the saved URI may be percent-encoded differently.
			want, _ := image.(string)
			ok = ok && decodeFileURI(s.Image) == decodeFileURI(want) && s.FillMode == args.Config["FillMode"]
		}
		if color, set := args.Config["Color"]; set {
			ok = ok && parsePlasmaColor(s.Color) == color
		}
		if !ok {
			return fmt.Errorf("plasmashell did not apply the wallpaper to screen %d", s.Screen)
		}
	}
	if checked == 0 {
		return errors.New("plasmashell reported no screen to apply the wallpaper to")
	}
	return nil
}

func (b *plasmaBackend) read(output string) (plasmaReply, error) {
	var reply plasmaReply
	out, err := b.evaluate(plasmaReadScript, plasmaArgs{Output: output})
	if err != nil {
		return reply, err
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return reply, fmt.Errorf("decode plasmashell script output %q: %w", out, err)
	}
	if !reply.Found {
		return reply, fmt.Errorf("plasmashell: unknown output %s", output)
	}
	return reply, nil
}

// evaluate runs script in plasmashell and returns what it printed.
func (b *plasmaBackend) evaluate(script string, args plasmaArgs) (string, error) {
	data, err := json.Marshal(args)
	if err != nil {
		return "", fmt.Errorf("encode script arguments: %w", err)
	}
	shell := busctl.User(b.r, "org.kde.plasmashell", "/PlasmaShell", "org.kde.PlasmaShell")
	var out string
	if err := shell.Query(&out, "evaluateScript", "s", "var args = "+string(data)+";"+script); err != nil {
		// The full error repeats the whole script, so keep only what Plasma said.
		if _, msg, ok := strings.Cut(err.Error(), "Call failed: "); ok {
			return "", fmt.Errorf("plasmashell rejected the script: %s", strings.TrimSpace(msg))
		}
		return "", err
	}
	return out, nil
}

func plasmaState(entries []domain.BackgroundEntry) domain.BackgroundState {
	return domain.BackgroundState{Backend: plasmaBackendName, Entries: entries, Source: "plasmashell"}
}

func plasmaMode(fillMode int) domain.BackgroundMode {
	for mode, n := range plasmaFillModes {
		if n == fillMode {
			return mode
		}
	}
	return ""
}

// parsePlasmaColor converts KConfig color spellings ("#rrggbb", "#aarrggbb", "r,g,b[,a]")
// to #rrggbb, returning "" for anything else.
func parsePlasmaColor(raw string) string {
	s := strings.TrimSpace(raw)
	if parts := strings.Split(s, ","); len(parts) == 3 || len(parts) == 4 {
		var rgb [3]uint8
		for i := range rgb {
			n, err := strconv.ParseUint(strings.TrimSpace(parts[i]), 10, 8)
			if err != nil {
				return ""
			}
			rgb[i] = uint8(n)
		}
		return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
	}
	if len(s) == 9 && s[0] == '#' {
		s = "#" + s[3:]
	}
	color, err := domain.NormalizeHexColor(s)
	if err != nil {
		return ""
	}
	return color
}
