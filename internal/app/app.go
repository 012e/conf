package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"conf/internal/backends/audio"
	"conf/internal/backends/bt"
	"conf/internal/backends/display"
	"conf/internal/backends/input"
	"conf/internal/backends/net"
	"conf/internal/backends/notify"
	"conf/internal/backends/power"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/term"
)

// Version is the CLI version string.
const Version = "0.1.0"

// App wires all domain registries, configuration, and output streams.
type App struct {
	Config     *config.Config
	ConfigPath string
	Runner     execx.Runner
	Stdout     io.Writer
	Stderr     io.Writer

	Audio   *registry.Registry[domain.Audio]
	Display *registry.Registry[domain.Display]
	Input   *registry.Registry[domain.Input]
	Power   *registry.Registry[domain.Power]
	Net     *registry.Registry[domain.Net]
	BT      *registry.Registry[domain.Bluetooth]
	Notify  *registry.Registry[domain.Notify]
}

// New constructs an App with all default backend factories registered explicitly.
func New(cfg *config.Config, cfgPath string, runner execx.Runner, stdout, stderr io.Writer) *App {
	if cfg == nil {
		cfg = config.Default()
	}
	if runner == nil {
		runner = execx.Default
	}

	audioReg := registry.New[domain.Audio]("audio")
	audioReg.Register(audio.WpctlFactory(runner))
	audioReg.Register(audio.PactlFactory(runner))
	audioReg.Register(audio.AmixerFactory(runner))

	displayReg := registry.New[domain.Display]("display")
	displayReg.Register(display.XrandrFactory(runner, cfg.GetDefault("backlight", "")))

	inputReg := registry.New[domain.Input]("input")
	inputReg.Register(input.XinputFactory(runner))

	powerReg := registry.New[domain.Power]("power")
	powerReg.Register(power.PowerProfilesFactory(runner))

	netReg := registry.New[domain.Net]("net")
	netReg.Register(net.NmcliFactory(runner))

	btReg := registry.New[domain.Bluetooth]("bt")
	btReg.Register(bt.BluetoothctlFactory(runner))

	notifyReg := registry.New[domain.Notify]("notify")
	notifyReg.Register(notify.DunstctlFactory(runner))

	return &App{
		Config:     cfg,
		ConfigPath: cfgPath,
		Runner:     runner,
		Stdout:     stdout,
		Stderr:     stderr,
		Audio:      audioReg,
		Display:    displayReg,
		Input:      inputReg,
		Power:      powerReg,
		Net:        netReg,
		BT:         btReg,
		Notify:     notifyReg,
	}
}

type globalOpts struct {
	jsonOutput bool
	backend    string
	configPath string
	colorMode  string
}

func parseGlobalFlags(args []string) (globalOpts, []string, error) {
	opts := globalOpts{colorMode: "auto"}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			rest = append(rest, args[i+1:]...)
			return opts, rest, nil
		case a == "--json":
			opts.jsonOutput = true
		case a == "--no-color":
			opts.colorMode = "never"
		case a == "--color":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--color requires a value (auto, always, never)")
			}
			i++
			opts.colorMode = args[i]
		case strings.HasPrefix(a, "--color="):
			opts.colorMode = strings.TrimPrefix(a, "--color=")
		case a == "--backend":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--backend requires a value")
			}
			i++
			opts.backend = args[i]
		case strings.HasPrefix(a, "--backend="):
			opts.backend = strings.TrimPrefix(a, "--backend=")
		case a == "--config":
			if i+1 >= len(args) {
				return opts, nil, fmt.Errorf("--config requires a path")
			}
			i++
			opts.configPath = args[i]
		case strings.HasPrefix(a, "--config="):
			opts.configPath = strings.TrimPrefix(a, "--config=")
		default:
			rest = append(rest, a)
		}
	}
	switch strings.ToLower(strings.TrimSpace(opts.colorMode)) {
	case "auto", "always", "never", "on", "off", "true", "false", "1", "0":
	default:
		return opts, nil, fmt.Errorf("invalid --color mode %q (expected auto, always, or never)", opts.colorMode)
	}
	return opts, rest, nil
}

