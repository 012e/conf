package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var negativeNumRE = regexp.MustCompile(`^-\d+(\.\d+)?%?$`)

// AddBackendFlag registers a persistent --backend flag scoped to a command subtree.
func AddBackendFlag(cmd *cobra.Command, target *string, domainName string) {
	cmd.PersistentFlags().StringVar(target, "backend", "", fmt.Sprintf("Force a specific %s tool for this command", domainName))
}

// AddLocalBackendFlag registers a non-persistent --backend flag for a single command.
func AddLocalBackendFlag(cmd *cobra.Command, target *string, domainName string) {
	cmd.Flags().StringVar(target, "backend", "", fmt.Sprintf("Force a specific %s tool for this command", domainName))
}

// AllowNegativeArgs configures a leaf Cobra command to accept negative numeric
// positional arguments (such as -5%, -10, -0.5, or -1) without Cobra/pflag
// treating them as unknown shorthand flags.
//
// Flag parsing is performed inside the wrapped Args hook (which runs before
// PersistentPreRunE, PreRunE, and RunE in Cobra) so persistent flags such as
// --config, --color, --no-color, --json, and --backend are populated before
// parent hooks execute, while Args validation and RunE receive only positional
// arguments.
func AllowNegativeArgs(cmd *cobra.Command) {
	if cmd == nil {
		return
	}

	origArgs := cmd.Args
	origPreRunE := cmd.PreRunE
	origPreRun := cmd.PreRun
	origRunE := cmd.RunE
	origRun := cmd.Run
	origPostRunE := cmd.PostRunE
	origPostRun := cmd.PostRun

	cmd.DisableFlagParsing = true

	var posArgs []string

	cmd.Args = func(c *cobra.Command, rawArgs []string) error {
		mergeAllFlags(c)
		flagArgs, parsedPos := splitNegativeArgs(rawArgs, c.Flags())

		fs := c.Flags()
		fs.ParseErrorsAllowlist = pflag.ParseErrorsAllowlist(c.FParseErrWhitelist)
		if err := fs.Parse(flagArgs); err != nil {
			if errors.Is(err, pflag.ErrHelp) {
				return pflag.ErrHelp
			}
			return c.FlagErrorFunc()(c, err)
		}

		if helpVal, err := fs.GetBool("help"); err == nil && helpVal {
			return pflag.ErrHelp
		}

		posArgs = parsedPos
		if origArgs != nil {
			return origArgs(c, posArgs)
		}
		return nil
	}

	if origPreRunE != nil {
		cmd.PreRunE = func(c *cobra.Command, _ []string) error {
			return origPreRunE(c, posArgs)
		}
		cmd.PreRun = nil
	} else if origPreRun != nil {
		cmd.PreRun = func(c *cobra.Command, _ []string) {
			origPreRun(c, posArgs)
		}
	}

	if origRunE != nil {
		cmd.RunE = func(c *cobra.Command, _ []string) error {
			return origRunE(c, posArgs)
		}
		cmd.Run = nil
	} else if origRun != nil {
		cmd.RunE = func(c *cobra.Command, _ []string) error {
			origRun(c, posArgs)
			return nil
		}
		cmd.Run = nil
	}

	if origPostRunE != nil {
		cmd.PostRunE = func(c *cobra.Command, _ []string) error {
			return origPostRunE(c, posArgs)
		}
		cmd.PostRun = nil
	} else if origPostRun != nil {
		cmd.PostRun = func(c *cobra.Command, _ []string) {
			origPostRun(c, posArgs)
		}
	}
}

func mergeAllFlags(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.AddFlagSet(cmd.PersistentFlags())
	for p := cmd.Parent(); p != nil; p = p.Parent() {
		fs.AddFlagSet(p.PersistentFlags())
	}
}

func splitNegativeArgs(args []string, fs *pflag.FlagSet) (flagArgs, posArgs []string) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(tok, "--") {
			flagArgs = append(flagArgs, tok)
			if !strings.Contains(tok, "=") {
				if f := fs.Lookup(tok[2:]); f != nil && f.NoOptDefVal == "" && i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		if tok == "-" || negativeNumRE.MatchString(tok) {
			posArgs = append(posArgs, tok)
			continue
		}
		if strings.HasPrefix(tok, "-") {
			flagArgs = append(flagArgs, tok)
			if !strings.Contains(tok, "=") && shortConsumesNext(tok[1:], fs) && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, tok)
	}
	return flagArgs, posArgs
}

func shortConsumesNext(shorts string, fs *pflag.FlagSet) bool {
	for i := 0; i < len(shorts); i++ {
		f := fs.ShorthandLookup(shorts[i : i+1])
		if f == nil {
			return false
		}
		if f.NoOptDefVal == "" {
			return i == len(shorts)-1
		}
	}
	return false
}
