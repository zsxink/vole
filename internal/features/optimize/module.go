// SPDX-License-Identifier: GPL-3.0-only

// Package optimize 是「优化」tab：首屏 → 只读检查中 → 结果清单（整页、逐项勾选）→ 确认 → 优化中 → 完成。
// 状态只在主线程读写；执行只发生在用户在确认框里确认之后，且只针对勾选的项。
package optimize

import (
	"context"

	"github.com/egoist/mygo"

	core "vole/internal/core/optimize"
	"vole/internal/i18n"
	"vole/internal/kit"
	"vole/internal/module"
	"vole/internal/task"
)

// Backend 是优化任务的数据源。界面测试用假的，绝不在本机执行。
type Backend interface {
	// Check 只读检查全部任务；progress 会从多个 goroutine 调用。
	Check(ctx context.Context, progress func(taskID string, done bool)) ([]core.Check, error)
	// Run 按清单执行；ctx 取消后当前这一项做完就停。
	Run(ctx context.Context, checks []core.Check, progress func(done, total int, o core.Outcome)) *core.Report
	LogDir() string
	// RestartRepair 重启用户级服务；只影响当前用户，不需要管理员权限。
	RestartRepair(ctx context.Context, id string) core.RepairOutcome
}

// NewBackend 是本机的真实数据源（core/optimize）。
func NewBackend() Backend {
	env, err := core.DefaultEnv()
	if err != nil {
		return errBackend{err}
	}
	return coreBackend{env}
}

type coreBackend struct{ env *core.Env }

func (b coreBackend) Check(ctx context.Context, progress func(string, bool)) ([]core.Check, error) {
	return core.CheckAll(ctx, b.env, core.CheckOptions{Progress: progress})
}

func (b coreBackend) Run(ctx context.Context, checks []core.Check, progress func(int, int, core.Outcome)) *core.Report {
	return core.Run(ctx, b.env, checks, core.RunOptions{Progress: progress})
}

func (b coreBackend) LogDir() string { return b.env.LogDir }

func (b coreBackend) RestartRepair(ctx context.Context, id string) core.RepairOutcome {
	return core.RestartRepair(ctx, b.env, id)
}

type errBackend struct{ err error }

func (b errBackend) Check(context.Context, func(string, bool)) ([]core.Check, error) {
	return nil, b.err
}
func (b errBackend) Run(context.Context, []core.Check, func(int, int, core.Outcome)) *core.Report {
	return &core.Report{}
}
func (b errBackend) LogDir() string { return "" }
func (b errBackend) RestartRepair(context.Context, string) core.RepairOutcome {
	return core.RepairOutcome{Status: core.RepairFailed}
}

type phase int

const (
	phaseHome phase = iota
	phaseChecking
	phaseResults
	phaseRunning
	phaseDone
)

// Module 是优化模块。
type Module struct {
	be    Backend
	theme kit.Theme
	tasks *task.Runner

	phase   phase
	running []string // 检查中：正在检查的任务
	scanErr error

	checks   []core.Check
	sel      map[string]bool // 任务 ID → 是否勾选
	expanded map[string]bool // 任务 ID → 是否展开
	confirm  bool            // 确认框是否打开

	repairs    map[string]core.RepairOutcome // 修复项 ID → 最近一次结果
	repairBusy map[string]bool               // 修复项 ID → 是否正在重启

	plan       []core.Check // 正在执行的清单
	runDone    int
	runFreed   int64
	runCancel  context.CancelFunc
	cancelling bool
	report     *core.Report

	openPath func(path string) // 在 Finder 中打开目录
}

var _ module.FullPage = (*Module)(nil)

// New 创建优化模块。
func New(be Backend) *Module {
	return &Module{
		be:         be,
		theme:      kit.Teal(),
		sel:        map[string]bool{},
		expanded:   map[string]bool{},
		repairs:    map[string]core.RepairOutcome{},
		repairBusy: map[string]bool{},
		openPath:   func(p string) { _ = mygo.Shell.OpenPath(p) },
	}
}

func (m *Module) ID() string         { return "optimize" }
func (m *Module) Title() string      { return i18n.T("优化") }
func (m *Module) Theme() kit.Theme   { return m.theme }
func (m *Module) Init(h module.Host) { m.tasks = h.Tasks() }

// FullPage：结果、优化中、完成页整页铺满，隐藏顶部 tab 条。
func (m *Module) FullPage() bool {
	return m.phase == phaseResults || m.phase == phaseRunning || m.phase == phaseDone
}

func (m *Module) OnActivate()   {}
func (m *Module) OnDeactivate() {}

// ── 检查 ──

type checkEvent struct {
	id     string
	done   bool
	checks []core.Check
	err    error
	final  bool
}

func (m *Module) startCheck() {
	m.phase, m.running, m.scanErr = phaseChecking, nil, nil
	be := m.be
	task.Stream(m.tasks, "check", func(ctx context.Context, emit func(checkEvent)) error {
		checks, err := be.Check(ctx, func(id string, done bool) { emit(checkEvent{id: id, done: done}) })
		emit(checkEvent{checks: checks, err: err, final: true})
		return nil
	}, m.onCheckEvent, nil)
}

