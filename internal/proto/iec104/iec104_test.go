package iec104

import (
	"bytes"
	"math"
	"testing"
	"time"
)

func TestAPDUFraming(t *testing.T) {
	f := encodeIFrame(5, 9, []byte{100, 1, 6, 0, 1, 0, 0, 0, 0, 20})
	if f[0] != 0x68 || int(f[1]) != len(f)-2 {
		t.Fatalf("bad header: % X", f)
	}
	a, err := parseAPDU(f)
	if err != nil {
		t.Fatal(err)
	}
	if a.kind != kindI || a.sendSeq != 5 || a.recvSeq != 9 || !bytes.Equal(a.asdu, f[6:]) {
		t.Fatalf("parsed I frame = %+v", a)
	}
	s, _ := parseAPDU(encodeSFrame(300))
	if s.kind != kindS || s.recvSeq != 300 {
		t.Fatalf("parsed S frame = %+v", s)
	}
	u, _ := parseAPDU(encodeUFrame(UStartDTAct))
	if u.kind != kindU || u.ufn != UStartDTAct {
		t.Fatalf("parsed U frame = %+v", u)
	}
	// Sequence numbers use 15 bits: 32767 is the largest.
	big, _ := parseAPDU(encodeIFrame(32767, 32766, nil))
	if big.sendSeq != 32767 || big.recvSeq != 32766 {
		t.Fatalf("15-bit sequence broken: %+v", big)
	}
	if _, err := parseAPDU([]byte{0x68, 4, 0x07, 0}); err == nil {
		t.Error("truncated APDU should fail")
	}
	if _, err := parseAPDU([]byte{0x69, 4, 0x07, 0, 0, 0}); err == nil {
		t.Error("wrong start byte should fail")
	}
}

func TestSinglePointRoundTrip(t *testing.T) {
	asdu := encodeSinglePoint(101, 7, CotInrogen, true, QualityBlocked)
	a, err := parseASDU(asdu)
	if err != nil {
		t.Fatal(err)
	}
	if a.TypeID != TypeSinglePoint || a.Cause != CotInrogen || a.CommonAddr != 7 || len(a.Objects) != 1 {
		t.Fatalf("asdu = %+v", a)
	}
	o := a.Objects[0]
	if o.IOA != 101 || o.Value != 1 || o.Quality != QualityBlocked {
		t.Fatalf("object = %+v", o)
	}
}

func TestShortFloatRoundTrip(t *testing.T) {
	asdu := encodeShortFloat(1001, 1, CotSpont, -12.5, 0)
	a, err := parseASDU(asdu)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Objects) != 1 || a.Objects[0].IOA != 1001 || math.Abs(a.Objects[0].Value-(-12.5)) > 1e-6 {
		t.Fatalf("objects = %+v", a.Objects)
	}
	if got := a.Objects[0].ValueText(); got != "-12.5" {
		t.Errorf("ValueText = %q", got)
	}
	// normalized
	asdu = encodeNormalized(5, 1, CotInrogen, 16384, 0)
	a, _ = parseASDU(asdu)
	if math.Abs(a.Objects[0].Value-0.500015) > 1e-4 {
		t.Errorf("normalized value = %v", a.Objects[0].Value)
	}
	// scaled
	asdu = encodeScaled(6, 1, CotInrogen, -320, 0)
	a, _ = parseASDU(asdu)
	if a.Objects[0].Value != -320 {
		t.Errorf("scaled value = %v", a.Objects[0].Value)
	}
}

func TestParseSequenceOfObjects(t *testing.T) {
	// SQ=1: IOA 10, 11, 12 with values 1,0,1.
	asdu := []byte{TypeSinglePoint, 0x83, CotSpont, 0, 1, 0, 10, 0, 0, 0x01, 0x00, 0x01}
	a, err := parseASDU(asdu)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Objects) != 3 || a.Objects[0].IOA != 10 || a.Objects[2].IOA != 12 || a.Objects[2].Value != 1 || a.Objects[1].Value != 0 {
		t.Fatalf("objects = %+v", a.Objects)
	}
	// Truncated ASDU must be an error, not a panic.
	bad := []byte{TypeSinglePoint, 0x02, CotSpont, 0, 1, 0, 10, 0, 0, 0x01}
	if _, err := parseASDU(bad); err == nil {
		t.Error("truncated ASDU should fail")
	}
}

func waitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestMasterSlaveInterrogation(t *testing.T) {
	slave, err := Listen(SlaveOptions{Addr: "127.0.0.1:0", CommonAddr: 1, Points: DefaultPoints()})
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	var slaveLogs []string
	slave.OnLog = func(dir, text string) { slaveLogs = append(slaveLogs, dir+" "+text) }

	m, err := Dial(slave.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var states []bool
	m.OnState = func(online bool, reason string) { states = append(states, online) }

	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if !m.started.Load() {
		t.Fatal("master should be started after Start()")
	}
	if err := m.Interrogation(1); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "8 points after general interrogation", func() bool { return len(m.Points()) == 8 })

	pts := m.Points()
	byIOA := map[uint32]Point{}
	for _, p := range pts {
		byIOA[p.IOA] = p
	}
	if p, ok := byIOA[1]; !ok || p.TypeID != TypeSinglePoint || p.Value != 1 {
		t.Errorf("IOA 1 = %+v", p)
	}
	if p, ok := byIOA[1001]; !ok || p.TypeID != TypeShortFloat || math.Abs(p.Value-220.5) > 1e-6 {
		t.Errorf("IOA 1001 = %+v", p)
	}

	// Single command to IOA 2 switches it on and is confirmed back.
	if err := m.SingleCommand(2, 1, true); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "slave point IOA 2 switched on", func() bool {
		for _, p := range slave.Points() {
			if p.TypeID == TypeSinglePoint && p.IOA == 2 {
				return p.Value == 1
			}
		}
		return false
	})

	// Spontaneous broadcast: change a value on the slave, push, and see
	// the master's point table update.
	pts2 := slave.Points()
	for i := range pts2 {
		if pts2[i].IOA == 1002 {
			pts2[i].Value = 9.75
		}
	}
	slave.SetPoints(pts2)
	if n := slave.Broadcast(); n == 0 {
		t.Fatal("broadcast sent nothing")
	}
	waitCond(t, "master sees broadcast value", func() bool {
		for _, p := range m.Points() {
			if p.IOA == 1002 && p.TypeID == TypeShortFloat {
				return math.Abs(p.Value-9.75) < 1e-6
			}
		}
		return false
	})

	if len(slaveLogs) == 0 {
		t.Error("slave log callback saw nothing")
	}

	// Closing the master must be noticed by the slave.
	_ = m.Close()
	waitCond(t, "slave notices disconnect", func() bool { return slave.Connected() == 0 })
}
