# 关闭主窗口即销毁实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 关闭主窗口时销毁窗口对象，只保留菜单栏常驻部分；再次打开时按需重建，开机自启不创建主窗口。

**Architecture:** 外壳 `Shell` 的 `win` 允许为 nil；关窗时停模块、切 accessory 策略后让 mygo 真正关闭窗口，`OnClosed` 置空；打开入口统一走 `ensureWindow()` 重建，并用 `WindowOptions.StateKey` 恢复位置大小。后台结果经 `Shell.post` 派发：有窗口走 `win.Update`，没有则走 `mygo.RunOnMain`。

**Tech Stack:** Go 1.27、mygo（AppKit 外壳 + `ui` 自绘内容）、现有 `internal/shell` 结构。

**Spec:** `docs/superpowers/specs/2026-12-16-destroy-main-window-design.md`

## Global Constraints

- 关窗后 `s.win` 必须为 nil；任何打开入口都先 `ensureWindow()`，不得直接假设窗口存在。
- `OnClose` 只在「菜单栏可用且不在退出中」时拦截状态切换；其余情况让窗口默认关闭（无菜单栏时由 `OnWindowAllClosed` 退出）。
- 主窗口 `StateKey` 固定为 `"vole-main"`。
- 所有窗口操作在主线程；后台结果只能经 `Shell.post` 回到主线程。
- 不新增中文字面量（本次预计不需要 i18n 文案变更）。
- 每个任务结束时 `go build ./...` 与 `go test ./internal/shell/...` 必须通过。

## Review Focus

1. 关窗时正逢退出（⌘Q、面板「退出」）：不切 accessory、不拦关闭，退出必须完成。
2. 窗口销毁后失控进程提醒的后台结果到达：菜单栏图标仍要刷新，不能访问 nil 窗口或崩溃。
3. 没有菜单栏、或菜单栏图标创建失败：关窗仍要退出应用。
4. 反复开关：窗口位置/大小保持，多次重建后内存不持续增长。
5. 打开入口的时序：通知点击、⌘,（设置）、面板「打开 Vole」、Finder/Spotlight 激活在无窗口时都能建窗；设置面板的打开状态不残留。

---

### Task 1: 让后台结果不依赖主窗口

**Files:**
- Modify: `internal/shell/shell.go`（`Shell` 结构体约 69-89 行、`newShell` 约 90-108 行）
- Test: `internal/shell/window_lifecycle_test.go`（新建，`package shell` 内部测试）

**Interfaces:**
- Consumes: 无。
- Produces: `func (s *Shell) post(fn func())`；`Shell.mainThread func(func())`（默认 `mygo.RunOnMain`）。

- [ ] **Step 1: 写失败的测试**

新建 `internal/shell/window_lifecycle_test.go`：

```go
package shell

import "testing"

func TestPostWithoutWindowRunsOnMainThread(t *testing.T) {
	calls := 0
	s := &Shell{mainThread: func(fn func()) { calls++; fn() }}
	ran := false
	s.post(func() { ran = true })
	if calls != 1 || !ran {
		t.Fatalf("没有主窗口时应交给 mainThread 执行：calls=%d ran=%v", calls, ran)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/shell/ -run TestPostWithoutWindowRunsOnMainThread -v`
Expected: 编译失败，`s.post undefined (type *Shell has no field or method post)`

- [ ] **Step 3: 实现 `post` 与 `mainThread` 字段**

在 `Shell` 结构体的窗口字段附近新增：

```go
	// mainThread 把后台结果排到主线程；有主窗口时优先用窗口的 Update（默认 mygo.RunOnMain，测试可替换）。
	mainThread func(func())
```

在 `newShell` 初始化 Shell 时补上 `mainThread: mygo.RunOnMain`。

新增方法（放在 `hideMain` 位置附近）：

```go
// post 把后台结果排到主线程：主窗口在就随窗口刷新，窗口已销毁时直接派发（提醒等仍要更新菜单栏）。
func (s *Shell) post(fn func()) {
	if w := s.win; w != nil && !w.IsDestroyed() {
		w.Update(fn)
		return
	}
	s.mainThread(fn)
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/shell/ -run TestPostWithoutWindowRunsOnMainThread -v`
Expected: `PASS`

- [ ] **Step 5: 全量构建与现有测试**

Run: `go build ./... && go test ./internal/shell/...`
Expected: 全部通过（此时 `Run` 还没改用 `post`，行为不变）。

- [ ] **Step 6: 提交**

```bash
git add internal/shell/shell.go internal/shell/window_lifecycle_test.go
git commit -m "refactor(shell): 后台结果主线程派发不再依赖窗口"
```

---

### Task 2: 关窗即销毁、开窗按需重建

