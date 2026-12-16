# 关闭主窗口即销毁设计

日期：2026-12-16
状态：待确认

## 意图

主窗口关闭后不再留在进程里：窗口、视图树和它占的内存一并销毁，只保留菜单栏图标、面板和失控进程巡检所需的部分。再打开时按需重建。开机自启（登录时启动）完全不创建主窗口，只留菜单栏。

## 现状与实测

- 现在关窗只是 `win.Hide()`（`internal/shell/shell.go:168-174` → `hideMain` `shell.go:279-287`），窗口对象从启动起一直活着。
- 实测：窗口打开时物理足迹 176–178 MB，关窗后回落到 94–99 MB（IOSurface 47–62 → 18 MB）。比第一次开窗前的 85 MB 多出的约 10–12 MB 是隐藏后仍占用的窗口视图树和 Go 堆，这部分只有销毁窗口才能回收。
- Go 堆的内存不一定会立刻还给系统，销毁后以 GC / 内存压力下的稳定值为准；实现后用同一方法复测。

## 目标

- 点红灯、⌘W 关闭主窗口 → 窗口销毁，`s.win == nil`；再打开时重建并恢复到关闭前的位置和大小。
- 打开主窗口的入口（菜单栏面板「打开 Vole」、失控进程通知点击、Finder/Spotlight 激活、设置…）都能按需重建窗口。
- 开机自启启动时：不创建窗口，`activationPolicy = accessory`；菜单栏面板照常可用。
- 失控进程提醒在窗口不存在时仍能刷新菜单栏图标、发通知（后台结果不再依赖窗口来排到主线程）。
- 关闭窗口时停掉只在该窗口可见时运行的模块任务（沿用 `OnDeactivate`），并清掉设置面板的打开状态。
- 没有菜单栏时行为不变：关窗即退出。

## 非目标

- 不优化窗口打开时的 176 MB 峰值（GPU 表面是打开窗口的固有成本）。
- 不改菜单栏面板（flyout）的生命周期，它仍在启动时建好并常驻隐藏。
- 不做「只销毁窗口内容、保留空窗口」这种中间态。

## 约束

- mygo 支持 `Window.Destroy()`（`window.go:720`），销毁时 `detachContent` 会释放 GPU 渲染器（`ui/window.go:662`）；之后可再 `NewWindow`。
- 窗口位置/大小要靠 `WindowOptions.StateKey` 跨重建保持（`window_state.go:116`），否则每次都回到居中。
- `task.Runner` 的 post 必须把函数排到主线程，且不能阻塞后台 goroutine；窗口不存在时借菜单栏面板（`fly.Update`）异步派发。不能用 `mygo.RunOnMain`：它会等主线程执行，退出时 `Runner.Close` 正在等这个 goroutine，两边互锁。
- `mygo.NewWindow` 可在应用 ready 后随时调用；不能早于 `WhenReady`。
- i18n 测试要求源码中每条中文字面量有英文、韩文译文。

## 方案对比

1. **关窗即销毁、开窗重建（采用）**：最贴合需求，开机自启也能省掉整个窗口。代价是每次打开多一次建窗 + 首帧，窗口内界面状态（滚动位置、展开项）重建后重置；模块自己的数据保留。
2. **关窗后延迟销毁（如 30 秒）**：短时间重开不卡，最终内存相同；但多一个定时器和状态机，复杂且没有解决开机自启建窗的问题。
3. **维持 Hide**：改动最小，但达不到「只留菜单栏内存」。

## 设计

### 外壳：`internal/shell/shell.go`

