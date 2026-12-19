# Logo 菜单与快捷工具实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Vole 顶栏左上角田鼠 Logo 上加下拉菜单，并把保持常亮、清洁屏幕、关闭外屏、风扇降温、隐藏桌面、网络与测速、AI 工具清理、运行诊断、设置、关于 Vole 接进去（不做检查更新）；菜单栏面板底部同时加入常亮、清洁屏幕、隐藏桌面、测速四个快捷按钮。

**Architecture:** 新增 6 个可测的 core 包（`keepawake`、`desktopicons`、`speedtest`、`externaldisplay`、`doctor`、`cleanscreen`）和一个 `internal/features/tools` 包（实现 `shell.Tools`：下拉菜单、二级菜单、网络与测速面板、系统诊断面板、清洁屏幕覆盖窗口）。`shell` 只新增 `Tools` 接口、Logo 按钮和 `Controller.Redraw`，`menubar` 新增 `Quick` 按钮列表；`app.go` 负责组装并注入真实后端。

**Tech Stack:** Go 1.27.3、`github.com/egoist/mygo` v0.11.1（`ui`、`Power.KeepAwake`、`Screen`、`Notification`、`Clipboard`、`ShowAboutPanel`）、`github.com/ebitengine/purego`（含 `objc` 子包）、`golang.org/x/sys/unix`、macOS 自带命令（绝对路径）、`i18n`、`kit`、`task`。

**Spec:** `docs/superpowers/specs/2026-12-19-logo-menu-tools-design.md`（下文「设计」指该文档；行为、阈值、文案以它为准）。

## Global Constraints

- 每个新 `.go` 文件第一行是 `// SPDX-License-Identifier: GPL-3.0-only`。
- 不新增第三方依赖；只用标准库、现有 `purego`、`golang.org/x/sys` 和仓库已有包。
- 所有界面文案走 `i18n.T(...)` / `i18n.Tf(...)` 字面量；每个任务结束前在 `internal/i18n/en.go`、`ko.go` 补齐本任务新增文案（先查重，map 字面量重复 key 会编译失败），并跑 `go test ./internal/i18n`。
- 外部命令一律绝对路径；`defaults`/`killall`/`networkQuality`/`csrutil`/`fdesetup` 都走注入的 runner 以便测试。
- UI 测试一律用假后端，绝不碰本机屏幕、桌面、外接显示器、风扇或网络。
- 不做「检查更新」；不改 `third_party/mole`；不改现有优化/清理任务行为。
- 保持常亮不调 `pmset disablesleep`；不扩 `vole-fan-helper`。
- 新菜单/面板的交互测试用 `ui.Tester`，断言用中文原文并 `skipUnlessChinese`（同 `features/settings/settings_test.go`）。

## Review Focus

1. **菜单打开时后端读失败**：`defaults read` 键不存在、`Fan.Status` 超时、`Snapshot` 超时都不能卡住 UI 或让菜单消失——显示默认状态/「暂无网络数据」并允许重试。
2. **保持常亮重复开始/切模式/到点/退出**：重复 `Start` 必须先释放旧 activity，不能泄漏；`Stop` 后定时器不能再触发一次 `OnChange`；退出时 `OnQuit` 必须释放。
3. **关闭外屏中途失败或强退**：部分显示器关闭失败要回滚已关的；强退后下次启动 `Restore` 必须恢复状态文件里的 ID。
4. **清洁屏幕退出路径**：按钮、Esc 长按、自动退出、切 tab/关窗/退出四条路径都要停 event tap、销毁覆盖窗口、恢复 presentationOptions；未授权时不能尝试创建 event tap。
5. **测速/诊断的取消与重开**：关闭面板或重新扫描要取消进行中的 context，旧结果回来后不能覆盖新状态。

---

### Task 1: `internal/core/keepawake`

**Files:**
- Create: `internal/core/keepawake/keepawake.go`
- Test: `internal/core/keepawake/keepawake_test.go`

