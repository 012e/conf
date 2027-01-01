package app

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"conf/internal/audit"

	"conf/internal/backends/audio"
	"conf/internal/backends/background"
	"conf/internal/backends/backlight"
	"conf/internal/backends/battery"
	"conf/internal/backends/bluetooth"
	"conf/internal/backends/colorscheme"
	"conf/internal/backends/cursor"
	"conf/internal/backends/defaultapps"
	"conf/internal/backends/defaultdirs"
	"conf/internal/backends/display"
	"conf/internal/backends/idle"
	"conf/internal/backends/notify"
	"conf/internal/backends/power"
	"conf/internal/backends/session"
	"conf/internal/backends/wifi"
	"conf/internal/cli"
	cliaudio "conf/internal/cli/audio"
	clibluetooth "conf/internal/cli/bluetooth"
	clidefaultapps "conf/internal/cli/defaultapps"
	clidefaultdirs "conf/internal/cli/defaultdirs"
	clidisplay "conf/internal/cli/display"
	clinotify "conf/internal/cli/notify"
	clipersonalization "conf/internal/cli/personalization"
	clipower "conf/internal/cli/power"
	clisession "conf/internal/cli/session"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/pkghint"
	"conf/internal/registry"
	"conf/internal/term"
)

// Version is the CLI version string (overridden via -ldflags in release builds).
var Version = "0.2.0"

const (
	skipConfigAnnotation = "conf/skip-config"
	annotationTrue       = "true"
	pathKey              = "path"
)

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
		"invalid argument:",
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
	// DetectPackages overrides host distro detection for install hints; nil uses pkghint.Detect.
	DetectPackages func() pkghint.Resolver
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
			ColorMode:  term.ColorAuto,
		},
	}
	a.registerBackends()
	return a
}

