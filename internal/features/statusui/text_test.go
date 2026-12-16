package statusui

import "testing"

func TestFanTexts(t *testing.T) {
	for _, c := range []struct {
		rpm int
		max float64
		pct int
		tag string
	}{
		{0, 6550, 0, "转速 0%"},
		{3275, 6550, 50, "转速 50%"},
		{7000, 6550, 100, "转速 100%"},
		{0, 0, 0, ""},
	} {
		if got := FanPercent(c.rpm, c.max); got != c.pct {
			t.Errorf("FanPercent(%d, %v) = %d, want %d", c.rpm, c.max, got, c.pct)
		}
		if got := FanSpeedTag(c.rpm, c.max); got != c.tag {
			t.Errorf("FanSpeedTag(%d, %v) = %q, want %q", c.rpm, c.max, got, c.tag)
		}
	}
	if got := FanFloor(2317, 6550); got != 35 {
		t.Errorf("FanFloor = %d, want 35", got)
	}
}

func TestPowerText(t *testing.T) {
	for _, c := range []struct {
		w    float64
		want string
	}{{11.368, "功耗 11.4 W"}, {7.0, "功耗 7.0 W"}, {0, ""}, {-1, ""}} {
		if got := PowerText(c.w); got != c.want {
			t.Fatalf("%v：%q 应为 %q", c.w, got, c.want)
		}
	}
}