**Interfaces:**
- Produces: `type Mode string`（`ModeDisplay = "display"`, `ModeTask = "task"`）；`type State struct { Active bool; Mode Mode; Until time.Time }`；`type Options struct { Keep func(display bool, reason string) func(); Now func() time.Time; AfterFunc func(time.Duration, func()) (stop func()); OnChange func() }`；`func New(o Options) *Controller`；`func (c *Controller) Start(mode Mode, d time.Duration)`；`func (c *Controller) Stop()`；`func (c *Controller) State() State`；`func (c *Controller) Remaining() time.Duration`。

- [ ] **Step 1: 写失败测试**：用假 `Keep`（记录 display/reason 与 release 次数）、假时钟、捕获 `AfterFunc` 的 fn/stop；断言：
  - `Start(ModeDisplay, 0)` → Active、Mode=display、Keep(display=true, "Vole keep screen on")、Until 零值、Remaining=0；`Stop` 调 release 一次并清空。
  - `Start(ModeTask, time.Hour)` → Keep(display=false)、Until=now+1h、Remaining=1h；触发定时器 fn 后自动停止并 release。
  - 激活中 `Start(ModeDisplay, 2*time.Hour)` → 旧 release 先调、旧 stop 先调，新 Until=now+2h，只保留新 release。
  - `Stop` 后再触发已取消的 fn 不改变状态、不再调 OnChange。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/keepawake -v`。
- [ ] **Step 3: 实现**：默认 `Now = time.Now`、`AfterFunc = func(d, fn) { t := time.AfterFunc(d, fn); return func() { t.Stop() } }`；`Keep` 为 nil 时返回空 release。`Start` 先 `Stop`（不触发两次 OnChange 也可接受，但测试按最终状态断言）；`d <= 0` 不加定时器；`Stop` 里先停定时器再 release。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/keepawake -v`。
- [ ] **Step 5: 提交**：`git add internal/core/keepawake && git commit -m "feat(keepawake): 保持常亮控制器"`。

### Task 2: `internal/core/desktopicons`

**Files:**
- Create: `internal/core/desktopicons/desktopicons.go`
- Test: `internal/core/desktopicons/desktopicons_test.go`

**Interfaces:**
- Produces: `type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)`；`func New(run Runner) *Controller`；`func (c *Controller) Hidden(ctx context.Context) (bool, error)`；`func (c *Controller) SetHidden(ctx context.Context, hidden bool) error`。

- [ ] **Step 1: 写失败测试**：假 Runner 记录命令并返回预设输出：
  - `Hidden`：`defaults read com.apple.WindowManager StandardHideDesktopIcons` 输出 `1\n` → true；输出 `true` → true；Runner 返回 error（键不存在）→ false, nil。
  - `SetHidden(true)`：依次写 `StandardHideDesktopIcons`/`StandardHideWidgets`/`StageManagerHideWidgets` `-bool true`，最后 `killall WindowManager`；`SetHidden(false)` 写 `-bool false`。
  - 某次 `defaults write` 失败 → 返回错误且不调 `killall`；`killall` 失败被忽略。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/desktopicons -v`。
- [ ] **Step 3: 实现**：`New(nil)` 用 `exec.CommandContext`（返回 CombinedOutput，非 0 退出转成 error）。命令名用绝对路径 `/usr/bin/defaults`、`/usr/bin/killall`。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/desktopicons -v`。
- [ ] **Step 5: 提交**：`git add internal/core/desktopicons && git commit -m "feat(desktopicons): 隐藏桌面图标开关"`。

### Task 3: `internal/core/speedtest`

**Files:**
- Create: `internal/core/speedtest/speedtest.go`
- Test: `internal/core/speedtest/speedtest_test.go`

**Interfaces:**
- Produces: `type Result struct { DownloadMbps, UploadMbps, LatencyMs, LoadedLatencyMs float64 }`；`type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)`；`func New(run Runner) *SpeedTest`；`func (s *SpeedTest) Run(ctx context.Context) (Result, error)`。

