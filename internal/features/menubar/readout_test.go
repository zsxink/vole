package menubar

import (
	"context"
	"image/png"
	"reflect"
	"sync"
	"testing"
	"time"

	"vole/internal/core/netrate"
	"vole/internal/core/settings"
	"vole/internal/core/status/cpumem"
	"vole/internal/core/status/thermal"
	"vole/internal/task"
)

func TestBlocksFor(t *testing.T) {
	items := []string{settings.MenuBarMem, settings.MenuBarCPUUsage, settings.MenuBarNetBoth, settings.MenuBarCPUTemp}
	got := blocksFor(items, readoutReading{NetDown: 300e3, NetUp: 1.2e6, NetOK: true, CPUPercent: 12, CPUTemp: 37, MemPercent: 63})
	want := []block{
		{Top: "↑ 1.2 M/s", Bottom: "↓ 300.0 K/s", BottomValue: true, AlignLeft: true, StableTop: "↑ 888.8 M/s", StableBottom: "↓ 888.8 M/s"},
		{Top: "12%", Bottom: "CPU", BigTop: true, StableTop: "100%", StableBottom: "CPU"},
		{Top: "37°C", Bottom: "SEN", BigTop: true, StableTop: "125°C", StableBottom: "SEN"},
		{Top: "63%", Bottom: "MEM", BigTop: true, StableTop: "100%", StableBottom: "MEM"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocksFor=\n%+v\nwant\n%+v", got, want)
	}
}

func TestBlocksForNetBothAndUnavailable(t *testing.T) {
	// 网速只有双向：旧设置里的仅上行/仅下行也归一成双向。
	for _, items := range [][]string{{settings.MenuBarNetBoth}, {"net-down"}, {"net-up"}} {
		got := blocksFor(items, readoutReading{NetDown: 300e3, NetUp: 1.2e6, NetOK: true})
		if len(got) != 1 || got[0].Top != "↑ 1.2 M/s" || got[0].Bottom != "↓ 300.0 K/s" || !got[0].BottomValue {
			t.Fatalf("items=%v got=%+v", items, got)
		}
	}
	if got := blocksFor([]string{settings.MenuBarNetBoth, settings.MenuBarCPUUsage, settings.MenuBarCPUTemp, settings.MenuBarMem}, readoutReading{CPUPercent: -1, MemPercent: -1}); got != nil {
		t.Fatalf("all unavailable should be nil: %+v", got)
	}
	if got := blocksFor(nil, readoutReading{CPUPercent: 1, MemPercent: 1}); got != nil {
		t.Fatalf("no items should be nil: %+v", got)
	}
}

func TestFormatValues(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0 B/s", 999: "999 B/s", 1500: "1.5 K/s", 1.2e6: "1.2 M/s", 2.5e9: "2.5 G/s", 999.96e3: "1.0 M/s",
	} {
		if got := formatRate(v); got != want {
			t.Errorf("formatRate(%v)=%q, want %q", v, got, want)
		}
	}
	if formatPercent(12) != "12%" || formatTemp(37) != "37°C" {
		t.Fatalf("percent/temp: %q %q", formatPercent(12), formatTemp(37))
	}
}

type fakeNet struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeNet) Sample(context.Context) (netrate.Rate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return netrate.Rate{Down: 300e3, Up: 1.2e6, Valid: f.calls > 1}, nil
}

type fakeCPU struct{}

func (fakeCPU) Read() cpumem.Reading { return cpumem.Reading{CPUPercent: 12, MemPercent: 63} }

type mainQueue struct {
	mu sync.Mutex
	ch chan func()
}

func newMainQueue() *mainQueue      { return &mainQueue{ch: make(chan func(), 64)} }
func (q *mainQueue) post(fn func()) { q.ch <- fn }
func (q *mainQueue) drain(t *testing.T, until func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		q.mu.Lock()
		ok := until()
		q.mu.Unlock()
		if ok {
			return
		}
		select {
		case fn := <-q.ch:
			fn()
		case <-deadline:
			t.Fatal("等待读数更新超时")
		}
	}
}

func TestReadoutSetItemsAndDedup(t *testing.T) {
	if _, err := systemFaces(); err != nil {
		t.Skip("no system font")
	}
	q := newMainQueue()
	runner := task.NewRunner(q.post)
	defer runner.Close()

	var mu sync.Mutex
	var got [][]byte
	set := func(png []byte) error {
		mu.Lock()
		got = append(got, append([]byte(nil), png...))
		mu.Unlock()
		return nil
	}
	deps := readoutDeps{
		newSampler:  func() netSampler { return &fakeNet{} },
		newCPUMem:   func() cpuMemReader { return fakeCPU{} },
		readThermal: func() thermal.Reading { return thermal.Reading{CPU: 37} },
		interval:    10 * time.Millisecond,
	}
	r := newReadout(set, deps)
	r.Init(runner)

	// 空列表：清空图片，不启动 stream
	r.SetItems(nil)
	if len(got) != 1 || got[0] != nil {
		t.Fatalf("empty SetItems should clear icon: %v", got)
	}

	// 温度 + CPU + 内存：首帧渲染，之后文本不变不重复设置
	r.SetItems([]string{settings.MenuBarCPUUsage, settings.MenuBarCPUTemp, settings.MenuBarMem})
	q.drain(t, func() bool { return len(got) >= 2 })
	first := got[1]
	if len(first) == 0 {
		t.Fatal("应渲染非空 PNG")
	}
	img, err := png.Decode(bytesReader(first))
	if err != nil || img.Bounds().Dy() != statusHeight {
		t.Fatalf("PNG 解码失败或高度不对：%v %v", img, err)
	}
	// 让 stream 再跑几轮：相同排版不应重复调用
	time.Sleep(50 * time.Millisecond)
	for {
		select {
		case fn := <-q.ch:
			fn()
		case <-time.After(20 * time.Millisecond):
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n != 2 {
				t.Fatalf("相同排版不应重复设置图标：calls=%d", n)
			}
			goto done
		}
	}
done:
	// 关闭：清空
	r.SetItems(nil)
	if len(got) != 3 || got[2] != nil {
		t.Fatalf("清空应调用 setIcon(nil): %v", got)
	}
}

type byteReader struct {
	b []byte
	i int
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, errEOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

var errEOF = &eofErr{}

type eofErr struct{}

func (*eofErr) Error() string          { return "EOF" }
func bytesReader(b []byte) *byteReader { return &byteReader{b: b} }
