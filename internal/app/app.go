package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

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

type domainRegistry interface {
	Domain() string
	Has(name string) bool
	Names() []string
	Inspect(override string) registry.DomainReport
}

// App wires domain registries, Viper config, Lipgloss palette, and IO streams.
type App struct {
	Config     *config.Config
	ConfigPath string
	Runner     execx.Runner
	Stdout     io.Writer
	Stderr     io.Writer

	autoLoadConfig bool
	jsonOutput     bool
	backend        string
	colorMode      string
	noColor        bool

	Audio     *registry.Registry[domain.Audio]
	Display   *registry.Registry[domain.Display]
	DPMS      *registry.Registry[domain.DPMS]
	Backlight *registry.Registry[domain.Backlight]
	Input     *registry.Registry[domain.Input]
	Keyboard  *registry.Registry[domain.Keyboard]
	Power     *registry.Registry[domain.Power]
	Net       *registry.Registry[domain.Net]
	BT        *registry.Registry[domain.Bluetooth]
	Notify    *registry.Registry[domain.Notify]
}

// New constructs an App with all default backend factories registered explicitly.
func New(cfg *config.Config, cfgPath string, runner execx.Runner, stdout, stderr io.Writer) *App {
	if cfg == nil {
		cfg = config.Default()
	}
	if runner == nil {
		runner = execx.Default
	}
	a := &App{
		Config:     cfg,
		ConfigPath: cfgPath,
		Runner:     runner,
		Stdout:     stdout,
		Stderr:     stderr,
		colorMode:  "auto",
	}
	a.registerBackends()
	return a
}

func (a *App) registerBackends() {
	audioReg := registry.New[domain.Audio]("audio")
	audioReg.Register(audio.WpctlFactory(a.Runner))
	audioReg.Register(audio.PactlFactory(a.Runner))
	audioReg.Register(audio.AmixerFactory(a.Runner))

	displayReg := registry.New[domain.Display]("display")
	displayReg.Register(display.XrandrFactory(a.Runner))

	dpmsReg := registry.New[domain.DPMS]("dpms")
	dpmsReg.Register(display.XsetDPMSFactory(a.Runner))

	backlightReg := registry.New[domain.Backlight]("backlight")
	backlightReg.Register(display.SysfsBacklightFactory(a.Config.GetDefault("backlight", "")))

	inputReg := registry.New[domain.Input]("input")
	inputReg.Register(input.XinputFactory(a.Runner))

	keyboardReg := registry.New[domain.Keyboard]("keyboard")
	keyboardReg.Register(input.SetxkbmapFactory(a.Runner))

	powerReg := registry.New[domain.Power]("power")
	powerReg.Register(power.PowerProfilesFactory(a.Runner))

	netReg := registry.New[domain.Net]("net")
	netReg.Register(net.NmcliFactory(a.Runner))

	btReg := registry.New[domain.Bluetooth]("bt")
	btReg.Register(bt.BluetoothctlFactory(a.Runner))

	notifyReg := registry.New[domain.Notify]("notify")
	notifyReg.Register(notify.DunstctlFactory(a.Runner))

	a.Audio = audioReg
	a.Display = displayReg
	a.DPMS = dpmsReg
	a.Backlight = backlightReg
	a.Input = inputReg
	a.Keyboard = keyboardReg
	a.Power = powerReg
	a.Net = netReg
	a.BT = btReg
	a.Notify = notifyReg
}

func (a *App) domainRegistries() []domainRegistry {
	var regs []domainRegistry
	if a.Audio != nil {
		regs = append(regs, a.Audio)
	}
	if a.Display != nil {
		regs = append(regs, a.Display)
	}
	if a.DPMS != nil {
		regs = append(regs, a.DPMS)
	}
	if a.Backlight != nil {
		regs = append(regs, a.Backlight)
	}
	if a.Input != nil {
		regs = append(regs, a.Input)
	}
	if a.Keyboard != nil {
		regs = append(regs, a.Keyboard)
	}
	if a.Power != nil {
		regs = append(regs, a.Power)
	}
	if a.Net != nil {
		regs = append(regs, a.Net)
	}
	if a.BT != nil {
		regs = append(regs, a.BT)
	}
	if a.Notify != nil {
		regs = append(regs, a.Notify)
	}
	return regs
}

func (a *App) registeredDomains() []string {
	regs := a.domainRegistries()
	domains := make([]string, len(regs))
	for i, r := range regs {
		domains[i] = r.Domain()
	}
	return domains
}

func skipConfigLoad(cmd *cobra.Command) bool {
	switch cmd.CommandPath() {
	case "conf version", "conf config", "conf config path", "conf config init":
		return true
	default:
		return false
	}
}

