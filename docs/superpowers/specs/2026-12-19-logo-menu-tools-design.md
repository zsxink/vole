# Logo 菜单与快捷工具设计

日期：2026-12-19
状态：已确认（用户 2026-12-19 确认「都做」）
参考：本机 `/Applications/Mole.app` 1.25.0（build 432）的 LogoMenu 与菜单栏快捷面板（Swift 源码未公开，行为按二进制与本地化字符串推断，只参考行为，不复制资源与文案）。

## 意图

把 Mole 桌面版左上角 Logo 菜单里的功能搬到 Vole：点顶栏左上角田鼠 Logo 弹出下拉菜单，并把其中适合随手开关的几项也放进菜单栏面板的快捷按钮。**不做「检查更新」**，也不做 Mole 的「激活 Mole」许可证门控。

## 目标

- 顶栏 Logo 可点击，弹出与 Mole 同位置的下拉菜单：图标 + 分组分隔 + 激活态，点击菜单外区域或按 Esc 关闭。
- 菜单项（自上而下）：保持常亮、清洁屏幕、关闭外屏、风扇降温、隐藏桌面 ｜ 网络与测速、AI 工具清理、运行诊断 ｜ 设置、关于 Vole。
- 菜单栏面板底部快捷按钮新增：常亮、清洁屏幕、隐藏桌面、测速（图标按钮，带激活态和鼠标停留提示）。
- 新增 6 个后端：保持常亮、清洁屏幕、关闭外屏、隐藏桌面、网络与测速、运行诊断；另外 4 项复用现有能力只补入口。
- 所有新文案补齐英文、韩文；README 中英文同步。
- 补齐核心与界面测试，`go test ./...`、`go vet ./...` 通过。

## 非目标

- 不做「检查更新」（Mole 的软件更新管理）、不做许可证/激活。
- 不做全局快捷键（Mole 每个工具都有快捷键，本期不引入）。
- 保持常亮不做合盖 `pmset -a disablesleep`（需要 root；Vole 只有一次性 osascript 授权，不扩 `vole-fan-helper` 权限）。
- 保持常亮不做低电量自动暂停、过热暂停、菜单栏咖啡杯图标。
- 关闭外屏不做外屏亮度/音量键接管与 DDC/CI HUD。
- 清洁屏幕不做辅助功能按键拦截之外的输入拦截（不改鼠标），不锁触控栏，不显示 Mole 的诗。
- 网络与测速不请求 `api.mole.fit/ip`、`chatgpt.com/cdn-cgi/trace` 等第三方接口，不显示公网 IP / 定位 / 运营商；测速本身由用户点击触发，调用系统 `networkQuality`（会联网）。
- 运行诊断不做 Mole 的全部环境字段；只保留下面列出的检查项和分区。
- 不改 `third_party/mole`，不新增第三方依赖（只用标准库、现有 `purego`、`golang.org/x/sys`）。

## 已验证事实

