package modbus

import (
	"context"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

var ctx = context.Background()

func openMock(t *testing.T) *MockBus {
	t.Helper()
	m := NewMockBus()
	if err := m.Open(ctx); err != nil {
		t.Fatal(err)
	}
	return m
}

func regs(b []byte) []int {
	out := make([]int, len(b)/2)
	for i := range out {
		out[i] = int(binary.BigEndian.Uint16(b[2*i:]))
	}
	return out
}

func TestMockReadBeforeOpenFails(t *testing.T) {
	m := NewMockBus()
	if _, err := m.ReadRegisters(ctx, 11, 3, 0, 1); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Fatalf("read before open = %v", err)
	}
	m.Open(ctx)
	m.Close()
	if _, err := m.ReadRegisters(ctx, 11, 3, 0, 1); err == nil {
		t.Fatal("read after close succeeded")
	}
}

// The soil probes at 11-13 answer three registers (moisture, temp, EC) and
// the reservoir transmitter at 1 answers registers 0-6, two bytes each, with
// values inside each register's simulated range however many times it is
// read.
func TestMockReadsStayInSimulatedRanges(t *testing.T) {
	m := openMock(t)
	soil := [][2]int{{250, 420}, {200, 260}, {900, 1450}}
	for i := 0; i < 500; i++ {
		for _, slave := range []uint8{11, 12, 13} {
			b, err := m.ReadRegisters(ctx, slave, 3, 0, 3)
			if err != nil {
				t.Fatalf("slave %d: %v", slave, err)
			}
			if len(b) != 6 {
				t.Fatalf("slave %d bytes = %d, want 6", slave, len(b))
			}
			for r, v := range regs(b) {
				if v < soil[r][0] || v > soil[r][1] {
					t.Fatalf("slave %d reg %d = %d outside %v", slave, r, v, soil[r])
				}
			}
		}
		b, err := m.ReadRegisters(ctx, 1, 3, 4, 1)
		if err != nil {
			t.Fatal(err)
		}
		if v := regs(b)[0]; v < 195 || v > 270 {
			t.Fatalf("reservoir level raw = %d outside 195..270", v)
		}
	}
	// Fixed registers never drift.
	b, _ := m.ReadRegisters(ctx, 1, 3, 0, 7)
	got := regs(b)
	if got[0] != 1 || got[1] != 3 || got[2] != 17 || got[3] != 1 || got[5] != 0 || got[6] != 1000 {
		t.Errorf("reservoir fixed registers = %v", got)
	}
}

func TestMockReadErrors(t *testing.T) {
	m := openMock(t)
	if _, err := m.ReadRegisters(ctx, 42, 3, 0, 1); err == nil || !strings.Contains(err.Error(), "no device at address 42") {
		t.Errorf("unknown slave = %v", err)
	}
	// A range running past the last register fails as an illegal address.
	if _, err := m.ReadRegisters(ctx, 11, 3, 1, 3); err == nil || !strings.Contains(err.Error(), "illegal data address 3") {
		t.Errorf("past last register = %v", err)
	}
	m.SetFailing(true)
	if _, err := m.ReadRegisters(ctx, 11, 3, 0, 1); err == nil || !strings.Contains(err.Error(), "simulated bus failure") {
		t.Errorf("failing = %v", err)
	}
	m.SetFailing(false)
	if _, err := m.ReadRegisters(ctx, 11, 3, 0, 1); err != nil {
		t.Errorf("after recovery = %v", err)
	}
}

// Scan finds the four simulated devices, honours the range, ends at 255
// without wrapping, and finds nothing while the bus is failing.
func TestMockScan(t *testing.T) {
	m := openMock(t)
	got, err := m.Scan(ctx, 1, 247)
	if err != nil || !reflect.DeepEqual(got, []uint8{1, 11, 12, 13}) {
		t.Errorf("scan 1..247 = %v (%v)", got, err)
	}
	if got, _ := m.Scan(ctx, 12, 12); !reflect.DeepEqual(got, []uint8{12}) {
		t.Errorf("scan 12..12 = %v", got)
	}
	if got, _ := m.Scan(ctx, 200, 255); got != nil {
		t.Errorf("scan 200..255 = %v, want none (and it must terminate)", got)
	}
	// Address 0 (broadcast) stops the loop before it starts; the API only
	// allows start >= 1.
	if got, _ := m.Scan(ctx, 0, 20); got != nil {
		t.Errorf("scan 0..20 = %v, want none", got)
	}
	m.SetFailing(true)
	if got, err := m.Scan(ctx, 1, 20); got != nil || err != nil {
		t.Errorf("failing scan = %v (%v)", got, err)
	}
}

func TestMockHealth(t *testing.T) {
	m := NewMockBus()
	if h := m.Health(ctx); h.Status != "offline" || h.Info["driver"] != "mock" {
		t.Errorf("before open = %+v", h)
	}
	m.Open(ctx)
	if h := m.Health(ctx); h.Status != "simulated" || h.LastSeen.IsZero() {
		t.Errorf("open = %+v", h)
	}
	m.SetFailing(true)
	if h := m.Health(ctx); h.Status != "offline" {
		t.Errorf("failing = %+v", h)
	}
}
