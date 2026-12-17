// Package iec104 implements the part of IEC 60870-5-104 an engineer needs
// at the bench: STARTDT/STOPDT/TESTFR, general interrogation, single
// points and measured values (single, double, normalized, scaled, short
// float), and single commands. A master (controlling station) and a slave
// simulator share the framing code here.
package iec104

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// StartByte begins every APDU.
const StartByte byte = 0x68

// U-frame control functions.
const (
	UStartDTAct byte = 0x07
	UStartDTCon byte = 0x0B
	UStopDTAct  byte = 0x13
	UStopDTCon  byte = 0x23
	UTestFRAct  byte = 0x43
	UTestFRCon  byte = 0x83
)

// Type identification values supported here.
const (
	TypeSinglePoint byte = 1  // M_SP_NA_1
	TypeDoublePoint byte = 3  // M_DP_NA_1
	TypeNormalized  byte = 9  // M_ME_NA_1
	TypeScaled      byte = 11 // M_ME_NB_1
	TypeShortFloat  byte = 13 // M_ME_NC_1
	TypeSingleCmd   byte = 45 // C_SC_NA_1
	TypeInterrogate byte = 100 // C_IC_NA_1
)

// Cause of transmission values.
const (
	CotSpont     byte = 3
	CotAct       byte = 6
	CotActCon    byte = 7
	CotActTerm   byte = 10
	CotInrogen   byte = 20
	CotUnknownType byte = 44
)

// QDS quality bits carried in the high nibble of a quality byte.
const (
	QualityInvalid       byte = 0x80
	QualityNotTopical    byte = 0x40
	QualitySubstituted   byte = 0x20
	QualityBlocked       byte = 0x10
)

// TypeName returns a readable name for a type identification.
func TypeName(t byte) string {
	switch t {
	case TypeSinglePoint:
		return "M_SP_NA_1 单点遥信"
	case TypeDoublePoint:
		return "M_DP_NA_1 双点遥信"
	case TypeNormalized:
		return "M_ME_NA_1 归一化值"
	case TypeScaled:
		return "M_ME_NB_1 标度化值"
	case TypeShortFloat:
		return "M_ME_NC_1 短浮点数"
	case TypeSingleCmd:
		return "C_SC_NA_1 单点遥控"
	case TypeInterrogate:
		return "C_IC_NA_1 总召唤"
	default:
		return fmt.Sprintf("类型 %d", t)
	}
}

// CotName returns a readable name for a cause of transmission.
func CotName(c byte) string {
	switch c {
	case CotSpont:
		return "突发上送(3)"
	case CotAct:
		return "激活(6)"
	case CotActCon:
		return "激活确认(7)"
	case CotActTerm:
		return "激活终止(10)"
	case CotInrogen:
		return "响应总召(20)"
	case CotUnknownType:
		return "未知类型(44)"
	default:
		return fmt.Sprintf("原因(%d)", c)
	}
}

// Point is one information object: a value with its address and type.
type Point struct {
	TypeID  byte
	IOA     uint32
	Value   float64
	Quality byte
	At      time.Time
}

// KindText describes the point kind in Chinese.
func (p Point) KindText() string {
	switch p.TypeID {
	case TypeSinglePoint:
		return "遥信"
	case TypeDoublePoint:
		return "双点遥信"
	case TypeNormalized, TypeScaled, TypeShortFloat:
		return "遥测"
	default:
		return TypeName(p.TypeID)
	}
}

// ValueText renders the value for a table.
func (p Point) ValueText() string {
	switch p.TypeID {
	case TypeSinglePoint:
		if p.Value != 0 {
			return "1 (合)"
		}
		return "0 (分)"
	case TypeDoublePoint:
		switch int(p.Value) {
		case 1:
			return "1 (分)"
		case 2:
			return "2 (合)"
		default:
			return fmt.Sprintf("%.0f (中间态)", p.Value)
		}
	case TypeShortFloat:
		return fmt.Sprintf("%.4g", p.Value)
	default:
		return fmt.Sprintf("%.0f", p.Value)
	}
}

