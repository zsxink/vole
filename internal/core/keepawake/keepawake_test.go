// SPDX-License-Identifier: GPL-3.0-only

package keepawake

import (
	"testing"
	"time"
)

type fakeTimer struct {
	d    time.Duration
	fn   func()
	stop int
}

func newFake(now time.Time) (*Controller, *[]string, *[]bool, *[]fakeTimer, *time.Time, *int) {
	t := now
	var reasons []string
	var displays []bool
	var timers []fakeTimer
	changes := 0
	c := New(Options{
		Keep: func(display bool, reason string) func() {
			displays = append(displays, display)
			reasons = append(reasons, reason)
			return func() { reasons = append(reasons, "release") }
		},
		Now: func() time.Time { return t },
		AfterFunc: func(d time.Duration, fn func()) func() {
			timers = append(timers, fakeTimer{d: d, fn: fn})
			i := len(timers) - 1
			return func() { timers[i].stop++ }
		},
		OnChange: func() { changes++ },
	})
	return c, &reasons, &displays, &timers, &t, &changes
}

func TestStartIndefiniteAndStop(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	c, reasons, displays, timers, _, changes := newFake(now)
	c.Start(ModeDisplay, 0)
	st := c.State()
	if !st.Active || st.Mode != ModeDisplay || !st.Until.IsZero() {
		t.Fatalf("state = %+v", st)
	}
	if len(*displays) != 1 || !(*displays)[0] {
		t.Fatalf("display = %v", *displays)
	}
	if (*reasons)[0] != "Vole keep screen on" {
		t.Fatalf("reason = %q", (*reasons)[0])
	}
	if len(*timers) != 0 {
		t.Fatalf("持续模式不该建定时器：%d", len(*timers))
	}
	if c.Remaining() != 0 {
		t.Fatalf("remaining = %v", c.Remaining())
	}
	c.Stop()
	if c.State().Active {
		t.Fatal("Stop 后应 inactive")
	}
	if (*reasons)[len(*reasons)-1] != "release" {
		t.Fatalf("应 release：%v", *reasons)
	}
	if *changes != 2 {
		t.Fatalf("changes = %d", *changes)
	}
}

func TestStartTimedAndAutoStop(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	c, reasons, displays, timers, _, changes := newFake(now)
	c.Start(ModeTask, time.Hour)
	st := c.State()
	if !st.Active || st.Mode != ModeTask || !st.Until.Equal(now.Add(time.Hour)) {
		t.Fatalf("state = %+v", st)
	}
	if (*displays)[0] {
		t.Fatal("ModeTask 应传 display=false")
	}
	if len(*timers) != 1 || (*timers)[0].d != time.Hour {
		t.Fatalf("timers = %+v", *timers)
	}
	if c.Remaining() != time.Hour {
		t.Fatalf("remaining = %v", c.Remaining())
	}
	(*timers)[0].fn()
	if c.State().Active {
		t.Fatal("到点应停止")
	}
	if (*reasons)[len(*reasons)-1] != "release" {
		t.Fatalf("到点应 release：%v", *reasons)
	}
	if *changes != 2 {
		t.Fatalf("changes = %d", *changes)
	}
}

func TestRestartReleasesOld(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	c, reasons, _, timers, _, _ := newFake(now)
	c.Start(ModeDisplay, time.Hour)
	c.Start(ModeDisplay, 2*time.Hour)
	if (*timers)[0].stop != 1 {
		t.Fatalf("旧定时器应停掉：%d", (*timers)[0].stop)
	}
	// 第一次 start 的 release + 第二次 start 的新 keep
	releases := 0
	for _, r := range *reasons {
		if r == "release" {
			releases++
		}
	}
	if releases != 1 {
		t.Fatalf("旧 keep 应释放一次：%v", *reasons)
	}
	if !c.State().Until.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("until = %v", c.State().Until)
	}
	// 旧定时器回调在 Stop 之后不应再触发状态变化
	c.Stop()
	before := c.State()
	(*timers)[0].fn()
	if c.State() != before {
		t.Fatalf("旧定时器不该改变状态：%+v -> %+v", before, c.State())
	}
}

func TestStopTwiceIsNoop(t *testing.T) {
	now := time.Now()
	c, reasons, _, _, _, changes := newFake(now)
	c.Stop()
	if *changes != 0 || len(*reasons) != 0 {
		t.Fatalf("未激活 Stop 不应有副作用：%v %d", *reasons, *changes)
	}
	c.Start(ModeDisplay, 0)
	c.Stop()
	c.Stop()
	if *changes != 2 {
		t.Fatalf("重复 Stop 不应再触发 OnChange：%d", *changes)
	}
}
