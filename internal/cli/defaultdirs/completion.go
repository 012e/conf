package defaultdirs

import (
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func dirKeyCompletions(toComplete string) []string {
	q := strings.ToLower(strings.TrimSpace(toComplete))
	var comps []string
	for _, spec := range builtInDirs {
		if q != "" && !strings.HasPrefix(spec.Name, q) {
			continue
		}
		comps = append(comps, spec.Name+"\tXDG_"+spec.Key+"_DIR")
	}
	return comps
}

func completeDirKey(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return dirKeyCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeSet(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return dirKeyCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
	case 1:
		return nil, cobra.ShellCompDirectiveFilterDirs
	default:
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeUnset(detect func() (domain.DefaultDirs, string, error)) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		b, _, err := detect()
		if err != nil {
			return dirKeyCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		mgr, ok := b.(domain.DefaultDirsManager)
		if !ok {
			return dirKeyCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		keys, err := mgr.ConfiguredKeys()
		if err != nil {
			return dirKeyCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, k := range keys {
			spec := specForKey(k)
			if q != "" && !strings.HasPrefix(spec.Name, q) {
				continue
			}
			comps = append(comps, spec.Name+"\tXDG_"+spec.Key+"_DIR")
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeBackend(env *cli.Env) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if env == nil || env.DefaultDirs == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, name := range env.DefaultDirs.Names() {
			if q == "" || strings.HasPrefix(strings.ToLower(name), q) {
				comps = append(comps, name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}
}