func (opts globalOpts) palette(w io.Writer) term.Palette {
	if opts.jsonOutput {
		return term.Plain()
	}
	return term.NewPalette(w, opts.colorMode)
}

func (a *App) overrideFor(domainName, flagOverride string) string {
	if strings.TrimSpace(flagOverride) != "" {
		return strings.TrimSpace(flagOverride)
	}
	return a.Config.BackendOverride(domainName)
}

func (a *App) emitJSON(v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Run parses global flags and dispatches the requested subcommand.
func Run(args []string, stdout, stderr io.Writer) int {
	opts, rest, err := parseGlobalFlags(args)
	errPal := opts.palette(stderr)
	if err != nil {
		fmt.Fprintf(stderr, "%s %v\n", errPal.ErrBold("conf:"), err)
		return 2
	}

	cfgPath := opts.configPath
	if cfgPath == "" {
		cfgPath = config.DefaultPath()
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s %v\n", errPal.ErrBold("conf:"), err)
		return 1
	}

	a := New(cfg, cfgPath, execx.Default, stdout, stderr)
	if err := a.dispatch(opts, rest); err != nil {
		fmt.Fprintf(stderr, "%s %v\n", errPal.ErrBold("conf:"), err)
		return 1
	}
	return 0
}

func (a *App) dispatch(opts globalOpts, args []string) error {
	p := opts.palette(a.Stdout)
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		a.printUsage(p)
		return nil
	}

	cmd, sub := args[0], args[1:]
	switch cmd {
	case "version":
		if opts.jsonOutput {
			return a.emitJSON(map[string]string{"version": Version})
		}
		fmt.Fprintf(a.Stdout, "%s %s\n", p.Header("conf"), p.Accent(Version))
		return nil
	case "doctor":
		return a.cmdDoctor(opts, p)
	case "config":
		return a.cmdConfig(opts, p, sub)
	case "audio":
		return a.cmdAudio(opts, p, sub)
	case "display":
		return a.cmdDisplay(opts, p, sub)
	case "input":
		return a.cmdInput(opts, p, sub)
	case "power":
		return a.cmdPower(opts, p, sub)
	case "net":
		return a.cmdNet(opts, p, sub)
	case "bt":
		return a.cmdBT(opts, p, sub)
	case "notify":
		return a.cmdNotify(opts, p, sub)
	default:
		return fmt.Errorf("unknown command %q (run `conf help`)", cmd)
	}
}

func (a *App) cmdDoctor(opts globalOpts, p term.Palette) error {
	reports := []registry.DomainReport{
		a.Audio.Inspect(a.overrideFor("audio", opts.backend)),
		a.Display.Inspect(a.overrideFor("display", opts.backend)),
		a.Input.Inspect(a.overrideFor("input", opts.backend)),
		a.Power.Inspect(a.overrideFor("power", opts.backend)),
		a.Net.Inspect(a.overrideFor("net", opts.backend)),
		a.BT.Inspect(a.overrideFor("bt", opts.backend)),
		a.Notify.Inspect(a.overrideFor("notify", opts.backend)),
	}
	if opts.jsonOutput {
		return a.emitJSON(map[string]any{
			"config_path": a.ConfigPath,
			"domains":     reports,
		})
	}
	fmt.Fprintf(a.Stdout, "%s %s  %s %s\n\n", p.Key("config:"), p.Dim(a.ConfigPath), p.Key("color:"), p.Accent(p.Level.String()))
	for _, dr := range reports {
		selected := p.OKBold(dr.Selected)
		if dr.Selected == "" {
			selected = p.ErrBold("NONE")
		}
		fmt.Fprintf(a.Stdout, "%s %s %s", term.Pad(dr.Domain, 8, p.Header), p.Dim("->"), selected)
		if dr.Error != "" {
			fmt.Fprintf(a.Stdout, "  %s", p.Err("("+dr.Error+")"))
		}
		fmt.Fprintln(a.Stdout)
		for _, br := range dr.Backends {
			nameStyle := p.Dim
			markText := "skip"
			markStyle := p.Dim
			reasonStyle := p.Dim
			if br.Selected {
				nameStyle = p.AccentBold
				markText = "ACTIVE"
				markStyle = p.OKBold
				reasonStyle = nil
			} else if br.OK {
				nameStyle = nil
				markText = "ready"
				markStyle = p.OK
				reasonStyle = p.Dim
			}
			override := ""
			if br.Override {
				override = " " + p.Warn("[override]")
			}
			reason := br.Reason
			if reasonStyle != nil {
				reason = reasonStyle(reason)
			}
			fmt.Fprintf(a.Stdout, "  %s %s %s %s%s\n",
				term.Pad(br.Name, 16, nameStyle),
				p.Dim(fmt.Sprintf("p=%-3d", br.Priority)),
				term.Pad(markText, 6, markStyle),
				reason,
				override,
			)
		}
	}
	return nil
}

