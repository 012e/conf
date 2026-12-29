package keyboard

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"conf/internal/cli"
	"conf/internal/domain"
)

type optionReplacement struct {
	Old      string
	New      string
	Category string
}

func filterKeyboardLayouts(layouts []domain.KeyboardLayout, layoutFilter, query string) []domain.KeyboardLayout {
	lf := strings.ToLower(strings.TrimSpace(layoutFilter))
	q := strings.ToLower(strings.TrimSpace(query))

	var out []domain.KeyboardLayout
	for _, l := range layouts {
		if lf != "" {
			if strings.ToLower(l.Name) != lf {
				continue
			}
			if q == "" {
				out = append(out, l)
				continue
			}
			var matched []domain.KeyboardVariant
			for _, v := range l.Variants {
				if strings.Contains(strings.ToLower(v.Name+" "+v.Description), q) {
					matched = append(matched, v)
				}
			}
			if len(matched) > 0 || strings.Contains(strings.ToLower(l.Name+" "+l.Description), q) {
				cp := l
				cp.Variants = matched
				out = append(out, cp)
			}
			continue
		}

		if q == "" {
			out = append(out, l)
			continue
		}
		if strings.Contains(strings.ToLower(l.Name+" "+l.Description), q) {
			out = append(out, l)
			continue
		}
		var matched []domain.KeyboardVariant
		for _, v := range l.Variants {
			if strings.Contains(strings.ToLower(v.Name+" "+v.Description), q) {
				matched = append(matched, v)
			}
		}
		if len(matched) > 0 {
			cp := l
			cp.Variants = matched
			out = append(out, cp)
		}
	}
	return out
}

func printKeyboardLayoutsTable(env *cli.Env, layouts []domain.KeyboardLayout, showVariants bool) error {
	if len(layouts) == 0 {
		_, err := fmt.Fprintln(env.Stdout, "no matching keyboard layouts")
		return err
	}
	p := env.Palette(env.Stdout)
	if showVariants {
		rows := make([][]string, 0, len(layouts))
		for _, l := range layouts {
			status := "-"
			if l.Active {
				status = p.OK("active")
			}
			desc := l.Description
			if desc == "" {
				desc = "-"
			}
			rows = append(rows, []string{status, l.Name, "-", desc})
			for _, v := range l.Variants {
				vStatus := "-"
				if v.Active {
					vStatus = p.OK("active")
				}
				vDesc := v.Description
				if vDesc == "" {
					vDesc = "-"
				}
				rows = append(rows, []string{vStatus, l.Name, v.Name, vDesc})
			}
		}
		_, err := fmt.Fprintln(env.Stdout, p.Table([]string{"STATUS", "LAYOUT", "VARIANT", "DESCRIPTION"}, rows, cli.TableOpts(env.Stdout)...))
		return err
	}

	hasAnyVariants := false
	for _, l := range layouts {
		if len(l.Variants) > 0 {
			hasAnyVariants = true
			break
		}
	}

	rows := make([][]string, 0, len(layouts))
	for _, l := range layouts {
		status := "-"
		if l.Active {
			status = p.OK("active")
		}
		desc := l.Description
		if desc == "" {
			desc = "-"
		}
		if hasAnyVariants {
			variants := "-"
			if len(l.Variants) > 0 {
				variants = strconv.Itoa(len(l.Variants))
			}
			rows = append(rows, []string{status, l.Name, desc, variants})
		} else {
			rows = append(rows, []string{status, l.Name, desc})
		}
	}
	headers := []string{"STATUS", "LAYOUT", "DESCRIPTION"}
	if hasAnyVariants {
		headers = append(headers, "VARIANTS")
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table(headers, rows, cli.TableOpts(env.Stdout)...))
	return err
}

