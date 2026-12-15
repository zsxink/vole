package thermal

import (
	"context"
	"testing"
	"time"

	"vole/internal/core/status"
)

type fakeSource struct{ snap status.Snapshot }

func (f fakeSource) Watch(ctx context.Context, _ time.Duration, emit func(status.Snapshot)) error {
	emit(f.snap)
	return ctx.Err()
}

type fakeReader struct{ r Reading }

func (f fakeReader) Read() Reading { return f.r }

func collectOne(t *testing.T, src status.Source) status.Snapshot {
	t.Helper()
	var got []status.Snapshot
	err := src.Watch(context.Background(), time.Second, func(s status.Snapshot) { got = append(got, s) })
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("收到 %d 帧，want 1", len(got))
	}
	return got[0]
}

func TestWrapOverlaysTemperatures(t *testing.T) {
	base := status.Snapshot{Thermal: status.Thermal{BatteryTemp: 27}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{CPU: 45, Disk: 32, Battery: 26}}))
	if got.Thermal.CPUTemp != 45 || got.Thermal.DiskTemp != 32 {
		t.Fatalf("Thermal = %+v", got.Thermal)
	}
	if got.Thermal.BatteryTemp != 27 {
		t.Fatalf("Mole 的电池温度被覆盖：%+v", got.Thermal)
	}
}

func TestWrapFillsBatteryOnlyWhenMissing(t *testing.T) {
	got := collectOne(t, wrapWith(fakeSource{status.Snapshot{}}, fakeReader{Reading{CPU: 45, Battery: 26}}))
	if got.Thermal.BatteryTemp != 26 {
		t.Fatalf("BatteryTemp = %v, want 26", got.Thermal.BatteryTemp)
	}
}

func TestWrapKeepsValuesWhenUnavailable(t *testing.T) {
	base := status.Snapshot{Thermal: status.Thermal{BatteryTemp: 27}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{}))
	if got.Thermal.CPUTemp != 0 || got.Thermal.DiskTemp != 0 || got.Thermal.BatteryTemp != 27 {
		t.Fatalf("Thermal = %+v", got.Thermal)
	}
}
