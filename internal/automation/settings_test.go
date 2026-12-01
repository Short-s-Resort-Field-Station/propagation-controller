package automation

import "testing"

func TestMergeSetting(t *testing.T) {
	stored := `{"enabled":true,"watering_window":{"start":"07:45","end":"11:00"}}`
	cases := []struct {
		name, stored, raw string
		want              Setting
		wasEnabled        bool
		wantErr           bool
	}{
		{"first value", "", `{"enabled":true}`, Setting{Enabled: true}, false, false},
		{"toggle keeps the window", stored, `{"enabled":false}`,
			Setting{Enabled: false, WateringWindow: &WateringWindow{"07:45", "11:00"}}, true, false},
		{"new window replaces", stored, `{"enabled":true,"watering_window":{"start":"06:00","end":"09:30"}}`,
			Setting{Enabled: true, WateringWindow: &WateringWindow{"06:00", "09:30"}}, true, false},
		{"empty window clears", stored, `{"enabled":true,"watering_window":{"start":"","end":""}}`,
			Setting{Enabled: true}, true, false},
		{"window past midnight", "", `{"enabled":true,"watering_window":{"start":"22:00","end":"02:00"}}`,
			Setting{Enabled: true, WateringWindow: &WateringWindow{"22:00", "02:00"}}, false, false},
		{"bad time", stored, `{"enabled":true,"watering_window":{"start":"7am","end":"11:00"}}`, Setting{}, false, true},
		{"equal ends", stored, `{"enabled":true,"watering_window":{"start":"09:00","end":"09:00"}}`, Setting{}, false, true},
		{"not an object", stored, `"on"`, Setting{}, false, true},
		{"unreadable stored value counts as off", `{"enabled":`, `{"enabled":true}`, Setting{Enabled: true}, false, false},
	}
	for _, c := range cases {
		got, was, err := MergeSetting(c.stored, []byte(c.raw))
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, want error %v", c.name, err, c.wantErr)
			continue
		}
		if c.wantErr {
			continue
		}
		if was != c.wasEnabled || got.Enabled != c.want.Enabled ||
			(got.WateringWindow == nil) != (c.want.WateringWindow == nil) ||
			(got.WateringWindow != nil && *got.WateringWindow != *c.want.WateringWindow) {
			t.Errorf("%s: got %+v (window %v), was %v; want %+v (window %v), was %v",
				c.name, got, got.WateringWindow, was, c.want, c.want.WateringWindow, c.wasEnabled)
		}
	}
}

func TestDecodeSettingKeepsTheSwitchReadable(t *testing.T) {
	if v, ok := decodeSetting(`{"enabled":true,"watering_window":{"start":"07:45","end":"11:00"}}`); !ok || !v.Enabled || v.WateringWindow == nil {
		t.Fatalf("well-formed value: %+v %v", v, ok)
	}
	// A malformed window must not switch automation off: the switch has
	// always been read on its own.
	if v, ok := decodeSetting(`{"enabled":true,"watering_window":"mornings"}`); ok || !v.Enabled || v.WateringWindow != nil {
		t.Fatalf("bad window: %+v %v; want enabled, no window, not readable", v, ok)
	}
	if v, _ := decodeSetting(`not json`); v.Enabled {
		t.Fatal("unreadable value must read as off")
	}
}

func TestMaintenanceSetting(t *testing.T) {
	if v, err := ParseMaintenance([]byte(`{"active":true}`)); err != nil || !v.Active {
		t.Fatalf("on: %+v %v", v, err)
	}
	if _, err := ParseMaintenance([]byte(`{"active":"yes"}`)); err == nil {
		t.Fatal("a string should be refused")
	}
	if !WasMaintenance(`{"active":true}`) || WasMaintenance(`{"active":false}`) || WasMaintenance(`garbage`) || WasMaintenance("") {
		t.Fatal("WasMaintenance")
	}
}