func (a *App) registerBackends() {
	audioReg := registry.New[domain.Audio](domain.DomainAudio)
	audioReg.Register(audio.WpctlFactory(a.Runner))
	audioReg.Register(audio.PactlFactory(a.Runner))
	audioReg.Register(audio.AmixerFactory(a.Runner))

	displayReg := registry.New[domain.Display](domain.DomainDisplay)
	displayReg.Register(display.MutterFactory())
	displayReg.Register(display.MuffinFactory())
	displayReg.Register(display.KscreenFactory(a.Runner))
	displayReg.Register(display.DeepinFactory(a.Runner))
	displayReg.Register(display.WlrRandrFactory(a.Runner))
	displayReg.Register(display.XrandrFactory(a.Runner))

	backlightDefault := func() string {
		return a.Config.GetDefault(config.DefaultBacklight, "")
	}
	backlightReg := registry.New[domain.Backlight](domain.DomainBacklight)
	backlightReg.Register(backlight.LogindFactoryFunc(a.Runner, backlightDefault))
	backlightReg.Register(backlight.SysfsFactoryFunc(backlightDefault))
	backlightReg.Register(backlight.XrandrFactoryFunc(a.Runner, backlightDefault))

	sessionReg := registry.New[domain.Session](domain.DomainSession)
	sessionReg.Register(session.KscreenlockerFactory(a.Runner))
	sessionReg.Register(session.CinnamonFactory(a.Runner))
	sessionReg.Register(session.MateFactory(a.Runner))
	sessionReg.Register(session.XfceFactory(a.Runner))
	sessionReg.Register(session.LxqtFactory(a.Runner))
	sessionReg.Register(session.DeepinFactory(a.Runner, nil))
	sessionReg.Register(session.XscreensaverFactory(a.Runner))
	sessionReg.Register(session.XsetFactory(a.Runner))
	sessionReg.Register(session.SwayidleFactory(a.Runner))
	sessionReg.Register(session.XSSLockFactory(a.Runner))

	screenOffReg := registry.New[domain.IdleTimer](domain.DomainScreenOff)
	screenOffReg.Register(idle.GsettingsScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.PowerdevilScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.CinnamonScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.MateScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.XfceScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.LxqtScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.CosmicScreenOffFactory(nil))
	screenOffReg.Register(idle.DeepinScreenOffFactory(a.Runner, nil))
	screenOffReg.Register(idle.XscreensaverScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.XsetScreenOffFactory(a.Runner))
	screenOffReg.Register(idle.SwayidleScreenOffFactory(a.Runner))

	sleepReg := registry.New[domain.IdleTimer](domain.DomainSleep)
	sleepReg.Register(idle.GsettingsSleepFactory(a.Runner))
	sleepReg.Register(idle.PowerdevilSleepFactory(a.Runner))
	sleepReg.Register(idle.CinnamonSleepFactory(a.Runner))
	sleepReg.Register(idle.MateSleepFactory(a.Runner))
	sleepReg.Register(idle.UnitySleepFactory(a.Runner))
	sleepReg.Register(idle.XfceSleepFactory(a.Runner))
	sleepReg.Register(idle.LxqtSleepFactory(a.Runner))
	sleepReg.Register(idle.CosmicSleepFactory(nil))
	sleepReg.Register(idle.DeepinSleepFactory(a.Runner, nil))
	sleepReg.Register(idle.SwayidleSleepFactory(a.Runner))
	sleepReg.Register(idle.XidlehookSleepFactory(a.Runner))
	sleepReg.Register(idle.XautolockSleepFactory(a.Runner))

	powerReg := registry.New[domain.Power](domain.DomainPower)
	powerReg.Register(power.PowerProfilesFactory(a.Runner))

	batteryReg := registry.New[domain.Battery](domain.DomainBattery)
	batteryReg.Register(battery.SysfsFactory())
	batteryReg.Register(battery.UpowerFactory(a.Runner))

	btReg := registry.New[domain.Bluetooth](domain.DomainBluetooth)
	btReg.Register(bluetooth.BluezFactory())
	btReg.Register(bluetooth.BluetoothctlFactory(a.Runner))

	wifiReg := registry.New[domain.Wifi](domain.DomainWifi)
	wifiReg.Register(wifi.NetworkManagerFactory())
	wifiReg.Register(wifi.IwdFactory())

	notifyReg := registry.New[domain.Notify](domain.DomainNotify)
	notifyReg.Register(notify.GsettingsFactory(a.Runner))
	notifyReg.Register(notify.PlasmaFactory(a.Runner))
	notifyReg.Register(notify.CinnamonFactory(a.Runner))
	notifyReg.Register(notify.MateFactory(a.Runner))
	notifyReg.Register(notify.PantheonFactory(a.Runner))
	notifyReg.Register(notify.BudgieFactory(a.Runner))
	notifyReg.Register(notify.XfceFactory(a.Runner))
	notifyReg.Register(notify.LxqtFactory(a.Runner))
	notifyReg.Register(notify.CosmicFactory(nil))
	notifyReg.Register(notify.DeepinFactory(a.Runner, nil))
	notifyReg.Register(notify.DunstctlFactory(a.Runner))
	notifyReg.Register(notify.SwayncFactory(a.Runner))

	defaultAppsReg := registry.New[domain.DefaultApps](domain.DomainDefaultApps)
	defaultAppsReg.Register(defaultapps.MimeappsFactory())
	defaultAppsReg.Register(defaultapps.XdgMimeFactory(a.Runner))

	defaultDirsReg := registry.New[domain.DefaultDirs](domain.DomainDefaultDirs)
	defaultDirsReg.Register(defaultdirs.UserDirsFactory())
	defaultDirsReg.Register(defaultdirs.XdgUserDirsFactory(a.Runner))

	backgroundReg := registry.New[domain.Background](domain.DomainBackground)
	backgroundReg.Register(background.PlasmaFactory(a.Runner))
	backgroundReg.Register(background.GsettingsFactory(a.Runner))
	backgroundReg.Register(background.CinnamonFactory(a.Runner))
	backgroundReg.Register(background.MateFactory(a.Runner))
	backgroundReg.Register(background.XfceFactory(a.Runner))
	backgroundReg.Register(background.LxqtFactory(a.Runner))
	backgroundReg.Register(background.LxdeFactory(a.Runner))
	backgroundReg.Register(background.CosmicFactory(a.Runner))
	backgroundReg.Register(background.DeepinFactory(a.Runner))
	backgroundReg.Register(background.EnlightenmentFactory(a.Runner))
	backgroundReg.Register(background.SwwwFactory(a.Runner))
	backgroundReg.Register(background.FehFactory(a.Runner))
	backgroundReg.Register(background.XwallpaperFactory(a.Runner))

	cursorReg := registry.New[domain.Cursor](domain.DomainCursor)
	cursorReg.Register(cursor.PlasmaFactory(a.Runner))
	cursorReg.Register(cursor.GsettingsFactory(a.Runner))
	cursorReg.Register(cursor.CinnamonFactory(a.Runner))
	cursorReg.Register(cursor.MateFactory(a.Runner))
	cursorReg.Register(cursor.XfceFactory(a.Runner))
	cursorReg.Register(cursor.LxqtFactory(a.Runner))
	cursorReg.Register(cursor.LxdeFactory(a.Runner))
	cursorReg.Register(cursor.CosmicFactory())
	cursorReg.Register(cursor.DeepinFactory(a.Runner))
	cursorReg.Register(cursor.XcursorFactory(a.Runner))

	colorSchemeReg := registry.New[domain.ColorScheme](domain.DomainColorScheme)
	colorSchemeReg.Register(colorscheme.PlasmaFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.GsettingsFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.XappFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.PantheonFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.XfceFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.MateFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.LxdeFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.CosmicFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.DeepinFactory(a.Runner))
	colorSchemeReg.Register(colorscheme.EnlightenmentFactory(a.Runner))

	a.Audio = audioReg
	a.Display = displayReg
	a.Backlight = backlightReg
	a.Session = sessionReg
	a.ScreenOff = screenOffReg
	a.Sleep = sleepReg
	a.Power = powerReg
	a.Battery = batteryReg
	a.Bluetooth = btReg
	a.Wifi = wifiReg
	a.Notify = notifyReg
	a.DefaultApps = defaultAppsReg
	a.DefaultDirs = defaultDirsReg
	a.Background = backgroundReg
	a.Cursor = cursorReg
	a.ColorScheme = colorSchemeReg
}