- `Shell.win` 允许为 nil；新增 `ensureWindow()`：`win == nil || win.IsDestroyed()` 时用 `StateKey: "vole-main"` 重建，注册 `OnClose` / `OnClosed`，返回窗口。窗口选项与现在一致（1200×780、最小 900×600、隐藏标题栏等）。
- `Shell.post(fn)`：窗口存活时走 `win.Update(fn)`；窗口销毁后走菜单栏面板的 `fly.Update(fn)`（同样是异步主线程队列）。实测发现用 `mygo.RunOnMain` 会在「关窗后点面板里的退出」时死锁：RunOnMain 等主线程，`Runner.Close` 等这个后台 goroutine。`newShell` 收到的 post 统一转发到这里，保证提醒任务不依赖窗口。
- `Run` 启动：
  - `atLogin`（`WasOpenedAtLogin` 且 `MenuBar != nil`）：不建窗，`SetActivationPolicy(Accessory)`，当前模块 `OnDeactivate()`。
  - 其余情况：建窗、`Show`、`Invalidate`（与现在一致）。
- `OnClose`（有菜单栏且不是退出中）：`visible = false`、当前模块 `OnDeactivate()`、`settingsOpen = false`、`SetActivationPolicy(Accessory)`；不调用 `PreventDefault`，让窗口真正关闭销毁。`OnClosed` 里把 `s.win = nil`。
- `OnBeforeQuit` 保持：置 `quitting`/`closed`，`close()` 取消所有任务；退出时 `OnClose` 直接返回，不切策略。
- `ShowMain`：先 `SetActivationPolicy(Regular)`，`ensureWindow()`，若之前不可见则 `OnActivate()`；然后 `Show`、`Focus`、`Invalidate`。面板先收起的行为不变。
- `OpenSettings`：`ShowMain("")` 负责重建窗口，再 `settings.Open()`、`settingsOpen = true`、`Invalidate`。
- 没有菜单栏（`MenuBar == nil`）时：启动仍建窗并显示；不注册 `OnClose` 的隐藏逻辑，关窗由 `OnWindowAllClosed` 退出，与现在一致。
- `hideMain` 删除，替换为上面的关闭路径。

### 窗口状态

- 主窗口加固定 `StateKey`。销毁时 mygo 的 `closeState()` 保存位置/大小，重建时自动恢复。
- 关闭后 `s.settingsOpen = false`，避免重建后设置面板又盖在界面上。

### 提醒与后台任务

- `alerts.go` 的 `redraw()` 已判空；`onReport` 经 `post` 在无窗口时仍能更新菜单栏图标。
- 各模块的 `task.Runner` 继续挂在 shell 上，窗口关闭时由 `OnDeactivate` 停掉采集；重建后 `OnActivate` 重新订阅，最后一帧数据仍在模块里。

### 边界

- 通知点击发生在启动早期（`s == nil`）：保持现有判空。
- 反复开关窗口不应持续增长内存（实现后连开/关多轮复测）。
- 打开延迟：记录建窗到首帧的实测值，若明显卡顿再考虑预热或延迟销毁。

## 测试

- `go test ./internal/shell/...`、`go vet ./...`、`go build ./...`。
- 现有 `NewShell` 测试不建真窗口，改为注入 post；需要补的纯逻辑测试：关闭时 `visible/settingsOpen` 复位、`post` 在无窗口时走 `RunOnMain`（可用可替换的函数字段验证）。
- 手工实测（沿用前一次方法）：
  - 关闭后物理足迹应接近启动基线（目标 ≈85–90 MB，现为 94–99 MB）。
  - 连续 5 轮开关无增长；每次打开后位置/大小与上次关闭时一致。
  - 菜单栏面板「打开 Vole」、⌘、设置、通知点击都能重建窗口。
  - 关闭后 `status` 采集子进程消失；重新打开后恢复。

## 文档

- 行为变化对用户可见（关窗后 Vole 仍在菜单栏），README 若有「关闭窗口」相关描述同步更新；否则不动。

## 留给实现者

- `ensureWindow` 的选项拆分、`OnClose`/`OnClosed` 的注册写法可按现有代码风格调整。
- 若 `RunOnMain` 在无窗口时带来可感知的卡顿，可在实现时改为窗口不存在时用轻量的异步派发（不改变设计意图）。