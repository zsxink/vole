// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	core "vole/internal/core/optimize"
	"vole/internal/task"
)

// fakeBackend 是假的优化数据源：检查返回固定结果，执行只记录清单、按 gate 卡住，绝不碰本机。
type fakeBackend struct {
	mu        sync.Mutex
	checks    []core.Check
	checkErr  error
	checkGate chan struct{}
	runGate   chan struct{}
	runs      [][]core.Check
	runReport *core.Report
	logDir    string

	repairGate   chan struct{}
	repairResult map[string]core.RepairOutcome
	repairCalls  []string
}

func (f *fakeBackend) Check(ctx context.Context, progress func(string, bool)) ([]core.Check, error) {
	progress("cache_refresh", false)
	if f.checkGate != nil {
		select {
		case <-f.checkGate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	progress("cache_refresh", true)
	return f.checks, f.checkErr
}

func (f *fakeBackend) Run(ctx context.Context, checks []core.Check, progress func(int, int, core.Outcome)) *core.Report {
	f.mu.Lock()
	f.runs = append(f.runs, checks)
	f.mu.Unlock()
	if f.runGate != nil {
		select {
		case <-f.runGate:
		case <-ctx.Done():
			return &core.Report{Canceled: true}
		}
	}
	if f.runReport != nil {
		return f.runReport
	}
	rep := &core.Report{}
	for i, c := range checks {
		o := core.Outcome{Check: c, Status: core.StatusApplied, Freed: c.Size}
		rep.Outcomes = append(rep.Outcomes, o)
		rep.Freed += o.Freed
		progress(i+1, len(checks), o)
	}
	return rep
}

func (f *fakeBackend) LogDir() string { return f.logDir }

func (f *fakeBackend) RestartRepair(ctx context.Context, id string) core.RepairOutcome {
	f.mu.Lock()
	f.repairCalls = append(f.repairCalls, id)
	f.mu.Unlock()
	if f.repairGate != nil {
		select {
		case <-f.repairGate:
		case <-ctx.Done():
			return core.RepairOutcome{Status: core.RepairFailed}
		}
	}
	if o, ok := f.repairResult[id]; ok {
		return o
	}
	return core.RepairOutcome{Status: core.RepairRefreshed}
}

func (f *fakeBackend) repairCallIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.repairCalls...)
}

func chk(id string, status core.Status, size int64, note string) core.Check {
	task, ok := core.TaskByID(id)
	if !ok {
		panic("unknown task " + id)
	}
	return core.Check{Task: task, Status: status, Size: size, Note: note}
}

type harness struct {
	t      *testing.T
	m      *Module
	be     *fakeBackend
	main   chan func()
	opened []string
}

type host struct{ r *task.Runner }

func (h host) Tasks() *task.Runner { return h.r }

func newHarness(t *testing.T, be Backend) *harness {
	t.Helper()
	h := &harness{t: t, main: make(chan func(), 256)}
	if fb, ok := be.(*fakeBackend); ok {
		h.be = fb
	}
	h.m = New(be)
	h.m.openPath = func(p string) { h.opened = append(h.opened, p) }
	r := task.NewRunner(func(fn func()) { h.main <- fn })
	t.Cleanup(r.Close)
	h.m.Init(host{r})
	h.m.OnActivate()
	return h
}

// drain 处理主线程队列，直到 wait 时间内没有新回调。
func (h *harness) drain(wait time.Duration) {
	for {
		select {
		case fn := <-h.main:
			fn()
		case <-time.After(wait):
			return
		}
	}
}

func selIDs(cs []core.Check) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Task.ID)
	}
	return strings.Join(out, ",")
}

func planIDs(cs []core.Check) string { return selIDs(cs) }

