// Package health holds the device-health report shared by the relay
// controller and the Modbus bus, so both report the same shape to the API.
package health

import "time"

// Health is one device's connection state as the screens show it.
type Health struct {
	Status     string            `json:"status"` // online | offline | error | simulated
	LastSeen   time.Time         `json:"last_seen,omitzero"`
	LastError  string            `json:"last_error,omitempty"`
	ErrorCount int               `json:"error_count"`
	Info       map[string]string `json:"info,omitempty"`
}