- 基线：本地 `publish` 已快进到 `origin/publish`（优化 tab 已合入），`go test ./...` 全绿。
- mygo v0.11.1：`Power.KeepAwake(reason, display)` 用 `NSProcessInfo beginActivityWithOptions:reason:`（display=true 同时禁用空闲屏幕和系统睡眠；false 只禁系统睡眠），不弹管理员授权；`GlobalShortcut` 存在但本期不用；`Notification`/`ShowNotification` 已有（`shell.showNotification` 封装）；`App.ShowAboutPanel(AboutPanelOptions)` 可显示带名称/版本/说明的系统关于面板；`Window.NativeHandle()` 返回 `NSWindow*`；`WindowOptions` 支持 `Frameless`、`AlwaysOnTop`、`Hidden`、`Position`、`Disable*`、`BackgroundColor`；`ui.Element.AttachTo(anchor, at, self)` 可把下拉菜单挂在 Logo 下方；`ui.DialogBase` 是现有设置/确认框的遮罩弹层。
- Vole 现有：`internal/core/fan` 的 `Manager.SetMode/Status/NeedsInstall` 与 `features/status/fan.go` 三档模式；`features/clean` 的 AI 页（`openAI` 目前私有）；`features/settings` 设置面板；`shell.Controller`（ShowMain/OpenSettings/SetAlerts/SetMenuBar/Quit）；`features/menubar` 底部 `tools()` 一排图标按钮（打开 Vole、扫描清理、设置、开机启动、退出）；`core/status.Snapshot` 含 Uptime、Disks、Memory.Pressure、Batteries、TopProcs、Alerts、TrashBytes、Net、Proxy；`sysenv.Probe()` 给 FullDiskAccess；操作日志目录 `~/Library/Logs/Vole`。
- 本机（macOS 27.3 arm64）：`/usr/bin/networkQuality -c` 输出 JSON，实测字段 `dl_throughput`/`ul_throughput`（字节/秒）、`base_rtt`（毫秒）、`responsiveness`（RPM）、`dl_phase_duration`/`ul_phase_duration`；`dl_responsiveness`/`ul_responsiveness` 在短测里不存在；`error_code`/`error_domain` 表示失败。
- 本机符号：`SkyLight` 有 `SLSConfigureDisplayEnabled` / `CGSConfigureDisplayEnabled`；`CoreGraphics` 有 `CGEventTapCreate` / `CGEventTapEnable` / `CFMachPortCreateRunLoopSource` / `CFRunLoopAddSource` / `CGEventGetIntegerValueField`；`ApplicationServices` 有 `AXIsProcessTrusted`。`/usr/bin/defaults`、`/usr/bin/killall`、`/usr/bin/networkQuality`、`/usr/bin/csrutil`、`/usr/bin/fdesetup` 存在。
- `defaults read com.apple.WindowManager` 本机有 `StandardHideWidgets = 0`、`StageManagerHideWidgets = 0`，没有 `StandardHideDesktopIcons`（默认显示）。Mole 的桌面图标控制器写 `StandardHideDesktopIcons` / `StandardHideWidgets` / `StageManagerHideWidgets`，用 `/usr/bin/killall` 重启 `WindowManager`。
- `i18n.TestTablesCoverSource` 要求源码里每条 `i18n.T/Tf/TC` 字面量在 `en.go`、`ko.go` 都有译文且不能有多余条目。新 `.go` 文件首行 `// SPDX-License-Identifier: GPL-3.0-only`。

## 方案对比

1. **Logo 下拉菜单 + 菜单栏面板快捷按钮，后端拆成独立 core 包（采用）**：菜单与面板共用同一套控制器；后端纯 Go 可测，界面测试注入假后端。代价：新增 6 个包和若干 UI 代码，工作量较大。
2. **每个功能做成独立 tab**：与截图不符，也把简单开关塞进顶部 tab 条，否决。
3. **直接调 Mole 的 Swift/CLI 或打包脚本**：Mole 桌面版源码未公开，CLI 没有这些桌面功能；保持常亮合盖要 root helper，否决。

## 设计

### 入口与外壳集成

`internal/shell`：

```go
// Tools 是左上角 Logo 菜单、菜单栏面板快捷动作和它们打开的面板。
type Tools interface {
    Toggle()                              // 点 Logo：开/关下拉菜单
    Close()                               // 关菜单和面板（切 tab、开设置、关窗时调用）
    View(c *ui.Context, anchor ui.Element) // 画下拉菜单和弹层；anchor 是 Logo 按钮元素
    OnQuit()                              // 退出前恢复系统状态（外屏、清洁屏幕、常亮）
}
```

- `shell.Options` 新增 `Tools func(ctl Controller) Tools`（可为 nil，测试旧用例不受影响）。
- `Controller` 新增 `Redraw()`（把重画排到主线程，供后台结果回来时调用）。
- `topBar`：`s.tools != nil` 时把 `logo(c)` 换成可点击的 `ButtonBase(c.Key("logo"))`（同样大小/圆角/图片，MarginEnd 10），`OnClick` 调 `s.tools.Toggle()`；把该元素存到 `s.logoEl`，在 `Shell.View` 里模块之后、设置面板之前调用 `s.tools.View(c, s.logoEl)`。
- `switchTo`、`ShowMain`、`OpenSettings`、`markHidden`、`OnBeforeQuit` 调 `s.tools.Close()` / `s.tools.OnQuit()`（Close 可重复调用）。
- 设置面板仍画在最上层；打开设置前先关 Tools 弹层。

