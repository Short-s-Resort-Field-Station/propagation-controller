package modbus

import (
	"path/filepath"
	"strings"
	"testing"
)

// A new bus reports offline with its port and baud, and Health hands out a
// copy of Info so callers cannot change the bus's own report.
func TestNewRTUBusHealth(t *testing.T) {
	b := NewRTUBus("/dev/ttyUSB7", 4800)
	h := b.Health(ctx)
	if h.Status != "offline" || h.Info["port"] != "/dev/ttyUSB7" || h.Info["baud"] != "4800" || h.ErrorCount != 0 || h.LastError != "" {
		t.Fatalf("health = %+v", h)
	}
	h.Info["port"] = "tampered"
	if b.Health(ctx).Info["port"] != "/dev/ttyUSB7" {
		t.Error("Health returned the bus's own Info map")
	}
	if b.handler.BaudRate != 4800 || b.handler.DataBits != 8 || b.handler.Parity != "N" || b.handler.StopBits != 1 || b.handler.Timeout != defaultTimeout {
		t.Errorf("serial settings = %+v", b.handler)
	}
}

// Every bus call on an unopened bus fails with "not open" without touching
// the serial port or counting as a device error.
func TestRTUNotOpenErrors(t *testing.T) {
	b := NewRTUBus("/dev/ttyUSB7", 9600)
	if _, err := b.ReadRegisters(ctx, 11, 3, 0, 3); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("ReadRegisters = %v", err)
	}
	if found, err := b.Scan(ctx, 1, 20); found != nil || err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("Scan = %v, %v", found, err)
	}
	if err := b.WriteRegister(ctx, 1, 0x100, 12); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("WriteRegister = %v", err)
	}
	if h := b.Health(ctx); h.Status != "offline" || h.ErrorCount != 0 {
		t.Errorf("health after not-open calls = %+v", h)
	}
	if err := b.Close(); err != nil {
		t.Errorf("Close on unopened bus = %v", err)
	}
}

// Opening a port that does not exist fails and records the error in Health.
func TestRTUOpenMissingPortRecordsError(t *testing.T) {
	b := NewRTUBus(filepath.Join(t.TempDir(), "no-such-tty"), 9600)
	if err := b.Open(ctx); err == nil || !strings.Contains(err.Error(), "open RS485 port") {
		t.Fatalf("Open = %v", err)
	}
	h := b.Health(ctx)
	if h.Status != "error" || h.LastError == "" || h.ErrorCount != 1 {
		t.Errorf("health = %+v", h)
	}
	b.Open(ctx)
	if h := b.Health(ctx); h.ErrorCount != 2 {
		t.Errorf("error count after second failure = %d", h.ErrorCount)
	}
	// Still not open.
	if _, err := b.ReadRegisters(ctx, 1, 3, 0, 1); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Errorf("read after failed open = %v", err)
	}
}
