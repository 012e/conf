package defaultapps

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
)

const (
	targetKindMIME     = "mime"
	colHeaderApp       = "APP"
	colHeaderDesktopID = "DESKTOP ID"
)

type resolvedTarget struct {
	Raw   string
	Kind  string // "role", "scheme", "extension", "wildcard", "mime"
	Mimes []string
}

func defaultCmdHint(cmdHint string) string {
	h := strings.TrimSpace(cmdHint)
	if h == "" {
		return "get"
	}
	return h
}

func looksLikeMimeTarget(q string) bool {
	return strings.Contains(q, "/") ||
		strings.HasPrefix(q, ".") ||
		strings.HasSuffix(q, ":") ||
		strings.HasSuffix(q, "://")
}

// resolveRoleTarget accepts only built-in role names (case-insensitive).
func resolveRoleTarget(raw string, cmdHint string) (resolvedTarget, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return resolvedTarget{}, fmt.Errorf("role cannot be empty")
	}

	if role, ok := lookupRole(q); ok {
		return resolvedTarget{
			Raw:   role.Name,
			Kind:  "role",
			Mimes: slices.Clone(role.Mimes),
		}, nil
	}

	if looksLikeMimeTarget(q) {
		hint := defaultCmdHint(cmdHint)
		return resolvedTarget{}, fmt.Errorf("%q is a MIME target, not a built-in role; use: conf default-apps mime %s %s", q, hint, q)
	}

	suggestions := suggestRoles(q, 3)
	if len(suggestions) > 0 {
		return resolvedTarget{}, fmt.Errorf("unknown role %q (did you mean: %s?); valid roles: %s", q, strings.Join(suggestions, ", "), strings.Join(roleNames(), ", "))
	}
	return resolvedTarget{}, fmt.Errorf("unknown role %q; valid roles: %s", q, strings.Join(roleNames(), ", "))
}

// resolveMimeTarget accepts only Layer 2 targets: URI scheme, file extension,
// MIME wildcard, or exact MIME type.
func resolveMimeTarget(b domain.DefaultApps, raw string, cmdHint string) (resolvedTarget, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return resolvedTarget{}, fmt.Errorf("target cannot be empty")
	}

	// Reject built-in role names and point to Layer 1.
	if role, ok := lookupRole(q); ok {
		hint := defaultCmdHint(cmdHint)
		return resolvedTarget{}, fmt.Errorf("%q is a built-in role, not a MIME target; use: conf default-apps role %s %s", role.Name, hint, role.Name)
	}

	// 1. URI scheme (ends with ":" or "://").
	if strings.HasSuffix(q, "://") || strings.HasSuffix(q, ":") {
		scheme := strings.TrimSuffix(q, "://")
		scheme = strings.TrimSuffix(scheme, ":")
		scheme = strings.ToLower(scheme)
		if !isValidScheme(scheme) {
			return resolvedTarget{}, fmt.Errorf("invalid URI scheme %q (expected e.g. https://, mailto:, or magnet:)", q)
		}
		return resolvedTarget{
			Raw:   q,
			Kind:  "scheme",
			Mimes: []string{"x-scheme-handler/" + scheme},
		}, nil
	}

	// 2. File extension (starts with ".").
	if strings.HasPrefix(q, ".") {
		if len(q) <= 1 || strings.ContainsAny(q, " \t\r\n/") {
			return resolvedTarget{}, fmt.Errorf("invalid file extension %q (expected e.g. .pdf or .mkv)", q)
		}
		mime, err := b.MimeForExtension(q)
		if err != nil {
			return resolvedTarget{}, fmt.Errorf("resolve extension %q: %w", q, err)
		}
		mime = strings.ToLower(strings.TrimSpace(mime))
		if mime == "" {
			return resolvedTarget{}, fmt.Errorf("unknown file extension %q", q)
		}
		return resolvedTarget{
			Raw:   q,
			Kind:  "extension",
			Mimes: []string{mime},
		}, nil
	}

	// 3. MIME wildcard (e.g. image/*, video/*).
	if before, ok := strings.CutSuffix(q, "/*"); ok {
		mediaType := strings.ToLower(before)
		if !isValidMimeSegment(mediaType) {
			return resolvedTarget{}, fmt.Errorf("invalid MIME wildcard %q (expected e.g. image/* or video/*)", q)
		}
		prefix := mediaType + "/"
		mimes, err := b.KnownMimes(prefix)
		if err != nil {
			return resolvedTarget{}, fmt.Errorf("resolve wildcard %q: %w", q, err)
		}
		cleaned := dedupNormalizedMimes(mimes)
		if len(cleaned) == 0 {
			return resolvedTarget{}, fmt.Errorf("no known MIME types match %q", q)
		}
		return resolvedTarget{
			Raw:   q,
			Kind:  "wildcard",
			Mimes: cleaned,
		}, nil
	}

	// 4. Exact MIME type (type/subtype).
	if strings.Contains(q, "/") {
		left, right, ok := strings.Cut(q, "/")
		if !ok || !isValidMimeSegment(left) || !isValidMimeSegment(right) || strings.Contains(right, "/") {
			return resolvedTarget{}, fmt.Errorf("invalid MIME type %q (expected type/subtype, e.g. application/pdf)", q)
		}
		lower := strings.ToLower(q)
		return resolvedTarget{
			Raw:   lower,
			Kind:  targetKindMIME,
			Mimes: []string{lower},
		}, nil
	}

	return resolvedTarget{}, fmt.Errorf("invalid MIME target %q; expected .ext, scheme:, type/*, or type/subtype", q)
}

