package hw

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

func TestWrapOverlaysGPUAndFan(t *testing.T) {
	base := status.Snapshot{GPUs: []status.GPU{{Name: "Apple M5", Usage: -1}}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{GPUUsage: 55, FanRPM: 0, FanCount: 1}}))
	if got.GPUs[0].Usage != 55 {
		t.Fatalf("GPU Usage = %v", got.GPUs[0].Usage)
	}
	if got.Thermal.FanRPM != 0 || got.Thermal.FanCount != 1 {
		t.Fatalf("Fan = %+v", got.Thermal)
	}
}

func TestWrapKeepsValuesWhenUnavailable(t *testing.T) {
	base := status.Snapshot{
		GPUs:    []status.GPU{{Usage: -1}},
		Thermal: status.Thermal{FanRPM: 1200, FanCount: 1},
	}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{GPUUsage: -1}}))
	if got.GPUs[0].Usage != -1 || got.Thermal.FanRPM != 1200 {
		t.Fatalf("不可用读数改变了原值：%+v", got)
	}
}
