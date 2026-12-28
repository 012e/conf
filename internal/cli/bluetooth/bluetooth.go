package bluetooth

import (
	"fmt"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

// New builds the bluetooth command group.
func New(env *cli.Env) *cobra.Command {
	var override string

	printBT := func(st domain.BluetoothStatus) error {
		if env.JSONOutput {
			return env.EmitJSON(st)
		}
		p := env.Palette(env.Stdout)
		state := p.Warn("off")
		if st.Powered {
			state = p.OK("on")
		}
		_, err := fmt.Fprintf(env.Stdout, "bluetooth: %s  (%s %s)\n", state, st.Name, st.Controller)
		return err
	}

	powerCmd := cli.NewBoolSwitchCmd(cli.BoolSwitchSpec{
		Use:     "power",
		Short:   "Turn Bluetooth on, off, or check its power state",
		GetDesc: "Show whether Bluetooth is powered on",
		OnDesc:  "Turn Bluetooth on",
		OffDesc: "Turn Bluetooth off",
		TogDesc: "Toggle Bluetooth power",
		Get: func() error {
			b, _, err := env.Bluetooth.Detect(env.OverrideFor(domain.DomainBluetooth, override))
			if err != nil {
				return err
			}
			st, err := b.Status()
			if err != nil {
				return err
			}
			return printBT(st)
		},
		Set: func(mode string) error {
			b, _, err := env.Bluetooth.Detect(env.OverrideFor(domain.DomainBluetooth, override))
			if err != nil {
				return err
			}
			st, err := b.SetPower(mode)
			if err != nil {
				return err
			}
			return printBT(st)
		},
	})

	cmd := &cobra.Command{
		Use:   domain.DomainBluetooth,
		Short: "Turn Bluetooth on/off and check its status",
	}
	cli.AddBackendFlag(cmd, &override, domain.DomainBluetooth)
	cmd.AddCommand(
		powerCmd,
	)
	return cmd
}