- [ ] **Step 1: 写失败测试**：假 Runner 断言命令是 `/usr/bin/networkQuality -c`；样例 JSON：`{"dl_throughput":194283616,"ul_throughput":34621380,"base_rtt":105.4,"responsiveness":289.03}` → DownloadMbps≈1554.27、UploadMbps≈276.97、LatencyMs=105.4、LoadedLatencyMs≈207.59（容差 0.05）。另有 `dl_responsiveness`/`ul_responsiveness` 时用二者平均的 `60000/rpm`；无 responsiveness 字段时 LoadedLatencyMs=0；`error_code:1003,"error_domain":"NetworkQualityErrorDomain"` → error；非 JSON → error；Runner 返回 error 原样返回。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/speedtest -v`。
- [ ] **Step 3: 实现**：`json.Unmarshal`；`Mbps = bytes * 8 / 1e6`；`LoadedLatencyMs` 按设计规则；错误信息包含 error_domain/code。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/speedtest -v`。
- [ ] **Step 5: 提交**：`git add internal/core/speedtest && git commit -m "feat(speedtest): networkQuality 测速与结果解析"`。

### Task 4: `internal/core/externaldisplay`

**Files:**
- Create: `internal/core/externaldisplay/externaldisplay.go`
- Create: `internal/core/externaldisplay/configure_darwin.go`
- Create: `internal/core/externaldisplay/configure_other.go`
- Test: `internal/core/externaldisplay/externaldisplay_test.go`

**Interfaces:**
- Produces: `type Display struct { ID uint32; Internal bool }`；`type Options struct { Configure func(id uint32, enabled bool) error; List func() []Display; StatePath string }`；`func New(o Options) *Controller`；`func (c *Controller) External() []uint32`；`func (c *Controller) Off() bool`；`func (c *Controller) Disable() error`；`func (c *Controller) Enable() error`；`func (c *Controller) Restore() error`；`var ErrNoExternal = errors.New("no external display")`；`var ErrUnsupported = errors.New("display control unsupported")`；`func DefaultConfigure(id uint32, enabled bool) error`。

- [ ] **Step 1: 写失败测试**（用临时 `StatePath`、假 `Configure`/`List`）：无外接屏 `Disable` → `ErrNoExternal`；两个外接屏 + 一个内建 → `Disable` 只关两个外接屏、`Off()` true、状态文件存在；`Enable` 重新打开并删文件、`Off()` false；中途第二个 `Configure` 失败 → 回滚第一个（重新 enabled=true）、不写状态文件、返回错误；`Restore` 在状态文件里有 ID 时打开它们并删文件；文件不存在时 nil；`External()` 返回内建以外的 ID。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/externaldisplay -v`。
- [ ] **Step 3: 实现**：状态文件 JSON `{"ids":[1,2]}`，0600，目录 `os.MkdirAll(..., 0o700)`；`Off()` 内存集合非空或状态文件可读且非空；`Enable` 用内存∪文件；`Restore` 只读文件。`configure_darwin.go`：`purego.Dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight")` + `Dlsym("SLSConfigureDisplayEnabled")`，失败试 `CGSConfigureDisplayEnabled`，`RegisterFunc(&fn, addr)` 类型 `func(display uint32, enabled uint8) int32`，返回 0 成功；dlopen/dlsym 失败返回 `ErrUnsupported`。`configure_other.go` 返回 `ErrUnsupported`。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/externaldisplay -v`。
- [ ] **Step 5: 提交**：`git add internal/core/externaldisplay && git commit -m "feat(externaldisplay): 关闭与恢复外接显示器"`。

### Task 5: `internal/core/doctor`

**Files:**
- Create: `internal/core/doctor/doctor.go`
- Test: `internal/core/doctor/doctor_test.go`

