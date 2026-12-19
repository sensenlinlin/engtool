// Package modbus implements the Modbus application protocol used by
// EngTool: a master for RTU (serial) and TCP, a register bank with the
// request handlers, and slave simulators for both transports.
package modbus

import (
	"encoding/binary"
	"fmt"
	"sync"
)

// Function codes.
const (
	FCReadCoils              byte = 0x01
	FCReadDiscreteInputs     byte = 0x02
	FCReadHoldingRegisters   byte = 0x03
	FCReadInputRegisters     byte = 0x04
	FCWriteMultipleCoils     byte = 0x0F
	FCWriteSingleCoil        byte = 0x05
	FCWriteSingleRegister    byte = 0x06
	FCWriteMultipleRegisters byte = 0x10
)

// Exception codes.
const (
	ExcIllegalFunction     byte = 0x01
	ExcIllegalDataAddress  byte = 0x02
	ExcIllegalDataValue    byte = 0x03
	ExcServerDeviceFailure byte = 0x04
)

// ExceptionError is a Modbus exception response (function | 0x80, code).
type ExceptionError struct {
	FC   byte
	Code byte
}

func (e *ExceptionError) Error() string {
	name := "未知异常"
	switch e.Code {
	case ExcIllegalFunction:
		name = "非法功能码"
	case ExcIllegalDataAddress:
		name = "非法数据地址"
	case ExcIllegalDataValue:
		name = "非法数据值"
	case ExcServerDeviceFailure:
		name = "从站设备故障"
	}
	return fmt.Sprintf("Modbus 异常 0x%02X: %s", e.Code, name)
}

// FCName returns a short Chinese name for a function code.
func FCName(fc byte) string {
	switch fc {
	case FCReadCoils:
		return "读线圈 (01)"
	case FCReadDiscreteInputs:
		return "读离散输入 (02)"
	case FCReadHoldingRegisters:
		return "读保持寄存器 (03)"
	case FCReadInputRegisters:
		return "读输入寄存器 (04)"
	case FCWriteMultipleCoils:
		return "写多个线圈 (15)"
	case FCWriteSingleCoil:
		return "写单个线圈 (05)"
	case FCWriteSingleRegister:
		return "写单个寄存器 (06)"
	case FCWriteMultipleRegisters:
		return "写多个寄存器 (16)"
	default:
		return fmt.Sprintf("功能码 0x%02X", fc)
	}
}

// CRC16 is the Modbus RTU CRC (polynomial 0xA001, init 0xFFFF, sent low
// byte first).
func CRC16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// AppendCRC returns a copy of frame followed by its CRC, low byte first.
func AppendCRC(frame []byte) []byte {
	crc := CRC16(frame)
	out := make([]byte, 0, len(frame)+2)
	out = append(out, frame...)
	out = append(out, byte(crc), byte(crc>>8))
	return out
}

// CheckCRC reports whether a frame ends with a valid CRC.
func CheckCRC(frame []byte) bool {
	if len(frame) < 4 {
		return false
	}
	got := uint16(frame[len(frame)-2]) | uint16(frame[len(frame)-1])<<8
	return got == CRC16(frame[:len(frame)-2])
}

func exception(fc, code byte) []byte {
	return []byte{fc | 0x80, code}
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }

// Bank is the data model of a Modbus slave; each slice has the same size
// (number of coils / discrete inputs / holding registers / input
// registers), indexed by address.
type Bank struct {
	mu             sync.RWMutex
	Coils          []bool
	DiscreteInputs []bool
	Holding        []uint16
	Input          []uint16
}

// NewBank creates a bank of size points per area. Input registers start
// with value i (so reads look alive), the other areas with zero.
func NewBank(size int) *Bank {
	if size < 1 {
		size = 1
	}
	b := &Bank{
		Coils:          make([]bool, size),
		DiscreteInputs: make([]bool, size),
		Holding:        make([]uint16, size),
		Input:          make([]uint16, size),
	}
	for i := 0; i < size; i++ {
		b.Input[i] = uint16(i)
	}
	return b
}

// Size returns the number of points in each area.
func (b *Bank) Size() int { return len(b.Holding) }

// Snapshot copies the four areas for display.
func (b *Bank) Snapshot() (coils, discrete []bool, holding, input []uint16) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	coils = append([]bool(nil), b.Coils...)
	discrete = append([]bool(nil), b.DiscreteInputs...)
	holding = append([]uint16(nil), b.Holding...)
	input = append([]uint16(nil), b.Input...)
	return
}

// SetHolding writes one holding register.
func (b *Bank) SetHolding(addr uint16, v uint16) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if int(addr) >= len(b.Holding) {
		return false
	}
	b.Holding[addr] = v
	return true
}

// SetCoil writes one coil.
func (b *Bank) SetCoil(addr uint16, on bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if int(addr) >= len(b.Coils) {
		return false
	}
	b.Coils[addr] = on
	return true
}

// SetInput writes one input register.
func (b *Bank) SetInput(addr uint16, v uint16) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if int(addr) >= len(b.Input) {
		return false
	}
	b.Input[addr] = v
	return true
}

// BumpInputs adds step to every input register, wrapping at 65536. It is
// used by the slave simulator to make input values change over time.
func (b *Bank) BumpInputs(step uint16) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.Input {
		b.Input[i] += step
	}
}

