package defaultapps

import (
	"bufio"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type globRule struct {
	weight        int
	mimeType      string
	suffix        string // includes leading dot, e.g. ".pdf" or ".tar.gz"
	caseSensitive bool
	dirOrder      int
	lineOrder     int
}

func parseGlobs2File(path string, dirOrder int) []globRule {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var rules []globRule
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 3 {
			continue
		}
		weight, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			continue
		}
		mimeType := strings.TrimSpace(parts[1])
		pattern := strings.TrimSpace(parts[2])
		if mimeType == "" || !strings.HasPrefix(pattern, "*.") {
			continue
		}
		// Only match simple extension globs (*.ext or *.tar.gz) without further glob metacharacters.
		extPart := pattern[2:]
		if extPart == "" || strings.ContainsAny(extPart, "*?[") {
			continue
		}
		cs := false
		if len(parts) >= 4 {
			for flag := range strings.SplitSeq(parts[3], ",") {
				if strings.TrimSpace(flag) == "cs" {
					cs = true
					break
				}
			}
		}
		rules = append(rules, globRule{
			weight:        weight,
			mimeType:      mimeType,
			suffix:        "." + extPart,
			caseSensitive: cs,
			dirOrder:      dirOrder,
			lineOrder:     lineNo,
		})
	}
	return rules
}

// mimeForExtension resolves a file extension (e.g. "pdf", ".pdf", "tar.gz") to a MIME type
// using XDG shared-mime-info globs2 files (ordered by weight descending), falling back to
// Go's mime.TypeByExtension. Returns ("", nil) if no MIME type matches.
func mimeForExtension(env xdgEnv, ext string) (string, error) {
	clean := strings.TrimSpace(ext)
	clean = strings.TrimPrefix(clean, ".")
	if clean == "" {
		return "", nil
	}

	target := "file." + clean
	targetLower := strings.ToLower(target)

	var matches []globRule
	for dirIdx, mimeDir := range env.mimeDirs() {
		rules := parseGlobs2File(filepath.Join(mimeDir, "globs2"), dirIdx)
		for _, r := range rules {
			if r.caseSensitive {
				if strings.HasSuffix(target, r.suffix) {
					matches = append(matches, r)
				}
			} else {
				if strings.HasSuffix(targetLower, strings.ToLower(r.suffix)) {
					matches = append(matches, r)
				}
			}
		}
	}

	if len(matches) > 0 {
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].weight != matches[j].weight {
				return matches[i].weight > matches[j].weight
			}
			if len(matches[i].suffix) != len(matches[j].suffix) {
				return len(matches[i].suffix) > len(matches[j].suffix)
			}
			if matches[i].dirOrder != matches[j].dirOrder {
				return matches[i].dirOrder < matches[j].dirOrder
			}
			return matches[i].lineOrder < matches[j].lineOrder
		})
		return matches[0].mimeType, nil
	}

	// Fallback to Go's standard mime database.
	if mt := mime.TypeByExtension("." + clean); mt != "" {
		if idx := strings.IndexByte(mt, ';'); idx >= 0 {
			mt = mt[:idx]
		}
		mt = strings.TrimSpace(mt)
		if mt != "" {
			return mt, nil
		}
	}
	return "", nil
}

// knownMimes reads XDG mime/types and globs2 files to return sorted MIME types matching prefix.
func knownMimes(env xdgEnv, prefix string) ([]string, error) {
	pfx := strings.ToLower(strings.TrimSpace(prefix))
	seen := make(map[string]bool)

	add := func(mt string) {
		mt = strings.TrimSpace(mt)
		if mt == "" || !strings.Contains(mt, "/") {
			return
		}
		if pfx != "" && !strings.HasPrefix(strings.ToLower(mt), pfx) {
			return
		}
		seen[mt] = true
	}

	for dirIdx, mimeDir := range env.mimeDirs() {
		if f, err := os.Open(filepath.Join(mimeDir, "types")); err == nil {
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				add(line)
			}
			_ = f.Close()
		}
		for _, rule := range parseGlobs2File(filepath.Join(mimeDir, "globs2"), dirIdx) {
			add(rule.mimeType)
		}
	}

	out := make([]string, 0, len(seen))
	for mt := range seen {
		out = append(out, mt)
	}
	sort.Strings(out)
	return out, nil
}