func (a *App) effectiveColorMode() string {
	if a.noColor {
		return "never"
	}
	return a.colorMode
}

func (a *App) palette(w io.Writer) term.Palette {
	if a.jsonOutput {
		return term.Plain()
	}
	return term.NewPalette(w, a.effectiveColorMode())
}

func tableOpts(w io.Writer, extra ...term.TableOption) []term.TableOption {
	opts := make([]term.TableOption, 0, len(extra)+1)
	opts = append(opts, extra...)
	if width := term.TerminalWidth(w); width > 0 {
		opts = append(opts, term.WithWidth(width))
	}
	return opts
}

func (a *App) printWarnings(warnings []string) {
	if a.jsonOutput || len(warnings) == 0 {
		return
	}
	p := a.palette(a.Stderr)
	for _, w := range warnings {
		fmt.Fprintf(a.Stderr, "%s %s\n", p.Warn("warning:"), w)
	}
}

func (a *App) overrideFor(domainName string) string {
	if strings.TrimSpace(a.backend) != "" {
		return strings.TrimSpace(a.backend)
	}
	return a.Config.BackendOverride(domainName)
}

func (a *App) resolveAlias(query string, scopes ...string) string {
	for _, scope := range scopes {
		if got := a.Config.ResolveAlias(scope, query); got != query {
			return got
		}
	}
	return query
}

type boolSwitchSpec struct {
	use     string
	aliases []string
	short   string
	getDesc string
	onDesc  string
	offDesc string
	togDesc string
	get     func() error
	set     func(mode string) error
}

func newBoolSwitchCmd(spec boolSwitchSpec) *cobra.Command {
	cmd := &cobra.Command{
		Use:     spec.use,
		Aliases: spec.aliases,
		Short:   spec.short,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   spec.getDesc,
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.get()
			},
		},
		&cobra.Command{
			Use:   "on",
			Short: spec.onDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.set("on")
			},
		},
		&cobra.Command{
			Use:   "off",
			Short: spec.offDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.set("off")
			},
		},
		&cobra.Command{
			Use:   "toggle",
			Short: spec.togDesc,
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				return spec.set("toggle")
			},
		},
	)
	return cmd
}

func (a *App) emitJSON(v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Run builds the Cobra command tree and executes it.
func Run(args []string, stdout, stderr io.Writer) int {
	a := &App{
		Config:         config.Default(),
		Runner:         execx.Default,
		Stdout:         stdout,
		Stderr:         stderr,
		ConfigPath:     config.DefaultPath(),
		colorMode:      "auto",
		autoLoadConfig: true,
	}
	a.registerBackends()
	root := a.NewRootCmd()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	if err := root.Execute(); err != nil {
		errPal := a.palette(stderr)
		fmt.Fprintf(stderr, "%s %v\n", errPal.ErrBold("conf:"), err)
		return 1
	}
	return 0
}

// NewRootCmd constructs the root Cobra command for conf.
func (a *App) NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "conf",
		Short:         "Control desktop settings from one command",
		Long:          "conf lets you control sound, display, touchpad, keyboard, power, network, Bluetooth, and notifications with one simple command. It automatically detects which system tools are installed.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if err := term.ValidateColorMode(a.effectiveColorMode()); err != nil {
				return err
			}
			if a.ConfigPath == "" {
				a.ConfigPath = config.DefaultPath()
			}
			if !a.autoLoadConfig || skipConfigLoad(cmd) {
				return nil
			}
			if len(a.registeredDomains()) == 0 {
				a.registerBackends()
			}
			cfg, err := config.LoadWithDomains(a.ConfigPath, a.registeredDomains())
			if err != nil {
				return err
			}
			a.Config = cfg
			a.registerBackends()
			return nil
		},
	}

	pf := root.PersistentFlags()
	pf.BoolVar(&a.jsonOutput, "json", false, "Output JSON (useful for scripts)")
	pf.StringVar(&a.colorMode, "color", "auto", "Color output mode (auto|always|never)")
	pf.BoolVar(&a.noColor, "no-color", false, "Disable colors")
	pf.StringVar(&a.backend, "backend", "", "Force a specific underlying tool for this command")
	pf.StringVar(&a.ConfigPath, "config", config.DefaultPath(), "Config file path (TOML/YAML/JSON)")

	root.AddCommand(
		a.newDoctorCmd(),
		a.newVersionCmd(),
		a.newConfigCmd(),
		a.newAudioCmd(),
		a.newDisplayCmd(),
		a.newInputCmd(),
		a.newPowerCmd(),
		a.newNetCmd(),
		a.newBTCmd(),
		a.newNotifyCmd(),
	)
	ensureHelpOrUnknownCmd(root)
	return root
}

func helpOrUnknownCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return cmd.Help()
}

