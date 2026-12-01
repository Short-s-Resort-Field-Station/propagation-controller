package main

import "testing"

// u16 reads big-endian Modbus registers: register n is bytes 2n and 2n+1.
func TestU16(t *testing.T) {
	regs := []byte{0x01, 0x2C, 0xFF, 0x38, 0x00, 0x0B}
	if got := u16(regs, 0); got != 300 {
		t.Errorf("reg 0 = %d, want 300 (30.0 %% moisture)", got)
	}
	if got := int16(u16(regs, 1)); got != -200 {
		t.Errorf("reg 1 as signed = %d, want -200 (-20.0 °C)", got)
	}
	if got := u16(regs, 2); got != 11 {
		t.Errorf("reg 2 = %d, want 11", got)
	}
}