**Files:**
- Modify: `internal/shell/shell.go`（`Shell` 字段、`Run` 128-213 行、`startMenuBar` 216-265 行、`hideMain` 278-287 行、`ShowMain` 289-311 行、`OpenSettings` 313-326 行）
- Test: `internal/shell/window_lifecycle_test.go`

**Interfaces:**
- Consumes: Task 1 的 `(*Shell).post`。
- Produces: `func (s *Shell) ensureWindow() *mygo.Window`；`func (s *Shell) markHidden()`；`Shell.quitting bool`；常量 `mainWindowStateKey = "vole-main"`。

- [ ] **Step 1: 写失败测试（关窗时的纯状态收尾）**

在 `internal/shell/window_lifecycle_test.go` 追加（同文件，`package shell`）：

```go
import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vole/internal/kit"
	"vole/internal/module"
)

type spyModule struct {
	id          string
	active      int
	deactivated int
}

func (m *spyModule) ID() string          { return m.id }
func (m *spyModule) Title() string       { return m.id }
func (m *spyModule) Theme() kit.Theme    { return kit.Ocean() }
func (m *spyModule) Init(module.Host)    {}
func (m *spyModule) OnActivate()         { m.active++ }
func (m *spyModule) OnDeactivate()       { m.deactivated++ }
func (m *spyModule) View(c *ui.Context)  {}

func TestMarkHiddenStopsModuleAndClosesSettings(t *testing.T) {
	m := &spyModule{id: "clean"}
	s := &Shell{opts: Options{Modules: []module.Module{m}, DefaultID: "clean"}, visible: true, settingsOpen: true}
	if got := s.active; got != 0 {
		t.Fatalf("active 默认应为 0，得到 %d", got)
	}
	s.markHidden()
	if s.visible || s.settingsOpen {
		t.Fatalf("关窗后应隐藏并关掉设置：visible=%v settingsOpen=%v", s.visible, s.settingsOpen)
	}
	if m.deactivated != 1 {
		t.Fatalf("应停一次当前模块，得到 %d", m.deactivated)
	}
	s.markHidden() // 已隐藏时再调不应重复停
	if m.deactivated != 1 {
		t.Fatalf("重复调用不应重复停模块，得到 %d", m.deactivated)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/shell/ -run TestMarkHiddenStopsModuleAndClosesSettings -v`
Expected: 编译失败，`s.markHidden undefined`

- [ ] **Step 3: 实现外壳生命周期**

在 `shell.go` 顶部常量区新增：

```go
// mainWindowStateKey 让主窗口的位置/大小跨销毁重建保持（mygo 的 WindowOptions.StateKey）。
const mainWindowStateKey = "vole-main"
```

`Shell` 结构体：`win` 注释改为可空，新增 `quitting bool`。

在 `hideMain` 原位置用 `markHidden` 替换（删除 `hideMain`）：

```go
// markHidden 记录主窗口已关闭：停掉只在可见时跑的东西、关掉设置面板；窗口本身的销毁由调用方完成。
func (s *Shell) markHidden() {
	if !s.visible {
		return
	}
	s.visible = false
	s.settingsOpen = false
	s.opts.Modules[s.active].OnDeactivate()
}
```

新增 `ensureWindow`：

```go
// ensureWindow 返回主窗口，没有就按上次的位置/大小重建。
func (s *Shell) ensureWindow() *mygo.Window {
	if s.win != nil && !s.win.IsDestroyed() {
		return s.win
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: s.opts.Name, Width: 1200, Height: 780, MinWidth: 900, MinHeight: 600,
		StateKey:             mainWindowStateKey,
		Content:              ui.View(func(c *ui.Context) { s.View(c) }),
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 20},
		BackgroundColor:      "#2a1e1a",
	})
	if s.opts.MenuBar != nil {
		win.OnClose(func(e *mygo.CloseEvent) {
			if s.quitting || s.noMenuBar {
				return // 退出中、或没有菜单栏可以退回：让窗口照常关闭，由 OnWindowAllClosed 退出
			}
			s.markHidden()
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		})
		win.OnClosed(func() { s.win = nil })
	}
	s.win = win
	return win
}
```

`Run`：
- 删除 `closed`、`quitting` 局部变量。
- `WhenReady` 内不再先建窗口；先构造 post 再 `newShell`：

```go
	mygo.App.WhenReady(func() {
		post := func(fn func()) {
			if s == nil {
				mygo.RunOnMain(fn)
				return
			}
			s.post(fn)
		}
		s = newShell(opts, post)
		atLogin := opts.MenuBar != nil && mygo.App.WasOpenedAtLogin()
		if atLogin {
			s.opts.Modules[s.active].OnDeactivate()
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		} else {
			s.visible = true
			s.win = s.ensureWindow()
			s.win.Invalidate()
		}
		if opts.MenuBar == nil {
			return
		}
		// 「主窗口隐藏时再打开 app」的处理不变
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !s.visible {
				s.ShowMain("")
			}
		})
		if err := s.startMenuBar(); err != nil {
			fmt.Fprintln(os.Stderr, i18n.T("菜单栏图标创建失败："), err)
			s.noMenuBar = true
		}
		// Alerts 部分保持原样
	})
```

