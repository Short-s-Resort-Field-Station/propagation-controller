package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnvHelpers(t *testing.T) {
	t.Setenv("PC_TEST_STR", "relay-port")
	t.Setenv("PC_TEST_BOOL", "true")
	t.Setenv("PC_TEST_BAD_BOOL", "sure")
	t.Setenv("PC_TEST_INT", "4800")
	t.Setenv("PC_TEST_BAD_INT", "fast")
	if envOr("PC_TEST_STR", "x") != "relay-port" || envOr("PC_TEST_UNSET", "x") != "x" {
		t.Error("envOr")
	}
	if !envBool("PC_TEST_BOOL") || envBool("PC_TEST_BAD_BOOL") || envBool("PC_TEST_UNSET") {
		t.Error("envBool: only a parseable true is true")
	}
	if envIntOr("PC_TEST_INT", 9600) != 4800 || envIntOr("PC_TEST_BAD_INT", 9600) != 9600 || envIntOr("PC_TEST_UNSET", 9600) != 9600 {
		t.Error("envIntOr: an unreadable or missing value keeps the default")
	}
}

func TestDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data", "nested")
	c := Config{DataDir: dir}
	if c.DatabasePath() != filepath.Join(dir, "propagation.db") {
		t.Errorf("DatabasePath = %s", c.DatabasePath())
	}
	if err := c.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("data dir not created: %v", err)
	}
	if err := c.EnsureDataDir(); err != nil {
		t.Fatalf("a second call must be harmless: %v", err)
	}
}

func TestAddonsPath(t *testing.T) {
	if got := (Config{DataDir: "/d"}).AddonsPath(); got != ProdAddonsFile {
		t.Errorf("unit default = %s", got)
	}
	if got := (Config{DataDir: "/d", Simulation: true}).AddonsPath(); got != filepath.Join("/d", "addons.json") {
		t.Errorf("simulation default = %s", got)
	}
	if got := (Config{DataDir: "/d", Simulation: true, AddonsFile: "/x.json"}).AddonsPath(); got != "/x.json" {
		t.Errorf("override = %s", got)
	}
}
