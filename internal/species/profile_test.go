package species

import "testing"

func TestValidateProfileSettings(t *testing.T) {
	for _, ok := range []string{`{}`, `{"ec":{"min":500,"max":1500}}`, `{"moisture":{"trigger_below":25,"recovered_above":40}}`} {
		if err := ValidateProfileSettings([]byte(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{``, `{`, `{"ec":{"min":1500,"max":500}}`, `{"temp":{"min":80,"max":80}}`,
		`{"moisture":{"trigger_below":40,"recovered_above":25}}`} {
		if err := ValidateProfileSettings([]byte(bad)); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
