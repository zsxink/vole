package status

import (
	"context"
	"strings"
	"sync"
	"testing"

	"vole/internal/core/fan"
	core "vole/internal/core/status"
)

type fakeFan struct {
	mu           sync.Mutex
	needsInstall bool
	err          error
	calls        []fan.Mode
	block        chan struct{}
}

func (f *fakeFan) NeedsInstall() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.needsInstall
}

func (f *fakeFan) SetMode(_ context.Context, mode fan.Mode) error {
	f.mu.Lock()
	f.calls = append(f.calls, mode)
	err, block := f.err, f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	return err
}

func (f *fakeFan) Calls() []fan.Mode {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fan.Mode(nil), f.calls...)
}

func fanFrame(rpm int, manual bool, target float64) *core.Snapshot {
	s := fullFrame()
	s.Thermal = core.Thermal{FanRPM: rpm, FanCount: 1, FanMin: 2317, FanMax: 6550, FanTarget: target, FanManual: manual}
	return s
}

func TestFanCardPercentAndDerivedMode(t *testing.T) {
	h := newHarness(t)
	h.m.WithFan(&fakeFan{})
	h.m.OnActivate()
	h.push(step{snap: fanFrame(3275, false, 0)}, 1)
	h.want("转速 50%", "3275", "RPM", "自动", "降温", "强冷", "由系统自动调节")
	h.snapshot("fan-auto")

	// 读到手动且目标是最低转速 → 降温
	h.push(step{snap: fanFrame(2317, true, 2317)}, 1)
	h.want("转速 35%", "35% 起步，升温时加速")
	h.wantNot("由系统自动调节")
	h.snapshot("fan-cool")

	// 本地已选降温，即使目标到满速也保持降温（不误判成强冷）
	h.push(step{snap: fanFrame(6550, true, 6550)}, 1)
	h.want("35% 起步，升温时加速")
	h.wantNot("保持全速")

	// 回到自动
	h.push(step{snap: fanFrame(0, false, 0)}, 1)
	h.want("转速 0%", "由系统自动调节")
}

func TestFanCardDerivesMaxFromManualFrame(t *testing.T) {
	h := newHarness(t)
	h.m.WithFan(&fakeFan{})
	h.m.OnActivate()
	h.push(step{snap: fanFrame(6550, true, 6550)}, 1)
	h.want("转速 100%", "保持全速")
	h.wantNot("由系统自动调节")
	h.snapshot("fan-max")
}

func TestFanCardClickCoolApplies(t *testing.T) {
	ff := &fakeFan{}
	h := newHarness(t)
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("降温"); err != nil {
		t.Fatal(err)
	}
	h.settle(1)
	h.want("35% 起步，升温时加速")
	// 刚切换成功时 SMC 读数可能还滞后（仍是自动），不应把选中状态闪回自动。
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	h.want("35% 起步，升温时加速")
	h.wantNot("由系统自动调节")
	calls := ff.Calls()
	if len(calls) != 1 || calls[0] != fan.ModeCool {
		t.Fatalf("calls = %v, want [cool]", calls)
	}
}

func TestFanCardPendingShowsTargetMode(t *testing.T) {
	block := make(chan struct{})
	ff := &fakeFan{block: block}
	h := newHarness(t)
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("强冷"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.want("保持全速")
	close(block)
	h.settle(1)
	h.want("保持全速")
	if calls := ff.Calls(); len(calls) != 1 || calls[0] != fan.ModeMax {
		t.Fatalf("calls = %v, want [max]", calls)
	}
}

func TestFanCardConfirmInstall(t *testing.T) {
	ff := &fakeFan{needsInstall: true}
	h := newHarness(t)
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("降温"); err != nil {
		t.Fatal(err)
	}
	h.settle(1)
	rec.mu.Lock()
	confirms := append([]string(nil), rec.confirms...)
	rec.mu.Unlock()
	if len(confirms) != 1 || !strings.HasPrefix(confirms[0], "安装风扇助手？｜") {
		t.Fatalf("confirms = %v", confirms)
	}
	if calls := ff.Calls(); len(calls) != 1 || calls[0] != fan.ModeCool {
		t.Fatalf("calls = %v, want [cool]", calls)
	}
	h.want("35% 起步，升温时加速")
}

func TestFanCardCancelInstallKeepsMode(t *testing.T) {
	ff := &fakeFan{needsInstall: true}
	h := newHarness(t)
	rec.mu.Lock()
	rec.confirmOK = false
	rec.mu.Unlock()
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("强冷"); err != nil {
		t.Fatal(err)
	}
	h.settle(1)
	if calls := ff.Calls(); len(calls) != 0 {
		t.Fatalf("cancelled install should not call SetMode: %v", calls)
	}
	rec.mu.Lock()
	alerts := append([]string(nil), rec.alerts...)
	rec.mu.Unlock()
	if len(alerts) != 0 {
		t.Fatalf("cancelled install should not alert: %v", alerts)
	}
	h.want("由系统自动调节")
}

func TestFanCardErrorAlertRestoresMode(t *testing.T) {
	ff := &fakeFan{err: fan.ErrSMC}
	h := newHarness(t)
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("降温"); err != nil {
		t.Fatal(err)
	}
	h.settle(1)
	waitDone(t)
	rec.mu.Lock()
	alerts := append([]string(nil), rec.alerts...)
	rec.mu.Unlock()
	if len(alerts) != 1 || !strings.Contains(alerts[0], "无法切换风扇模式") || !strings.Contains(alerts[0], "写入风扇控制失败") {
		t.Fatalf("alerts = %v", alerts)
	}
	h.tt.Frame()
	h.want("由系统自动调节")
}

func TestFanCardAdminCancelIsSilent(t *testing.T) {
	ff := &fakeFan{needsInstall: true, err: fan.ErrCanceled}
	h := newHarness(t)
	h.m.WithFan(ff)
	h.m.OnActivate()
	h.push(step{snap: fanFrame(2317, false, 0)}, 1)
	if err := h.tt.Click("降温"); err != nil {
		t.Fatal(err)
	}
	h.settle(1)
	rec.mu.Lock()
	alerts := append([]string(nil), rec.alerts...)
	confirms := append([]string(nil), rec.confirms...)
	rec.mu.Unlock()
	if len(confirms) != 1 {
		t.Fatalf("should confirm install first: %v", confirms)
	}
	if len(alerts) != 0 {
		t.Fatalf("cancelled admin prompt should be silent: %v", alerts)
	}
	h.want("由系统自动调节")
}

func TestFanCardReadOnlyWithoutMaxRPM(t *testing.T) {
	h := newHarness(t)
	h.m.WithFan(&fakeFan{})
	h.m.OnActivate()
	s := fullFrame()
	s.Thermal = core.Thermal{FanRPM: 0, FanCount: 1}
	h.push(step{snap: s}, 1)
	h.want("0", "RPM", "由系统自动调节")
	h.wantNot("降温", "强冷", "转速 0%")
}
