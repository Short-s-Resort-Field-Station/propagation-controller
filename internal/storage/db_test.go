package storage

import (
	"path/filepath"
	"testing"
)

// Open promises appliance pragmas (WAL, busy timeout, foreign keys,
// synchronous NORMAL) and a single connection so the one writer never meets
// SQLITE_BUSY. Each pragma is read back from the live connection.
func TestOpenAppliesAppliancePragmas(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q (%v), want wal", mode, err)
	}
	for _, c := range []struct {
		pragma string
		want   int
	}{
		{"busy_timeout", 5000},
		{"foreign_keys", 1},
		{"synchronous", 1}, // NORMAL
	} {
		var got int
		if err := db.QueryRow(`PRAGMA ` + c.pragma).Scan(&got); err != nil || got != c.want {
			t.Errorf("%s = %d (%v), want %d", c.pragma, got, err, c.want)
		}
	}
	if n := db.Stats().MaxOpenConnections; n != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", n)
	}
}

// Open creates the file when it does not exist and reopens it with its data.
func TestOpenCreatesAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unit.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE t (v INTEGER); INSERT INTO t VALUES (7)`); err != nil {
		t.Fatalf("exec: %v", err)
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != 7 {
		t.Errorf("after reopen v = %d (%v), want 7", v, err)
	}
}

// A path in a directory that does not exist fails at Open (the Ping), not at
// first use.
func TestOpenFailsForMissingDirectory(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "no", "such", "dir", "x.db"))
	if err == nil {
		db.Close()
		t.Fatal("Open succeeded for a path in a missing directory")
	}
}

// Foreign keys are enforced: a reading for a device that does not exist is
// refused.
func TestOpenEnforcesForeignKeys(t *testing.T) {
	db := openTestDB(t)
	_, err := db.Exec(`INSERT INTO sensor_readings (device_id, sensor_key, value, unit, read_at)
		VALUES (999, 'k', 1, '%', CURRENT_TIMESTAMP)`)
	if err == nil {
		t.Fatal("insert with dangling device_id succeeded; foreign_keys not enforced")
	}
}
