package defaultapps

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
)

var commonDesktops = []string{"GNOME", "KDE", "sway", "Hyprland", "XFCE", "i3"}

func completeRoleTarget() func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return roleTargetCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func roleTargetCompletions(toComplete string) []string {
	q := strings.ToLower(strings.TrimSpace(toComplete))
	var comps []string
	for _, role := range builtInRoles {
		if q != "" && !strings.HasPrefix(role.Name, q) {
			continue
		}
		comps = append(comps, role.Name+"\t"+roleDescription(role))
	}
	return comps
}

func completeMimeTarget(detect func() (domain.DefaultApps, string, error)) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return mimeTargetCompletions(detect, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func mimeTargetCompletions(detect func() (domain.DefaultApps, string, error), toComplete string) []string {
	q := strings.ToLower(strings.TrimSpace(toComplete))

	// Extensions aren't enumerated; disable file completion.
	if strings.HasPrefix(q, ".") {
		return nil
	}

	var comps []string
	seen := map[string]bool{}
	add := func(val, desc string) {
		key := strings.ToLower(val)
		if seen[key] {
			return
		}
		seen[key] = true
		if desc != "" {
			comps = append(comps, val+"\t"+desc)
		} else {
			comps = append(comps, val)
		}
	}

	if strings.Count(q, "/") == 1 {
		mediaType, subtype, _ := strings.Cut(q, "/")
		if isValidMimeSegment(mediaType) && (subtype == "" || subtype == "*") {
			add(mediaType+"/*", "all "+mediaType+" MIME types")
		}
	}

	if b, _, err := detect(); err == nil {
		if mimes, err := b.KnownMimes(q); err == nil {
			for _, m := range dedupNormalizedMimes(mimes) {
				if q == "" || strings.HasPrefix(m, q) {
					add(m, "")
				}
			}
		}
	}
	return comps
}

func roleDescription(role Role) string {
	if len(role.Mimes) == 1 {
		return role.Mimes[0]
	}
	return fmt.Sprintf("%s (+%d)", role.Mimes[0], len(role.Mimes)-1)
}

func completeRoleSet(env *cli.Env, detect func() (domain.DefaultApps, string, error)) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return roleTargetCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		return completeSetApps(env, detect, args, toComplete, func(_ domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveRoleTarget(raw, "set")
		})
	}
}

func completeMimeSet(env *cli.Env, detect func() (domain.DefaultApps, string, error)) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return mimeTargetCompletions(detect, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		return completeSetApps(env, detect, args, toComplete, func(b domain.DefaultApps, raw string) (resolvedTarget, error) {
			return resolveMimeTarget(b, raw, "set")
		})
	}
}

func completeSetApps(
	env *cli.Env,
	detect func() (domain.DefaultApps, string, error),
	args []string,
	toComplete string,
	resolve targetResolver,
) ([]string, cobra.ShellCompDirective) {
	b, _, err := detect()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	installed, err := b.ListInstalled()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	targetMimes := map[string]bool{}
	hasTarget := false
	if target, err := resolve(b, args[0]); err == nil {
		hasTarget = true
		for _, m := range target.Mimes {
			targetMimes[strings.ToLower(m)] = true
		}
	}

	used := map[string]bool{}
	for _, prev := range args[1:] {
		used[strings.ToLower(strings.TrimSpace(prev))] = true
		if app, err := resolveApp(env, installed, prev, false); err == nil {
			used[strings.ToLower(app.ID)] = true
		}
	}

	q := strings.ToLower(strings.TrimSpace(toComplete))

	// Offer matching configured aliases first.
	var aliasComps []string
	if env != nil && env.Config != nil && env.Config.Aliases != nil {
		if aliases, ok := env.Config.Aliases[config.AliasDefaultApps]; ok {
			keys := make([]string, 0, len(aliases))
			for k := range aliases {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				lk := strings.ToLower(k)
				if used[lk] {
					continue
				}
				if q != "" && !strings.HasPrefix(lk, q) {
					continue
				}
				aliasComps = append(aliasComps, k+"\talias -> "+aliases[k])
			}
		}
	}

	var matchingVisible, matchingHidden []domain.DesktopApp
	var otherVisible, otherHidden []domain.DesktopApp
	for _, app := range installed {
		if used[strings.ToLower(app.ID)] {
			continue
		}
		if !appMatchesCompletion(app, q) {
			continue
		}
		if hasTarget && appAdvertisesAnyMime(app, targetMimes) {
			if app.NoDisplay {
				matchingHidden = append(matchingHidden, app)
			} else {
				matchingVisible = append(matchingVisible, app)
			}
			continue
		}
		if app.NoDisplay {
			otherHidden = append(otherHidden, app)
		} else {
			otherVisible = append(otherVisible, app)
		}
	}

	var chosen []domain.DesktopApp
	switch {
	case len(matchingVisible) > 0:
		chosen = matchingVisible
	case len(otherVisible) > 0:
		chosen = otherVisible
	case len(matchingHidden) > 0:
		chosen = matchingHidden
	default:
		chosen = otherHidden
	}

	sort.Slice(chosen, func(i, j int) bool {
		return strings.ToLower(chosen[i].ID) < strings.ToLower(chosen[j].ID)
	})

	comps := make([]string, 0, len(aliasComps)+len(chosen))
	comps = append(comps, aliasComps...)
	for _, app := range chosen {
		name := strings.TrimSpace(app.Name)
		if name != "" && !strings.EqualFold(name, app.ID) {
			comps = append(comps, app.ID+"\t"+name)
		} else {
			comps = append(comps, app.ID)
		}
	}
	return comps, cobra.ShellCompDirectiveNoFileComp
}

