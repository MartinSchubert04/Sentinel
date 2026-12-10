package home

import "testing"

func TestRangeForOnlyRoomsByClass(t *testing.T) {
	c := &config{}
	for _, txt := range []string{"temperature=0..40", "sensor.freezer=..-12"} {
		r, ok := parseRange(txt)
		if !ok {
			t.Fatalf("no parsea %q", txt)
		}
		c.ranges = append(c.ranges, r)
	}
	if c.rangeFor("sensor.living_temp", "temperature", true) == nil {
		t.Error("un sensor con área tiene que tener la regla de su tipo")
	}
	if c.rangeFor("sensor.gpu_temp", "temperature", false) != nil {
		t.Error("una temperatura sin área (GPU, disco) no usa la regla por tipo")
	}
	if c.rangeFor("sensor.freezer", "temperature", false) == nil {
		t.Error("la regla de una entidad vale aunque no tenga área")
	}
}
