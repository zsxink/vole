package fan

import (
	"math"
	"testing"
	"time"
)

func TestFloorPercent(t *testing.T) {
	if got := FloorPercent(2317, 6550); got != 35 {
		t.Fatalf("FloorPercent = %d, want 35", got)
	}
	if got := FloorPercent(0, 6550); got != MinFloorPercent {
		t.Fatalf("FloorPercent(0) = %d, want %d", got, MinFloorPercent)
	}
	if got := FloorPercent(100, 0); got != 0 {
		t.Fatalf("FloorPercent max=0 = %d, want 0", got)
	}
}

func TestCoolPercent(t *testing.T) {
	for _, c := range []struct {
		temp  float64
		floor int
		want  int
	}{
		{40, 35, 35}, {50, 35, 35}, {67.5, 35, 68}, {85, 35, 100}, {95, 35, 100}, {50, 0, 0}, {85, 0, 100},
	} {
		if got := CoolPercent(c.temp, c.floor); got != c.want {
			t.Errorf("CoolPercent(%v, %d) = %d, want %d", c.temp, c.floor, got, c.want)
		}
	}
}

func TestCurveCoolAndMax(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	c := NewCurve(2317, 6550)
	if c.Floor() != 35 {
		t.Fatalf("floor = %d", c.Floor())
	}
	if got := c.Target(ModeCool, 40, now); math.Abs(got-2317) > 0.01 {
		t.Fatalf("40°C target = %v, want 2317", got)
	}
	c.Reset()
	if got := c.Target(ModeCool, 85, now); math.Abs(got-6550) > 0.01 {
		t.Fatalf("85°C target = %v, want 6550", got)
	}
	if got := c.Target(ModeMax, 40, now); math.Abs(got-6550) > 0.01 {
		t.Fatalf("max target = %v, want 6550", got)
	}
	if got := c.Target(ModeAuto, 85, now); got != 0 {
		t.Fatalf("auto target = %v, want 0", got)
	}
}

func TestCurveUnavailableTempFallsBackToFloor(t *testing.T) {
	c := NewCurve(2317, 6550)
	now := time.Now()
	if got := c.Target(ModeCool, 0, now); math.Abs(got-2317) > 0.01 {
		t.Fatalf("temp unavailable target = %v, want 2317", got)
	}
	if got := c.Target(ModeCool, math.NaN(), now); math.Abs(got-2317) > 0.01 {
		t.Fatalf("NaN temp target = %v, want 2317", got)
	}
}

func TestCurveDropIsRateLimited(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	c := NewCurve(2317, 6550)
	if got := c.Target(ModeCool, 85, now); math.Abs(got-6550) > 0.01 {
		t.Fatalf("85°C target = %v", got)
	}
	// 一秒后温度掉到 50：平滑后约 78.65°C（约 88%），但每秒最多降 5 个百分点 → 95%。
	got := c.Target(ModeCool, 50, now.Add(time.Second))
	want := 6550 * 0.95
	if math.Abs(got-want) > 1 {
		t.Fatalf("一秒后 target = %v, want ~%v", got, want)
	}
}

func TestCurveClampsToFanRange(t *testing.T) {
	c := NewCurve(3000, 6000)
	now := time.Now()
	if got := c.Target(ModeCool, 40, now); got != 3000 {
		t.Fatalf("floor target = %v, want 3000", got)
	}
	if got := c.Target(ModeCool, 95, now); got != 6000 {
		t.Fatalf("full target = %v, want 6000", got)
	}
}
