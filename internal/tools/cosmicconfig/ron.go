package cosmicconfig

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// This is only as much RON (Rusty Object Notation) as the settings used here need. Values
// that are not decoded are carried over as text, so nothing in an existing entry is lost.

// Bool decodes a RON boolean.
func Bool(raw string) (bool, error) {
	switch raw {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("invalid RON boolean %q", raw)
}

// Unwrap returns the contents of name(...), such as Some(5) or Path("/a").
func Unwrap(raw, name string) (string, bool) {
	inner, ok := strings.CutPrefix(strings.TrimSpace(raw), name)
	if !ok {
		return "", false
	}
	inner, ok = strings.CutPrefix(strings.TrimSpace(inner), "(")
	if !ok {
		return "", false
	}
	inner, ok = strings.CutSuffix(inner, ")")
	return strings.TrimSpace(inner), ok
}

// Quote encodes a RON string.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Unquote decodes a RON string, plain or raw (r#"..."#).
func Unquote(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	invalid := fmt.Errorf("invalid RON string %q", raw)
	if rest, ok := strings.CutPrefix(s, "r"); ok {
		hashes := rest[:len(rest)-len(strings.TrimLeft(rest, "#"))]
		rest, ok = strings.CutPrefix(rest[len(hashes):], `"`)
		if ok {
			rest, ok = strings.CutSuffix(rest, `"`+hashes)
		}
		if !ok {
			return "", invalid
		}
		return rest, nil
	}
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", invalid
	}
	s = s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i++; i == len(s) {
			return "", invalid
		}
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '0':
			b.WriteByte(0)
		case '"', '\\', '\'':
			b.WriteByte(s[i])
		case 'u':
			end := strings.IndexByte(s[i:], '}')
			if end < 2 || s[i+1] != '{' {
				return "", invalid
			}
			n, err := strconv.ParseUint(s[i+2:i+end], 16, 32)
			if err != nil {
				return "", invalid
			}
			b.WriteRune(rune(n))
			i += end
		default:
			return "", invalid
		}
	}
	return b.String(), nil
}

// List splits a RON list [a, b] into its raw elements.
func List(raw string) ([]string, error) {
	return enclosed(raw, '[', ']')
}

// Tuple splits a RON tuple (a, b) into its raw elements.
func Tuple(raw string) ([]string, error) {
	return enclosed(raw, '(', ')')
}

// Field is one field of a RON struct, with its value as raw RON.
type Field struct{ Name, Value string }

// Struct is a RON struct (a: 1, b: "x") with its fields in file order.
type Struct []Field

// ParseStruct decodes a RON struct, with or without its type name.
func ParseStruct(raw string) (Struct, error) {
	s := strings.TrimSpace(raw)
	if i := strings.IndexByte(s, '('); i > 0 && isIdent(strings.TrimSpace(s[:i])) {
		s = s[i:]
	}
	parts, err := Tuple(s)
	if err != nil {
		return nil, err
	}
	st := make(Struct, 0, len(parts))
	for _, part := range parts {
		name, value, ok := strings.Cut(part, ":")
		if name = strings.TrimSpace(name); !ok || !isIdent(name) {
			return nil, fmt.Errorf("invalid RON struct field %q", part)
		}
		st = append(st, Field{Name: name, Value: strings.TrimSpace(value)})
	}
	return st, nil
}

// Get returns the raw value of a field, or "" when it is absent.
func (s Struct) Get(name string) string {
	for _, f := range s {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

// Set returns a copy of s with the field set.
func (s Struct) Set(name, value string) Struct {
	out := slices.Clone(s)
	for i := range out {
		if out[i].Name == name {
			out[i].Value = value
			return out
		}
	}
	return append(out, Field{Name: name, Value: value})
}

// String encodes the struct the way COSMIC writes it.
func (s Struct) String() string {
	var b strings.Builder
	b.WriteString("(\n")
	for _, f := range s {
		fmt.Fprintf(&b, "    %s: %s,\n", f.Name, f.Value)
	}
	b.WriteString(")")
	return b.String()
}

func isIdent(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}) < 0
}

// enclosed splits the contents of open...closer at top-level commas, dropping comments.
func enclosed(raw string, open, closer byte) ([]string, error) {
	s := strings.TrimSpace(raw)
	invalid := fmt.Errorf("invalid RON value %q", raw)
	if len(s) < 2 || s[0] != open || s[len(s)-1] != closer {
		return nil, invalid
	}
	s = s[1 : len(s)-1]
	var (
		parts []string
		part  strings.Builder
		depth int
	)
	flush := func() {
		if p := strings.TrimSpace(part.String()); p != "" {
			parts = append(parts, p)
		}
		part.Reset()
	}
	for i := 0; i < len(s); i++ {
		rest := s[i:]
		switch c := s[i]; {
		case strings.HasPrefix(rest, "//"):
			if end := strings.IndexByte(rest, '\n'); end >= 0 {
				i += end - 1
			} else {
				i = len(s)
			}
			continue
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return nil, invalid
			}
			i += end + 3
			continue
		case c == '"' || c == 'r' && (strings.HasPrefix(rest, `r"`) || strings.HasPrefix(rest, `r#"`)):
			n := stringLen(rest)
			if n == 0 {
				return nil, invalid
			}
			part.WriteString(rest[:n])
			i += n - 1
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				return nil, invalid
			}
		case c == ',' && depth == 0:
			flush()
			continue
		}
		part.WriteByte(s[i])
	}
	if depth != 0 {
		return nil, invalid
	}
	flush()
	return parts, nil
}

// stringLen returns the length of the string literal that starts s, or 0 if it never ends.
func stringLen(s string) int {
	if s[0] == 'r' {
		quote := strings.IndexByte(s, '"')
		terminator := `"` + s[1:quote]
		if end := strings.Index(s[quote+1:], terminator); end >= 0 {
			return quote + 1 + end + len(terminator)
		}
		return 0
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return 0
}