**Interfaces:**
- Produces: `type Issue struct { Title, Detail, Target string }`；`type Row struct { Label, Value string }`；`type Section struct { Title string; Rows []Row }`；`type Input struct { Version string; Now time.Time; Snapshot corestatus.Snapshot; HasSnapshot bool; FDA sysenv.Access; LogDir string; LogWritable bool; Language string; RunawayEnabled bool; RunawayCount int; SIP, FileVault string }`；`type Report struct { Generated time.Time; Issues []Issue; Sections []Section; Markdown string }`；`func Collect(in Input) Report`；`func DefaultSystemStatus(ctx context.Context) (sip, fileVault string)`（调 `/usr/bin/csrutil status`、`/usr/bin/fdesetup status`，解析失败返回「未知」）。

- [ ] **Step 1: 写失败测试**：构造各阈值边界（磁盘 90/89.9、废纸篓 5_000_000_000/以下、电池 Capacity 79/80、Cycles 999/1000、内存 warn、uptime 7 天 + TopProcs[0].CPU 100、FDA Denied/Unknown、LogWritable false），断言 Issues 的 Title/Target 集合、Sections 标题与关键行、Markdown 含 `# Vole Doctor Report`、`## 待处理项` 与各分区行；无问题时 Markdown 含「没有发现问题」。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/doctor -v`。
- [ ] **Step 3: 实现**：按设计阈值与文案；`formatUptime`、`formatGB`（十进制 GB）；`Snapshot` 为空时系统状态行用「暂无数据」占位；所有用户可见文案走 `i18n.T/Tf` 字面量；`DefaultSystemStatus` 用 `exec.CommandContext` 绝对路径 + 2s 超时。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/doctor -v`。
- [ ] **Step 5: 提交**：`git add internal/core/doctor && git commit -m "feat(doctor): 只读系统诊断报告"`。

### Task 6: `internal/core/cleanscreen`（darwin 原生）

**Files:**
- Create: `internal/core/cleanscreen/cleanscreen.go`
- Create: `internal/core/cleanscreen/cleanscreen_darwin.go`
- Create: `internal/core/cleanscreen/cleanscreen_other.go`
- Test: `internal/core/cleanscreen/cleanscreen_test.go`（只测纯 Go 逻辑；原生调用在真实运行时验证）

**Interfaces:**
- Produces: `var ErrNotTrusted = errors.New("accessibility not trusted")`；`func Trusted() bool`；`func OpenAccessibilitySettings()`；`func BlockKeyboard(hold time.Duration, onExit func()) (stop func(), err error)`；`func HideSystemUI() (restore func())`；`func RaiseWindow(nsWindow uintptr)`。