`internal/features/tools`（新包）：

- 实现 `shell.Tools`。`Options` 注入：`Version`、`KeepAwake`、`DesktopIcons`、`ExternalDisplay`、`SpeedTest`、`Fan`（接口：`Status(ctx)`/`SetMode(ctx, mode)`/`NeedsInstall()`）、`FanMode func() fan.Mode`（打开菜单时异步刷新）、`Snapshot func(ctx) (corestatus.Snapshot, error)`、`DoctorInput func(ctx) doctor.Input`、`OpenAI func()`、`OpenLog func()`、`OpenFDA func()`、`Notify func(id, title, body string)`、`CleanScreen CleanScreen`（默认真实实现，测试注入假实现）。
- 主线程状态：`menuOpen`、`submenu`（`""`/`"keep"`/`"clean"`）、`panel`（`none`/`network`/`doctor`/`cleanExplainer`）、各功能状态。
- 菜单结构（宽度 300，圆角 16，内边距 8，行高 38，图标 16，文字 15；分组之间 1px 分隔线；激活项文字/图标用主题强调色并显示右侧状态）：

| 行 | 图标 | 行为 | 激活态 |
|---|---|---|---|
| 保持常亮 | 杯子 | 打开二级菜单（见下） | 文字「常亮已开启」，右侧显示剩余时间或「持续中」 |
| 清洁屏幕 | 屏幕 | 打开二级菜单：1 分钟 / 2 分钟 / 5 分钟 / 手动退出 | 无 |
| 关闭外屏 | 显示器 | 有外接屏时切换关闭/恢复；没有时置灰，提示「没有连接外接显示器」 | 文字「外屏已关闭」 |
| 风扇降温 | 风扇 | 自动 ↔ 降温 切换；调用中置灰 | 文字「正在降温」 |
| 隐藏桌面 | 桌面 | 切换隐藏/显示桌面图标与小组件 | 文字「桌面已隐藏」 |
| 网络与测速 | 波形 | 打开网络与测速面板 | 无 |
| AI 工具清理 | 闪光 | 关菜单，`OpenAI()` | 无 |
| 运行诊断 | 听诊器 | 打开系统诊断面板 | 无 |
| 设置 | 齿轮 | 关菜单，`ctl.OpenSettings()` | 无 |
| 关于 Vole | 信息 | 关菜单，`mygo.App.ShowAboutPanel`（名称 Vole、版本 `Version`） | 无 |

- 二级菜单用 `AttachTo(行元素, AnchorRight, AnchorLeft)` 挂在行右侧，宽度 220，内容：
  - 保持常亮：模式区「仅保持屏幕」（说明：屏幕保持点亮，任务继续运行）/「仅保持任务」（说明：屏幕可以睡眠，任务继续运行），带选中标记；分隔线；时长「30 分钟」「1 小时」「2 小时」「4 小时」「直到手动关闭」；激活时再加分隔线和「停止常亮」。选模式只改偏好（默认仅保持屏幕）；选时长立即以当前模式开始；再次选时长则重新计时。
  - 清洁屏幕：四项直接进入清洁屏幕（时长 0 = 手动退出）。
- 菜单外点击：透明遮罩按钮铺满窗口（在菜单下层），点击调 `Close()`。菜单打开时按 Esc 关闭由遮罩/面板处理（`ui.ButtonBase` 不处理 Esc 时至少点外部可关）。
- 打开菜单时异步刷新：桌面图标状态（读 `defaults`）、风扇模式（`Fan.Status` 短超时）、外屏列表（`mygo.Screen.Displays()`），回来后 `ctl.Redraw()`。

菜单栏面板（`internal/features/menubar`）：

