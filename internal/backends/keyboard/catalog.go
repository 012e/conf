package keyboard

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"conf/internal/domain"
)

const defaultXKBRulesDir = "/usr/share/X11/xkb/rules"

var reXKBSymbols = regexp.MustCompile(`xkb_symbols\s+"([^"]+)"`)

type xkbConfigRegistry struct {
	LayoutList struct {
		Layouts []struct {
			ConfigItem struct {
				Name        string `xml:"name"`
				Description string `xml:"description"`
			} `xml:"configItem"`
			VariantList struct {
				Variants []struct {
					ConfigItem struct {
						Name        string `xml:"name"`
						Description string `xml:"description"`
					} `xml:"configItem"`
				} `xml:"variant"`
			} `xml:"variantList"`
		} `xml:"layout"`
	} `xml:"layoutList"`
	OptionList struct {
		Groups []struct {
			AllowMultiple string `xml:"allowMultipleSelection,attr"`
			ConfigItem    struct {
				Name        string `xml:"name"`
				Description string `xml:"description"`
			} `xml:"configItem"`
			Options []struct {
				ConfigItem struct {
					Name        string `xml:"name"`
					Description string `xml:"description"`
				} `xml:"configItem"`
			} `xml:"option"`
		} `xml:"group"`
	} `xml:"optionList"`
}

// ParseLayoutCatalogXML parses an XKB rules XML file (e.g. evdev.xml) into
// KeyboardLayout entries with their variants.
func ParseLayoutCatalogXML(data []byte) ([]domain.KeyboardLayout, error) {
	var reg xkbConfigRegistry
	if err := xml.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse keyboard layout catalog xml: %w", err)
	}
	out := make([]domain.KeyboardLayout, 0, len(reg.LayoutList.Layouts))
	for _, l := range reg.LayoutList.Layouts {
		name := strings.TrimSpace(l.ConfigItem.Name)
		if name == "" {
			continue
		}
		var variants []domain.KeyboardVariant
		for _, v := range l.VariantList.Variants {
			vName := strings.TrimSpace(v.ConfigItem.Name)
			if vName == "" {
				continue
			}
			variants = append(variants, domain.KeyboardVariant{
				Name:        vName,
				Description: strings.TrimSpace(v.ConfigItem.Description),
			})
		}
		out = append(out, domain.KeyboardLayout{
			Name:        name,
			Description: strings.TrimSpace(l.ConfigItem.Description),
			Variants:    variants,
		})
	}
	return out, nil
}

// ParseLayoutCatalogLST parses an XKB rules .lst file (e.g. evdev.lst) into
// KeyboardLayout entries with their variants as a fallback when XML is unavailable.
func ParseLayoutCatalogLST(content string) []domain.KeyboardLayout {
	var out []domain.KeyboardLayout
	idxByName := map[string]int{}
	section := ""

	for raw := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "!") {
			section = trimmed
			continue
		}
		if trimmed == "" {
			continue
		}
		switch section {
		case "! layout":
			fields := strings.Fields(trimmed)
			if len(fields) < 2 {
				continue
			}
			name := fields[0]
			desc := strings.TrimSpace(strings.TrimPrefix(trimmed, name))
			if _, exists := idxByName[name]; exists {
				continue
			}
			idxByName[name] = len(out)
			out = append(out, domain.KeyboardLayout{
				Name:        name,
				Description: desc,
			})
		case "! variant":
			fields := strings.Fields(trimmed)
			if len(fields) < 3 {
				continue
			}
			vName := fields[0]
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, vName))
			layoutName, desc, ok := strings.Cut(rest, ":")
			if !ok {
				continue
			}
			layoutName = strings.TrimSpace(layoutName)
			desc = strings.TrimSpace(desc)
			idx, ok := idxByName[layoutName]
			if !ok {
				continue
			}
			out[idx].Variants = append(out[idx].Variants, domain.KeyboardVariant{
				Name:        vName,
				Description: desc,
			})
		}
	}
	return out
}