func skipConfigLoad(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	if cmd.Annotations[skipConfigAnnotation] == annotationTrue {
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
			ColorMode:  term.ColorAuto,
		},
		autoLoadConfig: true,
	}
	a.registerBackends()
	return a.Execute(args)
}

// Execute runs the Cobra command tree with args, records the audit entry if applicable,
// and returns the process exit code (0 ok, 1 runtime error, 2 usage error).
func (a *App) Execute(args []string) int {
	root := a.NewRootCmd()
	root.SetArgs(args)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)

	var (
		mu              sync.Mutex
		detectedDomain  string
		detectedBackend string
	)
	for _, reg := range a.Registries() {
		r := reg
		r.SetOnDetect(func(dom, backend string, _ error) {
			mu.Lock()
			detectedDomain = dom
			detectedBackend = backend
			mu.Unlock()
		})
	}
	defer func() {
		for _, reg := range a.Registries() {
			reg.SetOnDetect(nil)
		}
	}()

	a.ResetAuditState()
	start := time.Now()
	cmd, err := root.ExecuteC()
	duration := time.Since(start)

	exitCode := 0
	if err != nil {
		a.printError(err)
		if isUsageError(err) {
			exitCode = 2
		} else {
			exitCode = 1
		}
	}

	mu.Lock()
	dom, backend := detectedDomain, detectedBackend
	mu.Unlock()
	a.recordAudit(cmd, args, dom, backend, err, exitCode, duration)
	return exitCode
}

func (a *App) packageResolver() pkghint.Resolver {
	if a.DetectPackages != nil {
		return a.DetectPackages()
	}
	return pkghint.Detect()
}

// printError writes err to stderr. A missing backend is followed by install
// hints; unwrapped auto-detection failures are listed one per line.
func (a *App) printError(err error) {
	prefix := a.Palette(a.Stderr).ErrBold("conf:")
	var nbe *registry.NoBackendError
	if !errors.As(err, &nbe) {
		_, _ = fmt.Fprintf(a.Stderr, "%s %v\n", prefix, err)
		return
	}
	if nbe.Backend == "" && err.Error() == nbe.Error() {
		_, _ = fmt.Fprintf(a.Stderr, "%s %s: no available backend\n", prefix, nbe.Domain)
		var others []string
		for _, f := range nbe.Failures {
			if f.OtherDesktop {
				others = append(others, f.Name)
				continue
			}
			_, _ = fmt.Fprintf(a.Stderr, "  - %s: %s\n", f.Name, f.Reason)
		}
		if len(others) > 0 {
			_, _ = fmt.Fprintf(a.Stderr, "  - for other desktops: %s\n", strings.Join(others, ", "))
		}
	} else {
		_, _ = fmt.Fprintf(a.Stderr, "%s %v\n", prefix, err)
	}
	for _, line := range installHints(nbe.Failures, a.packageResolver()) {
		_, _ = fmt.Fprintln(a.Stderr, line)
	}
	_, _ = fmt.Fprintln(a.Stderr, "Run 'conf doctor -v' for details.")
}