- `Options` 新增 `Quick []Quick`，`Quick{Key, Tip string; Icon *ui.SVG; On, Disabled bool; OnClick func()}`（每次渲染由 `Quick func() []Quick` 提供更好：`Quick func() []Quick`）。
- `tools()` 在「设置」之后、`Spacer` 之前渲染这些图标按钮（复用 `iconButton`，on 时绿底）。app 里提供 4 个：
  - `keep` 常亮：`OnClick` 开/关（关时用上次选的模式与时长；默认 1 小时？——默认「直到手动关闭」更符合菜单栏随手开关，取 `keepawake.DefaultDuration = 0` 即持续到手动关闭）；激活时 on。
  - `clean` 清洁屏幕：直接进入（2 分钟自动退出；未授权辅助功能时打开主窗口显示说明弹层）。
  - `desktop` 隐藏桌面：切换。
  - `speed` 测速：打开主窗口的「网络与测速」面板。
- 图标在 `tools` 包导出（`kit.LineIcon` 自绘），menubar 不新增 i18n 文案之外的状态逻辑。

### 后端与行为

#### 1. 保持常亮 `internal/core/keepawake`

```go
type Mode string
const (ModeDisplay Mode = "display"; ModeTask Mode = "task")
type State struct { Active bool; Mode Mode; Until time.Time } // Until 零值 = 持续到手动关闭
type Options struct {
    Keep func(display bool, reason string) (release func())
    Now  func() time.Time
    AfterFunc func(time.Duration, func()) (stop func())
    OnChange func()
}
type Controller struct{ ... }
func New(o Options) *Controller
func (c *Controller) Start(mode Mode, d time.Duration) // d <= 0 表示持续
func (c *Controller) Stop()
func (c *Controller) State() State
func (c *Controller) Remaining() time.Duration // 非激活或持续时为 0
```

- `Start`：先释放旧的 keep；`display := mode != ModeTask`；调用 `Keep(display, "Vole keep screen on")`；`d > 0` 时用 `AfterFunc` 到点自动 `Stop`；记录状态并 `OnChange`。重复 `Start` 会重新计时。
- `Stop`：停定时器、调 release、清状态、`OnChange`；未激活时无操作。
- 默认模式 `ModeDisplay`；默认时长 0（持续）。
- app 里 `Keep` 用 `mygo.Power.KeepAwake(reason, display)`；退出时 `OnQuit` 调 `Stop`。

#### 2. 隐藏桌面 `internal/core/desktopicons`

```go
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)
type Controller struct{ run Runner }
func New(run Runner) *Controller // nil = exec.CommandContext
func (c *Controller) Hidden(ctx context.Context) (bool, error)
func (c *Controller) SetHidden(ctx context.Context, hidden bool) error
```

- `Hidden`：`/usr/bin/defaults read com.apple.WindowManager StandardHideDesktopIcons`；输出去空白为 `1`/`true` → true；退出非 0（键不存在）→ false, nil。
- `SetHidden`：对 `StandardHideDesktopIcons`、`StandardHideWidgets`、`StageManagerHideWidgets` 依次 `/usr/bin/defaults write com.apple.WindowManager <key> -bool <true|false>`；任一失败返回错误（不再 killall）；全部成功后 `/usr/bin/killall WindowManager`（失败忽略，进程可能没在跑）。
- 不记录 Mole 的 `mole-desktop-icons` 键；Vole 直接以三个键的当前值为状态（用户在系统设置里改过也能同步显示）。显示/隐藏后由 tools 发系统通知。

#### 3. 网络与测速 `internal/core/speedtest`

```go
type Result struct {
    DownloadMbps, UploadMbps float64
    LatencyMs, LoadedLatencyMs float64
}
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)
type SpeedTest struct{ run Runner }
func New(run Runner) *SpeedTest // nil = exec.CommandContext
func (s *SpeedTest) Run(ctx context.Context) (Result, error)
```

- 命令：`/usr/bin/networkQuality -c`（不传 `-M`，调用方给 120s 超时）。
- 解析 JSON：`dl_throughput`/`ul_throughput` 字节/秒 → `Mbps = bytes*8/1e6`；`LatencyMs = base_rtt`；负载延迟：若 `dl_responsiveness`、`ul_responsiveness` 都 > 0 取 `60000/rpm` 的平均，否则 `responsiveness > 0` 用 `60000/responsiveness`；取不到为 0。`error_code != 0` 或 JSON 解析失败 → 错误（错误信息带 `error_domain`）。
- 网络详情面板的数据：打开面板时用 `Snapshot` 取一帧状态（最多等 5s，取到第一帧就停），显示网卡列表（名称、IPv4、↓/↑ 实时速率、连接类型用现有 `menubar.connType` 同款逻辑或简化：Wi-Fi/以太网/VPN/其他）、系统代理（启用/类型/地址）；拿不到快照显示「暂无网络数据」。不发起任何第三方请求。

