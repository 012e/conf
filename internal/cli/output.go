package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"conf/internal/term"
)

// EmitJSON encodes v as indented JSON to stdout.
func (e *Env) EmitJSON(v any) error {
	enc := json.NewEncoder(e.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// PrintWarnings writes non-empty warnings to stderr when not emitting JSON.
func (e *Env) PrintWarnings(warnings []string) {
	if e.JSONOutput || len(warnings) == 0 {
		return
	}
	p := e.Palette(e.Stderr)
	for _, w := range warnings {
		_, _ = fmt.Fprintf(e.Stderr, "%s %s\n", p.Warn("warning:"), w)
	}
}

// TableOpts builds table options with terminal width detection when available.
func TableOpts(w io.Writer, extra ...term.TableOption) []term.TableOption {
	opts := make([]term.TableOption, 0, len(extra)+1)
	opts = append(opts, extra...)
	if width := term.TerminalWidth(w); width > 0 {
		opts = append(opts, term.WithWidth(width))
	}
	return opts
}

// NonNilSlice returns an empty non-nil slice when s is nil so JSON encodes [] instead of null.
func NonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