func shouldSkipAuditInvocation(cmd *cobra.Command, err error) bool {
	if cmd == nil {
		return false
	}
	if cli.ShouldSkipAudit(cmd) {
		return true
	}
	if f := cmd.Flags().Lookup("help"); f != nil && f.Changed {
		return true
	}
	if err == nil && cmd.HasSubCommands() {
		return true
	}
	return false
}

func deriveDomainFromCommandPath(commandPath string) string {
	switch {
	case strings.HasPrefix(commandPath, "display brightness"):
		return domain.DomainBacklight
	case strings.HasPrefix(commandPath, "session idle screen-off"):
		return domain.DomainScreenOff
	case strings.HasPrefix(commandPath, "session idle sleep"):
		return domain.DomainSleep
	case strings.HasPrefix(commandPath, "power battery"):
		return domain.DomainBattery
	case strings.HasPrefix(commandPath, "personalization background"):
		return domain.DomainBackground
	case strings.HasPrefix(commandPath, "personalization cursor"):
		return domain.DomainCursor
	case strings.HasPrefix(commandPath, "personalization color-scheme"):
		return domain.DomainColorScheme
	}
	if first, _, _ := strings.Cut(commandPath, " "); first != "" {
		return first
	}
	return ""
}

func (a *App) recordAudit(cmd *cobra.Command, args []string, detectedDomain, detectedBackend string, execErr error, exitCode int, duration time.Duration) {
	if shouldSkipAuditInvocation(cmd, execErr) {
		return
	}

	auditCfg := a.Config.Audit
	if a.autoLoadConfig && skipConfigLoad(cmd) {
		auditCfg = config.ApplyAuditEnv(auditCfg)
	}
	if !auditCfg.Enabled {
		return
	}

	mutating := (cmd != nil && cli.IsMutatingCommand(cmd)) || a.WasMutated()
	if mutating && cmd != nil {
		if dryRun, derr := cmd.Flags().GetBool("dry-run"); derr == nil && dryRun {
			mutating = false
		}
	}
	if !mutating && !auditCfg.IncludeReads {
		return
	}

	commandPath := ""
	if cmd != nil && cmd != cmd.Root() {
		commandPath = strings.TrimPrefix(cmd.CommandPath(), "conf ")
	}
	dom := detectedDomain
	if dom == "" {
		dom = deriveDomainFromCommandPath(commandPath)
	}

	status := audit.StatusOK
	errMsg := ""
	if execErr != nil {
		status = audit.StatusError
		errMsg = execErr.Error()
	}

	rawArgs := args
	if rawArgs == nil {
		rawArgs = []string{}
	}

	entry := audit.Entry{
		Timestamp:  time.Now().UTC(),
		Command:    commandPath,
		Domain:     dom,
		Backend:    detectedBackend,
		Args:       rawArgs,
		Mutating:   mutating,
		Status:     status,
		ExitCode:   exitCode,
		Error:      errMsg,
		DurationMs: duration.Milliseconds(),
	}

	store := audit.NewStore(audit.ResolvePath(auditCfg.Path), auditCfg.MaxEntries)
	if writeErr := store.Append(entry); writeErr != nil {
		a.PrintWarnings([]string{fmt.Sprintf("audit log write failed: %v", writeErr)})
	}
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
		a.ColorMode = term.ColorAuto
	}

	root := &cobra.Command{
		Use:           "conf",
		Short:         "Control desktop settings from one command",
		Long:          "conf lets you control audio, display, session, power, Bluetooth, notifications, default applications, default user directories, and personalization with one command. It automatically detects which system tools are installed.",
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
		clipower.New(a.Env),
		clibluetooth.New(a.Env),
		clinotify.New(a.Env),
		clidefaultapps.New(a.Env),
		clidefaultdirs.New(a.Env),
		clipersonalization.New(a.Env),
	}
	for _, cmd := range desktopCmds {
		cmd.GroupID = groupDesktop
	}

	doctorCmd := a.newDoctorCmd()
	doctorCmd.GroupID = groupConfig
	configCmd := a.newConfigCmd()
	configCmd.GroupID = groupConfig
	auditCmd := a.newAuditCmd()
	auditCmd.GroupID = groupConfig
	tuiCmd := a.newTUICmd()
	tuiCmd.GroupID = groupDesktop

	root.AddCommand(desktopCmds...)
	root.AddCommand(
		tuiCmd,
		doctorCmd,
		configCmd,
		auditCmd,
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
		cmd.Annotations[skipConfigAnnotation] = annotationTrue
	}
	for _, sub := range cmd.Commands() {
		ensureHelpOrUnknownCmd(sub)
	}
}