func TestCheckFlowAndSelection(t *testing.T) {
	be := &fakeBackend{
		checks: []core.Check{
			chk("cache_refresh", core.StatusReady, 1024, "刷新缓存"),
			chk("saved_state_cleanup", core.StatusReady, 2048, "旧状态"),
			chk("network_optimization", core.StatusReady, 0, "DNS"),
			chk("sqlite_vacuum", core.StatusUnchanged, 0, "已最优"),
			chk("disk_verify", core.StatusReady, 0, "校验"),
			chk("login_items_audit", core.StatusAttention, 0, "1 个失效"),
		},
		checkGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(30 * time.Millisecond)
	if h.m.phase != phaseChecking || len(h.m.running) != 1 || h.m.running[0] != "cache_refresh" {
		t.Fatalf("phase=%v running=%v", h.m.phase, h.m.running)
	}
	close(be.checkGate)
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseResults {
		t.Fatalf("phase = %v", h.m.phase)
	}
	if ids := selIDs(h.m.selected()); ids != "cache_refresh" {
		t.Fatalf("默认勾选 = %s", ids)
	}
	h.m.selectAll()
	if ids := selIDs(h.m.selected()); ids != "cache_refresh,saved_state_cleanup,network_optimization,disk_verify" {
		t.Fatalf("全选 = %s", ids)
	}
	h.m.clearAll()
	if len(h.m.selected()) != 0 {
		t.Fatal("清空后应为 0")
	}
	h.m.recommend()
	if ids := selIDs(h.m.selected()); ids != "cache_refresh" {
		t.Fatalf("推荐 = %s", ids)
	}
	h.m.toggle("saved_state_cleanup")
	if ids := selIDs(h.m.selected()); ids != "cache_refresh,saved_state_cleanup" {
		t.Fatalf("toggle = %s", ids)
	}
	if !h.m.FullPage() {
		t.Fatal("结果页应整页")
	}
	h.m.closeResults()
	if h.m.phase != phaseHome || h.m.checks != nil {
		t.Fatalf("关闭后应回首屏：%v", h.m.phase)
	}
}

func TestPlanOrderAndRun(t *testing.T) {
	be := &fakeBackend{
		checks: []core.Check{
			chk("cache_refresh", core.StatusReady, 1024, ""),
			chk("network_optimization", core.StatusReady, 0, ""),
			chk("disk_verify", core.StatusReady, 0, ""),
		},
		runGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.selectAll()
	h.m.confirm = true
	h.m.startRun()
	h.drain(30 * time.Millisecond)
	if h.m.phase != phaseRunning || h.m.confirm {
		t.Fatalf("phase=%v confirm=%v", h.m.phase, h.m.confirm)
	}
	if got := planIDs(h.m.plan); got != "cache_refresh,disk_verify,network_optimization" {
		t.Fatalf("plan = %s", got)
	}
	close(be.runGate)
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseDone || h.m.report == nil || h.m.report.Freed != 1024 {
		t.Fatalf("phase=%v report=%+v", h.m.phase, h.m.report)
	}
	h.m.finish()
	if h.m.phase != phaseHome || h.m.report != nil || h.m.plan != nil {
		t.Fatalf("finish 后 = %+v", h.m)
	}
}

func TestCheckCancelAndError(t *testing.T) {
	be := &fakeBackend{checkGate: make(chan struct{})}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(30 * time.Millisecond)
	h.m.cancelCheck()
	h.drain(50 * time.Millisecond)
	if h.m.phase != phaseHome || h.m.running != nil || h.m.scanErr != nil {
		t.Fatalf("取消检查后 = %v %v %v", h.m.phase, h.m.running, h.m.scanErr)
	}
	be2 := &fakeBackend{checkErr: errors.New("boom")}
	h2 := newHarness(t, be2)
	h2.m.startCheck()
	h2.drain(100 * time.Millisecond)
	if h2.m.phase != phaseHome || h2.m.scanErr == nil {
		t.Fatalf("检查失败后 = %v %v", h2.m.phase, h2.m.scanErr)
	}
}

func TestRestartRepairFlow(t *testing.T) {
	be := &fakeBackend{
		checks:       []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate:   make(chan struct{}),
		repairResult: map[string]core.RepairOutcome{"spotlight": {Status: core.RepairFailed}},
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.restartRepair("input_method")
	h.drain(30 * time.Millisecond)
	if !h.m.repairBusy["input_method"] {
		t.Fatal("重启中应 busy")
	}
	h.m.restartRepair("input_method")
	if ids := be.repairCallIDs(); len(ids) != 1 || ids[0] != "input_method" {
		t.Fatalf("busy 时重复点击应忽略：%v", ids)
	}
	close(be.repairGate)
	h.drain(100 * time.Millisecond)
	if h.m.repairBusy["input_method"] || h.m.repairs["input_method"].Status != core.RepairRefreshed {
		t.Fatalf("完成后状态 = busy:%v repairs:%+v", h.m.repairBusy, h.m.repairs)
	}
	h.m.restartRepair("spotlight")
	h.drain(100 * time.Millisecond)
	if h.m.repairs["spotlight"].Status != core.RepairFailed {
		t.Fatalf("spotlight 失败 = %+v", h.m.repairs)
	}
}

func TestRestartRepairReset(t *testing.T) {
	// finish 取消在途任务并清空
	be := &fakeBackend{
		checks:     []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.restartRepair("input_method")
	h.drain(30 * time.Millisecond)
	h.m.finish()
	close(be.repairGate)
	h.drain(100 * time.Millisecond)
	if len(h.m.repairs) != 0 || len(h.m.repairBusy) != 0 {
		t.Fatalf("finish 后未清空：%+v %+v", h.m.repairs, h.m.repairBusy)
	}

	// closeResults 清空
	be2 := &fakeBackend{
		checks:     []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate: make(chan struct{}),
	}
	h2 := newHarness(t, be2)
	h2.m.startCheck()
	h2.drain(100 * time.Millisecond)
	h2.m.restartRepair("notifications")
	h2.drain(30 * time.Millisecond)
	h2.m.closeResults()
	close(be2.repairGate)
	h2.drain(100 * time.Millisecond)
	if len(h2.m.repairs) != 0 || len(h2.m.repairBusy) != 0 {
		t.Fatalf("closeResults 后未清空：%+v %+v", h2.m.repairs, h2.m.repairBusy)
	}

	// 重新检查完成时清空
	be3 := &fakeBackend{checks: []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")}}
	h3 := newHarness(t, be3)
	h3.m.startCheck()
	h3.drain(100 * time.Millisecond)
	h3.m.restartRepair("universal_clipboard")
	h3.drain(100 * time.Millisecond)
	if h3.m.repairs["universal_clipboard"].Status != core.RepairRefreshed {
		t.Fatalf("应先成功：%+v", h3.m.repairs)
	}
	h3.m.startCheck()
	h3.drain(100 * time.Millisecond)
	if len(h3.m.repairs) != 0 || len(h3.m.repairBusy) != 0 {
		t.Fatalf("重新检查后未清空：%+v %+v", h3.m.repairs, h3.m.repairBusy)
	}
}

func TestRunCancel(t *testing.T) {
	be := &fakeBackend{checks: []core.Check{chk("cache_refresh", core.StatusReady, 1024, "")}, runGate: make(chan struct{})}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.recommend()
	h.m.confirm = true
	h.m.startRun()
	h.drain(30 * time.Millisecond)
	h.m.cancelRun()
	if !h.m.cancelling {
		t.Fatal("cancelling 应为 true")
	}
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseDone || h.m.report == nil || !h.m.report.Canceled {
		t.Fatalf("phase=%v report=%+v", h.m.phase, h.m.report)
	}
}
