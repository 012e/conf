package app

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/domain"
	"conf/internal/term"
)

func (a *App) newAudioCmd() *cobra.Command {
	detectSwitcher := func() (domain.AudioSwitcher, error) {
		b, name, err := a.Audio.Detect(a.overrideFor("audio"))
		if err != nil {
			return nil, err
		}
		sw, ok := b.(domain.AudioSwitcher)
		if !ok {
			return nil, fmt.Errorf("audio backend %q does not support switching devices or listing inputs; use wpctl or pactl", name)
		}
		return sw, nil
	}

	statusRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Audio.Detect(a.overrideFor("audio"))
		if err != nil {
			return err
		}
		st, err := b.Status()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(st)
		}
		a.printWarnings(st.Warnings)
		p := a.palette(a.Stdout)
		muted := ""
		if st.Muted {
			muted = " " + p.ErrBold("[MUTED]")
		}
		sinkName := "unknown"
		if st.Sink != nil {
			sinkName = st.Sink.Description
		}
		fmt.Fprintf(a.Stdout, "%d%%%s  %s  (using %s)\n", st.Volume, muted, sinkName, st.Backend)
		return nil
	}

	volCmd := &cobra.Command{
		Use:     "volume",
		Aliases: []string{"vol"},
		Short:   "Get or set the volume",
	}
	volCmd.AddCommand(
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Get the current volume",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Audio.Detect(a.overrideFor("audio"))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]any{"volume": st.Volume, "muted": st.Muted})
				}
				fmt.Fprintf(a.Stdout, "%d%%\n", st.Volume)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <value|+N%|-N%>",
			Short: "Set or adjust the volume",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				b, _, err := a.Audio.Detect(a.overrideFor("audio"))
				if err != nil {
					return err
				}
				vol, err := b.SetVolume(args[0])
				if err != nil {
					return err
				}
				if a.jsonOutput {
					return a.emitJSON(map[string]int{"volume": vol})
				}
				fmt.Fprintf(a.Stdout, "%d%%\n", vol)
				return nil
			},
		},
	)

	printMute := func(muted bool) error {
		if a.jsonOutput {
			return a.emitJSON(map[string]bool{"muted": muted})
		}
		p := a.palette(a.Stdout)
		if muted {
			fmt.Fprintln(a.Stdout, p.Warn("muted"))
		} else {
			fmt.Fprintln(a.Stdout, p.OK("unmuted"))
		}
		return nil
	}

	muteCmd := newBoolSwitchCmd(boolSwitchSpec{
		use:     "mute",
		short:   "Mute, unmute, or check sound mute state",
		getDesc: "Show whether sound is muted",
		onDesc:  "Mute sound",
		offDesc: "Unmute sound",
		togDesc: "Toggle mute state",
		get: func() error {
			b, _, err := a.Audio.Detect(a.overrideFor("audio"))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printMute(st.Muted)
		},
		set: func(mode string) error {
			b, _, err := a.Audio.Detect(a.overrideFor("audio"))
			if err != nil {
				return err
			}
			muted, err := b.SetMute(mode)
			if err != nil {
				return err
			}
			return printMute(muted)
		},
	})

	listOutputsRun := func(_ *cobra.Command, _ []string) error {
		b, _, err := a.Audio.Detect(a.overrideFor("audio"))
		if err != nil {
			return err
		}
		sinks, err := b.ListSinks()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(sinks)
		}
		a.printAudioDevices(a.palette(a.Stdout), sinks)
		return nil
	}

	listInputsRun := func(_ *cobra.Command, _ []string) error {
		sw, err := detectSwitcher()
		if err != nil {
			return err
		}
		sources, err := sw.ListSources()
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(sources)
		}
		a.printAudioDevices(a.palette(a.Stdout), sources)
		return nil
	}

	setOutputRun := func(_ *cobra.Command, args []string) error {
		sw, err := detectSwitcher()
		if err != nil {
			return err
		}
		q := a.resolveAlias(strings.Join(args, " "), "audio_outputs", "audio_sinks")
		dev, err := sw.SetDefaultSink(q)
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(dev)
		}
		fmt.Fprintf(a.Stdout, "default output: %s (%s)\n", dev.Description, dev.Name)
		return nil
	}

	outputCmd := &cobra.Command{
		Use:     "output",
		Aliases: []string{"sink"},
		Short:   "List, get, or switch speaker/headphone outputs",
	}
	outputCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List speakers, headphones, and other outputs",
			Args:  cobra.NoArgs,
			RunE:  listOutputsRun,
		},
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Show the default speaker/headphone output",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, _, err := a.Audio.Detect(a.overrideFor("audio"))
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if st.Sink == nil {
					return fmt.Errorf("no default output device found")
				}
				if a.jsonOutput {
					return a.emitJSON(st.Sink)
				}
				fmt.Fprintf(a.Stdout, "%s (%s)\n", st.Sink.Description, st.Sink.Name)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default speaker/headphone output",
			Args:  cobra.MinimumNArgs(1),
			RunE:  setOutputRun,
		},
	)

	setInputRun := func(_ *cobra.Command, args []string) error {
		sw, err := detectSwitcher()
		if err != nil {
			return err
		}
		q := a.resolveAlias(strings.Join(args, " "), "audio_inputs", "audio_sources")
		dev, err := sw.SetDefaultSource(q)
		if err != nil {
			return err
		}
		if a.jsonOutput {
			return a.emitJSON(dev)
		}
		fmt.Fprintf(a.Stdout, "default input: %s (%s)\n", dev.Description, dev.Name)
		return nil
	}

	inputCmd := &cobra.Command{
		Use:     "input",
		Aliases: []string{"source"},
		Short:   "List, get, or switch microphone inputs",
	}
	inputCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List microphones and other inputs",
			Args:  cobra.NoArgs,
			RunE:  listInputsRun,
		},
		&cobra.Command{
			Use:     "get",
			Aliases: []string{"status"},
			Short:   "Show the default microphone input",
			Args:    cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				sources, err := sw.ListSources()
				if err != nil {
					return err
				}
				for _, d := range sources {
					if d.Default {
						if a.jsonOutput {
							return a.emitJSON(d)
						}
						fmt.Fprintf(a.Stdout, "%s (%s)\n", d.Description, d.Name)
						return nil
					}
				}
				return fmt.Errorf("no default input device found")
			},
		},
		&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default microphone input",
			Args:  cobra.MinimumNArgs(1),
			RunE:  setInputRun,
		},
	)

	outputsLegacyCmd := &cobra.Command{
		Use:        "outputs",
		Aliases:    []string{"sinks"},
		Short:      "List speakers, headphones, and other outputs",
		Deprecated: "use `conf audio output list` instead",
		Hidden:     true,
		Args:       cobra.NoArgs,
		RunE:       listOutputsRun,
	}

	inputsLegacyCmd := &cobra.Command{
		Use:        "inputs",
		Aliases:    []string{"sources"},
		Short:      "List microphones and other inputs",
		Deprecated: "use `conf audio input list` instead",
		Hidden:     true,
		Args:       cobra.NoArgs,
		RunE:       listInputsRun,
	}

	setOutputLegacyCmd := &cobra.Command{
		Use:        "set-output <name|alias|substring>",
		Aliases:    []string{"set-sink"},
		Short:      "Switch default speaker/headphone output",
		Deprecated: "use `conf audio output set` instead",
		Hidden:     true,
		Args:       cobra.MinimumNArgs(1),
		RunE:       setOutputRun,
	}

	setInputLegacyCmd := &cobra.Command{
		Use:        "set-input <name|alias|substring>",
		Aliases:    []string{"set-source"},
		Short:      "Switch default microphone input",
		Deprecated: "use `conf audio input set` instead",
		Hidden:     true,
		Args:       cobra.MinimumNArgs(1),
		RunE:       setInputRun,
	}

	cmd := &cobra.Command{
		Use:     "audio",
		Aliases: []string{"sound"},
		Short:   "Control volume, mute, speakers, and microphones",
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show volume, mute, and current output device", RunE: statusRun},
		volCmd,
		muteCmd,
		outputCmd,
		inputCmd,
		outputsLegacyCmd,
		inputsLegacyCmd,
		setOutputLegacyCmd,
		setInputLegacyCmd,
	)
	return cmd
}

func (a *App) printAudioDevices(p term.Palette, devs []domain.AudioDevice) {
	rows := make([][]string, 0, len(devs))
	for _, d := range devs {
		mark := ""
		vol := fmt.Sprintf("%d%%", d.Volume)
		if d.Default {
			mark = p.OKBold("*")
		}
		if d.Muted {
			vol = p.Warn(fmt.Sprintf("%d%% (muted)", d.Volume))
		}
		rows = append(rows, []string{mark, d.ID, vol, d.Description, d.Name})
	}
	fmt.Fprintln(a.Stdout, p.Table([]string{"", "ID", "VOL", "DEVICE", "NAME"}, rows, tableOpts(a.Stdout, term.RightAlign(1, 2))...))
}