// LoadLayoutCatalog loads available keyboard layouts and variants from the
// system XKB rules directory.
func LoadLayoutCatalog(rulesDir, rules string) ([]domain.KeyboardLayout, error) {
	if rulesDir == "" {
		rulesDir = defaultXKBRulesDir
	}
	candidates := ruleBaseCandidates(rules)
	for _, base := range candidates {
		data, err := os.ReadFile(filepath.Join(rulesDir, base+".xml"))
		if err != nil {
			continue
		}
		layouts, err := ParseLayoutCatalogXML(data)
		if err == nil && len(layouts) > 0 {
			return layouts, nil
		}
	}
	for _, base := range candidates {
		data, err := os.ReadFile(filepath.Join(rulesDir, base+".lst"))
		if err != nil {
			continue
		}
		if layouts := ParseLayoutCatalogLST(string(data)); len(layouts) > 0 {
			return layouts, nil
		}
	}
	return nil, fmt.Errorf("keyboard layout catalog not found in %s", rulesDir)
}

// ParseOptionCatalogXML parses an XKB rules XML file (e.g. evdev.xml) into
// human-readable KeyboardOption entries.
func ParseOptionCatalogXML(data []byte) ([]domain.KeyboardOption, error) {
	var reg xkbConfigRegistry
	if err := xml.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse keyboard option catalog xml: %w", err)
	}
	var out []domain.KeyboardOption
	for _, g := range reg.OptionList.Groups {
		groupName := strings.TrimSpace(g.ConfigItem.Name)
		category := strings.TrimSpace(g.ConfigItem.Description)
		if category == "" {
			category = groupName
		}
		exclusive := strings.ToLower(strings.TrimSpace(g.AllowMultiple)) != "true"
		for _, opt := range g.Options {
			name := strings.TrimSpace(opt.ConfigItem.Name)
			if name == "" {
				continue
			}
			out = append(out, domain.KeyboardOption{
				Name:        name,
				Group:       groupName,
				Category:    category,
				Description: strings.TrimSpace(opt.ConfigItem.Description),
				Exclusive:   exclusive,
			})
		}
	}
	return out, nil
}

// ParseOptionCatalogLST parses an XKB rules .lst file (e.g. evdev.lst) as a
// fallback when the XML catalog is unavailable.
func ParseOptionCatalogLST(content string) []domain.KeyboardOption {
	type groupMeta struct {
		group    string
		category string
	}
	groups := map[string]groupMeta{}
	var out []domain.KeyboardOption

	inOptions := false
	for raw := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "!") {
			inOptions = trimmed == "! option"
			continue
		}
		if !inOptions || trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		desc := strings.TrimSpace(strings.TrimPrefix(trimmed, name))
		if !strings.Contains(name, ":") {
			groups[name] = groupMeta{group: name, category: desc}
			continue
		}
		prefix, _, _ := strings.Cut(name, ":")
		meta := groups[prefix]
		if meta.group == "" {
			meta = groupMeta{group: prefix, category: prefix}
		}
		out = append(out, domain.KeyboardOption{
			Name:        name,
			Group:       meta.group,
			Category:    meta.category,
			Description: desc,
		})
	}
	return out
}

// ParseOptionRules parses the `! option` section of an XKB rules file (e.g.
// evdev) and returns a reverse map from symbol expressions (such as
// "capslock(swapescape)") to canonical option names (such as "caps:swapescape").
// Names present in preferred (e.g. from the catalog) win over deprecated aliases.
func ParseOptionRules(content string, preferred map[string]bool) map[string]string {
	type candidate struct {
		opt    string
		inPref bool
	}
	chosen := map[string]candidate{}

	inOptions := false
	for raw := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "!") {
			fields := strings.Fields(trimmed)
			inOptions = len(fields) == 2 && fields[0] == "!" && fields[1] == "option" ||
				len(fields) == 4 && fields[0] == "!" && fields[1] == "option" && fields[2] == "=" && fields[3] == "symbols"
			continue
		}
		if !inOptions || trimmed == "" {
			continue
		}
		lhs, rhs, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		opt := strings.TrimSpace(lhs)
		expr := strings.TrimPrefix(strings.TrimSpace(rhs), "+")
		if opt == "" || expr == "" || strings.Contains(opt, "*") {
			continue
		}
		// Normalize whitespace around '+'.
		parts := strings.Split(expr, "+")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		expr = strings.Join(parts, "+")

		isPref := preferred[opt]
		prev, exists := chosen[expr]
		if !exists || (!prev.inPref && isPref) {
			chosen[expr] = candidate{opt: opt, inPref: isPref}
		}
	}

	out := make(map[string]string, len(chosen))
	for expr, c := range chosen {
		out[expr] = c.opt
	}
	return out
}

