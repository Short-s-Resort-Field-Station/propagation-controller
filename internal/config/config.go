package config

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
)

// Config holds process-level settings. Everything operational (schedules,
// zones, calibration, ...) lives in the database per the spec; this is only
// what the daemon needs before the database is open.
type Config struct {
	ListenAddr string
	DataDir    string
	Simulation bool
	// PowerOffCmd is what the touch-screen shutdown runs once the unit is safe.
	PowerOffCmd string
	RelayPort   string
	ModbusPort  string
	ModbusBaud  int
	LogLevel    string
	LogPretty   bool
	// AddonsFile is addons.json, the add-on list (docs/ADDONS.md). Empty
	// means the default: ProdAddonsFile on the unit, <data-dir>/addons.json
	// in simulation.
	AddonsFile string
}

// ProdAddonsFile is where the add-on installers write their entries.
const ProdAddonsFile = "/etc/propagation-controller/addons.json"

func Load() Config {
	var c Config
	flag.StringVar(&c.ListenAddr, "listen", envOr("PROPAGATION_LISTEN", ":8080"), "HTTP listen address")
	flag.StringVar(&c.DataDir, "data-dir", envOr("PROPAGATION_DATA_DIR", "./data"), "directory for database and runtime data")
	flag.BoolVar(&c.Simulation, "simulation", envBool("PROPAGATION_SIMULATION"), "run with simulated hardware drivers")
	flag.StringVar(&c.RelayPort, "relay-port", envOr("PROPAGATION_RELAY_PORT", ""), "serial port of the Numato relay controller (autodetected if empty)")
	flag.StringVar(&c.ModbusPort, "modbus-port", envOr("PROPAGATION_MODBUS_PORT", ""), "serial port of the RS485 adapter (autodetected if empty)")
	// The bus runs at 9600, the level transmitter's factory rate. The ZTS-3000
	// soil probes ship at 4800 and were reconfigured to 9600 to match.
	flag.IntVar(&c.ModbusBaud, "modbus-baud", envIntOr("PROPAGATION_MODBUS_BAUD", 9600), "Modbus RTU baud rate (bus runs at the level transmitter's factory 9600; soil probes set to match)")
	flag.StringVar(&c.PowerOffCmd, "poweroff-cmd", envOr("PROPAGATION_POWEROFF_CMD", "sudo -n /usr/bin/systemctl poweroff"), "command run by POST /system/shutdown after relays are off (needs a sudoers rule; see deploy/sudoers)")
	flag.StringVar(&c.LogLevel, "log-level", envOr("PROPAGATION_LOG_LEVEL", "info"), "log level: debug|info|warn|error")
	flag.BoolVar(&c.LogPretty, "log-pretty", envBool("PROPAGATION_LOG_PRETTY"), "human-readable console logs instead of JSON")
	flag.StringVar(&c.AddonsFile, "addons", envOr("PROPAGATION_ADDONS", ""), "add-on list (default "+ProdAddonsFile+", or <data-dir>/addons.json in simulation)")
	flag.Parse()
	return c
}

func (c Config) DatabasePath() string {
	return filepath.Join(c.DataDir, "propagation.db")
}

// AddonsPath is the addons.json the daemon reads: the -addons flag, or the
// default for the mode it runs in.
func (c Config) AddonsPath() string {
	switch {
	case c.AddonsFile != "":
		return c.AddonsFile
	case c.Simulation:
		return filepath.Join(c.DataDir, "addons.json")
	default:
		return ProdAddonsFile
	}
}

func (c Config) EnsureDataDir() error {
	return os.MkdirAll(c.DataDir, 0o755)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envBool(key string) bool {
	v, err := strconv.ParseBool(os.Getenv(key))
	return err == nil && v
}

func envIntOr(key string, fallback int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return fallback
}
