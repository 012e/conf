package app

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"conf/internal/backends/audio"
	"conf/internal/backends/backlight"
	"conf/internal/backends/bluetooth"
	"conf/internal/backends/defaultapps"
	"conf/internal/backends/defaultdirs"
	"conf/internal/backends/display"
	"conf/internal/backends/keyboard"
	"conf/internal/backends/notify"
	"conf/internal/backends/pointer"
	"conf/internal/backends/power"
	"conf/internal/backends/session"
	"conf/internal/cli"
	cliaudio "conf/internal/cli/audio"
	clibluetooth "conf/internal/cli/bluetooth"
	clidefaultapps "conf/internal/cli/defaultapps"
	clidefaultdirs "conf/internal/cli/defaultdirs"
	clidisplay "conf/internal/cli/display"
	cliinput "conf/internal/cli/input"
	clinotify "conf/internal/cli/notify"
	clipower "conf/internal/cli/power"
	clisession "conf/internal/cli/session"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
	"conf/internal/term"
)

// Version is the CLI version string (overridden via -ldflags in release builds).
var Version = "0.2.0"

const skipConfigAnnotation = "conf/skip-config"

const (
	groupDesktop = "desktop"
	groupConfig  = "config"
)

var disableCommandSortingOnce sync.Once

type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func isUsageError(err error) bool {
	if err == nil {
		return false
	}
	var ue usageError
	var ube *registry.UnknownBackendError
	if errors.As(err, &ue) || errors.As(err, &ube) {
		return true
	}
	msg := err.Error()
	for _, prefix := range []string{
		"unknown command ",
		"unknown flag: ",
		"unknown shorthand flag: ",
		"flag needs an argument: ",
		"invalid argument ",
		"invalid --color mode ",
		"accepts ",
		"requires at least ",
		"requires at most ",
		"requires exactly ",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

// App wires domain registries, Viper config, Lipgloss palette, IO streams, and CLI groups.
type App struct {
	*cli.Env
	autoLoadConfig bool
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
		Env: &cli.Env{
			Config:     cfg,
			ConfigPath: cfgPath,
			Runner:     runner,
			Stdout:     stdout,
			Stderr:     stderr,
			ColorMode:  "auto",
		},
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

	backlightDefault := func() string {
		return a.Config.GetDefault("backlight", "")
	}
	backlightReg := registry.New[domain.Backlight]("backlight")
	backlightReg.Register(backlight.LogindFactoryFunc(a.Runner, backlightDefault))
	backlightReg.Register(backlight.SysfsFactoryFunc(backlightDefault))

	sessionReg := registry.New[domain.Session]("session")
	sessionReg.Register(session.XsetFactory(a.Runner))

	pointerReg := registry.New[domain.Pointer]("pointer")
	pointerReg.Register(pointer.XinputFactory(a.Runner))

	keyboardReg := registry.New[domain.Keyboard]("keyboard")
	keyboardReg.Register(keyboard.SetxkbmapFactory(a.Runner))

	powerReg := registry.New[domain.Power]("power")
	powerReg.Register(power.PowerProfilesFactory(a.Runner))

	btReg := registry.New[domain.Bluetooth]("bluetooth")
	btReg.Register(bluetooth.BluetoothctlFactory(a.Runner))

	notifyReg := registry.New[domain.Notify]("notify")
	notifyReg.Register(notify.DunstctlFactory(a.Runner))

	defaultAppsReg := registry.New[domain.DefaultApps]("default-apps")
	defaultAppsReg.Register(defaultapps.MimeappsFactory())
	defaultAppsReg.Register(defaultapps.XdgMimeFactory(a.Runner))

	defaultDirsReg := registry.New[domain.DefaultDirs]("default-dirs")
	defaultDirsReg.Register(defaultdirs.UserDirsFactory())
	defaultDirsReg.Register(defaultdirs.XdgUserDirsFactory(a.Runner))

	a.Audio = audioReg
	a.Display = displayReg
	a.Backlight = backlightReg
	a.Session = sessionReg
	a.Pointer = pointerReg
	a.Keyboard = keyboardReg
	a.Power = powerReg
	a.Bluetooth = btReg
	a.Notify = notifyReg
	a.DefaultApps = defaultAppsReg
	a.DefaultDirs = defaultDirsReg
}

func skipConfigLoad(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	if cmd.Annotations[skipConfigAnnotation] == "true" {
		return true
	}
	root := cmd.Root()
	for c := cmd; c != nil && c != root; c = c.Parent() {
		if c.Parent() == root && (c.Name() == "help" || c.Name() == "completion") {
			return true
		}
	}
	return false
}

// Run builds the Cobra command tree and executes it.
func Run(args []string, stdout, stderr io.Writer) int {
	a := &App{
		Env: &cli.Env{
			Config:     config.Default(),
			Runner:     execx.Default,
			Stdout:     stdout,
			Stderr:     stderr,
			ConfigPath: config.DefaultPath(),
			ColorMode:  "auto",
		},
		autoLoadConfig: true,
	}
	a.registerBackends()
	root := a.NewRootCmd()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	if err := root.Execute(); err != nil {
		errPal := a.Palette(stderr)
		_, _ = fmt.Fprintf(stderr, "%s %v\n", errPal.ErrBold("conf:"), err)
		if isUsageError(err) {
			return 2
		}
		return 1
	}
	return 0
}

// NewRootCmd constructs the root Cobra command for conf.
func (a *App) NewRootCmd() *cobra.Command {
	disableCommandSortingOnce.Do(func() {
		cobra.EnableCommandSorting = false
	})

	if a.ConfigPath == "" {
		a.ConfigPath = config.DefaultPath()
	}
	if a.ColorMode == "" {
		a.ColorMode = "auto"
	}

	root := &cobra.Command{
		Use:           "conf",
		Short:         "Control desktop settings from one command",
		Long:          "conf lets you control audio, display, session, input, power, Bluetooth, notifications, default applications, and default user directories with one command. It automatically detects which system tools are installed.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if err := term.ValidateColorMode(a.EffectiveColorMode()); err != nil {
				return usageError{err: err}
			}
			if a.ConfigPath == "" {
				a.ConfigPath = config.DefaultPath()
			}
			if !a.autoLoadConfig || skipConfigLoad(cmd) {
				return nil
			}
			if len(a.RegisteredDomains()) == 0 {
				a.registerBackends()
			}
			cfg, err := config.LoadWithOptions(a.ConfigPath, config.LoadOptions{
				Domains:     a.RegisteredDomains(),
				RequireFile: cmd.Root().PersistentFlags().Changed("config"),
			})
			if err != nil {
				return err
			}
			a.Config = cfg
			return nil
		},
	}

	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{err: err}
	})

	pf := root.PersistentFlags()
	pf.BoolVar(&a.JSONOutput, "json", a.JSONOutput, "Output JSON (useful for scripts)")
	pf.StringVar(&a.ColorMode, "color", a.ColorMode, "Color output mode (auto|always|never)")
	pf.BoolVar(&a.NoColor, "no-color", a.NoColor, "Disable colors")
	pf.StringVar(&a.ConfigPath, "config", a.ConfigPath, "Config file path (TOML/YAML/JSON)")

	root.AddGroup(
		&cobra.Group{ID: groupDesktop, Title: "Desktop Settings:"},
		&cobra.Group{ID: groupConfig, Title: "Configuration & Diagnostics:"},
	)

	desktopCmds := []*cobra.Command{
		cliaudio.New(a.Env),
		clidisplay.New(a.Env),
		clisession.New(a.Env),
		cliinput.New(a.Env),
		clipower.New(a.Env),
		clibluetooth.New(a.Env),
		clinotify.New(a.Env),
		clidefaultapps.New(a.Env),
		clidefaultdirs.New(a.Env),
	}
	for _, cmd := range desktopCmds {
		cmd.GroupID = groupDesktop
	}

	doctorCmd := a.newDoctorCmd()
	doctorCmd.GroupID = groupConfig
	configCmd := a.newConfigCmd()
	configCmd.GroupID = groupConfig

	root.AddCommand(desktopCmds...)
	root.AddCommand(
		doctorCmd,
		configCmd,
		a.newVersionCmd(),
	)
	ensureHelpOrUnknownCmd(root)
	return root
}

func helpOrUnknownCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageError{err: fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())}
	}
	return cmd.Help()
}

func ensureHelpOrUnknownCmd(cmd *cobra.Command) {
	if cmd.HasSubCommands() && cmd.Run == nil && cmd.RunE == nil {
		cmd.RunE = helpOrUnknownCmd
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		cmd.Annotations[skipConfigAnnotation] = "true"
	}
	for _, sub := range cmd.Commands() {
		ensureHelpOrUnknownCmd(sub)
	}
}
