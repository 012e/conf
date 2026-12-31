package audio

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
	"conf/internal/term"
)

// New builds the audio command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	detect := func() (domain.Audio, error) {
		b, _, err := env.Audio.Detect(env.OverrideFor(domain.DomainAudio, override))
		return b, err
	}

	detectSwitcher := func() (domain.AudioSwitcher, error) {
		b, name, err := env.Audio.Detect(env.OverrideFor(domain.DomainAudio, override))
		if err != nil {
			return nil, err
		}
		sw, ok := b.(domain.AudioSwitcher)
		if !ok {
			return nil, fmt.Errorf("audio backend %q does not support switching devices or listing microphones", name)
		}
		return sw, nil
	}

	printVolume := func(vol int) error {
		if env.JSONOutput {
			return env.EmitJSON(map[string]int{"volume": vol})
		}
		_, err := fmt.Fprintf(env.Stdout, "%d%%\n", vol)
		return err
	}

	const subcmdGet = "get"

	volCmd := &cobra.Command{
		Use:   "volume",
		Short: "Get, set, or adjust the volume",
	}
	volGetCmd := &cobra.Command{
		Use:   subcmdGet,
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
			return printVolume(st.Volume)
		},
	}
	volSetCmd := &cobra.Command{
		Use:   "set <value>",
		Short: "Set the volume",
		Long:  "Set the volume to an absolute level (e.g. 50, 50%, or 0.5 for 0.0-1.5 ratio).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pct, err := domain.ParseVolume(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			vol, err := b.SetVolume(pct)
			if err != nil {
				return err
			}
			return printVolume(vol)
		},
	}
	volUpCmd := &cobra.Command{
		Use:   "up <amount>",
		Short: "Increase the volume",
		Long:  "Increase the volume by a percentage step (e.g. 5 or 5%).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			step, err := domain.ParseVolumeStep(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			vol, err := b.AdjustVolume(step)
			if err != nil {
				return err
			}
			return printVolume(vol)
		},
	}
	volDownCmd := &cobra.Command{
		Use:   "down <amount>",
		Short: "Decrease the volume",
		Long:  "Decrease the volume by a percentage step (e.g. 5 or 5%).",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			step, err := domain.ParseVolumeStep(args[0])
			if err != nil {
				return err
			}
			b, err := detect()
			if err != nil {
				return err
			}
			vol, err := b.AdjustVolume(-step)
			if err != nil {
				return err
			}
			return printVolume(vol)
		},
	}
	volCmd.AddCommand(
		volGetCmd,
		cli.MarkMutating(volSetCmd),
		cli.MarkMutating(volUpCmd),
		cli.MarkMutating(volDownCmd),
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

	speakerCmd := &cobra.Command{
		Use:   "speaker",
		Short: "List, get, or switch speaker/headphone devices",
	}
	speakerCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List speakers, headphones, and other audio outputs",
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
			Use:   subcmdGet,
			Short: "Show the default speaker/headphone device",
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
					return fmt.Errorf("no default speaker device found")
				}
				if env.JSONOutput {
					return env.EmitJSON(st.Sink)
				}
				_, err = fmt.Fprintf(env.Stdout, "%s (%s)\n", st.Sink.Description, st.Sink.Name)
				return err
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default speaker/headphone device",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasAudioOutputs, strings.Join(args, " "))
				dev, err := sw.SetDefaultSink(q)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(dev)
				}
				_, err = fmt.Fprintf(env.Stdout, "default speaker: %s (%s)\n", dev.Description, dev.Name)
				return err
			},
		}),
	)

	micCmd := &cobra.Command{
		Use:   "mic",
		Short: "List, get, or switch microphone devices",
	}
	micCmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List microphones and other capture devices",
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
			Use:   subcmdGet,
			Short: "Show the default microphone device",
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
				return fmt.Errorf("no default microphone device found")
			},
		},
		cli.MarkMutating(&cobra.Command{
			Use:   "set <name|alias|substring>",
			Short: "Switch default microphone device",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				sw, err := detectSwitcher()
				if err != nil {
					return err
				}
				q := env.ResolveAlias(config.AliasAudioInputs, strings.Join(args, " "))
				dev, err := sw.SetDefaultSource(q)
				if err != nil {
					return err
				}
				if env.JSONOutput {
					return env.EmitJSON(dev)
				}
				_, err = fmt.Fprintf(env.Stdout, "default mic: %s (%s)\n", dev.Description, dev.Name)
				return err
			},
		}),
	)

	cmd := &cobra.Command{
		Use:   domain.DomainAudio,
		Short: "Control volume, mute, speakers, and microphones",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainAudio)
	cmd.AddCommand(
		volCmd,
		muteCmd,
		speakerCmd,
		micCmd,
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