// QualityText renders the quality byte.
func QualityText(q byte) string {
	if q&0xF0 == 0 {
		return "有效"
	}
	s := ""
	if q&QualityInvalid != 0 {
		s += "无效 "
	}
	if q&QualityNotTopical != 0 {
		s += "非当前 "
	}
	if q&QualitySubstituted != 0 {
		s += "取代 "
	}
	if q&QualityBlocked != 0 {
		s += "封锁 "
	}
	return s
}

type frameKind int

const (
	kindI frameKind = iota
	kindS
	kindU
)

type apdu struct {
	kind    frameKind
	sendSeq uint16
	recvSeq uint16
	ufn     byte
	asdu    []byte
}

// encodeIFrame builds an I-format APDU carrying asdu.
func encodeIFrame(sendSeq, recvSeq uint16, asdu []byte) []byte {
	b := make([]byte, 6+len(asdu))
	b[0] = StartByte
	b[1] = byte(4 + len(asdu))
	b[2] = byte(sendSeq << 1)
	b[3] = byte(sendSeq >> 7)
	b[4] = byte(recvSeq << 1)
	b[5] = byte(recvSeq >> 7)
	copy(b[6:], asdu)
	return b
}

func encodeSFrame(recvSeq uint16) []byte {
	return []byte{StartByte, 4, 0x01, 0x00, byte(recvSeq << 1), byte(recvSeq >> 7)}
}

func encodeUFrame(fn byte) []byte {
	return []byte{StartByte, 4, fn, 0x00, 0x00, 0x00}
}

// parseAPDU decodes a complete APDU (start byte included, no trailing bytes).
func parseAPDU(b []byte) (apdu, error) {
	if len(b) < 6 || b[0] != StartByte {
		return apdu{}, fmt.Errorf("不是 104 报文（起始字节 0x%02X，长度 %d）", first(b), len(b))
	}
	if int(b[1])+2 != len(b) {
		return apdu{}, fmt.Errorf("APDU 长度字段 %d 与实际长度 %d 不符", b[1], len(b)-2)
	}
	a := apdu{}
	c0 := b[2]
	switch {
	case c0&0x01 == 0: // I format
		a.kind = kindI
		a.sendSeq = uint16(b[2])>>1 | uint16(b[3])<<7
		a.recvSeq = uint16(b[4])>>1 | uint16(b[5])<<7
		a.asdu = b[6:]
	case c0&0x03 == 0x01: // S format
		a.kind = kindS
		a.recvSeq = uint16(b[4])>>1 | uint16(b[5])<<7
	case c0&0x03 == 0x03: // U format
		a.kind = kindU
		a.ufn = c0
	default:
		return apdu{}, fmt.Errorf("无法识别的控制域 0x%02X", c0)
	}
	return a, nil
}

