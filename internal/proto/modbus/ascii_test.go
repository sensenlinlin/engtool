package modbus

import (
	"bytes"
	"strings"
	"testing"
)

func TestLRC(t *testing.T) {
	if got := LRC([]byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}); got != 0xF2 {
		t.Errorf("LRC = 0x%02X, want 0xF2", got)
	}
	if got := LRC(nil); got != 0 {
		t.Errorf("LRC(nil) = 0x%02X, want 0x00", got)
	}
	for _, data := range [][]byte{
		{0x01, 0x06, 0x00, 0x01, 0x00, 0x2A},
		{0xFF, 0xFF, 0xFF},
		{0x80},
	} {
		sum := LRC(data)
		for _, b := range data {
			sum += b
		}
		if sum != 0 {
			t.Errorf("sum(data)+LRC(data) = 0x%02X for % X, want 0", sum, data)
		}
	}
}

func TestEncodeASCIICanonical(t *testing.T) {
	// Unit 01, read holding registers 0..9: LRC = -(01+03+0A) = 0xF2.
	got, err := EncodeASCII(0x01, []byte{0x03, 0x00, 0x00, 0x00, 0x0A})
	if err != nil {
		t.Fatal(err)
	}
	want := ":01030000000AF2\r\n"
	if string(got) != want {
		t.Fatalf("EncodeASCII = %q, want %q", got, want)
	}
	if got[0] != ':' || !bytes.HasSuffix(got, []byte("\r\n")) {
		t.Errorf("frame must start with ':' and end with CRLF: %q", got)
	}
	if len(got) != ASCIIFrameLen(5) || ASCIIFrameLen(5) != 17 {
		t.Errorf("len = %d, ASCIIFrameLen(5) = %d, want 17", len(got), ASCIIFrameLen(5))
	}
	if n := ASCIIFrameLen(253); n != 513 {
		t.Errorf("ASCIIFrameLen(253) = %d, want 513", n)
	}
}

func TestASCIIEncodeDecodeRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		unit byte
		pdu  []byte
		want string
	}{
		{"读保持寄存器请求", 0x01, []byte{0x03, 0x00, 0x00, 0x00, 0x0A}, ":01030000000AF2\r\n"},
		{"写单寄存器请求", 0x01, []byte{0x06, 0x00, 0x01, 0x00, 0x2A}, ":01060001002ACE\r\n"},
		{"写多寄存器请求", 0x01, []byte{0x10, 0x00, 0x04, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x00, 0x14}, ":01100004000204000A0014C7\r\n"},
		{"写多线圈请求", 0x11, []byte{0x0F, 0x00, 0x13, 0x00, 0x0A, 0x02, 0xCD, 0x01}, ":110F0013000A02CD01F3\r\n"},
		{"写多寄存器响应", 0x01, []byte{0x10, 0x00, 0x04, 0x00, 0x02}, ":011000040002E9\r\n"},
		{"异常响应", 0x01, []byte{0x83, ExcIllegalDataAddress}, ":0183027A\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := EncodeASCII(tc.unit, tc.pdu)
			if err != nil {
				t.Fatal(err)
			}
			if string(frame) != tc.want {
				t.Fatalf("EncodeASCII = %q, want %q", frame, tc.want)
			}
			if len(frame) != ASCIIFrameLen(len(tc.pdu)) {
				t.Errorf("len(frame) = %d, ASCIIFrameLen(%d) = %d", len(frame), len(tc.pdu), ASCIIFrameLen(len(tc.pdu)))
			}
			unit, pdu, err := DecodeASCII(frame)
			if err != nil {
				t.Fatalf("DecodeASCII(%q): %v", frame, err)
			}
			if unit != tc.unit || !bytes.Equal(pdu, tc.pdu) {
				t.Errorf("decoded = unit %d pdu % X, want unit %d pdu % X", unit, pdu, tc.unit, tc.pdu)
			}
		})
	}
}

func TestDecodeASCIILenientInputs(t *testing.T) {
	// Lowercase hex without the trailing CRLF decodes the same way.
	line := strings.ToLower(":01030000000AF2\r\n")
	line = strings.TrimRight(line, "\r\n")
	unit, pdu, err := DecodeASCII([]byte(line))
	if err != nil {
		t.Fatalf("DecodeASCII(%q): %v", line, err)
	}
	if unit != 0x01 || !bytes.Equal(pdu, []byte{0x03, 0x00, 0x00, 0x00, 0x0A}) {
		t.Errorf("decoded = unit %d pdu % X", unit, pdu)
	}
	// Only CR, only LF, or plain ending are accepted too.
	for _, ending := range []string{"", "\r", "\n", "\r\n"} {
		u, p, err := DecodeASCII([]byte(":01060001002ACE" + ending))
		if err != nil || u != 0x01 || !bytes.Equal(p, []byte{0x06, 0x00, 0x01, 0x00, 0x2A}) {
			t.Errorf("ending %q: unit %d pdu % X err %v", ending, u, p, err)
		}
	}
	// Decoded PDU must not alias the caller's buffer.
	buf := []byte(":01030000000AF2\r\n")
	_, pdu, err = DecodeASCII(buf)
	if err != nil {
		t.Fatal(err)
	}
	buf[1] = 'F'
	if pdu[0] != 0x03 {
		t.Errorf("decoded PDU aliases input buffer: % X", pdu)
	}
}