func (a *App) cmdConfig(opts globalOpts, p term.Palette, args []string) error {
	sub := "path"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "path":
		if opts.jsonOutput {
			return a.emitJSON(map[string]string{"path": a.ConfigPath})
		}
		fmt.Fprintln(a.Stdout, a.ConfigPath)
		return nil
	case "show":
		if opts.jsonOutput {
			return a.emitJSON(a.Config)
		}
		data, err := os.ReadFile(a.ConfigPath)
		if err != nil {
			return fmt.Errorf("read %s: %w (run `conf config init` to create one)", a.ConfigPath, err)
		}
		_, err = a.Stdout.Write(data)
		return err
	case "init":
		if err := os.MkdirAll(filepath.Dir(a.ConfigPath), 0o755); err != nil {
			return err
		}
		if _, err := os.Stat(a.ConfigPath); err == nil {
			return fmt.Errorf("config already exists at %s", a.ConfigPath)
		}
		if err := os.WriteFile(a.ConfigPath, []byte(config.Template()), 0o644); err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]string{"created": a.ConfigPath})
		}
		fmt.Fprintf(a.Stdout, "%s %s\n", p.OK("created"), a.ConfigPath)
		return nil
	default:
		return fmt.Errorf("unknown config subcommand %q (expected path, show, or init)", sub)
	}
}

func (a *App) cmdAudio(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Audio.Detect(a.overrideFor("audio", opts.backend))
	if err != nil {
		return err
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status":
		st, err := b.Status()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		volText := p.AccentBold(fmt.Sprintf("%d%%", st.Volume))
		muted := ""
		if st.Muted {
			volText = p.Warn(fmt.Sprintf("%d%%", st.Volume))
			muted = " " + p.ErrBold("[MUTED]")
		}
		sinkName := "unknown"
		if st.Sink != nil {
			sinkName = st.Sink.Description
		}
		fmt.Fprintf(a.Stdout, "%s%s  %s  %s\n", volText, muted, sinkName, p.Dim("(backend: "+st.Backend+")"))
		return nil
	case "vol", "volume":
		if len(args) < 2 {
			st, err := b.Status()
			if err != nil {
				return err
			}
			if opts.jsonOutput {
				return a.emitJSON(map[string]any{"volume": st.Volume, "muted": st.Muted})
			}
			fmt.Fprintln(a.Stdout, p.AccentBold(fmt.Sprintf("%d%%", st.Volume)))
			return nil
		}
		vol, err := b.SetVolume(args[1])
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]int{"volume": vol})
		}
		fmt.Fprintln(a.Stdout, p.AccentBold(fmt.Sprintf("%d%%", vol)))
		return nil
	case "mute":
		mode := "toggle"
		if len(args) >= 2 {
			mode = args[1]
		}
		muted, err := b.SetMute(mode)
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]bool{"muted": muted})
		}
		if muted {
			fmt.Fprintln(a.Stdout, p.Warn("muted"))
		} else {
			fmt.Fprintln(a.Stdout, p.OK("unmuted"))
		}
		return nil
	case "sinks":
		sinks, err := b.ListSinks()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(sinks)
		}
		a.printAudioDevices(p, sinks)
		return nil
	case "sources":
		sources, err := b.ListSources()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(sources)
		}
		a.printAudioDevices(p, sources)
		return nil
	case "set-sink":
		if len(args) < 2 {
			return fmt.Errorf("usage: conf audio set-sink <name|alias|substring>")
		}
		q := a.Config.ResolveAlias("audio_sinks", strings.Join(args[1:], " "))
		dev, err := b.SetDefaultSink(q)
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(dev)
		}
		fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("default sink:"), p.OKBold(dev.Description), p.Dim("("+dev.Name+")"))
		return nil
	case "set-source":
		if len(args) < 2 {
			return fmt.Errorf("usage: conf audio set-source <name|alias|substring>")
		}
		q := a.Config.ResolveAlias("audio_sources", strings.Join(args[1:], " "))
		dev, err := b.SetDefaultSource(q)
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(dev)
		}
		fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("default source:"), p.OKBold(dev.Description), p.Dim("("+dev.Name+")"))
		return nil
	default:
		return fmt.Errorf("unknown audio subcommand %q", sub)
	}
}

