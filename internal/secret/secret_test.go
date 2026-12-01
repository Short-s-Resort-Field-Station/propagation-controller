package secret

import (
	"strings"
	"testing"
)

func TestNewAndHash(t *testing.T) {
	a, err := New("pv_", 24)
	if err != nil || !strings.HasPrefix(a, "pv_") || len(a) != 3+48 {
		t.Fatalf("New = %q, %v", a, err)
	}
	if b, _ := New("pv_", 24); a == b {
		t.Fatal("two secrets should differ")
	}
	if Hash("x") != Hash("x") || Hash("x") == Hash("y") || len(Hash("x")) != 64 {
		t.Fatal("Hash must be a stable 64-hex-digit SHA-256")
	}
	if Hash("abc") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("Hash is not SHA-256")
	}
}
