package app

import (
	"slices"
	"strings"

	"conf/internal/pkghint"
	"conf/internal/registry"
)

// installHints turns backend failures into user-facing lines naming what to
// install or start. Names appear in failure order, each at most once. It never
// suggests a command, only package (or, if unresolved, tool) names.
func installHints(failures []registry.BackendFailure, resolver pkghint.Resolver) []string {
	var install, check []string
	resolved := false
	// Missing tools go first so a package is not repeated in the check line.
	for _, kind := range []registry.FailKind{registry.KindMissing, registry.KindUnreachable} {
		for _, f := range failures {
			if f.Kind != kind || f.Tool == "" {
				continue
			}
			name, ok := resolver.Package(f.Tool)
			if !ok {
				name = f.Tool
			}
			if kind == registry.KindMissing {
				resolved = resolved || ok
				if !slices.Contains(install, name) {
					install = append(install, name)
				}
			} else if !slices.Contains(install, name) && !slices.Contains(check, name) {
				check = append(check, name)
			}
		}
	}

	noun := "tool"
	if resolved {
		noun = "package"
	}
	var lines []string
	if len(install) > 0 {
		lines = append(lines, hintLine("Install "+noun, "Install one of these "+noun+"s", install))
	}
	if len(check) > 0 {
		lines = append(lines, hintLine("Check that this is installed and running", "Check that one of these is installed and running", check))
	}
	return lines
}

func hintLine(one, several string, names []string) string {
	label := one
	if len(names) > 1 {
		label = several
	}
	return label + ": " + strings.Join(names, ", ")
}
