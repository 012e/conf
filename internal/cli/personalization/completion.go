package personalization

import (
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/domain"
)

func completeBackgroundMode(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	q := strings.ToLower(strings.TrimSpace(toComplete))
	var comps []string
	for _, m := range domain.ValidBackgroundModes() {
		s := string(m)
		if q == "" || strings.HasPrefix(s, q) {
			comps = append(comps, s)
		}
	}
	return comps, cobra.ShellCompDirectiveNoFileComp
}

func completeBackgroundBackend(env *cli.Env) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if env == nil || env.Background == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, name := range env.Background.Names() {
			if q == "" || strings.HasPrefix(strings.ToLower(name), q) {
				comps = append(comps, name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeCursorBackend(env *cli.Env) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if env == nil || env.Cursor == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, name := range env.Cursor.Names() {
			if q == "" || strings.HasPrefix(strings.ToLower(name), q) {
				comps = append(comps, name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeCursorTheme(detect func() (domain.Cursor, string, error)) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		b, _, err := detect()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		cat, ok := b.(domain.CursorThemeCatalog)
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		themes, err := cat.ListCursorThemes()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, t := range themes {
			if q != "" && !strings.HasPrefix(strings.ToLower(t.Name), q) {
				continue
			}
			if t.Description != "" {
				comps = append(comps, t.Name+"\t"+t.Description)
			} else {
				comps = append(comps, t.Name)
			}
		}
		return comps, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeColorScheme(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return matchPrefix([]string{
		string(domain.ColorSchemeDark), string(domain.ColorSchemeLight), string(domain.ColorSchemeDefault),
	}, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeColorSchemeBackend(env *cli.Env) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if env == nil || env.ColorScheme == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return matchPrefix(env.ColorScheme.Names(), toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func matchPrefix(values []string, toComplete string) []string {
	q := strings.ToLower(strings.TrimSpace(toComplete))
	var comps []string
	for _, v := range values {
		if strings.HasPrefix(strings.ToLower(v), q) {
			comps = append(comps, v)
		}
	}
	return comps
}