#### 4. 运行诊断 `internal/core/doctor`

```go
type Issue struct { Title, Detail, Target string } // Target: ""|"clean"|"status"|"settings"
type Row struct { Label, Value string }
type Section struct { Title string; Rows []Row }
type Input struct {
    Version string
    Now time.Time
    Snapshot corestatus.Snapshot
    HasSnapshot bool
    FDA sysenv.Access
    LogDir string
    LogWritable bool
    Language string
    RunawayEnabled bool
    RunawayCount int
    SIP, FileVault string // 已启用 / 已关闭 / 未知
}
type Report struct { Generated time.Time; Issues []Issue; Sections []Section; Markdown string }
func Collect(in Input) Report
```

- 检查项（只读）：
  - FDA `AccessDenied` → 「未开启完全磁盘访问权限，部分项目无法扫描或清理。」Target `settings`。
  - 启动盘（`Mount == "/"`，没有则第一个非外接盘）`UsedPercent >= 90` → 「启动磁盘已使用 90% 以上，可到清理页释放空间。」Target `clean`。
  - 内存压力 `warn`/`critical` → 「内存压力偏高，关掉不用的 App 会缓解。」Target `status`。
  - 电池 `Capacity > 0 && Capacity < 80` → 「电池健康度 %d%%，可以去 Apple Store 检测一下。」Target `status`。
  - 电池 `Cycles >= 1000` → 「电池已循环 %d 次，可到状态页查看健康度。」Target `status`。
  - 废纸篓 `TrashBytes > 5_000_000_000` → 「废纸篓已超过 5 GB，可以在清理中清空并释放空间。」Target `clean`。
  - 开机 `Uptime >= 7*24h` 且 `TopProcs[0].CPU >= 100` → 「已开机 %d 天，%s 一直占用 %d%% CPU，重启通常可恢复。」Target `status`。
  - `!LogWritable` → 「操作日志写入失败，最近的部分活动可能未被记录。」Target `""`。
- 分区（Sections）：系统状态（机型、芯片、系统、已开机、启动磁盘、内存、电池）、权限（完全磁盘访问）、环境（主机名、界面语言、操作日志目录）、Vole 运行状态（版本、操作日志、失控进程提醒）、安全（系统完整性保护、文件保险箱）。待处理项（Issues）单独放报告顶部，不放进 Sections。
- `Markdown`：`# Vole Doctor Report`，`## 待处理项`（无则「没有发现问题」），随后各分区 `- **Label**: Value`。
- 系统信息读取：`/usr/bin/csrutil status`（含 `enabled` → 已启用；`disabled` → 已关闭；其他/失败 → 未知）；`/usr/bin/fdesetup status`（含 `FileVault is On` → 已启用；`Off` → 已关闭；其他 → 未知）。这两个命令在 app 组装 `DoctorInput` 时注入，core 包不直接执行（保持可测）；用可替换函数 `Status func(ctx) string` 之类，默认实现放 `doctor.DefaultSystemStatus`。
- 日志可写性：`unix.Access(logDir, unix.W_OK)`（目录不存在时看父目录可写或视为不可写——实现取 `os.Stat` + `unix.Access`，目录不存在返回 false）。

#### 5. 关闭外屏 `internal/core/externaldisplay`

```go
type Display struct{ ID uint32; Internal bool }
type Options struct {
    Configure func(id uint32, enabled bool) error
    List      func() []Display
    StatePath string // 持久化已关闭的外屏 ID，崩溃/强退后下次启动恢复
}
type Controller struct{ ... }
func New(o Options) *Controller
func (c *Controller) External() []uint32
func (c *Controller) Off() bool
func (c *Controller) Disable() error   // 关闭全部外屏；持久化；失败回滚已关的
func (c *Controller) Enable() error    // 恢复记录的外屏；删除状态文件
func (c *Controller) Restore() error   // 启动时/退出时：有状态文件就恢复并删除
```

