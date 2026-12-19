package modbus

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func TestCRC(t *testing.T) {
	req := []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0A}
	if got := CRC16(req); got != 0xCDC5 {
		t.Errorf("CRC16 = 0x%04X, want 0xCDC5", got)
	}
	frame := AppendCRC(req)
	if !bytes.Equal(frame[len(frame)-2:], []byte{0xC5, 0xCD}) {
		t.Errorf("CRC bytes = % X, want C5 CD", frame[len(frame)-2:])
	}
	if !CheckCRC(frame) {
		t.Error("CheckCRC rejected a valid frame")
	}
	frame[2] ^= 0xFF
	if CheckCRC(frame) {
		t.Error("CheckCRC accepted a corrupted frame")
	}
}

func TestBankPDU(t *testing.T) {
	b := NewBank(10)
	// FC03 read holding registers 0..2 after writing them.
	b.SetHolding(0, 0x1234)
	b.SetHolding(1, 0xABCD)
	resp := b.HandlePDU(1, []byte{0x03, 0, 0, 0, 2})
	want := []byte{0x03, 4, 0x12, 0x34, 0xAB, 0xCD}
	if !bytes.Equal(resp, want) {
		t.Fatalf("read holding = % X, want % X", resp, want)
	}
	// FC04 input registers start as 0,1,2...
	resp = b.HandlePDU(1, []byte{0x04, 0, 0, 0, 2})
	if !bytes.Equal(resp, []byte{0x04, 4, 0, 0, 0, 1}) {
		t.Fatalf("read input = % X", resp)
	}
	// FC05/FC01 coil.
	if resp = b.HandlePDU(1, []byte{0x05, 0, 2, 0xFF, 0}); !bytes.Equal(resp, []byte{0x05, 0, 2, 0xFF, 0}) {
		t.Fatalf("write coil echo = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x01, 0, 0, 0, 4}); !bytes.Equal(resp, []byte{0x01, 1, 0x04}) {
		t.Fatalf("read coils = % X", resp)
	}
	// FC06 write single register and FC16 write multiple.
	if resp = b.HandlePDU(1, []byte{0x06, 0, 5, 0x00, 0x2A}); !bytes.Equal(resp, []byte{0x06, 0, 5, 0x00, 0x2A}) {
		t.Fatalf("write single = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x10, 0, 6, 0, 2, 4, 0x00, 0x01, 0x00, 0x02}); !bytes.Equal(resp, []byte{0x10, 0, 6, 0, 2}) {
		t.Fatalf("write multiple = % X", resp)
	}
	_, _, holding, _ := b.Snapshot()
	if holding[5] != 0x2A || holding[6] != 1 || holding[7] != 2 {
		t.Errorf("holding after writes = %v", holding)
	}
	// FC15 write multiple coils: 10 bits at 0 -> byte0 = 0x65, byte1 = 0x01.
	pdu15 := PackBits([]bool{true, false, true, false, false, true, true, false, true, false})
	resp = b.HandlePDU(1, append([]byte{0x0F, 0, 0, 0, 10, 2}, pdu15...))
	if !bytes.Equal(resp, []byte{0x0F, 0, 0, 0, 10}) {
		t.Fatalf("write multiple coils = % X", resp)
	}
	coils, _, _, _ := b.Snapshot()
	for i, want := range []bool{true, false, true, false, false, true, true, false, true, false} {
		if coils[i] != want {
			t.Errorf("coil[%d] = %v, want %v", i, coils[i], want)
		}
	}
	// FC15 exceptions: zero qty, quantity too large, byte count mismatch, out of range.
	if resp = b.HandlePDU(1, []byte{0x0F, 0, 0, 0, 0, 0}); !bytes.Equal(resp, []byte{0x8F, ExcIllegalDataValue}) {
		t.Errorf("FC15 zero qty = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x0F, 0, 0, 0x07, 0xA9, 245}); !bytes.Equal(resp, []byte{0x8F, ExcIllegalDataValue}) {
		t.Errorf("FC15 qty 1961 = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x0F, 0, 0, 0, 9, 1, 0}); !bytes.Equal(resp, []byte{0x8F, ExcIllegalDataValue}) {
		t.Errorf("FC15 byte count mismatch = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x0F, 0, 9, 0, 2, 1, 0}); !bytes.Equal(resp, []byte{0x8F, ExcIllegalDataAddress}) {
		t.Errorf("FC15 out of range = % X", resp)
	}
	// Exceptions: illegal address, illegal function, illegal value.
	if resp = b.HandlePDU(1, []byte{0x03, 0, 9, 0, 2}); !bytes.Equal(resp, []byte{0x83, ExcIllegalDataAddress}) {
		t.Errorf("out of range = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x07, 0, 0, 0, 1}); !bytes.Equal(resp, []byte{0x87, ExcIllegalFunction}) {
		t.Errorf("bad fc = % X", resp)
	}
	if resp = b.HandlePDU(1, []byte{0x03, 0, 0, 0, 0}); !bytes.Equal(resp, []byte{0x83, ExcIllegalDataValue}) {
		t.Errorf("bad qty = % X", resp)
	}
}

func TestMasterTCPSlaveLoopback(t *testing.T) {
	bank := NewBank(20)
	slave, err := StartTCPSlave("127.0.0.1:0", bank)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	var frames []string
	slave.OnFrame = func(dir string, frame []byte) { frames = append(frames, dir) }

	m, err := OpenTCP(slave.Addr(), 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var masterFrames int
	m.OnFrame = func(dir string, frame []byte) { masterFrames++ }

	// FC04 read input registers: initial values 0,1,2,3.
	regs, err := m.ReadInputRegisters(0, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(regs) != 4 || regs[0] != 0 || regs[3] != 3 {
		t.Fatalf("input regs = %v", regs)
	}
	// FC06 write and FC03 read back.
	if err := m.WriteSingleRegister(2, 0xBEEF); err != nil {
		t.Fatal(err)
	}
	regs, err = m.ReadHoldingRegisters(2, 1)
	if err != nil || len(regs) != 1 || regs[0] != 0xBEEF {
		t.Fatalf("holding after write = %v, %v", regs, err)
	}
	// FC16 write multiple.
	if err := m.WriteMultipleRegisters(4, []uint16{10, 20, 30}); err != nil {
		t.Fatal(err)
	}
	regs, err = m.ReadHoldingRegisters(4, 3)
	if err != nil || regs[0] != 10 || regs[1] != 20 || regs[2] != 30 {
		t.Fatalf("holding multiple = %v, %v", regs, err)
	}
	// FC05 coil and FC01 read.
	if err := m.WriteSingleCoil(3, true); err != nil {
		t.Fatal(err)
	}
	coils, err := m.ReadCoils(0, 8)
	if err != nil {
		t.Fatal(err)
	}
	if coils[3] != true || coils[0] != false {
		t.Errorf("coils = %v", coils)
	}
	// FC15 write multiple coils: write 4 coils at 4 and check the bank.
	if err := m.WriteMultipleCoils(4, []bool{true, false, true, true}); err != nil {
		t.Fatal(err)
	}
	coils, _, _, _ = bank.Snapshot()
	if !coils[4] || coils[5] || !coils[6] || !coils[7] || coils[3] != true || coils[8] {
		t.Errorf("coils after FC15 = %v", coils)
	}
	// Master-side validation for FC15: empty, too many, address overflow.
	var nilErr error
	if nilErr = m.WriteMultipleCoils(0, nil); nilErr == nil {
		t.Error("empty coil list should fail")
	}
	if nilErr = m.WriteMultipleCoils(0, make([]bool, 1961)); nilErr == nil {
		t.Error("1961 coils should fail")
	}
	if nilErr = m.WriteMultipleCoils(65535, []bool{true, true}); nilErr == nil {
		t.Error("address overflow should fail")
	}
	// FC15 past the bank end returns a Modbus exception.
	var exc *ExceptionError
	err = m.WriteMultipleCoils(19, []bool{true, true})
	if !errors.As(err, &exc) || exc.FC != FCWriteMultipleCoils || exc.Code != ExcIllegalDataAddress {
		t.Errorf("want FC15 illegal address exception, got %v", err)
	}
	// Out-of-range read returns a Modbus exception.
	_, err = m.ReadHoldingRegisters(19, 5)
	if !errors.As(err, &exc) || exc.Code != ExcIllegalDataAddress {
		t.Errorf("want illegal address exception, got %v", err)
	}
	if masterFrames == 0 || len(frames) == 0 {
		t.Error("frame callbacks were not called")
	}
}
