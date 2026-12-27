package audio

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
	"conf/internal/term"
)

// New builds the audio command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Audio, error) {
		b, _, err := env.Audio.Detect(env.OverrideFor("audio", override))
		return b, err
	}

	detectSwitcher := func() (domain.AudioSwitcher, error) {
		b, name, err := env.Audio.Detect(env.OverrideFor("audio", override))
		if err != nil {
			return nil, err
		}
		sw, ok := b.(domain.AudioSwitcher)
		if !ok {
			return nil, fmt.Errorf("audio backend %q does not support switching devices or listing inputs", name)
		}
		return sw, nil
	}

	volCmd := &cobra.Command{
		Use:   "volume",
		Short: "Get or set the volume",
	}
	volSetCmd := &cobra.Command{
		Use:   "set <value|+N%|-N%>",
		Short: "Set or adjust the volume",
		Long:  "Set or adjust the volume (e.g. 50, 50%, 0.5 for 0.0-1.5 ratio, +5%, -10%, +5, or -5).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			b, err := detect()
			if err != nil {
				return err
			}
			vol, err := b.SetVolume(args[0])
			if err != nil {
				return err
			}
			if env.JSONOutput {
				return env.EmitJSON(map[string]int{"volume": vol})
			}
			_, err = fmt.Fprintf(env.Stdout, "%d%%\n", vol)
			return err
		},
	}
	cli.AllowNegativeArgs(volSetCmd)
	volCmd.AddCommand(
		&cobra.Command{
			Use:   "get",
			Short: "Get the current volume",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				st, err := b.Status()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(map[string]int{"volume": st.Volume})
				}
				_, err = fmt.Fprintf(env.Stdout, "%d%%\n", st.Volume)
				return err
			},
		},
		volSetCmd,
	)

	printMute := func(muted bool) error {
		if env.JSONOutput {
			return env.EmitJSON(map[string]bool{"muted": muted})
		}
		p := env.Palette(env.Stdout)
		if muted {
			_, err := fmt.Fprintln(env.Stdout, p.Warn("muted"))
			return err
		}
		_, err := fmt.Fprintln(env.Stdout, p.OK("unmuted"))
		return err
	}

	muteCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "mute",
		Short:   "Mute, unmute, or check sound mute state",
		GetDesc: "Show whether sound is muted",
		OnDesc:  "Mute sound",
		OffDesc: "Unmute sound",
		TogDesc: "Toggle mute state",
		Get: func() error {
			b, err := detect()
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printMute(st.Muted)
		},
		Set: func(mode string) error {
			b, err := detect()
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

	outputCmd := &cobra.Command{
		Use:   "output",
		Short: "List, get, or switch speaker/headphone outputs",
	}
	outputCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List speakers, headphones, and other outputs",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
				if err != nil {
					return err
				}
				devs, err := b.ListSinks()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(cli.NonNilSlice(devs))
				}
				return printAudioDevices(env, env.Palette(env.Stdout), devs)
			},
		},
		&cobra.Command{
			Use:   "get",
			Short: "Show the default speaker/headphone output",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				b, err := detect()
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
				if env.JSONOutput {
					return env.EmitJSON(st.Sink)
				}
				_, err = fmt.Fprintf(env.Stdout, "%s (%s)\n", st.Sink.Description, st.Sink.Name)
				return err
			},
		},
		&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default speaker/headphone output",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				q := env.ResolveAlias("audio_outputs", strings.Join(args, " "))
				dev, err := sw.SetDefaultSink(q)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(dev)
				}
				_, err = fmt.Fprintf(env.Stdout, "default output: %s (%s)\n", dev.Description, dev.Name)
				return err
			},
		},
	)

	inputCmd := &cobra.Command{
		Use:   "input",
		Short: "List, get, or switch microphone inputs",
	}
	inputCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List microphones and other inputs",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				devs, err := sw.ListSources()
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(cli.NonNilSlice(devs))
				}
				return printAudioDevices(env, env.Palette(env.Stdout), devs)
			},
		},
		&cobra.Command{
			Use:   "get",
			Short: "Show the default microphone input",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				devs, err := sw.ListSources()
				if err != nil {
					return err
				}
				for _, d := range devs {
					if d.Default {
						if env.JSONOutput {
							return env.EmitJSON(d)
						}
						_, err := fmt.Fprintf(env.Stdout, "%s (%s)\n", d.Description, d.Name)
						return err
					}
				}
				return fmt.Errorf("no default input device found")
			},
		},
		&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default microphone input",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				q := env.ResolveAlias("audio_inputs", strings.Join(args, " "))
				dev, err := sw.SetDefaultSource(q)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(dev)
				}
				_, err = fmt.Fprintf(env.Stdout, "default input: %s (%s)\n", dev.Description, dev.Name)
				return err
			},
		},
	)

	cmd := &cobra.Command{
		Use:   "audio",
		Short: "Control volume, mute, speakers, and microphones",
	}
	cli.AddBackendFlag(cmd, &override, "audio")
	cmd.AddCommand(
		volCmd,
		muteCmd,
		outputCmd,
		inputCmd,
	)
	return cmd
}

func printAudioDevices(env *cli.Env, p term.Palette, devs []domain.AudioDevice) error {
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
	_, err := fmt.Fprintln(env.Stdout, p.Table([]string{"", "ID", "VOL", "DEVICE", "NAME"}, rows, cli.TableOpts(env.Stdout, term.RightAlign(1, 2), term.NoWrap(0, 1, 2))...))
	return err
}
