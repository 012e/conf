package wifi

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// renderQRCode renders payload as terminal rows using inverted Unicode half-blocks
// (packing 2 bitmap rows per line) or ASCII ("##" / "  ") when ascii is true.
func renderQRCode(payload string, ascii bool) ([]string, error) {
	q, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	bitmap := q.Bitmap()
	size := len(bitmap)
	if size == 0 {
		return []string{}, nil
	}

	if ascii {
		lines := make([]string, 0, size)
		for y := 0; y < size; y++ {
			var b strings.Builder
			for x := 0; x < len(bitmap[y]); x++ {
				if bitmap[y][x] {
					b.WriteString("##")
				} else {
					b.WriteString("  ")
				}
			}
			lines = append(lines, b.String())
		}
		return lines, nil
	}

	lines := make([]string, 0, (size+1)/2)
	for y := 0; y < size; y += 2 {
		var b strings.Builder
		for x := 0; x < len(bitmap[y]); x++ {
			topDark := bitmap[y][x]
			botDark := false
			if y+1 < size && x < len(bitmap[y+1]) {
				botDark = bitmap[y+1][x]
			}
			// Inverted half-blocks render the light quiet zone solid on dark terminals.
			switch {
			case !topDark && !botDark:
				b.WriteRune('█')
			case !topDark && botDark:
				b.WriteRune('▀')
			case topDark && !botDark:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		lines = append(lines, b.String())
	}
	return lines, nil
}
