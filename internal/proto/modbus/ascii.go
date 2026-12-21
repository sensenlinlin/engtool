package modbus

import (
	"errors"
	"fmt"
)

// Modbus ASCII framing (in contrast to the binary RTU frames handled by
// AppendCRC / CheckCRC above):
//
//	':' + HEX(unit || pdu || LRC) + CRLF
//
// Every byte of unit, PDU and the trailing LRC is sent as two uppercase
// hexadecimal characters; the frame starts with ':' (0x3A) and ends with
// CR LF (0x0D 0x0A). LRC is the two's complement of the 8-bit sum of
// unit + PDU, so adding it to the sum yields zero. Decoding also accepts
// lowercase hex digits and a frame without the trailing CRLF, which is
// convenient for the serial terminal and tests.
const (
	// ASCIIMaxPDU is the largest Modbus PDU (function code + data)
	// that fits an ASCII frame.
	ASCIIMaxPDU = 253
	// ASCIIMinBytes is the smallest decoded payload: unit + 2-byte PDU
	// (e.g. an exception response) + LRC.
	ASCIIMinBytes = 4
)

// LRC returns the Modbus ASCII longitudinal redundancy check: the two's
// complement of the sum of data (i.e. 0x100 - sum&0xFF, modulo 0x100).
func LRC(data []byte) byte {
	var sum byte
	for _, b := range data {
		sum += b
	}
	return byte(0 - sum)
}

// ASCIIFrameLen returns the encoded length in bytes of an ASCII frame
// carrying a PDU of pduLen bytes: ':' + 2 hex chars per byte (unit, PDU,
// LRC) + CRLF.
func ASCIIFrameLen(pduLen int) int {
	return 1 + 2*(1+pduLen+1) + 2
}

// EncodeASCII builds a complete Modbus ASCII frame for unit and pdu:
// ':' followed by uppercase hex of unit || pdu || LRC and CRLF.
func EncodeASCII(unit byte, pdu []byte) ([]byte, error) {
	if len(pdu) == 0 {
		return nil, errors.New("ASCII 帧编码失败：PDU 不能为空")
	}
	if len(pdu) > ASCIIMaxPDU {
		return nil, fmt.Errorf("ASCII 帧编码失败：PDU 长度 %d 超过上限 %d", len(pdu), ASCIIMaxPDU)
	}
	raw := make([]byte, 0, len(pdu)+2)
	raw = append(raw, unit)
	raw = append(raw, pdu...)
	raw = append(raw, LRC(raw))

	const hexDigits = "0123456789ABCDEF"
	out := make([]byte, 0, ASCIIFrameLen(len(pdu)))
	out = append(out, ':')
	for _, b := range raw {
		out = append(out, hexDigits[b>>4], hexDigits[b&0x0F])
	}
	return append(out, '\r', '\n'), nil
}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

// DecodeASCII parses one Modbus ASCII frame and returns its unit address
// and request/response PDU. The trailing CRLF is optional and lowercase
// hex digits are accepted. Errors are in Chinese and distinguish a
// missing ':', an odd number of hex digits, an illegal hex character, a
// too-short frame and an LRC mismatch.
func DecodeASCII(line []byte) (unit byte, pdu []byte, err error) {
	if len(line) == 0 {
		return 0, nil, errors.New("ASCII 帧为空：缺少起始符 ':'")
	}
	if line[0] != ':' {
		return 0, nil, fmt.Errorf("ASCII 帧缺少起始符 ':'（首字符为 %q）", line[0])
	}
	body := line[1:]
	for len(body) > 0 && (body[len(body)-1] == '\r' || body[len(body)-1] == '\n') {
		body = body[:len(body)-1]
	}
	if len(body)%2 != 0 {
		return 0, nil, fmt.Errorf("ASCII 帧长度非法：十六进制字符数为奇数 (%d)", len(body))
	}
	raw := make([]byte, len(body)/2)
	for i := 0; i < len(body); i += 2 {
		hi, ok := fromHex(body[i])
		if !ok {
			return 0, nil, fmt.Errorf("ASCII 帧第 %d 个字符 %q 不是合法十六进制字符", i+1, body[i])
		}
		lo, ok := fromHex(body[i+1])
		if !ok {
			return 0, nil, fmt.Errorf("ASCII 帧第 %d 个字符 %q 不是合法十六进制字符", i+2, body[i+1])
		}
		raw[i/2] = hi<<4 | lo
	}
	if len(raw) < ASCIIMinBytes {
		return 0, nil, fmt.Errorf("ASCII 帧过短：解码后仅 %d 字节，至少需要 %d 字节（从站地址+功能码+数据+LRC）", len(raw), ASCIIMinBytes)
	}
	if n := len(raw) - 2; n > ASCIIMaxPDU {
		return 0, nil, fmt.Errorf("ASCII 帧过长：PDU %d 字节，上限 %d 字节", n, ASCIIMaxPDU)
	}
	got := raw[len(raw)-1]
	if want := LRC(raw[:len(raw)-1]); got != want {
		return 0, nil, fmt.Errorf("ASCII 帧 LRC 校验失败：帧内 0x%02X，按内容计算应为 0x%02X", got, want)
	}
	pdu = make([]byte, len(raw)-2)
	copy(pdu, raw[1:len(raw)-1])
	return raw[0], pdu, nil
}