// ParseActiveSymbols extracts option names from `xkbcomp -xkb $DISPLAY -` output
// using a reverse symbol map built by ParseOptionRules.
func ParseActiveSymbols(xkbcompOut string, symMap map[string]string) []string {
	if len(symMap) == 0 {
		return nil
	}
	m := reXKBSymbols.FindStringSubmatch(xkbcompOut)
	if len(m) < 2 {
		return nil
	}
	maxParts := 1
	for expr := range symMap {
		if n := strings.Count(expr, "+") + 1; n > maxParts {
			maxParts = n
		}
	}

	tokens := strings.Split(m[1], "+")
	for i := range tokens {
		tokens[i] = strings.TrimSpace(tokens[i])
	}

	var opts []string
	seen := map[string]bool{}
	for i := 0; i < len(tokens); {
		if tokens[i] == "" {
			i++
			continue
		}
		matched := false
		limit := maxParts
		if rem := len(tokens) - i; rem < limit {
			limit = rem
		}
		for n := limit; n >= 1; n-- {
			expr := strings.Join(tokens[i:i+n], "+")
			if opt, ok := symMap[expr]; ok {
				if !seen[opt] {
					seen[opt] = true
					opts = append(opts, opt)
				}
				i += n
				matched = true
				break
			}
		}
		if !matched {
			i++
		}
	}
	return opts
}

// SplitOptions splits a comma-separated option string, trimming blanks and
// deduplicating while preserving order.
func SplitOptions(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for part := range strings.SplitSeq(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// JoinOptions normalizes and joins options into a comma-separated string.
func JoinOptions(opts []string) string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range opts {
		for _, p := range SplitOptions(raw) {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return strings.Join(out, ",")
}

func ruleBaseCandidates(rules string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		// Guard against path traversal if a rules value is ever malformed.
		if name == "" || strings.ContainsAny(name, `/\`) || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	add(rules)
	add("evdev")
	add("base")
	return out
}

// LoadOptionCatalog loads available keyboard options from the system XKB rules directory.
func LoadOptionCatalog(rulesDir, rules string) ([]domain.KeyboardOption, error) {
	if rulesDir == "" {
		rulesDir = defaultXKBRulesDir
	}
	candidates := ruleBaseCandidates(rules)
	for _, base := range candidates {
		data, err := os.ReadFile(filepath.Join(rulesDir, base+".xml"))
		if err != nil {
			continue
		}
		opts, err := ParseOptionCatalogXML(data)
		if err == nil && len(opts) > 0 {
			return opts, nil
		}
	}
	for _, base := range candidates {
		data, err := os.ReadFile(filepath.Join(rulesDir, base+".lst"))
		if err != nil {
			continue
		}
		if opts := ParseOptionCatalogLST(string(data)); len(opts) > 0 {
			return opts, nil
		}
	}
	return nil, fmt.Errorf("keyboard option catalog not found in %s", rulesDir)
}

// LoadSymbolMap loads the reverse symbol-to-option mapping from the rules directory.
func LoadSymbolMap(rulesDir, rules string, catalog []domain.KeyboardOption) (map[string]string, error) {
	if rulesDir == "" {
		rulesDir = defaultXKBRulesDir
	}
	preferred := make(map[string]bool, len(catalog))
	for _, opt := range catalog {
		preferred[opt.Name] = true
	}
	for _, base := range ruleBaseCandidates(rules) {
		data, err := os.ReadFile(filepath.Join(rulesDir, base))
		if err != nil {
			continue
		}
		if m := ParseOptionRules(string(data), preferred); len(m) > 0 {
			return m, nil
		}
	}
	return nil, fmt.Errorf("keyboard option rules not found in %s", rulesDir)
}