- `Off()`：内存里记录的已关闭集合非空，或状态文件存在。
- `Disable`：`List()` 里 `!Internal` 的 ID；空 → `ErrNoExternal`；逐个 `Configure(id, false)`；成功的写入状态文件（JSON `{"ids":[...]}`，0600）；中途失败则把已关的重新 `Configure(id, true)` 并返回错误。
- `Enable`：取内存集合 ∪ 状态文件里的 ID，逐个 `Configure(id, true)`；全部成功（或该 ID 已不在当前屏幕列表）后清空集合和状态文件。部分失败保留未恢复的 ID 并返回错误。
- `Restore`：只读状态文件；有则按 `Enable` 恢复（不依赖内存），没有则 nil。
- darwin 实现 `configure_darwin.go`：`purego.Dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight")`，`Dlsym("SLSConfigureDisplayEnabled")`，失败再试 `CGSConfigureDisplayEnabled`；签名 `func(display uint32, enabled uint8) int32`（C `bool` 传 0/1）。返回 0 视为成功，非 0 返回错误；符号找不到返回 `ErrUnsupported`。非 darwin 桩返回 `ErrUnsupported`。
- app 启动后调用 `Restore`（后台 goroutine，失败静默）；退出 `OnQuit` 调 `Restore`。

#### 6. 清洁屏幕 `internal/core/cleanscreen` + `internal/features/tools/cleanscreen.go`

核心包 `cleanscreen`（darwin，purego）：

```go
var ErrNotTrusted = errors.New("accessibility not trusted")
func Trusted() bool // AXIsProcessTrusted()
func OpenAccessibilitySettings() // mygo.Shell.OpenExternal(...Privacy_Accessibility)
// BlockKeyboard 吞掉所有键盘/系统功能键事件；按住 Esc 达到 hold 触发 onExit（onExit 可能在主线程调用）。
// 返回 stop 释放事件 tap。未授权或创建失败返回 ErrNotTrusted/其他错误。
func BlockKeyboard(hold time.Duration, onExit func()) (stop func(), err error)
func HideSystemUI() (restore func()) // NSApp presentationOptions: HideDock|HideMenuBar，返回恢复函数
func RaiseWindow(nsWindow uintptr)   // setLevel: 1000 (NSScreenSaverWindowLevel)，collectionBehavior canJoinAllSpaces|fullScreenAuxiliary|stationary
```

- `BlockKeyboard`：`CGEventTapCreate(kCGHIDEventTap=0, kCGHeadInsertEventTap=0, kCGEventTapOptionDefault=0, mask=(1<<10)|(1<<11)|(1<<12)|(1<<14), cb, 0)`；`CFMachPortCreateRunLoopSource` + `CFRunLoopAddSource(CFRunLoopGetMain(), src, kCFRunLoopCommonModes)`；`CGEventTapEnable(tap, true)`；`stop` 禁用并 invalidate。回调：吞掉所有事件（返回 0）；keycode 53（Esc）keyDown 启动 `hold` 定时器，keyUp/停止时取消；定时器到点调 `onExit`。`AXIsProcessTrusted` 为 false 直接返回 `ErrNotTrusted`。
- 界面侧 `CleanScreen` 接口（`features/tools` 定义，默认实现用 mygo + cleanscreen）：

```go
type CleanScreen interface {
    Trusted() bool
    OpenAccessibilitySettings()
    Enter(autoExit time.Duration, blockKeys bool, onExit func()) (blocked bool, err error)
    Exit()
    Active() bool
}
```

