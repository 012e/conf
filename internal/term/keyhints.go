package term

import "strings"

// RenderKeyHints styles keyboard hint keys in cyan (Accent) and descriptions/separators in Dim.
func RenderKeyHints(hints string, p Palette) string {
	if p.Renderer == nil {
		p = Plain()
	}
	items := splitKeyHints(hints)
	if len(items) == 0 {
		return ""
	}
	rendered := make([]string, 0, len(items))
	for _, item := range items {
		key, desc, hasDesc := strings.Cut(item, " ")
		desc = strings.TrimSpace(desc)
		if hasDesc && desc != "" {
			rendered = append(rendered, p.Accent(key)+p.Dim(" "+desc))
		} else {
			rendered = append(rendered, p.Accent(key))
		}
	}
	return strings.Join(rendered, p.Dim(" • "))
}

func splitKeyHints(hints string) []string {
	var items []string
	chunks := strings.FieldsFunc(hints, func(r rune) bool {
		return r == '·' || r == '•'
	})
	for _, chunk := range chunks {
		rest := strings.TrimSpace(chunk)
		for rest != "" {
			idx := strings.Index(rest, "  ")
			if idx < 0 {
				items = append(items, rest)
				break
			}
			if part := strings.TrimSpace(rest[:idx]); part != "" {
				items = append(items, part)
			}
			rest = strings.TrimSpace(rest[idx+2:])
		}
	}
	return items
}
