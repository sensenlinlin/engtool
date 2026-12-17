package codec

import (
	"bytes"
	"testing"
)

func TestParseHex(t *testing.T) {
	cases := []struct {
		in   string
		want []byte
	}{
		{"01 03 00 00 00 0A", []byte{1, 3, 0, 0, 0, 10}},
		{"0x01,0x03;0x0A", []byte{1, 3, 10}},
		{"0103000a", []byte{1, 3, 0, 10}},
		{"  68\t04\n01 00  ", []byte{0x68, 0x04, 0x01, 0x00}},
		{"", []byte{}},
	}
	for _, c := range cases {
		got, err := ParseHex(c.in)
		if err != nil {
			t.Errorf("ParseHex(%q): %v", c.in, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("ParseHex(%q) = % X, want % X", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"0", "01 0", "zz", "0x1"} {
		if _, err := ParseHex(bad); err == nil {
			t.Errorf("ParseHex(%q) should fail", bad)
		}
	}
}

func TestParseEscaped(t *testing.T) {
	got, err := ParseEscaped(`AT+VER?\r\n`)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "AT+VER?\r\n" {
		t.Errorf("got %q", got)
	}
	got, err = ParseEscaped(`\x01\x02A\\B\0`)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{1, 2, 'A', '\\', 'B', 0}) {
		t.Errorf("got % X", got)
	}
	// Unknown escapes are kept as typed.
	got, _ = ParseEscaped(`\q`)
	if string(got) != `\q` {
		t.Errorf("unknown escape: got %q", got)
	}
	if _, err := ParseEscaped(`abc\`); err == nil {
		t.Error("trailing backslash should fail")
	}
	if _, err := ParseEscaped(`\xZ1`); err == nil {
		t.Error("bad \\x should fail")
	}
}

func TestEncode(t *testing.T) {
	b := []byte{0x01, 0xAB, 0x00, 'O', 'K', 0x0D, 0x0A}
	if got := EncodeHex(b); got != "01 AB 00 4F 4B 0D 0A" {
		t.Errorf("EncodeHex = %q", got)
	}
	if got := EncodeASCII([]byte{'O', 'K', 0, '\n'}); got != "OK.." {
		t.Errorf("EncodeASCII = %q", got)
	}
}

func TestRoundTrip(t *testing.T) {
	raw := []byte{0, 1, 2, 254, 255}
	back, err := ParseHex(EncodeHex(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, back) {
		t.Errorf("round trip % X != % X", back, raw)
	}
}
