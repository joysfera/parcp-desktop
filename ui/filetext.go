package ui

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// atariST are the characters 0x80-0xFF of the Atari ST character set, from
// https://www.unicode.org/Public/MAPPINGS/VENDORS/MISC/ATARIST.TXT
var atariST = []rune("ÇüéâäàåçêëèïîìÄÅ" +
	"ÉæÆôöòûùÿÖÜ¢£¥ßƒ" +
	"áíóúñÑªº¿⌐¬½¼¡«»" +
	"ãõØøœŒÀÃÕ¨´†¶©®™" +
	"ĳĲאבגדהוזחטיכלמנ" +
	"סעפצקרשתןךםףץ§∧∞" +
	"αβΓπΣσµτΦΘΩδ∮φ∈∩" +
	"≡±≥≤⌠⌡÷≈°∙·√ⁿ²³¯")

// looksBinary guesses from the beginning of a file whether it is not a text.
func looksBinary(data []byte) bool {
	if len(data) > 8192 {
		data = data[:8192]
	}
	odd := 0
	for _, b := range data {
		switch {
		case b == 0:
			return true
		case b < ' ' && !strings.ContainsRune("\t\n\r\f\x1a\x1b", rune(b)):
			odd++
		}
	}
	return odd*50 > len(data) // more than 2 %
}

func decodeText(data []byte, atari bool) string {
	if !atari {
		return strings.ToValidUTF8(string(data), "\uFFFD")
	}
	var sb strings.Builder
	sb.Grow(len(data))
	for _, b := range data {
		if b < 0x80 {
			sb.WriteByte(b)
		} else {
			sb.WriteRune(atariST[b-0x80])
		}
	}
	return sb.String()
}

const tabWidth = 8

// textLines splits a text with any line endings (Atari and DOS CR+LF, Unix LF,
// old Mac CR) into lines, expands tabs and replaces control characters.
func textLines(text string) []string {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.TrimSuffix(text, "\x1a") // the CP/M and DOS end of file
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, line := range lines {
		if strings.IndexFunc(line, unicode.IsControl) < 0 {
			continue
		}
		var sb strings.Builder
		col := 0
		for _, r := range line {
			switch {
			case r == '\t':
				n := tabWidth - col%tabWidth
				sb.WriteString(strings.Repeat(" ", n))
				col += n
				continue
			case unicode.IsControl(r):
				r = '·'
			}
			sb.WriteRune(r)
			col++
		}
		lines[i] = sb.String()
	}
	return lines
}

// wrapLines breaks lines longer than cols characters.
func wrapLines(lines []string, cols int) []string {
	if cols < 1 {
		cols = 1
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		for len(line) > cols && utf8.RuneCountInString(line) > cols {
			cut := 0
			for n := 0; n < cols; n++ {
				_, size := utf8.DecodeRuneInString(line[cut:])
				cut += size
			}
			out = append(out, line[:cut])
			line = line[cut:]
		}
		out = append(out, line)
	}
	return out
}

const hexRowBytes = 16

func hexRowCount(data []byte) int { return (len(data) + hexRowBytes - 1) / hexRowBytes }

// hexRow formats one row: offset, bytes and characters.
func hexRow(data []byte, row int, atari bool) string {
	offset := row * hexRowBytes
	b := data[offset:min(offset+hexRowBytes, len(data))]
	var hex, chars bytes.Buffer
	for i := 0; i < hexRowBytes; i++ {
		if i == hexRowBytes/2 {
			hex.WriteByte(' ')
		}
		if i >= len(b) {
			hex.WriteString("   ")
			continue
		}
		fmt.Fprintf(&hex, "%02x ", b[i])
		switch {
		case b[i] >= 0x80 && atari:
			chars.WriteRune(atariST[b[i]-0x80])
		case b[i] < ' ' || b[i] >= 0x7f:
			chars.WriteByte('.')
		default:
			chars.WriteByte(b[i])
		}
	}
	return fmt.Sprintf("%08x  %s %s", offset, hex.String(), chars.String())
}
