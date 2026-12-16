package btbattery

import (
	"context"
	"testing"
	"time"

	core "vole/internal/core/status"
)

func TestMergeBattery(t *testing.T) {
	devs := []core.BluetoothDevice{
		{Name: "Xiaoxin Mouse 5.0", Connected: true},
		{Name: "Keyboard", Connected: true, Battery: "80%"},
		{Name: "Phone", Connected: false},
		{Name: "Headset", Connected: true},
		{Name: "", Connected: true},
	}
	got := mergeBattery(devs, map[string]int{
		"Xiaoxin Mouse 5.0": 94,
		"Keyboard":          10,
		"Phone":             50,
		"Headset":           150,
	})
	want := []core.BluetoothDevice{
		{Name: "Xiaoxin Mouse 5.0", Connected: true, Battery: "94%"},
		{Name: "Keyboard", Connected: true, Battery: "80%"}, // Mole 已有电量不覆盖
		{Name: "Phone", Connected: false},                   // 未连接不补
		{Name: "Headset", Connected: true, Battery: "100%"},
		{Name: "", Connected: true}, // 没名字不补
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("dev[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if devs[0].Battery != "" {
		t.Fatalf("不应修改传入切片：%+v", devs)
	}
}

func TestMergeBatteryCaseInsensitive(t *testing.T) {
	got := mergeBattery([]core.BluetoothDevice{{Name: "xiaoxin mouse 5.0", Connected: true}}, map[string]int{"Xiaoxin Mouse 5.0": 77})
	if len(got) != 1 || got[0].Battery != "77%" {
		t.Fatalf("got %+v", got)
	}
}

type loopSource struct{ snap core.Snapshot }

func (f loopSource) Watch(ctx context.Context, _ time.Duration, emit func(core.Snapshot)) error {
	emit(f.snap)
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			emit(f.snap)
		}
	}
}

func TestWrapFillsMissingBatteryWithoutBlockingFrames(t *testing.T) {
	base := core.Snapshot{Bluetooth: []core.BluetoothDevice{
		{Name: "Mouse", Connected: true},
		{Name: "Keyboard", Connected: true, Battery: "80%"},
	}}
	src := wrapWith(loopSource{base}, func(context.Context) map[string]int {
		return map[string]int{"Mouse": 94, "Keyboard": 10}
	}, time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan core.Snapshot, 32)
	go func() {
		_ = src.Watch(ctx, time.Second, func(s core.Snapshot) {
			select {
			case got <- s:
			default:
			}
		})
	}()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case s := <-got:
			if len(s.Bluetooth) != 2 {
				t.Fatalf("Bluetooth = %+v", s.Bluetooth)
			}
			if s.Bluetooth[0].Battery == "94%" && s.Bluetooth[1].Battery == "80%" {
				return
			}
		case <-deadline:
			t.Fatal("没有收到补上蓝牙电量的帧")
		}
	}
}

func TestWrapDoesNotBlockFramesOnSlowReader(t *testing.T) {
	base := core.Snapshot{Bluetooth: []core.BluetoothDevice{{Name: "Mouse", Connected: true}}}
	slow := func(ctx context.Context) map[string]int {
		<-ctx.Done()
		return nil
	}
	src := wrapWith(immediateSource{base}, slow, time.Hour)
	start := time.Now()
	got := collectOne(t, src)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("采集被蓝牙读取阻塞：%v", elapsed)
	}
	if len(got.Bluetooth) != 1 || got.Bluetooth[0].Battery != "" {
		t.Fatalf("Bluetooth = %+v", got.Bluetooth)
	}
}

type immediateSource struct{ snap core.Snapshot }

func (f immediateSource) Watch(ctx context.Context, _ time.Duration, emit func(core.Snapshot)) error {
	emit(f.snap)
	return ctx.Err()
}

func collectOne(t *testing.T, src core.Source) core.Snapshot {
	t.Helper()
	var got []core.Snapshot
	_ = src.Watch(context.Background(), time.Second, func(s core.Snapshot) { got = append(got, s) })
	if len(got) != 1 {
		t.Fatalf("收到 %d 帧，want 1", len(got))
	}
	return got[0]
}