- [ ] **Step 1: 写失败测试**：测试纯 Go 的 `HoldDetector`（`type HoldDetector struct{ hold time.Duration; now func() time.Time; armed bool; at time.Time }`，`Down()`/`Up() (fire bool)`：按下后经过 ≥hold 时 Up 返回 true，提前松开 false，重复 Down 不重置？——实现为 Down 记录开始时间、Up 判断经过是否 ≥ hold；简单包一层供 darwin 回调使用）。断言 `ErrNotTrusted` 非 nil、`Trusted()` 在测试环境不 panic（不强制断言真假）。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/core/cleanscreen -v`。
- [ ] **Step 3: 实现**：
  - `cleanscreen_darwin.go`：用 purego `Dlopen` CoreGraphics / ApplicationServices / CoreFoundation；`AXIsProcessTrusted`；`CGEventTapCreate(0,0,0, mask, cb, 0)`，mask 位 10/11/12/14；`CFMachPortCreateRunLoopSource`；`CFStringCreateWithCString(nil, "kCFRunLoopCommonModes", 0x08000100)`；`CFRunLoopAddSource(CFRunLoopGetMain(), src, mode)`；`CGEventTapEnable`；`CGEventGetIntegerValueField(ev, 9)` 取 keycode；`purego.NewCallback(func(proxy uintptr, typ uint32, ev uintptr, user uintptr) uintptr { ... return 0 })`（吞掉所有事件；Esc=53 用 `HoldDetector` + `time.AfterFunc(hold, onExit)`，keyUp 取消定时器；stop 里 `CGEventTapEnable(tap, false)` + `CFMachPortInvalidate(tap)`）。`HideSystemUI` 用 `github.com/ebitengine/purego/objc`：`objc.ID(objc.GetClass("NSApplication"))` 的 `sharedApplication`，读 `presentationOptions`，`setPresentationOptions:` 0x0A（HideDock 2 | HideMenuBar 8），restore 设回旧值；注意用 `runtime.LockOSThread`? 调用在主线程序列化即可，加 `mygo.RunOnMain` 同步等待。`RaiseWindow`：`objc.ID(nsWindow).Send("setLevel:", 1000)` 和 `Send("setCollectionBehavior:", uintptr(1|(1<<8)|(1<<4)))`。`OpenAccessibilitySettings` 调 `mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")`。
  - `cleanscreen_other.go`：返回 `ErrNotTrusted`/空操作。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/core/cleanscreen -v`。
- [ ] **Step 5: 提交**：`git add internal/core/cleanscreen && git commit -m "feat(cleanscreen): 按键拦截与全屏覆盖原生能力"`。

### Task 7: `internal/shell` 的 Tools 接口与 Logo 按钮

**Files:**
- Modify: `internal/shell/shell.go`
- Create: `internal/shell/tools_test.go`

**Interfaces:**
- Produces: `type Tools interface { Toggle(); Close(); View(c *ui.Context, anchor ui.Element); OnQuit() }`；`Options.Tools func(ctl Controller) Tools`；`Controller` 新增 `Redraw()`；`Shell` 新增字段 `tools Tools`、`logoEl ui.Element`。`NewShell` 里 `if opts.Tools != nil { s.tools = opts.Tools(s) }`。

- [ ] **Step 1: 写失败测试**：假 Tools 记录 Toggle/Close/OnQuit/View 调用并在 View 里画「假工具菜单」；`ui.NewTester` 断言：启动后无「假工具菜单」；`tt.Click("菜单")`（Logo 按钮 label）→ Toggle 1 次，假 Tools 置 open 后 View 显示；切 tab / `s.OpenSettings()` / `markHidden()` 调 Close；`OnBeforeQuit` 路径由 `s.quitTools()` 测 OnQuit。无 Tools 时旧测试不变。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/shell -run Tools -v`。
- [ ] **Step 3: 实现**：topBar 中 `s.tools != nil` 时用 `ui.ButtonBase(c.Key("logo")).Label(i18n.T("菜单"))` 包 `ui.Image(c, logoBitmap)`，`OnClick(s.tools.Toggle)`，存 `s.logoEl`；`Shell.View` 在 module 之后、settings 之前 `s.tools.View(c, s.logoEl)`；`switchTo`、`ShowMain`、`OpenSettings`、`markHidden` 调 `s.tools.Close()`（判空）；`Run` 的 `OnBeforeQuit` 调 `s.tools.OnQuit()`；`Controller.Redraw()` 实现 `s.post(func(){ s.redraw() })`（`redraw` 已在 alerts.go，需要重画主窗口和面板，`s.win.Invalidate()` 即可；若窗口 nil 也安全）。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/shell -v`。
- [ ] **Step 5: 提交**：`git add internal/shell && git commit -m "feat(shell): Logo 菜单入口与 Tools 接口"`。

### Task 8: `internal/features/tools`

**Files:**
- Create: `internal/features/tools/tools.go`（Options、Tools、状态、动作）
- Create: `internal/features/tools/view.go`（菜单、二级菜单、弹层、网络/诊断面板）
- Create: `internal/features/tools/cleanscreen.go`（CleanScreen 接口 + 真实实现，darwin/other）
- Create: `internal/features/tools/tools_test.go`
- Modify: `internal/features/tools/cleanscreen.go` 中的 i18n 文案；`internal/i18n/en.go`、`ko.go`

**Interfaces:**
- Consumes: Task 1-7 的类型。
- Produces: `type Options struct { Version string; KeepAwake *keepawake.Controller; DesktopIcons *desktopicons.Controller; ExternalDisplay *externaldisplay.Controller; SpeedTest *speedtest.SpeedTest; Fan Fan; FanMode func() fan.Mode; Snapshot func(ctx context.Context) (corestatus.Snapshot, error); DoctorInput func(ctx context.Context) doctor.Input; OpenAI, OpenLog, OpenFDA func(); Notify func(id, title, body string); CleanScreen CleanScreen }`；`type Fan interface { Status(ctx context.Context) (fan.HelperStatus, error); SetMode(ctx context.Context, mode fan.Mode) error; NeedsInstall() bool }`；`func New(o Options) *Tools`；`func (t *Tools) Toggle()/Close()/View(c, anchor)/OnQuit()`；导出图标 `KeepIcon/CleanScreenIcon/ExternalDisplayIcon/FanIcon/DesktopIcon/NetworkIcon/AIIcon/DoctorIcon/SettingsIcon/AboutIcon`（供 menubar 复用）。

- [ ] **Step 1: 写失败测试**（假后端 + `ui.Tester`）：
  - 点 Logo 打开菜单：出现 10 项（保持常亮、清洁屏幕、关闭外屏、风扇降温、隐藏桌面、网络与测速、AI 工具清理、运行诊断、设置、关于 Vole），不出现「检查更新」。
  - 保持常亮二级菜单：选「1 小时」→ `KeepAwake.State()` Active、Mode=display、Until≈now+1h；菜单行显示「常亮已开启」；重开选「停止常亮」→ 停止；选「仅保持任务」再选「30 分钟」→ ModeTask。
  - 隐藏桌面：初始 `Hidden=false`；点击 → `SetHidden(true)` 调用、通知「桌面已隐藏，文件都还在」；再点 → `SetHidden(false)`、通知「桌面已重新显示」；失败通知「没能切换桌面显示，可以到系统设置的桌面与程序坞里切换」。
  - 风扇降温：`FanMode` auto → 点击调 `SetMode(ModeCool)` 后激活显示「正在降温」；再点调 `SetMode(ModeAuto)`。
  - 关闭外屏：无外屏时行 disabled/点击不调用；有外屏点击调 `Disable`，激活「外屏已关闭」；再点 `Enable`。
  - 清洁屏幕：`CleanScreen.Trusted()==false` 点击「1 分钟」→ 显示说明弹层（标题、两个按钮）；点「暂时跳过」→ `Enter(1m, blockKeys=false)` 被调用；`Trusted()==true` 直接 `Enter(1m, blockKeys=true)`。
  - 网络与测速：点「网络与测速」→ 面板出现网卡/代理；点「开始测速」→ 假 SpeedTest 返回结果 → 显示下载/上传/延迟/负载延迟；失败显示「测速失败：…」；关闭面板取消 context。
  - 运行诊断：点「运行诊断」→ 假 DoctorInput 返回 Issue + Sections → 显示「待处理项」、问题文案、「前往清理」点击调 `ShowMain("clean")`；「复制报告」调 Clipboard（测试注入 `Copy` 函数或只验证报告生成与按钮存在；为避免碰系统剪贴板，Options 加 `Copy func(string)`，nil 时用 `mygo.Clipboard.WriteText`）。
  - AI 工具清理/设置/关于：点击调对应回调/`OpenSettings`/`ShowAboutPanel`（Options 加 `About func()`，nil 时调 mygo）。
  - 菜单外部点击关闭；`Close()` 关菜单和面板并调 `CleanScreen.Exit()`（激活时）。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/features/tools -v`。