// HandlePDU processes one request PDU (function code and data, no unit
// ID, no CRC, no MBAP) and returns the response PDU. It never returns
// nil: malformed requests get an exception response.
func (b *Bank) HandlePDU(unit byte, pdu []byte) []byte {
	_ = unit
	if len(pdu) == 0 {
		return exception(0, ExcIllegalFunction)
	}
	fc := pdu[0]
	b.mu.Lock()
	defer b.mu.Unlock()
	switch fc {
	case FCReadCoils, FCReadDiscreteInputs:
		if len(pdu) != 5 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, qty := be16(pdu[1:3]), be16(pdu[3:5])
		if qty < 1 || qty > 2000 {
			return exception(fc, ExcIllegalDataValue)
		}
		src := b.Coils
		if fc == FCReadDiscreteInputs {
			src = b.DiscreteInputs
		}
		if int(addr)+int(qty) > len(src) {
			return exception(fc, ExcIllegalDataAddress)
		}
		byteCount := (int(qty) + 7) / 8
		out := make([]byte, 2+byteCount)
		out[0], out[1] = fc, byte(byteCount)
		for i := 0; i < int(qty); i++ {
			if src[int(addr)+i] {
				out[2+i/8] |= 1 << uint(i%8)
			}
		}
		return out

	case FCReadHoldingRegisters, FCReadInputRegisters:
		if len(pdu) != 5 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, qty := be16(pdu[1:3]), be16(pdu[3:5])
		if qty < 1 || qty > 125 {
			return exception(fc, ExcIllegalDataValue)
		}
		src := b.Holding
		if fc == FCReadInputRegisters {
			src = b.Input
		}
		if int(addr)+int(qty) > len(src) {
			return exception(fc, ExcIllegalDataAddress)
		}
		out := make([]byte, 2+int(qty)*2)
		out[0], out[1] = fc, byte(int(qty)*2)
		for i := 0; i < int(qty); i++ {
			binary.BigEndian.PutUint16(out[2+i*2:], src[int(addr)+i])
		}
		return out

	case FCWriteSingleCoil:
		if len(pdu) != 5 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, val := be16(pdu[1:3]), be16(pdu[3:5])
		if val != 0x0000 && val != 0xFF00 {
			return exception(fc, ExcIllegalDataValue)
		}
		if int(addr) >= len(b.Coils) {
			return exception(fc, ExcIllegalDataAddress)
		}
		b.Coils[addr] = val == 0xFF00
		return append([]byte(nil), pdu[:5]...)

	case FCWriteMultipleCoils:
		if len(pdu) < 6 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, qty, byteCount := be16(pdu[1:3]), be16(pdu[3:5]), int(pdu[5])
		if qty < 1 || qty > 1960 || byteCount != (int(qty)+7)/8 || len(pdu) != 6+byteCount {
			return exception(fc, ExcIllegalDataValue)
		}
		if int(addr)+int(qty) > len(b.Coils) {
			return exception(fc, ExcIllegalDataAddress)
		}
		for i, on := range UnpackBits(pdu[6:], int(qty)) {
			b.Coils[int(addr)+i] = on
		}
		return append([]byte(nil), pdu[:5]...)

	case FCWriteSingleRegister:
		if len(pdu) != 5 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, val := be16(pdu[1:3]), be16(pdu[3:5])
		if int(addr) >= len(b.Holding) {
			return exception(fc, ExcIllegalDataAddress)
		}
		b.Holding[addr] = val
		return append([]byte(nil), pdu[:5]...)

	case FCWriteMultipleRegisters:
		if len(pdu) < 6 {
			return exception(fc, ExcIllegalDataValue)
		}
		addr, qty, byteCount := be16(pdu[1:3]), be16(pdu[3:5]), int(pdu[5])
		if qty < 1 || qty > 123 || byteCount != int(qty)*2 || len(pdu) != 6+byteCount {
			return exception(fc, ExcIllegalDataValue)
		}
		if int(addr)+int(qty) > len(b.Holding) {
			return exception(fc, ExcIllegalDataAddress)
		}
		for i := 0; i < int(qty); i++ {
			b.Holding[int(addr)+i] = be16(pdu[6+i*2:])
		}
		return append([]byte(nil), pdu[:5]...)

	default:
		return exception(fc, ExcIllegalFunction)
	}
}

// DescribePDU renders a request/response PDU for logs.
func DescribePDU(pdu []byte) string {
	if len(pdu) == 0 {
		return "空帧"
	}
	fc := pdu[0]
	name := FCName(fc & 0x7F)
	if fc&0x80 != 0 && len(pdu) >= 2 {
		return fmt.Sprintf("异常响应 %s 异常码=0x%02X", name, pdu[1])
	}
	return name
}

// UnpackBits converts packed coil bytes to bools.
func UnpackBits(data []byte, qty int) []bool {
	out := make([]bool, 0, qty)
	for i := 0; i < qty; i++ {
		if i/8 < len(data) {
			out = append(out, data[i/8]&(1<<uint(i%8)) != 0)
		} else {
			out = append(out, false)
		}
	}
	return out
}

// PackBits converts bools to Modbus packed coil bytes.
func PackBits(bits []bool) []byte {
	out := make([]byte, (len(bits)+7)/8)
	for i, v := range bits {
		if v {
			out[i/8] |= 1 << uint(i%8)
		}
	}
	return out
}