func resolveApp(env *cli.Env, installed []domain.DesktopApp, raw string, force bool) (domain.DesktopApp, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return domain.DesktopApp{}, fmt.Errorf("application cannot be empty")
	}

	// 1. Alias lookup via default_apps scope.
	query := trimmed
	if env != nil {
		if resolved := strings.TrimSpace(env.ResolveAlias(config.AliasDefaultApps, trimmed)); resolved != "" {
			query = resolved
		}
	}
	qLower := strings.ToLower(query)

	// 2. Exact desktop ID (case-insensitive).
	for _, app := range installed {
		if strings.ToLower(app.ID) == qLower {
			return app, nil
		}
	}

	// 3. Desktop ID without .desktop suffix.
	var matches []domain.DesktopApp
	for _, app := range installed {
		base := strings.TrimSuffix(strings.ToLower(app.ID), ".desktop")
		if base == qLower {
			matches = append(matches, app)
		}
	}
	if app, ok, err := selectAppCandidate(query, matches); ok || err != nil {
		return app, err
	}

	// 4. Reverse-DNS leaf (last dot-separated segment before .desktop).
	matches = nil
	for _, app := range installed {
		if leaf := reverseDNSLeaf(app.ID); leaf != "" && leaf == qLower {
			matches = append(matches, app)
		}
	}
	if app, ok, err := selectAppCandidate(query, matches); ok || err != nil {
		return app, err
	}

	// 5. Case-insensitive exact match on Name.
	matches = nil
	for _, app := range installed {
		if strings.ToLower(strings.TrimSpace(app.Name)) == qLower {
			matches = append(matches, app)
		}
	}
	if app, ok, err := selectAppCandidate(query, matches); ok || err != nil {
		return app, err
	}

	// 6. Exact binary basename from TryExec or first token of Exec.
	matches = nil
	for _, app := range installed {
		if matchesExecBinary(app, qLower) {
			matches = append(matches, app)
		}
	}
	if app, ok, err := selectAppCandidate(query, matches); ok || err != nil {
		return app, err
	}

	// 7. Unique case-insensitive substring match on ID or Name.
	matches = nil
	for _, app := range installed {
		if strings.Contains(strings.ToLower(app.ID), qLower) ||
			strings.Contains(strings.ToLower(app.Name), qLower) {
			matches = append(matches, app)
		}
	}
	if app, ok, err := selectAppCandidate(query, matches); ok || err != nil {
		return app, err
	}

	// Nothing matched.
	if force {
		if isValidForcedDesktopID(query) {
			return domain.DesktopApp{
				ID:        query,
				Name:      query,
				Installed: false,
			}, nil
		}
		return domain.DesktopApp{}, fmt.Errorf("application %q is not installed; --force requires an explicit .desktop ID (e.g. %s.desktop)", query, strings.TrimSuffix(query, ".desktop"))
	}

	suggestions := suggestApps(query, installed, 3)
	if len(suggestions) > 0 {
		return domain.DesktopApp{}, fmt.Errorf("application %q not found (did you mean: %s?) — use --force with a .desktop ID to set an uninstalled app", query, strings.Join(suggestions, ", "))
	}
	return domain.DesktopApp{}, fmt.Errorf("application %q not found — use --force with a .desktop ID to set an uninstalled app", query)
}

func selectAppCandidate(query string, matches []domain.DesktopApp) (domain.DesktopApp, bool, error) {
	if len(matches) == 0 {
		return domain.DesktopApp{}, false, nil
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	var visible []domain.DesktopApp
	for _, m := range matches {
		if !m.NoDisplay {
			visible = append(visible, m)
		}
	}
	if len(visible) == 1 {
		return visible[0], true, nil
	}
	if len(visible) > 1 {
		matches = visible
	}
	sorted := slices.Clone(matches)
	sort.Slice(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].ID) < strings.ToLower(sorted[j].ID)
	})
	labels := make([]string, len(sorted))
	for i, m := range sorted {
		labels[i] = formatAppLabel(m)
	}
	return domain.DesktopApp{}, false, fmt.Errorf("ambiguous application %q; matches: %s (specify the exact .desktop ID)", query, strings.Join(labels, ", "))
}