func appMatchesCompletion(app domain.DesktopApp, qLower string) bool {
	if qLower == "" {
		return true
	}
	for _, key := range []string{
		strings.ToLower(app.ID),
		strings.ToLower(strings.TrimSpace(app.Name)),
		reverseDNSLeaf(app.ID),
		binaryBasename(app.TryExec),
		binaryBasename(firstExecToken(app.Exec)),
	} {
		if key != "" && strings.HasPrefix(key, qLower) {
			return true
		}
	}
	return false
}

func appAdvertisesAnyMime(app domain.DesktopApp, targetMimes map[string]bool) bool {
	for _, mt := range app.MimeTypes {
		if targetMimes[strings.ToLower(strings.TrimSpace(mt))] {
			return true
		}
	}
	return false
}

func completeRoleUnsetTarget(
	detectManager func(string) (domain.DefaultApps, domain.DefaultAppsManager, error),
	desktop *string,
) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		_, mgr, err := detectManager("listing configured MIME types")
		if err != nil {
			return roleTargetCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		entries, err := mgr.ListConfigured(strings.TrimSpace(*desktop))
		if err != nil {
			return roleTargetCompletions(toComplete), cobra.ShellCompDirectiveNoFileComp
		}

		configured := make(map[string]domain.MimeDefault, len(entries))
		for _, e := range entries {
			mt := strings.ToLower(strings.TrimSpace(e.MimeType))
			if mt != "" {
				configured[mt] = e
			}
		}

		q := strings.ToLower(strings.TrimSpace(toComplete))
		var comps []string
		for _, role := range builtInRoles {
			if q != "" && !strings.HasPrefix(role.Name, q) {
				continue
			}
			count := 0
			var firstApp *domain.DesktopApp
			for _, m := range role.Mimes {
				if e, ok := configured[strings.ToLower(m)]; ok {
					count++
					if firstApp == nil {
						firstApp = e.Default
					}
				}
			}
			if count == 0 {
				continue
			}
			desc := roleDescription(role)
			if count == len(role.Mimes) && firstApp != nil {
				desc = appDisplayName(firstApp)
			}
			comps = append(comps, role.Name+"\t"+desc)
		}

		return comps, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	}
}

func completeMimeUnsetTarget(
	detect func() (domain.DefaultApps, string, error),
	detectManager func(string) (domain.DefaultApps, domain.DefaultAppsManager, error),
	desktop *string,
) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		_, mgr, err := detectManager("listing configured MIME types")
		if err != nil {
			return mimeTargetCompletions(detect, toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		entries, err := mgr.ListConfigured(strings.TrimSpace(*desktop))
		if err != nil {
			return mimeTargetCompletions(detect, toComplete), cobra.ShellCompDirectiveNoFileComp
		}

		configured := make(map[string]domain.MimeDefault, len(entries))
		for _, e := range entries {
			mt := strings.ToLower(strings.TrimSpace(e.MimeType))
			if mt != "" {
				configured[mt] = e
			}
		}

		q := strings.ToLower(strings.TrimSpace(toComplete))
		mimes := make([]string, 0, len(configured))
		for m := range configured {
			if q != "" && !strings.HasPrefix(m, q) {
				continue
			}
			mimes = append(mimes, m)
		}
		sort.Strings(mimes)

		comps := make([]string, 0, len(mimes))
		for _, m := range mimes {
			e := configured[m]
			if e.Default != nil {
				comps = append(comps, m+"\t"+appDisplayName(e.Default))
			} else {
				comps = append(comps, m)
			}
		}

		return comps, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	}
}

func completeDesktop(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	q := strings.ToLower(strings.TrimSpace(toComplete))
	var comps []string
	seen := map[string]bool{}
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		key := strings.ToLower(d)
		if seen[key] {
			return
		}
		if q != "" && !strings.HasPrefix(key, q) {
			return
		}
		seen[key] = true
		comps = append(comps, d)
	}

	if xdg := os.Getenv("XDG_CURRENT_DESKTOP"); xdg != "" {
		for part := range strings.SplitSeq(xdg, ":") {
			add(part)
		}
	}
	for _, d := range commonDesktops {
		add(d)
	}
	return comps, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
}
