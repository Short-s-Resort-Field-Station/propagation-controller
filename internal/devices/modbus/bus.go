// Package modbus provides the shared RS485 Modbus RTU bus (spec §8). All
// sensors hang off one bus; access is serialized so requests never interleave
// on the wire.
package modbus

import (
	"context"

	"propagation-controller/internal/devices/health"
)

type Bus interface {
	Open(ctx context.Context) error
	Close() error
	// ReadRegisters reads quantity registers starting at address from the
	// given slave. functionCode 3 = holding registers, 4 = input registers.
	// Returns raw big-endian register bytes (2 per register).
	ReadRegisters(ctx context.Context, slaveID uint8, functionCode uint8, address, quantity uint16) ([]byte, error)
	// Scan probes each address in [start, end] and returns those that
	// answered anything at all (including Modbus exceptions — an exception
	// still proves a device is present).
	Scan(ctx context.Context, start, end uint8) ([]uint8, error)
	Health(ctx context.Context) health.Health
}
