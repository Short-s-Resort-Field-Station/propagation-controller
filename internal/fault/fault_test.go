package fault

import (
	"errors"
	"fmt"
	"testing"
)

func TestRefuse(t *testing.T) {
	missing := NewKind(NotFound, "unknown zone")
	err := Refuse(missing, "unknown zone %q", "zone_9")
	if err.Error() != `unknown zone "zone_9"` || !errors.Is(err, missing) || ClassOf(err) != NotFound {
		t.Fatalf("refusal: %v, is %v, class %v", err, errors.Is(err, missing), ClassOf(err))
	}
	wrapped := fmt.Errorf("enqueue: %w", err)
	if ClassOf(wrapped) != NotFound || !errors.Is(wrapped, missing) {
		t.Fatal("class must survive wrapping")
	}
	if ClassOf(errors.New("disk I/O error")) != 0 || ClassOf(nil) != 0 {
		t.Fatal("a plain error is not a refusal")
	}
}