func splitKeyboardOptions(args []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, arg := range args {
		for _, part := range strings.Split(arg, ",") {
			p := strings.TrimSpace(part)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func indexCatalog(catalog []domain.KeyboardOption) map[string]domain.KeyboardOption {
	byName := make(map[string]domain.KeyboardOption, len(catalog))
	for _, opt := range catalog {
		byName[opt.Name] = opt
	}
	return byName
}

func enrichKeyboardOptions(active []string, byName map[string]domain.KeyboardOption) []domain.KeyboardOption {
	out := make([]domain.KeyboardOption, 0, len(active))
	for _, name := range active {
		if meta, ok := byName[name]; ok {
			meta.Active = true
			out = append(out, meta)
			continue
		}
		out = append(out, domain.KeyboardOption{
			Name:   name,
			Active: true,
		})
	}
	return out
}

func filterKeyboardOptions(catalog []domain.KeyboardOption, query, category string, enabledOnly bool) []domain.KeyboardOption {
	q := strings.ToLower(strings.TrimSpace(query))
	cat := strings.ToLower(strings.TrimSpace(category))
	var out []domain.KeyboardOption
	for _, opt := range catalog {
		if enabledOnly && !opt.Active {
			continue
		}
		if cat != "" {
			if strings.ToLower(opt.Group) != cat && !strings.Contains(strings.ToLower(opt.Category), cat) {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(opt.Name + " " + opt.Group + " " + opt.Category + " " + opt.Description)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, opt)
	}
	return out
}

func formatOptionLabel(opt domain.KeyboardOption) string {
	if opt.Description != "" {
		return fmt.Sprintf("%s — %s", opt.Name, opt.Description)
	}
	return opt.Name
}

func printKeyboardOptionsTable(env *cli.Env, opts []domain.KeyboardOption, showStatus bool) error {
	if len(opts) == 0 {
		if showStatus {
			_, err := fmt.Fprintln(env.Stdout, "no matching keyboard options")
			return err
		}
		_, err := fmt.Fprintln(env.Stdout, "no keyboard options enabled")
		return err
	}
	p := env.Palette(env.Stdout)
	rows := make([][]string, 0, len(opts))
	for _, opt := range opts {
		cat := opt.Category
		if cat == "" {
			cat = "-"
		}
		desc := opt.Description
		if desc == "" {
			desc = "-"
		}
		if showStatus {
			status := "-"
			if opt.Active {
				status = p.OK("enabled")
			}
			rows = append(rows, []string{status, opt.Name, cat, desc})
		} else {
			rows = append(rows, []string{opt.Name, cat, desc})
		}
	}
	headers := []string{"OPTION", "CATEGORY", "EFFECT"}
	if showStatus {
		headers = []string{"STATUS", "OPTION", "CATEGORY", "EFFECT"}
	}
	_, err := fmt.Fprintln(env.Stdout, p.Table(headers, rows, cli.TableOpts(env.Stdout)...))
	return err
}

func unknownOptionError(name string, catalog []domain.KeyboardOption) error {
	suggestions := suggestKeyboardOptions(name, catalog, 3)
	if len(suggestions) > 0 {
		return fmt.Errorf("unknown keyboard option %q (did you mean: %s?) — use --force to bypass", name, strings.Join(suggestions, ", "))
	}
	return fmt.Errorf("unknown keyboard option %q — run 'conf keyboard option available' to browse, or use --force to bypass", name)
}

func validateKeyboardOptions(requested []string, byName map[string]domain.KeyboardOption, catalog []domain.KeyboardOption, force bool) error {
	if len(byName) == 0 {
		return nil
	}
	if !force {
		for _, name := range requested {
			if _, ok := byName[name]; !ok {
				return unknownOptionError(name, catalog)
			}
		}
	}
	// Detect multiple conflicting choices within the same single-select category.
	byGroup := map[string][]string{}
	groupCat := map[string]string{}
	for _, name := range requested {
		meta, ok := byName[name]
		if !ok || !meta.Exclusive || meta.Group == "" {
			continue
		}
		byGroup[meta.Group] = append(byGroup[meta.Group], name)
		groupCat[meta.Group] = meta.Category
	}
	for group, names := range byGroup {
		if len(names) > 1 {
			cat := groupCat[group]
			if cat == "" {
				cat = group
			}
			return fmt.Errorf("conflicting options in %q: %s (only one can be enabled)", cat, strings.Join(names, ", "))
		}
	}
	return nil
}

func mergeKeyboardOptions(current, additions []string, byName map[string]domain.KeyboardOption) ([]string, []optionReplacement) {
	next := make([]string, len(current))
	copy(next, current)
	var replaced []optionReplacement

	for _, add := range additions {
		meta, hasMeta := byName[add]
		if hasMeta && meta.Exclusive && meta.Group != "" {
			filtered := next[:0]
			var removed []string
			for _, cur := range next {
				if cur == add {
					filtered = append(filtered, cur)
					continue
				}
				if cm, ok := byName[cur]; ok && cm.Group == meta.Group {
					removed = append(removed, cur)
					continue
				}
				filtered = append(filtered, cur)
			}
			next = filtered
			cat := meta.Category
			if cat == "" {
				cat = meta.Group
			}
			for _, old := range removed {
				replaced = append(replaced, optionReplacement{
					Old:      old,
					New:      add,
					Category: cat,
				})
			}
		}

		exists := false
		for _, cur := range next {
			if cur == add {
				exists = true
				break
			}
		}
		if !exists {
			next = append(next, add)
		}
	}
	return next, replaced
}

func removeKeyboardOptions(current, removals []string, byName map[string]domain.KeyboardOption, catalog []domain.KeyboardOption, force bool) ([]string, []string, error) {
	activeSet := make(map[string]bool, len(current))
	for _, cur := range current {
		activeSet[cur] = true
	}

	removeSet := map[string]bool{}
	var missing []string
	for _, name := range removals {
		if activeSet[name] {
			removeSet[name] = true
			continue
		}
		if !force && len(byName) > 0 {
			if _, ok := byName[name]; !ok {
				return nil, nil, unknownOptionError(name, catalog)
			}
		}
		missing = append(missing, name)
	}

	var next []string
	for _, cur := range current {
		if !removeSet[cur] {
			next = append(next, cur)
		}
	}
	return next, missing, nil
}

func suggestKeyboardOptions(query string, catalog []domain.KeyboardOption, limit int) []string {
	type scored struct {
		name  string
		score int
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 {
		return nil
	}
	_, qSuffix, _ := strings.Cut(q, ":")

	var candidates []scored
	for _, opt := range catalog {
		name := strings.ToLower(opt.Name)
		d := levenshtein(q, name)
		maxDist := 3
		if len(q) >= 10 {
			maxDist = 4
		}
		if strings.HasPrefix(name, q) || strings.HasPrefix(q, name) {
			if d > 1 {
				d = 1
			}
		}
		if qSuffix != "" {
			if _, oSuffix, ok := strings.Cut(name, ":"); ok && oSuffix == qSuffix && d > 2 {
				d = 2
			}
		}
		if d <= maxDist {
			candidates = append(candidates, scored{name: opt.Name, score: d})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score < candidates[j].score
		}
		return candidates[i].name < candidates[j].name
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.name
	}
	return out
}

func levenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := cur[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			cur[j] = m
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func printReplacementNotes(env *cli.Env, replaced []optionReplacement) {
	if env.JSONOutput || len(replaced) == 0 {
		return
	}
	p := env.Palette(env.Stderr)
	for _, r := range replaced {
		_, _ = fmt.Fprintf(env.Stderr, "%s replaced %s with %s (%s allows one choice)\n", p.Warn("note:"), r.Old, r.New, r.Category)
	}
}