func (m *Module) onCheckEvent(e checkEvent) {
	if !e.final {
		if e.done {
			m.running = remove(m.running, e.id)
		} else if !contains(m.running, e.id) {
			m.running = append(m.running, e.id)
		}
		return
	}
	if e.err != nil || e.checks == nil {
		m.phase, m.scanErr = phaseHome, e.err
		return
	}
	m.resetRepairs()
	m.checks = e.checks
	m.expanded = map[string]bool{}
	m.recommend()
	m.phase = phaseResults
}

// cancelCheck 取消检查，回到首屏。
func (m *Module) cancelCheck() {
	m.tasks.Cancel("check")
	m.phase, m.running, m.scanErr = phaseHome, nil, nil
}

// closeResults 关掉结果页回首屏（结果丢弃，下次重新检查）。
func (m *Module) closeResults() {
	m.phase, m.checks, m.confirm, m.scanErr = phaseHome, nil, false, nil
	m.resetRepairs()
}

// ── 快速修复 ──

// resetRepairs 取消在途修复并清空修复状态。
func (m *Module) resetRepairs() {
	if m.tasks != nil {
		for _, id := range core.RepairIDs() {
			m.tasks.Cancel("repair-" + id)
		}
	}
	m.repairs = map[string]core.RepairOutcome{}
	m.repairBusy = map[string]bool{}
}

// restartRepair 重启指定用户级服务；同一项在途时忽略重复点击。
func (m *Module) restartRepair(id string) {
	if m.repairs == nil {
		m.repairs = map[string]core.RepairOutcome{}
	}
	if m.repairBusy == nil {
		m.repairBusy = map[string]bool{}
	}
	if m.repairBusy[id] {
		return
	}
	m.repairBusy[id] = true
	be := m.be
	task.Go(m.tasks, "repair-"+id, func(ctx context.Context) (core.RepairOutcome, error) {
		return be.RestartRepair(ctx, id), nil
	}, func(o core.RepairOutcome, err error) {
		delete(m.repairBusy, id)
		if err != nil {
			m.repairs[id] = core.RepairOutcome{Status: core.RepairFailed}
			return
		}
		m.repairs[id] = o
	})
}

// ── 勾选 ──

// selectable 是能勾选的项：可执行且检查通过。
func selectable(c core.Check) bool { return c.Task.Actionable && c.Status == core.StatusReady }

// recommend 恢复默认勾选（只勾推荐项）。
func (m *Module) recommend() {
	m.sel = map[string]bool{}
	for _, c := range m.checks {
		if selectable(c) && c.Task.Default {
			m.sel[c.Task.ID] = true
		}
	}
}

func (m *Module) selectAll() {
	for _, c := range m.checks {
		if selectable(c) {
			m.sel[c.Task.ID] = true
		}
	}
}

func (m *Module) clearAll() { m.sel = map[string]bool{} }

func (m *Module) toggle(id string) {
	for _, c := range m.checks {
		if c.Task.ID == id && selectable(c) {
			m.sel[id] = !m.sel[id]
			return
		}
	}
}

// selected 是勾选的项（按检查结果顺序）。
func (m *Module) selected() []core.Check {
	var out []core.Check
	for _, c := range m.checks {
		if selectable(c) && m.sel[c.Task.ID] {
			out = append(out, c)
		}
	}
	return out
}

// ── 执行 ──

type runEvent struct {
	done   int
	o      core.Outcome
	report *core.Report
}

// startRun 在用户确认后开始优化勾选的项。
func (m *Module) startRun() {
	plan := core.Order(m.selected())
	if len(plan) == 0 {
		return
	}
	m.confirm, m.phase = false, phaseRunning
	m.plan, m.runDone, m.runFreed, m.cancelling, m.report = plan, 0, 0, false, nil
	userCtx, cancel := context.WithCancel(context.Background())
	m.runCancel = cancel
	be := m.be
	task.Stream(m.tasks, "run", func(ctx context.Context, emit func(runEvent)) error {
		// 用户取消和应用退出都会让优化在当前这一项做完后停下；最终结果一定送回界面
		rctx, stop := context.WithCancel(userCtx)
		defer stop()
		unhook := context.AfterFunc(ctx, stop)
		defer unhook()
		rep := be.Run(rctx, plan, func(done, total int, o core.Outcome) { emit(runEvent{done: done, o: o}) })
		emit(runEvent{report: rep})
		return nil
	}, m.onRunEvent, nil)
}

func (m *Module) onRunEvent(e runEvent) {
	if e.report == nil {
		m.runDone = e.done
		m.runFreed += e.o.Freed
		return
	}
	m.report, m.phase, m.runCancel = e.report, phaseDone, nil
}

func (m *Module) cancelRun() {
	if m.runCancel != nil && !m.cancelling {
		m.cancelling = true
		m.runCancel()
	}
}

// finish 从完成页回到首屏。
func (m *Module) finish() {
	m.phase, m.checks, m.report, m.plan = phaseHome, nil, nil, nil
	m.sel, m.expanded = map[string]bool{}, map[string]bool{}
	m.confirm, m.cancelling = false, false
	m.runDone, m.runFreed = 0, 0
	m.resetRepairs()
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func remove(ss []string, s string) []string {
	var out []string
	for _, x := range ss {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}