func (a *App) printAudioDevices(p term.Palette, devs []domain.AudioDevice) {
	for _, d := range devs {
		mark := " "
		desc := d.Description
		vol := p.Accent(fmt.Sprintf("%3d%%", d.Volume))
		if d.Default {
			mark = p.OKBold("*")
			desc = p.OKBold(d.Description)
			vol = p.AccentBold(fmt.Sprintf("%3d%%", d.Volume))
		}
		if d.Muted {
			vol = p.Warn(fmt.Sprintf("%3d%%", d.Volume))
		}
		fmt.Fprintf(a.Stdout, "%s %s %s  %s  %s\n", mark, term.Pad(d.ID, 4, p.Dim), vol, desc, p.Dim("("+d.Name+")"))
	}
}

func (a *App) cmdDisplay(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Display.Detect(a.overrideFor("display", opts.backend))
	if err != nil {
		return err
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status":
		st, err := b.Status()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		for _, o := range st.Outputs {
			if !o.Connected {
				continue
			}
			prim := ""
			if o.Primary {
				prim = " " + p.OK("[primary]")
			}
			fmt.Fprintf(a.Stdout, "%s %s %s%s\n", term.Pad(o.Name, 10, p.Header), p.AccentBold(o.Resolution), p.Dim(o.Refresh), prim)
		}
		if st.ActiveProfile != "" {
			fmt.Fprintf(a.Stdout, "%s %s\n", p.Key("profile:"), p.Accent(st.ActiveProfile))
		}
		if st.DPMS != nil {
			dpmsStr := p.Warn("off")
			if st.DPMS.Enabled {
				dpmsStr = p.OK("on")
			}
			ssStr := p.Warn("off")
			if st.DPMS.ScreenSaver {
				ssStr = p.OK("on")
			}
			fmt.Fprintf(a.Stdout, "%s %s %s  %s %s\n", p.Key("dpms:"), dpmsStr, p.Dim(fmt.Sprintf("(off=%ds)", st.DPMS.OffSec)), p.Key("screensaver:"), ssStr)
		}
		if st.Brightness != nil {
			fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("brightness:"), p.AccentBold(fmt.Sprintf("%d%%", st.Brightness.Percent)), p.Dim("("+st.Brightness.Device+")"))
		}
		return nil
	case "outputs":
		outs, err := b.ListOutputs()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(outs)
		}
		for _, o := range outs {
			nameStyle := p.Dim
			state := term.Pad("disconnected", 12, p.Dim)
			res := p.Dim(o.Resolution)
			if o.Connected {
				nameStyle = p.Header
				state = term.Pad("connected", 12, p.OK)
				res = p.Accent(o.Resolution)
			}
			fmt.Fprintf(a.Stdout, "%s %s %s %s\n", term.Pad(o.Name, 10, nameStyle), state, res, p.Dim(o.Refresh))
		}
		return nil
	case "profiles":
		profiles, err := b.ListProfiles()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(profiles)
		}
		for _, prof := range profiles {
			fmt.Fprintln(a.Stdout, p.Accent(prof))
		}
		return nil
	case "apply":
		if len(args) < 2 {
			return fmt.Errorf("usage: conf display apply <profile>")
		}
		if err := b.ApplyProfile(args[1]); err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]string{"applied": args[1]})
		}
		fmt.Fprintf(a.Stdout, "%s %s\n", p.Key("applied display profile:"), p.OKBold(args[1]))
		return nil
	case "dpms":
		var st domain.DPMSState
		if len(args) < 2 || args[1] == "status" {
			st, err = b.GetDPMS()
		} else {
			st, err = b.SetDPMS(args[1])
		}
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		if st.Enabled {
			fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("dpms:"), p.OKBold("on"), p.Dim(fmt.Sprintf("(standby=%ds suspend=%ds off=%ds)", st.StandbySec, st.SuspendSec, st.OffSec)))
		} else {
			fmt.Fprintf(a.Stdout, "%s %s\n", p.Key("dpms:"), p.Warn("off"))
		}
		return nil
	case "screensaver":
		var st domain.DPMSState
		if len(args) < 2 || args[1] == "status" {
			st, err = b.GetDPMS()
		} else {
			st, err = b.SetScreenSaver(args[1])
		}
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		if st.ScreenSaver {
			fmt.Fprintf(a.Stdout, "%s %s\n", p.Key("screensaver:"), p.OKBold("on"))
		} else {
			fmt.Fprintf(a.Stdout, "%s %s\n", p.Key("screensaver:"), p.Warn("off"))
		}
		return nil
	case "brightness":
		var br domain.BrightnessState
		if len(args) < 2 || args[1] == "get" {
			br, err = b.GetBrightness()
		} else if args[1] == "set" && len(args) >= 3 {
			br, err = b.SetBrightness(args[2])
		} else {
			br, err = b.SetBrightness(args[1])
		}
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(br)
		}
		fmt.Fprintf(a.Stdout, "%s %s\n", p.AccentBold(fmt.Sprintf("%d%%", br.Percent)), p.Dim(fmt.Sprintf("(%d/%d %s)", br.Raw, br.Max, br.Device)))
		return nil
	default:
		return fmt.Errorf("unknown display subcommand %q", sub)
	}
}