- `Enter`：对 `mygo.Screen.Displays()` 每个屏幕创建一个 `mygo.NewWindow`（`Frameless`、`AlwaysOnTop`、`BackgroundColor:"#000000"`、`DisableResize/Move/Minimize/Maximize/Close/FullScreen/Shadow`、`Hidden`、`Position` 为屏幕 Bounds 左上角、宽高为屏幕尺寸）；`Show` 后对 `NativeHandle()` 调 `RaiseWindow`；调 `HideSystemUI`；`blockKeys` 时调 `cleanscreen.BlockKeyboard(1500ms, onExit)`；自动退出 `autoExit > 0` 用定时器调 `onExit`。`Exit`：停定时器、stop tap、销毁所有覆盖窗口、restore system UI。`onExit` 由 tools 包装成主线程 `finishCleanScreen`。
- 覆盖窗口内容：纯黑背景，底部一行小字「屏幕键盘已锁住 · 2 分钟后自动退出 · 按住 Esc 退出」（未拦截键盘时「点击退出」；手动退出时去掉自动退出部分），底部一个白色胶囊按钮「退出」点击即退出。
- 未授权流程：选清洁屏幕时若 `!Trusted()`，不直接进入，打开主窗口并显示说明弹层（`DialogBase`）：标题「清洁屏幕需要辅助功能权限」，正文「清洁屏幕时，Vole 会拦截亮度、音量、听写等功能键，退出后恢复；需要先在系统设置里允许辅助功能。」按钮「打开系统设置」（`OpenAccessibilitySettings`，关弹层）和「暂时跳过」（以 `blockKeys=false` 进入）。授权已给时直接以 `blockKeys=true` 进入。
- 退出/关窗/切 tab 时 `Tools.Close()` 若清洁屏幕激活则 `Exit()`。

#### 7. 复用入口

- **风扇降温**：tools 里调用 `Fan.SetMode`。点击时按当前模式切换：`fan.ModeAuto` → `fan.ModeCool`；`fan.ModeCool`/`fan.ModeMax` → `fan.ModeAuto`。操作在后台 goroutine，完成/失败回主线程 `Redraw`；失败发系统通知「无法切换风扇模式」+ 现有错误文案（复用 `fan` 错误映射）。菜单打开时异步 `Fan.Status` 刷新模式。`NeedsInstall` 时直接由 `SetMode` 触发 osascript 授权（不再额外确认框，菜单点击本身即确认）。
- **AI 工具清理**：`clean.Module` 新增导出方法 `OpenAITools()`：若当前是 `phaseHome`/`phaseResults` 调 `openAI()`；若是 `phaseScanning` 先取消扫描再 `openAI()`；若已在 AI 阶段无操作。app 里 `OpenAI` 回调先 `ctl.ShowMain("clean")` 再 `cleanMod.OpenAITools()`。
- **设置**：`ctl.OpenSettings()`。
- **关于 Vole**：`mygo.App.ShowAboutPanel(mygo.AboutPanelOptions{ApplicationName: "Vole", ApplicationVersion: Version, Credits: i18n.T("清理与系统状态工具，基于 Mole 开源项目")})`。

### 面板 UI（`features/tools/view.go`）

- **网络与测速**（`DialogBase`，宽 560，圆角 20，样式同设置面板）：
  - 标题「网络与测速」+ 关闭按钮。
  - 「网络」区：网卡行（名称 · 类型 · IPv4 · ↓/↑ 速率）、代理行；无数据时「暂无网络数据」；刷新按钮重新取快照。
  - 「测速」区：未测速时按钮「开始测速」；测速中显示「测速中…」+「取消」；完成后四格结果：下载（Mbps）、上传（Mbps）、延迟（ms）、负载延迟（ms）；失败显示「测速失败：…」+「重试」。
  - 关闭面板取消进行中的测速/快照请求。
- **系统诊断**（`DialogBase`，宽 600，可滚动）：
  - 标题「系统诊断」+ 关闭；加载中「正在检查…」；失败显示错误 +「重试」。
  - 顶部「待处理项」：每条 Issue 显示标题/说明，`Target` 非空时带「前往」按钮（`clean` → `ShowMain("clean")`，`status` → `ShowMain("status")`，`settings` → `OpenFDA`），无问题时「没有发现问题」。
  - 其余 Sections 用现有 `row` 风格列出 Label/Value。
  - 底部按钮：「重新扫描」「复制报告」（`mygo.Clipboard.WriteText(report.Markdown)` 并短暂显示「已复制」）、「显示操作日志」（`OpenLog`）。
