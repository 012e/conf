package inifile

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The QSettings functions follow qtbase's iniEscapedString and iniUnescapedStringList.

// rawQt reports whether Qt stores s byte by byte, one character per byte.
func rawQt(s string) bool {
	return strings.HasPrefix(s, "@ByteArray(") || strings.HasPrefix(s, "@Variant(") || strings.HasPrefix(s, "@DateTime(")
}

// QtEncode escapes a string the way QSettings writes it. For the binary "@Variant(...)"
// forms every character of s stands for one byte.
func QtEncode(s string) string {
	var b strings.Builder
	raw := rawQt(s)
	quote, hexPending := false, false
	for _, c := range s {
		if c == ';' || c == ',' || c == '=' {
			quote = true
		}
		if hexPending && isHex(c) {
			b.WriteString(`\x` + strconv.FormatInt(int64(c), 16))
			continue
		}
		hexPending = false
		switch c {
		case 0:
			b.WriteString(`\0`)
			hexPending = true
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			if c <= 0x1f || raw && c >= 0x7f {
				b.WriteString(`\x` + strconv.FormatInt(int64(c), 16))
				hexPending = true
			} else {
				b.WriteRune(c)
			}
		}
	}
	out := b.String()
	if quote || strings.HasPrefix(out, " ") || strings.HasSuffix(out, " ") {
		out = `"` + out + `"`
	}
	return out
}

// QtString encodes a plain string value, which Qt marks when it starts with "@".
func QtString(s string) string {
	if strings.HasPrefix(s, "@") {
		s = "@" + s
	}
	return QtEncode(s)
}

var qtEscapes = map[byte]rune{
	'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v',
	'"': '"', '?': '?', '\'': '\'', '\\': '\\',
}

func isHex(c rune) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// QtDecode unescapes a single QSettings value.
func QtDecode(raw string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(raw); {
		switch c := raw[i]; {
		case c == '"':
			quoted = !quoted
			i++
		case c == '\\' && i+1 < len(raw):
			i++
			e := raw[i]
			i++
			if r, ok := qtEscapes[e]; ok {
				b.WriteRune(r)
				continue
			}
			base := 16
			if e != 'x' {
				// An octal escape starts at e itself.
				base, i = 8, i-1
			}
			var v rune
			digits := 0
			for i < len(raw) {
				d, err := strconv.ParseUint(raw[i:i+1], base, 8)
				if err != nil {
					break
				}
				v = v*rune(base) + rune(d)
				i++
				digits++
			}
			if digits > 0 {
				b.WriteRune(v)
			}
		default:
			r, size := utf8.DecodeRuneInString(raw[i:])
			b.WriteRune(r)
			i += size
		}
	}
	return atAt(b.String())
}

// atAt undoes the doubling of a leading "@".
func atAt(s string) string {
	if strings.HasPrefix(s, "@@") {
		return s[1:]
	}
	return s
}

// KeyEncode escapes a string value of a GLib key file.
func KeyEncode(s string) string {
	s = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
	if strings.HasPrefix(s, " ") {
		s = `\s` + s[1:]
	}
	return s
}

// KeyDecode unescapes a string value of a GLib key file.
func KeyDecode(raw string) string {
	return strings.NewReplacer(`\\`, `\`, `\s`, " ", `\n`, "\n", `\r`, "\r", `\t`, "\t").Replace(raw)
}