func (a *App) cmdInput(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Input.Detect(a.overrideFor("input", opts.backend))
	if err != nil {
		return err
	}
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list":
		devs, err := b.ListDevices()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(devs)
		}
		for _, d := range devs {
			name := d.Name
			if d.Role == "master" {
				name = p.Header(d.Name)
			} else if strings.Contains(strings.ToLower(d.Name), "xtest") {
				name = p.Dim(d.Name)
			}
			fmt.Fprintf(a.Stdout, "%s %s %s %s\n",
				p.Dim("id=")+term.Pad(d.ID, 3, p.Accent),
				term.Pad(d.Role, 6, p.Dim),
				term.Pad(d.Kind, 8, p.Key),
				name,
			)
		}
		return nil
	case "touchpad":
		target := a.Config.ResolveAlias("input_devices", a.Config.GetDefault("touchpad", "touchpad"))
		mode := "status"
		if len(args) >= 2 {
			mode = args[1]
		}
		var (
			dev  domain.InputDevice
			prop string
			val  string
		)
		switch mode {
		case "status":
			dev, prop, val, err = b.GetProperty(target, "Device Enabled")
		case "toggle":
			dev, prop, val, err = b.ToggleProperty(target, "Device Enabled")
		default:
			dev, prop, val, err = b.SetProperty(target, "Device Enabled", mode)
		}
		if err != nil {
			return err
		}
		enabled := val == "1"
		if opts.jsonOutput {
			return a.emitJSON(map[string]any{"device": dev, "property": prop, "enabled": enabled})
		}
		if enabled {
			fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("touchpad:"), p.OKBold("enabled"), p.Dim("("+dev.Name+")"))
		} else {
			fmt.Fprintf(a.Stdout, "%s %s %s\n", p.Key("touchpad:"), p.Warn("disabled"), p.Dim("("+dev.Name+")"))
		}
		return nil
	case "device":
		if len(args) < 3 {
			return fmt.Errorf("usage: conf input device <query> <property> [value|toggle]")
		}
		q := a.Config.ResolveAlias("input_devices", args[1])
		propName := args[2]
		var (
			dev  domain.InputDevice
			prop string
			val  string
		)
		if len(args) == 3 {
			dev, prop, val, err = b.GetProperty(q, propName)
		} else if args[3] == "toggle" {
			dev, prop, val, err = b.ToggleProperty(q, propName)
		} else {
			dev, prop, val, err = b.SetProperty(q, propName, args[3])
		}
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]any{"device": dev, "property": prop, "value": val})
		}
		fmt.Fprintf(a.Stdout, "%s %s %s %s\n", p.Header(dev.Name+":"), p.Key(prop), p.Dim("="), p.AccentBold(val))
		return nil
	case "keyboard":
		mode := "status"
		if len(args) >= 2 {
			mode = args[1]
		}
		var st domain.KeyboardState
		switch mode {
		case "status":
			st, err = b.GetKeyboard()
		case "layout":
			if len(args) < 3 {
				return fmt.Errorf("usage: conf input keyboard layout <layout> [variant]")
			}
			variant := ""
			if len(args) >= 4 {
				variant = args[3]
			}
			st, err = b.SetKeyboardLayout(args[2], variant)
		case "options":
			if len(args) < 3 {
				return fmt.Errorf("usage: conf input keyboard options <opts>")
			}
			st, err = b.SetKeyboardOptions(args[2])
		default:
			return fmt.Errorf("unknown keyboard subcommand %q", mode)
		}
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		fmt.Fprintf(a.Stdout, "%s%s", p.Key("layout="), p.AccentBold(st.Layout))
		if st.Variant != "" {
			fmt.Fprintf(a.Stdout, " %s%s", p.Key("variant="), p.Accent(st.Variant))
		}
		if st.Options != "" {
			fmt.Fprintf(a.Stdout, " %s%s", p.Key("options="), p.Dim(st.Options))
		}
		fmt.Fprintln(a.Stdout)
		return nil
	default:
		return fmt.Errorf("unknown input subcommand %q", sub)
	}
}