- 关闭弹层（遮罩/Esc）时取消后台请求。

### 数据来源与 app 组装（`internal/app/app.go`）

- 创建：`keepAwake := keepawake.New(...)`；`desktopIcons := desktopicons.New(nil)`；`extDisplay := externaldisplay.New(...)`（`List` 从 `mygo.Screen.Displays()` 映射）；`speed := speedtest.New(nil)`；`cleanMod := clean.New(...)` 保留引用。
- `Snapshot`：用现有 `stat`（`corestatus.Shared`）包一个 `firstSnapshot(ctx)`：`Watch(ctx, 1s, emit)` 取第一帧后取消，最多 5s。
- `DoctorInput`：`Snapshot` 取帧 + `sysenv.Probe()` + `unix.Access(logDir, W_OK)` + 设置里的语言/失控进程开关 + `board.Report()` 数量 + `doctor.DefaultSystemStatus(ctx)`。
- `Notify`：`shell` 需要导出一个发通知函数或 tools 自己调 `mygo.NewNotification`（复用 `showNotification` 逻辑；tools 包自己实现同名小函数）。
- `shell.Options.Tools = func(ctl shell.Controller) shell.Tools { ... }`；`MenuBar.Panel` 里 `menubar.Options.Quick` 返回 4 个快捷动作（引用同一个 tools 实例；`tools` 在 `newShell` 里先建，`startMenuBar` 后建面板，时序成立）。
- 退出：`mygo.App.OnBeforeQuit` 里除 `fanMgr.Close()` 外调用 `toolsInst.OnQuit()`（恢复外屏/退出清洁屏幕/停常亮）。
- `menubar.Panel` 的 `Quick` 在测试里可为 nil（现有测试不传，保持兼容）。

### i18n 与文档

- 所有新文案走 `i18n.T/Tf` 字面量；`en.go`、`ko.go` 补齐。复用已有 key（如「设置」「风扇」「自动」「降温」「已授权」「未授权」「未知」等）前先查重。
- `README.md`、`README.zh-CN.md` 功能列表新增一条「快捷工具 / 菜单」说明：Logo 菜单与菜单栏面板快捷按钮，列出保持常亮、清洁屏幕、关闭外屏、隐藏桌面、网络与测速、运行诊断。

### 测试

- core 包各自 `*_test.go`：keepawake（假时钟/AfterFunc 测开始、重新计时、到点停止、切换模式、Stop）、desktopicons（假 runner 测读写命令与错误）、speedtest（样例 JSON、错误码、缺少 responsiveness）、externaldisplay（假 Configure/List/临时 StatePath 测关闭/恢复/回滚/Restore）、doctor（各阈值边界、Markdown、无快照）。
- `features/tools`：用假后端 + `ui.Tester` 测：点 Logo 开菜单显示全部菜单项（无「检查更新」）、点外部关闭、保持常亮选时长/模式/停止、清洁屏幕未授权弹层与「暂时跳过」、隐藏桌面切换通知、风扇降温切换、外屏无外屏置灰、网络面板测速成功/失败/取消、诊断面板加载与复制/前往、AI/设置/关于回调；`cleanscreen` 真实实现不参与 UI 测试。
- `features/menubar`：`Quick` 按钮渲染与点击回调。
- `shell`：无 Tools 时保持原行为；有 Tools 时 Logo 可点、切 tab/开设置/关窗会 Close。
- `clean`：`OpenAITools` 各阶段行为。
- 全部 `go test ./...`、`go vet ./...`。

### 风险与限制

- 关闭外屏依赖私有 SkyLight API，macOS 更新可能失效；失败时菜单显示错误通知，不崩溃。
- 清洁屏幕的按键拦截依赖辅助功能权限；未授权时只锁界面不拦键，弹层里已说明。事件 tap 回调运行在主 RunLoop，退出统一回主线程。
- 隐藏桌面需要重启 `WindowManager`，屏幕会闪一下；`killall` 失败不视为错误。
- 保持常亮不覆盖合盖场景，界面文案不承诺合盖。
- `networkQuality` 耗时约 20–60 秒，可取消；同一时间只跑一个测速。
