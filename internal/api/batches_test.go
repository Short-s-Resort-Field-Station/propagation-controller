package api

import (
	"testing"

	"propagation-controller/internal/auth"
)

func TestBatchRoles(t *testing.T) {
	for _, c := range []struct{ method, path, want string }{
		{"POST", "/api/v1/batches", auth.RoleOperator},
		{"PATCH", "/api/v1/batches/3", auth.RoleOperator},
		{"POST", "/api/v1/batches/3/log", auth.RoleOperator},
		{"DELETE", "/api/v1/batches/3", auth.RoleAdmin},
	} {
		if got := mutationRole(c.method, c.path); got != c.want {
			t.Errorf("%s %s needs %q, want %q", c.method, c.path, got, c.want)
		}
	}
}