func first(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

func describeAPDU(a apdu) string {
	switch a.kind {
	case kindI:
		return fmt.Sprintf("I 发送序号=%d 接收序号=%d", a.sendSeq, a.recvSeq)
	case kindS:
		return fmt.Sprintf("S 接收序号=%d", a.recvSeq)
	default:
		name := fmt.Sprintf("U 0x%02X", a.ufn)
		switch a.ufn {
		case UStartDTAct:
			name = "U STARTDT 激活"
		case UStartDTCon:
			name = "U STARTDT 确认"
		case UStopDTAct:
			name = "U STOPDT 激活"
		case UStopDTCon:
			name = "U STOPDT 确认"
		case UTestFRAct:
			name = "U TESTFR 激活"
		case UTestFRCon:
			name = "U TESTFR 确认"
		}
		return name
	}
}

// ---------------------------------------------------------------------------
// ASDU encoding

func putIOA(b []byte, ioa uint32) {
	b[0] = byte(ioa)
	b[1] = byte(ioa >> 8)
	b[2] = byte(ioa >> 16)
}

func getIOA(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
}

// encodeASDU1 builds an ASDU with one information object (SQ=0, Num=1).
func encodeASDU1(typeID, cot byte, commonAddr uint16, ioa uint32, info []byte) []byte {
	b := make([]byte, 0, 6+3+len(info))
	b = append(b, typeID, 0x01, cot&0x3F, 0x00, byte(commonAddr), byte(commonAddr>>8))
	var ia [3]byte
	putIOA(ia[:], ioa)
	b = append(b, ia[:]...)
	return append(b, info...)
}

// encodeGI builds a general interrogation (C_IC_NA_1, IOA 0, QOI 20).
func encodeGI(commonAddr uint16, cot byte) []byte {
	return encodeASDU1(TypeInterrogate, cot, commonAddr, 0, []byte{20})
}

// encodeSinglePoint builds M_SP_NA_1 with one SIQ.
func encodeSinglePoint(ioa uint32, commonAddr uint16, cot byte, on bool, quality byte) []byte {
	siq := quality & 0xF0
	if on {
		siq |= 0x01
	}
	return encodeASDU1(TypeSinglePoint, cot, commonAddr, ioa, []byte{siq})
}

func encodeDoublePoint(ioa uint32, commonAddr uint16, cot byte, state byte, quality byte) []byte {
	diq := (state & 0x03) | (quality & 0xF0)
	return encodeASDU1(TypeDoublePoint, cot, commonAddr, ioa, []byte{diq})
}

func encodeNormalized(ioa uint32, commonAddr uint16, cot byte, v int16, quality byte) []byte {
	return encodeASDU1(TypeNormalized, cot, commonAddr, ioa, []byte{byte(v), byte(uint16(v) >> 8), quality & 0xF0})
}

func encodeScaled(ioa uint32, commonAddr uint16, cot byte, v int16, quality byte) []byte {
	return encodeASDU1(TypeScaled, cot, commonAddr, ioa, []byte{byte(v), byte(uint16(v) >> 8), quality & 0xF0})
}

func encodeShortFloat(ioa uint32, commonAddr uint16, cot byte, v float32, quality byte) []byte {
	bits := math.Float32bits(v)
	return encodeASDU1(TypeShortFloat, cot, commonAddr, ioa, []byte{byte(bits), byte(bits >> 8), byte(bits >> 16), byte(bits >> 24), quality & 0xF0})
}

// encodeSingleCommand builds C_SC_NA_1. select only sets the S/E bit.
func encodeSingleCommand(ioa uint32, commonAddr uint16, cot byte, on bool, selectBit bool) []byte {
	sco := byte(0)
	if on {
		sco |= 0x01
	}
	if selectBit {
		sco |= 0x80
	}
	return encodeASDU1(TypeSingleCmd, cot, commonAddr, ioa, []byte{sco})
}

// encodePoint encodes a Point as its natural information object.
func encodePoint(p Point, commonAddr uint16, cot byte) []byte {
	switch p.TypeID {
	case TypeSinglePoint:
		return encodeSinglePoint(p.IOA, commonAddr, cot, p.Value != 0, p.Quality)
	case TypeDoublePoint:
		return encodeDoublePoint(p.IOA, commonAddr, cot, byte(p.Value), p.Quality)
	case TypeNormalized:
		return encodeNormalized(p.IOA, commonAddr, cot, int16(math.Round(p.Value*32767)), p.Quality)
	case TypeScaled:
		return encodeScaled(p.IOA, commonAddr, cot, int16(math.Round(p.Value)), p.Quality)
	case TypeShortFloat:
		return encodeShortFloat(p.IOA, commonAddr, cot, float32(p.Value), p.Quality)
	default:
		return encodeShortFloat(p.IOA, commonAddr, cot, float32(p.Value), p.Quality)
	}
}

// elementSize is the size of one information element for a type, or -1
// when this implementation cannot decode it.
func elementSize(t byte) int {
	switch t {
	case TypeSinglePoint, TypeDoublePoint:
		return 1 // SIQ / DIQ
	case TypeNormalized, TypeScaled:
		return 3 // value (2) + QDS
	case TypeShortFloat:
		return 5 // IEEE 754 float (4) + QDS
	case TypeSingleCmd, TypeInterrogate: // SCO / QOI element
		return 1
	case 30, 31: // single/double point with CP56Time2a
		return 8
	case 34, 35: // normalized/scaled + QDS + time
		return 10
	case 36: // short float + QDS + time
		return 12
	default:
		return -1
	}
}

type asdu struct {
	TypeID     byte
	SQ         bool
	Num        int
	Cause      byte
	Originator uint16
	CommonAddr uint16
	Objects    []Point
}

func parseASDU(b []byte) (asdu, error) {
	if len(b) < 6 {
		return asdu{}, fmt.Errorf("ASDU 过短 (%d 字节)", len(b))
	}
	a := asdu{
		TypeID:     b[0],
		SQ:         b[1]&0x80 != 0,
		Num:        int(b[1] & 0x7F),
		Cause:      b[2] & 0x3F,
		Originator: uint16(b[2]>>6) | uint16(b[3])<<2,
		CommonAddr: binary.LittleEndian.Uint16(b[4:6]),
	}
	sz := elementSize(a.TypeID)
	if sz < 0 {
		return a, fmt.Errorf("暂不支持的类型标识 %d (%s)", a.TypeID, TypeName(a.TypeID))
	}
	pos := 6
	if a.SQ {
		if len(b) < 6+3+sz {
			return a, fmt.Errorf("ASDU 过短: SQ=1 但缺少地址或信息体")
		}
		base := getIOA(b[6:9])
		pos = 9
		for i := 0; i < a.Num; i++ {
			if pos+sz > len(b) {
				return a, fmt.Errorf("ASDU 信息体不完整: 期望 %d 个, 截断于第 %d 个", a.Num, i)
			}
			a.Objects = append(a.Objects, decodeObject(a.TypeID, base+uint32(i), b[pos:pos+sz]))
			pos += sz
		}
	} else {
		for i := 0; i < a.Num; i++ {
			if pos+3+sz > len(b) {
				return a, fmt.Errorf("ASDU 信息体不完整: 期望 %d 个, 截断于第 %d 个", a.Num, i)
			}
			ioa := getIOA(b[pos : pos+3])
			pos += 3
			a.Objects = append(a.Objects, decodeObject(a.TypeID, ioa, b[pos:pos+sz]))
			pos += sz
		}
	}
	return a, nil
}

func decodeObject(t byte, ioa uint32, e []byte) Point {
	p := Point{TypeID: t, IOA: ioa, At: time.Now()}
	switch t {
	case TypeSinglePoint, 30:
		p.Quality = e[0] & 0xF0
		p.Value = float64(e[0] & 0x01)
	case TypeDoublePoint, 31:
		p.Quality = e[0] & 0xF0
		p.Value = float64(e[0] & 0x03)
	case TypeNormalized, 34:
		v := int16(binary.LittleEndian.Uint16(e[0:2]))
		p.Value = float64(v) / 32767.0
		p.Quality = e[2] & 0xF0
	case TypeScaled, 35:
		v := int16(binary.LittleEndian.Uint16(e[0:2]))
		p.Value = float64(v)
		p.Quality = e[2] & 0xF0
	case TypeShortFloat, 36:
		p.Value = float64(math.Float32frombits(binary.LittleEndian.Uint32(e[0:4])))
		p.Quality = e[4] & 0xF0
	}
	return p
}

func describeASDU(a asdu) string {
	s := fmt.Sprintf("%s CA=%d COT=%s 对象=%d", TypeName(a.TypeID), a.CommonAddr, CotName(a.Cause), len(a.Objects))
	if len(a.Objects) > 0 && a.Objects[0].IOA != 0 {
		o := a.Objects[0]
		s += fmt.Sprintf(" 首个 IOA=%d 值=%s", o.IOA, o.ValueText())
	}
	return s
}