func TestASCIIEncodeErrors(t *testing.T) {
	if _, err := EncodeASCII(1, nil); err == nil || !strings.Contains(err.Error(), "PDU 不能为空") {
		t.Errorf("empty PDU error = %v", err)
	}
	if _, err := EncodeASCII(1, make([]byte, ASCIIMaxPDU+1)); err == nil || !strings.Contains(err.Error(), "超过上限") {
		t.Errorf("oversized PDU error = %v", err)
	}
	frame, err := EncodeASCII(1, make([]byte, ASCIIMaxPDU))
	if err != nil {
		t.Fatalf("253-byte PDU should encode: %v", err)
	}
	if len(frame) != ASCIIFrameLen(ASCIIMaxPDU) || len(frame) != 513 {
		t.Errorf("max frame len = %d, want 513", len(frame))
	}
	unit, pdu, err := DecodeASCII(frame)
	if err != nil || unit != 1 || len(pdu) != ASCIIMaxPDU {
		t.Errorf("max frame decode: unit %d pdu len %d err %v", unit, len(pdu), err)
	}
}

func TestDecodeASCIIErrors(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"空帧", "", "缺少起始符"},
		{"缺少起始符", "01030000000AF2\r\n", "缺少起始符"},
		{"奇数位", ":01030000000AF\r\n", "奇数"},
		{"非法十六进制字符", ":010300ZZ0AF2\r\n", "不是合法十六进制字符"},
		{"LRC 错误", ":01030000000AF3\r\n", "LRC 校验失败"},
		{"帧过短", ":0103F8\r\n", "过短"},
		{"只有冒号", ":\r\n", "过短"},
		{"内部换行", ":0103\r\n0000000AF2\r\n", "不是合法十六进制字符"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unit, pdu, err := DecodeASCII([]byte(tc.line))
			if err == nil {
				t.Fatalf("DecodeASCII(%q) = unit %d pdu % X, want error", tc.line, unit, pdu)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
			if unit != 0 || pdu != nil {
				t.Errorf("failed decode returned unit %d pdu % X, want zero values", unit, pdu)
			}
		})
	}
	// Oversized decoded frame (PDU 254 bytes) is rejected.
	raw := make([]byte, 0, 256)
	raw = append(raw, 0x01)
	raw = append(raw, make([]byte, 254)...)
	raw = append(raw, LRC(raw))
	var b strings.Builder
	b.WriteByte(':')
	for _, x := range raw {
		const hexDigits = "0123456789ABCDEF"
		b.WriteByte(hexDigits[x>>4])
		b.WriteByte(hexDigits[x&0x0F])
	}
	b.WriteString("\r\n")
	if _, _, err := DecodeASCII([]byte(b.String())); err == nil || !strings.Contains(err.Error(), "过长") {
		t.Errorf("oversized frame error = %v", err)
	}
}

func TestASCIIBankRoundTrip(t *testing.T) {
	bank := NewBank(10)
	bank.SetHolding(3, 0x1234)
	requests := [][]byte{
		{0x03, 0x00, 0x03, 0x00, 0x02},                               // read holding 3..4
		{0x06, 0x00, 0x05, 0xBE, 0xEF},                               // write single
		{0x10, 0x00, 0x06, 0x00, 0x02, 0x04, 0x00, 0x0A, 0x00, 0x14}, // write multiple registers
		{0x0F, 0x00, 0x00, 0x00, 0x04, 0x01, 0x05},                   // write multiple coils
		{0x05, 0x00, 0x02, 0xFF, 0x00},                               // write single coil
		{0x01, 0x00, 0x00, 0x00, 0x04},                               // read coils
		{0x03, 0x00, 0x08, 0x00, 0x05},                               // out of range -> exception
		{0x07, 0x00, 0x00, 0x00, 0x01},                               // illegal function -> exception
	}
	for i, req := range requests {
		line, err := EncodeASCII(0x01, req)
		if err != nil {
			t.Fatalf("case %d encode request: %v", i, err)
		}
		unit, pdu, err := DecodeASCII(line)
		if err != nil {
			t.Fatalf("case %d decode request: %v", i, err)
		}
		respPDU := bank.HandlePDU(unit, pdu)
		respLine, err := EncodeASCII(unit, respPDU)
		if err != nil {
			t.Fatalf("case %d encode response: %v", i, err)
		}
		gotUnit, gotPDU, err := DecodeASCII(respLine)
		if err != nil {
			t.Fatalf("case %d decode response: %v", i, err)
		}
		if gotUnit != unit || !bytes.Equal(gotPDU, respPDU) {
			t.Fatalf("case %d response mismatch: unit %d pdu % X, want unit %d pdu % X", i, gotUnit, gotPDU, unit, respPDU)
		}
		if i == 0 && !bytes.Equal(gotPDU, []byte{0x03, 0x04, 0x12, 0x34, 0x00, 0x00}) {
			t.Errorf("read holding response = % X", gotPDU)
		}
		if i == 6 && (len(gotPDU) != 2 || gotPDU[1] != ExcIllegalDataAddress) {
			t.Errorf("out of range response = % X, want exception 02", gotPDU)
		}
		if i == 7 && (len(gotPDU) != 2 || gotPDU[1] != ExcIllegalFunction) {
			t.Errorf("illegal function response = % X, want exception 01", gotPDU)
		}
	}
	_, _, holding, _ := bank.Snapshot()
	if holding[5] != 0xBEEF || holding[6] != 10 || holding[7] != 20 {
		t.Errorf("holding after ASCII exchanges = %v", holding)
	}
	coils, _, _, _ := bank.Snapshot()
	if !coils[0] || !coils[2] || coils[1] || coils[3] {
		t.Errorf("coils after ASCII exchanges = %v", coils)
	}
}
