package statusui

import "testing"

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