- [ ] **Step 3: 实现**：
  - `tools.go`：状态字段与动作；异步刷新（goroutine + `ctl.Redraw`，用 `mygo.RunOnMain` 或 Options 注入 `Post func(func())`？`shell.Controller` 只有 `Redraw`，`Redraw` 内部 `s.post` 会执行 fn 再重画——直接 `go func(){ ...; ctl.Redraw() }()` 可以，但状态要在主线程写；用 `ctl.Redraw` 只重画不执行设置状态的 fn。需要主线程执行状态写入：给 `Controller` 加 `Post(fn func())`? 更简单：Tools 保存 `Redraw` 和 `post`? 让 `Controller.Redraw()` 不接收 fn，Tools 用 `mygo.RunOnMain` 更新状态再 `ctl.Redraw()`；测试里 mygo.RunOnMain 在无 app 时可能不执行——所以 Options 加 `RunOnMain func(func())`，nil 时 `mygo.RunOnMain`，测试注入同步执行。所有后台结果通过 `t.main(fn)`。
  - 菜单 View：用 `ui.Box(c.Key("tools-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0)`；打开时先放透明遮罩按钮（`Label(i18n.T("关闭菜单"))`, `OnClick(t.Close)`），再放 `ui.Column(c.Key("logo-menu")).AttachTo(anchor, ui.AnchorBottomLeft, ui.AnchorTopLeft).Width(300).Padding(8).Radius(16).Background(t.Surface).Border(1, ui.RGBA(255,255,255,0.10)).Gap(2)`（`t` 从 `kit.Olive()` 或模块主题？Tools 不拿主题；用 `kit.Graphite()` 或固定深色 `ui.Hex("#2a2927")` 渐变，同设置面板风格）。行用 `menuRow`：`ui.ButtonBase(c.Key("menu-"+key)).Label(label).FillWidth().Height(38).Padding(0,12).Gap(10).Radius(10).Justify(ui.Start)`，图标 + 文本 + Spacer + 状态文字；hover 背景白 0.08；激活强调色。二级菜单用 `AttachTo(rowEl, ui.AnchorRight, ui.AnchorLeft)`，记录 row 元素。
  - 面板：`DialogBase(c, &open, ...)` 分别画网络/诊断/清洁说明；`open` 是局部 bool，`!open` 时调用对应关闭清理。
  - 清洁屏幕真实实现 `cleanScreen`：`Enter` 创建每屏窗口（`mygo.Screen.Displays()`，`WindowOptions{Frameless:true, AlwaysOnTop:true, BackgroundColor:"#000000", DisableResize:true, DisableMove:true, DisableMinimize:true, DisableMaximize:true, DisableClose:true, DisableFullScreen:true, DisableShadow:true, Hidden:true, Title:i18n.T("清洁屏幕"), Width:d.Bounds.Width, Height:d.Bounds.Height, Position:&mygo.Point{X:d.Bounds.X, Y:d.Bounds.Y}, Content: ui.View(...)}`）；`Show` 后 `cleanscreen.RaiseWindow(w.NativeHandle())`；`HideSystemUI`；`blockKeys` 时 `cleanscreen.BlockKeyboard(1500*time.Millisecond, onExit)`，失败则继续不拦键（返回 blocked=false, err）；`autoExit>0` 用 `time.AfterFunc` 调 `onExit`；`Exit` 清理。覆盖窗口内容用 `ui.Column` 黑底：底部文字 + 白色胶囊按钮「退出」`OnClick(onExit)`。
  - 非 darwin 的 cleanscreen 真实实现 stub（测试只注入假实现，编译需要）。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/features/tools -v`；`go test ./internal/i18n`。
- [ ] **Step 5: 提交**：`git add internal/features/tools internal/i18n && git commit -m "feat(tools): Logo 菜单与快捷工具面板"`。

### Task 9: 菜单栏面板快捷按钮

**Files:**
- Modify: `internal/features/menubar/panel.go`
- Modify: `internal/features/menubar/panel_test.go`（或新增 `quick_test.go`）
- Test: `internal/features/menubar/quick_test.go`

**Interfaces:**
- Produces: `type Quick struct { Key, Tip string; Icon *ui.SVG; On, Disabled bool; OnClick func() }`；`Options.Quick func() []Quick`。

- [ ] **Step 1: 写失败测试**：`Options.Quick` 返回 4 个假按钮（常亮/清洁/隐藏桌面/测速），`ui.Tester` 断言面板显示这 4 个 tip 文本、点击分别回调、`On=true` 时有绿底（可用文本/点击断言，不测颜色）；`Quick == nil` 时行为与原来一致。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/features/menubar -run Quick -v`。
- [ ] **Step 3: 实现**：`tools()` 在「设置」后渲染 `p.o.Quick()` 的按钮，复用 `iconButton(c, t, "quick-"+q.Key, q.Icon, q.Tip, q.On, q.Disabled, q.OnClick)`；`Height()` 不变（同一排）。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/features/menubar -v`。
- [ ] **Step 5: 提交**：`git add internal/features/menubar && git commit -m "feat(menubar): 快捷按钮支持常亮/清洁/桌面/测速"`。

### Task 10: `clean.OpenAITools` 与 `app.go` 组装

**Files:**
- Modify: `internal/features/clean/module.go`
- Test: `internal/features/clean/module_test.go`（新增用例）
- Modify: `internal/app/app.go`

**Interfaces:**
- Produces: `func (m *Module) OpenAITools()`（home/results 调 `openAI`；scanning 先 `tasks.Cancel("scan")` 清状态再 `openAI`；AI 阶段无操作；cleaning/done 无操作）。

- [ ] **Step 1: 写失败测试**：假 Backend 的 `ScanAITools` 记录调用；分别把 module 置为 `phaseHome`/`phaseResults`/`phaseScanning`/`phaseAIScanning` 调 `OpenAITools()`，断言进入 AI 阶段/不重复调用。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/features/clean -run OpenAITools -v`。
- [ ] **Step 3: 实现**：按上面规则；`app.go` 创建 `cleanMod` 变量、`keepAwake`、`desktopIcons`、`extDisplay`（`List` 从 `mygo.Screen.Displays()`）、`speed`、`toolsInst`；`shell.Options.Tools = func(ctl) shell.Tools { toolsInst = tools.New(...); return toolsInst }`；`MenuBar.Panel` 的 `menubar.Options.Quick` 返回 4 个动作（常亮 toggle、清洁屏幕 `toolsInst.StartCleanScreen(2*time.Minute)`、隐藏桌面 toggle、测速 `ctl.ShowMain("") + toolsInst.OpenNetwork()`）；`OnBeforeQuit` 里 `toolsInst.OnQuit()`；启动后 `go extDisplay.Restore()`；`Snapshot` 用 `stat` 取第一帧（5s 超时）；`DoctorInput` 组装 `sysenv.Probe()`、`unix.Access(logDir, W_OK)`、`saved.Lang`/`saved.RunawayOff`、`board.Report()` 数量、`doctor.DefaultSystemStatus`；`Notify` 复用 `showNotification`（需要 shell 导出或 app 内实现 `mygo.NewNotification`）。
- [ ] **Step 4: 跑测试通过**：`go test ./internal/features/clean ./internal/app -v`。
- [ ] **Step 5: 提交**：`git add internal/features/clean internal/app && git commit -m "feat(app): 组装 Logo 菜单与快捷工具"`。

### Task 11: 文案、README 与整体验证

**Files:**
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Modify: `README.md`、`README.zh-CN.md`

- [ ] **Step 1:** 跑 `go test ./internal/i18n`，把缺失的 key 全部补进 `en.go`、`ko.go`（先查重），再跑通过。
- [ ] **Step 2:** README 中英文功能列表各加一条快捷工具/菜单说明（保持常亮、清洁屏幕、关闭外屏、隐藏桌面、网络与测速、运行诊断；不含检查更新）。
- [ ] **Step 3:** `gofmt -l .`（除 third_party）、`go vet ./...`、`go test ./...` 全通过；`go build ./...`。
- [ ] **Step 4:** 提交 `git add -A && git commit -m "docs: 补充 Logo 菜单与快捷工具文案"`。