- `OnBeforeQuit` 改为：

```go
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		if s != nil {
			s.quitting = true
			s.close()
		}
	})
```

- `startMenuBar` 去掉 `quitting *bool` 参数，面板 `OnClose` 改为读 `s.quitting`；调用处同步修改。

`ShowMain` 末尾改为先确保窗口存在：

```go
	win := s.ensureWindow()
	win.Show()
	mygo.App.Focus()
	win.Invalidate()
```

`OpenSettings` 去掉两处 `if s.win != nil`，改为：

```go
	s.ShowMain("")
	s.settings.Open()
	s.settingsOpen = true
	s.win.Invalidate()
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/shell/ -run TestMarkHiddenStopsModuleAndClosesSettings -v && go test ./internal/shell/...`
Expected: `PASS`，现有测试全部通过。

- [ ] **Step 5: 构建**

Run: `go build ./... && go vet ./...`
Expected: 无输出、退出码 0。

- [ ] **Step 6: 提交**

```bash
git add internal/shell/shell.go internal/shell/window_lifecycle_test.go
git commit -m "feat(shell): 关闭主窗口即销毁，打开时按需重建"
```

---

### Task 3: 手工验证与内存复测

**Files:**
- 无代码改动；产出验证记录。

**Interfaces:**
- Consumes: Task 2 的行为。

- [ ] **Step 1: 先退出正在运行的 Vole，再启动开发构建**

```bash
osascript -e 'tell application "Vole" to quit'
cd /Users/xian/Project/tools/vole
scripts/dev.sh &   # 前台运行也行，另开终端做测量
```

确认进程只有开发版：`pgrep -fl 'bin/vole'`。

- [ ] **Step 2: 关窗后应是「无窗口 + 菜单栏仍在」**

```bash
osascript -e 'tell application "System Events" to tell process "Vole" to get count of windows'
```

Expected: `0`（此时是启动后显示过窗口、再关掉的路径）。再点菜单栏图标，面板应正常弹出。

- [ ] **Step 3: 五个入口都能重建窗口**

依次验证：面板「打开 Vole」、菜单「设置… ⌘,」、关闭后再按 ⌘W、点击失控进程通知（可先用 `kill -9` 造一个可疑进程后等待巡检）、Finder/Spotlight 激活。每次窗口应出现且状态 tab/数据正常。

- [ ] **Step 4: 位置/大小跨重建保持**

移动窗口到另一个位置并改大小 → 关闭 → 重新打开。Expected: 位置和大小与关闭前一致（不是居中）。

- [ ] **Step 5: 复测内存与开关稳定性**

用与上一次测量相同的口径（`ps -o rss`、`footprint -p <pid>`）：

```bash
sample() { ps -o rss= -p $PID; footprint -p $PID 2>/dev/null | head -3; pgrep -P $PID; }
```

- 冷启动（只显示过窗口并关闭）：物理足迹目标 ≈ 85–90 MB（改动前为 94–99 MB）。
- 连续 5 轮「打开 8 秒 → ⌘W 关闭 → 等 8 秒」：关闭态足迹每轮不递增。
- 关窗后 `pgrep -P <pid>` 应为空（status 采集进程退出）；重新打开后恢复。

- [ ] **Step 6: 退出路径与无菜单栏路径**

- 面板「退出」和 ⌘Q：应用应正常退出，不残留进程。
- 若是从 `scripts/dev.sh` 运行（有菜单栏）：关窗不退出，符合预期。
- 代码审查 `OnWindowAllClosed`：`MenuBar == nil` 或 `noMenuBar` 时仍会 `Quit()`。

- [ ] **Step 7: 恢复原应用并记录结果**

退出开发构建，重新打开 `/Applications/Vole.app`。把复测数值和发现写进交付说明（有异常则回到实现，不提交额外代码）。

---

## 自审

- 规格覆盖：销毁（Task 2）、按需重建与 StateKey（Task 2）、开机自启不建窗（Task 2）、无窗口派发（Task 1）、关闭时停模块/清设置（Task 2 + 测试）、无菜单栏行为不变（Task 2 代码 + Task 3 检查）、内存复测（Task 3）。
- 类型一致性：`ensureWindow() *mygo.Window`、`markHidden()`、`post(func())`、`mainWindowStateKey` 在各任务中命名一致。
- 审查重点的测试归属：第 1、3 条靠 `quitting`/`noMenuBar` 守卫与 Task 3 手工验证；第 2 条由 Task 1 的测试与 Task 2 的 `post` 实现覆盖；第 4、5 条由 Task 3 手工验证。