func (a *App) cmdPower(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Power.Detect(a.overrideFor("power", opts.backend))
	if err != nil {
		return err
	}
	formatProfile := func(prof string) string {
		switch prof {
		case "performance":
			return p.Warn(prof)
		case "power-saver":
			return p.OKBold(prof)
		default:
			return p.AccentBold(prof)
		}
	}
	if len(args) == 0 || args[0] == "status" || (args[0] == "profile" && (len(args) == 1 || args[1] == "get")) {
		st, err := b.Status()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		fmt.Fprintf(a.Stdout, "%s  %s\n", formatProfile(st.Profile), p.Dim("(available: "+strings.Join(st.Profiles, ", ")+")"))
		return nil
	}
	if args[0] == "profile" && args[1] == "set" && len(args) >= 3 {
		cur, err := b.SetProfile(args[2])
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]string{"profile": cur})
		}
		fmt.Fprintln(a.Stdout, formatProfile(cur))
		return nil
	}
	return fmt.Errorf("usage: conf power [status | profile [get|set <name>]]")
}

func (a *App) cmdNet(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Net.Detect(a.overrideFor("net", opts.backend))
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] != "status" && args[0] != "active" {
		return fmt.Errorf("usage: conf net [status|active]")
	}
	st, err := b.Status()
	if err != nil {
		return err
	}
	if opts.jsonOutput {
		return a.emitJSON(st)
	}
	for _, c := range st.Active {
		nameStyle := p.OKBold
		if c.Type == "loopback" {
			nameStyle = p.Dim
		}
		fmt.Fprintf(a.Stdout, "%s %s %s\n", term.Pad(c.Name, 20, nameStyle), term.Pad(c.Type, 18, p.Accent), p.Dim(c.Device))
	}
	return nil
}