func ensureHelpOrUnknownCmd(cmd *cobra.Command) {
	if cmd.HasSubCommands() && cmd.Run == nil && cmd.RunE == nil {
		cmd.RunE = helpOrUnknownCmd
	}
	for _, sub := range cmd.Commands() {
		ensureHelpOrUnknownCmd(sub)
	}
}

func (a *App) newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print conf version",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.jsonOutput {
				return a.emitJSON(map[string]string{"version": Version})
			}
			fmt.Fprintf(a.Stdout, "conf %s\n", Version)
			return nil
		},
	}
}

func (a *App) newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check which system tools conf detected and is using",
		RunE: func(_ *cobra.Command, _ []string) error {
			override := strings.TrimSpace(a.backend)
			regs := a.domainRegistries()
			if override != "" {
				matched := false
				seen := map[string]struct{}{}
				for _, r := range regs {
					if r.Has(override) {
						matched = true
					}
					for _, name := range r.Names() {
						seen[name] = struct{}{}
					}
				}
				if !matched {
					avail := make([]string, 0, len(seen))
					for name := range seen {
						avail = append(avail, name)
					}
					sort.Strings(avail)
					if len(avail) == 0 {
						return fmt.Errorf("unknown backend %q", override)
					}
					return fmt.Errorf("unknown backend %q (available: %s)", override, strings.Join(avail, ", "))
				}
			}

			reports := make([]registry.DomainReport, 0, len(regs))
			for _, r := range regs {
				domOverride := a.Config.BackendOverride(r.Domain())
				if override != "" && r.Has(override) {
					domOverride = override
				}
				reports = append(reports, r.Inspect(domOverride))
			}

			if a.jsonOutput {
				return a.emitJSON(map[string]any{
					"config_path": a.ConfigPath,
					"domains":     reports,
				})
			}
			p := a.palette(a.Stdout)
			fmt.Fprintf(a.Stdout, "config: %s  color: %s\n", a.ConfigPath, p.ProfileName())
			var rows [][]string
			for _, dr := range reports {
				domainLabel := dr.Domain
				if len(dr.Backends) == 0 {
					status := p.ErrBold("NONE")
					details := ""
					if dr.Error != "" {
						details = p.Err(dr.Error)
					}
					rows = append(rows, []string{domainLabel, "", "", status, details})
					continue
				}
				for i, br := range dr.Backends {
					colDomain := ""
					if i == 0 {
						colDomain = domainLabel
					}
					mark := "skip"
					reason := br.Reason
					if br.Selected {
						mark = p.OKBold("ACTIVE")
					} else if br.OK {
						mark = "ready"
					}
					if br.Override {
						reason = strings.TrimSpace(reason + " " + p.Warn("[override]"))
					}
					rows = append(rows, []string{
						colDomain,
						br.Name,
						fmt.Sprintf("%d", br.Priority),
						mark,
						reason,
					})
				}
			}
			fmt.Fprintln(a.Stdout, p.Table([]string{"DOMAIN", "TOOL", "PRI", "STATUS", "DETAILS"}, rows, tableOpts(a.Stdout, term.RightAlign(2))...))
			return nil
		},
	}
}

func (a *App) newConfigCmd() *cobra.Command {
	pathCmd := &cobra.Command{
		Use:   "path",
		Short: "Print active config file path",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.jsonOutput {
				return a.emitJSON(map[string]string{"path": a.ConfigPath})
			}
			fmt.Fprintln(a.Stdout, a.ConfigPath)
			return nil
		},
	}
	showCmd := &cobra.Command{
		Use:   "show",
		Short: "Show config file contents (or merged effective config with --json)",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.jsonOutput {
				return a.emitJSON(a.Config)
			}
			data, err := os.ReadFile(a.ConfigPath)
			if err != nil {
				return fmt.Errorf("read %s: %w (run `conf config init` to create one)", a.ConfigPath, err)
			}
			_, err = a.Stdout.Write(data)
			return err
		},
	}
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Create a starter config.toml template",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := os.MkdirAll(filepath.Dir(a.ConfigPath), 0o755); err != nil {
				return err
			}
			if _, err := os.Stat(a.ConfigPath); err == nil {
				return fmt.Errorf("config already exists at %s", a.ConfigPath)
			}
			if err := os.WriteFile(a.ConfigPath, []byte(config.Template()), 0o644); err != nil {
				return err
			}
			if a.jsonOutput {
				return a.emitJSON(map[string]string{"created": a.ConfigPath})
			}
			fmt.Fprintf(a.Stdout, "created %s\n", a.ConfigPath)
			return nil
		},
	}
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect or initialize configuration",
	}
	cmd.AddCommand(pathCmd, showCmd, initCmd)
	return cmd
}