func formatAppLabel(app domain.DesktopApp) string {
	name := strings.TrimSpace(app.Name)
	if name == "" || strings.EqualFold(name, app.ID) {
		return app.ID
	}
	return fmt.Sprintf("%s (%s)", name, app.ID)
}

func reverseDNSLeaf(desktopID string) string {
	base := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(desktopID)), ".desktop")
	idx := strings.LastIndex(base, ".")
	if idx < 0 || idx+1 >= len(base) {
		return ""
	}
	return base[idx+1:]
}

func matchesExecBinary(app domain.DesktopApp, qLower string) bool {
	if b := binaryBasename(app.TryExec); b != "" && b == qLower {
		return true
	}
	if b := binaryBasename(firstExecToken(app.Exec)); b != "" && b == qLower {
		return true
	}
	return false
}

func firstExecToken(execLine string) string {
	s := strings.TrimSpace(execLine)
	if s == "" {
		return ""
	}
	if s[0] == '"' || s[0] == '\'' {
		quote := s[0]
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if quote == '"' && s[i] == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if s[i] == quote {
				return b.String()
			}
			b.WriteByte(s[i])
		}
		return b.String()
	}
	idx := strings.IndexFunc(s, unicode.IsSpace)
	if idx < 0 {
		return s
	}
	return s[:idx]
}

func binaryBasename(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'`)
	if s == "" {
		return ""
	}
	base := filepath.Base(s)
	if base == "." || base == "/" {
		return ""
	}
	return strings.ToLower(base)
}

func isValidScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if c < 'a' || c > 'z' {
				return false
			}
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func isValidMimeSegment(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '+' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidForcedDesktopID(s string) bool {
	lower := strings.ToLower(s)
	if !strings.HasSuffix(lower, ".desktop") {
		return false
	}
	stem := strings.TrimSuffix(s, s[len(s)-len(".desktop"):])
	if stem == "" {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n/\\;")
}

func dedupNormalizedMimes(mimes []string) []string {
	var out []string
	seen := make(map[string]bool, len(mimes))
	for _, m := range mimes {
		norm := strings.ToLower(strings.TrimSpace(m))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func suggestRoles(query string, limit int) []string {
	type scored struct {
		name  string
		score int
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 {
		return nil
	}
	var candidates []scored
	for _, r := range builtInRoles {
		d := levenshtein(q, r.Name)
		maxDist := 2
		if len(q) >= 5 {
			maxDist = 3
		}
		if strings.HasPrefix(r.Name, q) || strings.HasPrefix(q, r.Name) {
			if d > 1 {
				d = 1
			}
		}
		if d <= maxDist {
			candidates = append(candidates, scored{name: r.Name, score: d})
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

func suggestApps(query string, installed []domain.DesktopApp, limit int) []string {
	type scored struct {
		label     string
		id        string
		noDisplay bool
		score     int
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 {
		return nil
	}
	maxDist := 3
	if len(q) >= 8 {
		maxDist = 4
	}
	var candidates []scored
	for _, app := range installed {
		keys := appSuggestionKeys(app)
		best := maxDist + 1
		for _, k := range keys {
			if k == "" {
				continue
			}
			d := levenshtein(q, k)
			if strings.HasPrefix(k, q) || strings.HasPrefix(q, k) {
				if d > 1 {
					d = 1
				}
			}
			if d < best {
				best = d
			}
		}
		if best <= maxDist {
			candidates = append(candidates, scored{
				label:     formatAppLabel(app),
				id:        strings.ToLower(app.ID),
				noDisplay: app.NoDisplay,
				score:     best,
			})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score < candidates[j].score
		}
		if candidates[i].noDisplay != candidates[j].noDisplay {
			return !candidates[i].noDisplay
		}
		return candidates[i].id < candidates[j].id
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.label
	}
	return out
}

func appSuggestionKeys(app domain.DesktopApp) []string {
	idLower := strings.ToLower(strings.TrimSpace(app.ID))
	stem := strings.TrimSuffix(idLower, ".desktop")
	keys := []string{
		idLower,
		stem,
		reverseDNSLeaf(app.ID),
		strings.ToLower(strings.TrimSpace(app.Name)),
		binaryBasename(app.TryExec),
		binaryBasename(firstExecToken(app.Exec)),
	}
	return keys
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
			cur[j] = min(ins, del, sub)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