func (a *App) cmdBT(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.BT.Detect(a.overrideFor("bt", opts.backend))
	if err != nil {
		return err
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	var st domain.BluetoothStatus
	switch sub {
	case "status":
		st, err = b.Status()
	case "power":
		mode := "toggle"
		if len(args) >= 2 {
			mode = args[1]
		}
		st, err = b.SetPower(mode)
	default:
		return fmt.Errorf("usage: conf bt [status | power [on|off|toggle]]")
	}
	if err != nil {
		return err
	}
	if opts.jsonOutput {
		return a.emitJSON(st)
	}
	state := p.Warn("off")
	if st.Powered {
		state = p.OKBold("on")
	}
	fmt.Fprintf(a.Stdout, "%s %s  %s\n", p.Key("bluetooth:"), state, p.Dim("("+st.Name+" "+st.Controller+")"))
	return nil
}

func (a *App) cmdNotify(opts globalOpts, p term.Palette, args []string) error {
	b, _, err := a.Notify.Detect(a.overrideFor("notify", opts.backend))
	if err != nil {
		return err
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status":
		st, err := b.Status()
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(st)
		}
		if st.Paused {
			fmt.Fprintln(a.Stdout, p.Warn("paused"))
		} else {
			fmt.Fprintln(a.Stdout, p.OKBold("active"))
		}
		return nil
	case "paused":
		mode := "toggle"
		if len(args) >= 2 {
			mode = args[1]
		}
		paused, err := b.SetPaused(mode)
		if err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]bool{"paused": paused})
		}
		if paused {
			fmt.Fprintln(a.Stdout, p.Warn("paused"))
		} else {
			fmt.Fprintln(a.Stdout, p.OKBold("active"))
		}
		return nil
	case "close":
		if err := b.CloseAll(); err != nil {
			return err
		}
		if opts.jsonOutput {
			return a.emitJSON(map[string]bool{"closed_all": true})
		}
		fmt.Fprintln(a.Stdout, p.OK("closed all notifications"))
		return nil
	default:
		return fmt.Errorf("usage: conf notify [status | paused [on|off|toggle] | close]")
	}
}

func (a *App) printUsage(p term.Palette) {
	fmt.Fprintf(a.Stdout, "%s %s - centralized desktop configuration CLI\n\n%s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s %s\n\n%s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s %s\n  %s\n",
		p.Header("conf"), p.Accent(Version),
		p.Key("Global flags:"),
		term.Pad("--json", 18, p.Accent), "Emit machine-readable JSON",
		term.Pad("--color <mode>", 18, p.Accent), "Color output (auto|always|never)",
		term.Pad("--no-color", 18, p.Accent), "Disable ANSI colors",
		term.Pad("--backend <name>", 18, p.Accent), "Override auto-detected backend for this command",
		term.Pad("--config <path>", 18, p.Accent), "Override config path", p.Dim("(default: "+a.ConfigPath+")"),
		p.Key("Commands:"),
		term.Pad("doctor", 10, p.Accent), "Inspect domains, backend priorities, and probe results",
		term.Pad("config", 10, p.Accent), "[path|show|init]",
		term.Pad("audio", 10, p.Accent), "[status|vol|mute|sinks|sources|set-sink|set-source]",
		term.Pad("display", 10, p.Accent), "[status|outputs|profiles|apply|dpms|screensaver|brightness]",
		term.Pad("input", 10, p.Accent), "[list|touchpad|device|keyboard]",
		term.Pad("power", 10, p.Accent), "[status|profile [get|set <name>]]",
		term.Pad("net", 10, p.Accent), "[status|active]",
		term.Pad("bt", 10, p.Accent), "[status|power [on|off|toggle]]",
		term.Pad("notify", 10, p.Accent), "[status|paused [on|off|toggle]|close]",
		p.Accent("version"),
	)
}
