// Package codec converts between the bytes on the wire and the text an
// engineer types or reads: ASCII text with escapes, and hexadecimal.
package codec

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// Mode is how the user types the payload of a send.
type Mode int

const (
	// ASCII sends the text as typed, with \r \n \t \0 \\ and \xNN escapes.
	ASCII Mode = iota
	// HEX sends the hex digits typed, with spaces, commas and 0x allowed.
	HEX
)

func (m Mode) String() string {
	if m == HEX {
		return "HEX"
	}
	return "ASCII"
}

// ParseInput converts what the user typed into the bytes to send.
func ParseInput(s string, mode Mode) ([]byte, error) {
	if mode == HEX {
		return ParseHex(s)
	}
	return ParseEscaped(s)
}

// ParseHex reads hexadecimal digits. Separators (spaces, tabs, newlines,
// commas, semicolons, underscores) and 0x/0X prefixes are ignored; each
// run of digits must have an even length.
func ParseHex(s string) ([]byte, error) {
	r := strings.NewReplacer(
		",", " ", ";", " ", "_", " ", "\t", " ", "\r", " ", "\n", " ",
		"0x", " ", "0X", " ",
	)
	fields := strings.Fields(r.Replace(s))
	out := make([]byte, 0, len(fields))
	for _, f := range fields {
		if len(f)%2 != 0 {
			return nil, fmt.Errorf("hex digits must be in pairs, got %q", f)
		}
		b, err := hex.DecodeString(f)
		if err != nil {
			return nil, fmt.Errorf("invalid hex %q", f)
		}
		out = append(out, b...)
	}
	return out, nil
}

// ParseEscaped turns typed text into bytes, understanding the usual C
// escapes (\r \n \t \0 \\ \xNN). An unknown escape is kept as typed.
func ParseEscaped(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		if i+1 >= len(s) {
			return nil, fmt.Errorf("trailing backslash")
		}
		i++
		switch s[i] {
		case 'r':
			out = append(out, '\r')
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case '0':
			out = append(out, 0)
		case '\\':
			out = append(out, '\\')
		case 'x':
			if i+2 >= len(s) {
				return nil, fmt.Errorf("\\x needs two hex digits")
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return nil, fmt.Errorf("invalid escape \\x%s", s[i+1:i+3])
			}
			out = append(out, byte(v))
			i += 2
		default:
			out = append(out, '\\', s[i])
		}
	}
	return out, nil
}

// EncodeHex renders bytes as uppercase hex pairs separated by spaces,
// e.g. "01 03 00 0A".
func EncodeHex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(b)*3-1)
	for i, v := range b {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, digits[v>>4], digits[v&0x0F])
	}
	return string(out)
}

// EncodeASCII renders bytes for display: printable ASCII stays, anything
// else becomes a dot so that line breaks never split a log row.
func EncodeASCII(b []byte) string {
	out := make([]byte, len(b))
	for i, v := range b {
		if v >= 0x20 && v <= 0x7E {
			out[i] = v
		} else {
			out[i] = '.'
		}
	}
	return string(out)
}
