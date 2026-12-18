# 菜单栏常驻读数（首批：网速 / CPU / 温度 / 内存）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在菜单栏图标右侧常驻显示双行分块读数：网速（↑/↓）、CPU 占用、CPU 温度（CPU 最高，标签 `SEN`）、内存占用；数值大、标签小，块间完整竖线，默认关闭，设置里可开关。

**Architecture:** 用 `Tray.SetIcon` 画一张 template PNG（图标 + 竖线 + 各指标块），避开 mygo `SetTitle` 的单字号/单行限制。采样器各自独立：`core/netrate`（`netstat -ibdnW`）、`core/status/cpumem`（Mach `host_statistics`）、已有 `thermal.Shared()`。`features/menubar.Readout` 每秒采样、排版、渲染 PNG，经 `task.Stream` 在主线程更新图标；`shell` 统一处理读数图片与失控进程提醒图标的优先级。

**Tech Stack:** Go 1.27.3、`github.com/egoist/mygo v0.11.1`、`github.com/ebitengine/purego v0.11.1`、`golang.org/x/image v0.46.0`、`golang.org/x/sys v0.49.0`。

**Spec:** `docs/superpowers/specs/2026-12-18-menu-bar-readout-design.md`

## Global Constraints

- 不修改 `third_party/mole`。
- 默认全部关闭；没有开启任何段位时不启动采样、不跑命令、不读传感器。
- 不修改 mygo 版本；菜单栏读数用 `Tray.SetIcon` 的模板 PNG 实现。
- 首批只开放：`net-both`、`net-down`、`net-up`、`cpu-usage`、`cpu-temp`、`mem`。
- 数值字体 8.5pt、标签字体 6pt（2x 图片下分别为 17px / 12px）；图片高 36px（18pt × 2）。
- 每个块之间、图标与首块之间都要有贯穿图片高度的完整竖线；末块后不加。
- 所有新增中文字面量必须补 `internal/i18n/en.go` 和 `ko.go`。
- 不要提交/推送，除非用户明确说「提交」；保留工作区已有无关改动。

## Review Focus

- `netstat` 链路行 Address 列为空（lo0）或 MAC（en0）时字段偏移不同：解析必须按尾部 8 个数字字段取 Ibytes/Obytes，不能按固定下标。
- 计数器回绕/重置、接口消失再出现、VPN 默认路由为隧道：不得产生负速率或把物理网卡与隧道重复相加。
- CPU 第一次采样没有基线、uint32 tick 回绕、内存 `inactive+free` 口径：不得显示假 0% 或溢出。
- 读数图标与失控进程提醒图标互相覆盖：提醒优先；提醒解除后恢复最新读数图片；关闭读数后恢复基础图标。
- 没有系统字体、字体解析失败、图片解码失败：不能 panic，也不能把原图标清空。

---

### Task 1: 设置字段与规范化

**Files:**
- Modify: `internal/core/settings/settings.go`
- Test: `internal/core/settings/settings_test.go`

**Interfaces:**
- Produces: `Settings.MenuBar []string`（`json:"menuBar,omitempty"`）
- Produces: `const MenuBarNetBoth = "net-both"`, `MenuBarNetDown = "net-down"`, `MenuBarNetUp = "net-up"`, `MenuBarCPUUsage = "cpu-usage"`, `MenuBarCPUTemp = "cpu-temp"`, `MenuBarMem = "mem"`
- Produces: `func NormalizeMenuBar(items []string) []string`

- [ ] **Step 1: 写失败测试** 在 `internal/core/settings/settings_test.go` 增加 `TestNormalizeMenuBar`：输入 `[]string{"mem","unknown","cpu-temp","net-up","net-both","mem"}` 期望 `[]string{"net-both","cpu-temp","mem"}`；输入 `{"net-down","net-up"}` 期望 `{"net-down"}`；输入 `nil`/空期望 nil；输入 `{"cpu-usage","mem"}` 保持 `{"cpu-usage","mem"}`；再验证 `Save`/`Load` 往返 `MenuBar`，空值不写入 JSON。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/core/settings -run TestNormalizeMenuBar -v`，期望编译失败/未定义。
- [ ] **Step 3: 实现** 在 `Settings` 加 `MenuBar` 字段；定义六个常量和 `NormalizeMenuBar`：忽略未知 ID、去重、网速按 `net-both > net-down > net-up` 取一个，输出固定顺序 `[net, cpu-usage, cpu-temp, mem]`，空时返回 nil。
- [ ] **Step 4: 运行测试** `go test ./internal/core/settings -v`，全部通过。

### Task 2: `internal/core/netrate` 采样器

**Files:**
- Create: `internal/core/netrate/netrate.go`
- Test: `internal/core/netrate/netrate_test.go`

**Interfaces:**
- Produces: `type Counter struct { Name string; In, Out uint64 }`
- Produces: `type Rate struct { Down, Up float64; Valid bool }`
- Produces: `type Reader interface { Read(ctx context.Context) ([]Counter, error) }`
- Produces: `func NewSampler() *Sampler`
- Produces: `func (s *Sampler) Sample(ctx context.Context) (Rate, error)`
- 测试用内部构造：`func newSampler(r Reader, route func(context.Context) (string, error), now func() time.Time) *Sampler`

- [ ] **Step 1: 写失败测试** 覆盖：`parseNetstat` 处理 lo0 无 Address、en0 有 MAC、带 `*` 接口名、忽略地址行；`keepIface` 过滤 `lo/awdl/utun/llw/bridge/gif/stf/xhc/anpi/ap` 前缀；首次 `Sample` 返回 `Valid=false`；第二次按经过时间算 Down/Up；`cur < prev` 增量记 0；接口消失再出现按新基线；默认路由为 `utun3` 时只统计 `utun3`，路由缓存 10 秒；`route` 失败时汇总保留接口；Reader 错误原样返回。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/core/netrate -v`。
- [ ] **Step 3: 实现** `parseNetstat` 取含 `<Link#` 的行，接口名去尾 `*`，按行尾 8 个数字字段解析 `Ibytes`（倒数第 6 个）和 `Obytes`（倒数第 3 个）；生产 Reader 执行 `/usr/sbin/netstat -ibdnW`；默认路由执行 `/sbin/route -n get default` 解析 `interface:`；`Sampler` 保存全部接口上次计数，`Sample` 按 `now` 差求速率，`cur < prev` 记 0，缺少上次记录则本次不计；隧道路由只统计该接口，否则过滤噪声后汇总。
- [ ] **Step 4: 运行测试** `go test ./internal/core/netrate -v`，全部通过。

### Task 3: `internal/core/status/cpumem` 采样器

**Files:**
- Create: `internal/core/status/cpumem/cpumem.go`
- Create: `internal/core/status/cpumem/read_darwin_arm64.go`
- Create: `internal/core/status/cpumem/read_other.go`
- Test: `internal/core/status/cpumem/cpumem_test.go`

**Interfaces:**
- Produces: `type Reading struct { CPUPercent, MemPercent float64 }`（`< 0` 表示本次读不到）
- Produces: `func NewSensor() *Sensor`
- Produces: `func (s *Sensor) Read() Reading`
- 测试用内部构造：`func newSensor(read func() (raw, error), now func() time.Time) *Sensor`

- [ ] **Step 1: 写失败测试** 用假 `read`/`now` 覆盖：首次 `Read` CPUPercent 为 -1、MemPercent 按 `total-(free+inactive)*pageSize` 计算；1 秒后第二次 `Read` 按 tick 差值算 CPU%；uint32 回绕正确；1 秒内缓存不重复调用 `read`；`read` 报错返回 -1/-1；`total=0` 或 `pageSize=0` 时 MemPercent 为 -1；内存可用大于 total 时钳到 0%。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/core/status/cpumem -v`。
- [ ] **Step 3: 实现** `cpumem.go` 放结构、缓存、`cpuPercent`/`memPercent` 纯函数；`read_darwin_arm64.go` 用 purego 绑定 `/usr/lib/libSystem.B.dylib` 的 `mach_host_self`、`host_statistics`，CPU 用 `HOST_CPU_LOAD_INFO=3` 4 个 uint32，内存用 `HOST_VM_INFO=2` 结构 `4×uint32 + [44]byte`、count `0xf`，pagesize 用 `os.Getpagesize()`，总量用 `unix.SysctlUint64("hw.memsize")`；`read_other.go` 用 `//go:build !(darwin && arm64)` 返回错误。
- [ ] **Step 4: 运行测试** `go test ./internal/core/status/cpumem -v`，全部通过；真机可再跑 `go test ./internal/core/status/cpumem -run TestReal -v`（若实现可选真机测试）。

### Task 4: 读数块排版（纯函数）

**Files:**
- Create: `internal/features/menubar/readout.go`
- Test: `internal/features/menubar/readout_test.go`

**Interfaces:**
- Produces（包内）：`type block struct { Top, Bottom string; BottomValue bool; StableTop, StableBottom string }`
- Produces（包内）：`type readoutReading struct { NetDown, NetUp float64; NetOK bool; CPUPercent, CPUTemp, MemPercent float64 }`
- Produces（包内）：`func blocksFor(items []string, r readoutReading) []block`

- [ ] **Step 1: 写失败测试** 覆盖：空 items 返回 nil；`net-both` 上 `↑...`、下 `↓...` 且 `BottomValue=true`；`net-up`/`net-down` 下行是 `NET` 标签且 `BottomValue=false`；`cpu-usage` 上百分比、下 `CPU`；`cpu-temp` 上温度、下 `SEN`；`mem` 上百分比、下 `MEM`；`NetOK=false` / CPUPercent<0 / CPUTemp<=0 / MemPercent<0 时省略对应块；顺序固定为网速 → CPU 占用 → CPU 温度 → 内存；`formatRate` 的 B/K/M/G 与固定宽度模板（如 `888.8M/s`）；`formatPercent`/`formatTemp`。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/features/menubar -run TestBlocksFor -v`。
- [ ] **Step 3: 实现** `blocksFor` 只依赖 `settings.NormalizeMenuBar` 和 `readoutReading`；`formatRate` 用十进制单位，`<1000` 用 `%.0fB/s`，否则缩放到 K/M/G 用 `%.1f` 加单位并处理四舍五入进位；百分比 `%.0f%%`，温度 `%.0f°C`；每块填稳定宽度模板（网速 `888.8M/s`、百分比 `100%`、温度 `125°C`）。
- [ ] **Step 4: 运行测试** `go test ./internal/features/menubar -run TestBlocksFor -v`，通过。

### Task 5: 模板 PNG 渲染器

**Files:**
- Create: `internal/features/menubar/render.go`
- Test: `internal/features/menubar/render_test.go`

**Interfaces:**
- Produces（包内）：`func renderStatus(icon []byte, blocks []block) ([]byte, error)`
- Produces（包内）：`func loadFaces(paths []string) (faces, error)`；`type faces struct { value, label font.Face }`
- 常量：`statusHeight = 36`、`statusIconSize = 32`、`statusValueSize = 17`、`statusLabelSize = 12`、`statusGap = 4`、`statusPad = 3`

- [ ] **Step 1: 写失败测试** 若 `loadFaces` 找不到字体则跳过。调用 `renderStatus(TrayIcon, blocks)` 覆盖：返回 PNG 解码后高度 36；宽度随块数增加；图片中有 `len(blocks)` 列从上到下（留 2px 边距）alpha 连续非零（图标后一条 + 每两块之间一条）；末块后没有竖线列；文字非空（存在 alpha>0 像素）；空 blocks 返回 nil, nil；`loadFaces([]string{"/nonexistent"})` 返回错误；`statusLabelSize < statusValueSize`。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/features/menubar -run TestRender -v`。
- [ ] **Step 3: 实现** `render.go`：`sync.OnceValues` 加载 `/System/Library/Fonts/SFNS.ttf`，失败回退 `SFNSMono.ttf`；`opentype.NewFace` 建 value 17px / label 12px；PNG 解码图标（32×32）画在左侧垂直居中；每块宽度 = max(测量 Top, Bottom, StableTop, StableBottom)，两行居中绘制；上行用 value 字体，下行按 `BottomValue` 选 value 或 label；竖线用 alpha≈120 的 1px 列从 y=2 到 h-3；返回 PNG。
- [ ] **Step 4: 运行测试** `go test ./internal/features/menubar -run TestRender -v`，通过。

### Task 6: `menubar.Readout` 采样循环

**Files:**
- Modify: `internal/features/menubar/readout.go`
- Test: `internal/features/menubar/readout_test.go`

**Interfaces:**
- Produces: `func NewReadout(setIcon func([]byte) error) *Readout`
- Produces: `func (r *Readout) Init(tasks *task.Runner)`
- Produces: `func (r *Readout) SetItems(items []string)`
- 测试用内部构造：`func newReadout(setIcon func([]byte) error, deps readoutDeps) *Readout`，`type readoutDeps struct { newSampler func() netSampler; newCPUMem func() cpuMemReader; readThermal func() thermal.Reading; interval time.Duration }`

- [ ] **Step 1: 写失败测试** 用 fake sampler/cpumem/thermal 与 `interval=10ms`：`SetItems(nil)` 调用 `setIcon(nil)` 且不启动 stream；`SetItems([]string{"cpu-temp"})` 首帧渲染并 `setIcon` 非空 PNG；相同排版不重复调用 `setIcon`；改为空清空图片；切换 items 后立即重新采样（旧 stream 被取消）；首次网速无效时网络块省略、下一帧有效后出现。用 `task.NewRunner` + 手动主线程队列 drain。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/features/menubar -run TestReadout -v`。
- [ ] **Step 3: 实现** `Readout` 保存 `items`、`tasks`、`lastKey`/`haveKey`；默认 deps 用 `netrate.NewSampler()`、`cpumem.NewSensor()`、`thermal.Shared().Read`、`time.Second`；`SetItems` 规范化，空则 `tasks.Cancel("readout")` + `setIcon(nil)`；非空用 `task.Stream(r.tasks, "readout", ...)`：每轮按 items 调对应采样器，`blocksFor`，key 为块内容序列化；key 变化才 `renderStatus(TrayIcon, blocks)` 并 `emit`；主线程回调 key 变化才 `setIcon(png)`（无块时 png 为 nil）。
- [ ] **Step 4: 运行测试** `go test ./internal/features/menubar -run TestReadout -v`，通过。

### Task 7: 外壳接线与图标优先级

**Files:**
- Modify: `internal/shell/shell.go`
- Modify: `internal/shell/alerts.go`
- Test: `internal/shell/menubar_test.go`

**Interfaces:**
- Produces: `type Readout interface { Init(tasks *task.Runner); SetItems(items []string) }`
- Produces: `MenuBar.Readout func(setIcon func([]byte) error) Readout`、`MenuBar.ReadoutItems func() []string`
- Produces: `Controller.SetMenuBar(items []string)`、`(*Shell).SetMenuBar(items []string)`
- 包内：`func trayIcon(alerting bool, alertIcon, readoutIcon, base []byte) ([]byte, bool)`

- [ ] **Step 1: 写失败测试** `package shell` 测试 `trayIcon`：alerting=true 返回 alert 非 template；alerting=false 且有 readoutIcon 返回 readout template；都没有返回 base template；`Shell{readout: stub}` 调 `SetMenuBar` 转发；`Shell.SetAlerts(false)`/`refreshAlerts` 不破坏读数优先级（用 `trayIcon` 断言）。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/shell -run 'TestTrayIcon|TestSetMenuBar' -v`。
- [ ] **Step 3: 实现** `shell.go` 加 `Readout` 接口、`MenuBar` 两个字段、`Shell.readout`/`readoutIcon` 字段；`startMenuBar` 在 tray 建好后设置 `s.tray`，构造 readout + `task.NewRunner(s.post)` 并 `Init`/`SetItems(ReadoutItems())`；`setReadoutIcon(png)` 保存并在非 alerting 时 `applyIcon`；`applyIcon` 用 `trayIcon` 选图并调用 `tray.SetIcon`；`alerts.go` 的 `refreshAlerts` 状态切换改为调用 `applyIcon`，保持 tooltip 逻辑不变。
- [ ] **Step 4: 运行测试** `go test ./internal/shell -run 'TestTrayIcon|TestSetMenuBar' -v`，通过。

### Task 8: 设置面板、app 装配、i18n、README

**Files:**
- Modify: `internal/features/settings/settings.go`
- Modify: `internal/app/app.go`
- Modify: `internal/i18n/en.go`
- Modify: `internal/i18n/ko.go`
- Modify: `README.md`
- Modify: `README.zh-CN.md`
- Test: `internal/features/settings/menubar_test.go`

**Interfaces:**
- Produces: `settings.Options.MenuBar func(items []string)`
- `app.go`：`bar.Readout = func(set func([]byte) error) shell.Readout { return menubar.NewReadout(set) }`；`bar.ReadoutItems` 从 `corestore.Load(prefsPath)` 读并 `NormalizeMenuBar`；`settings.Options{MenuBar: ctl.SetMenuBar}`。

- [ ] **Step 1: 写失败测试** 新 `internal/features/settings/menubar_test.go`：harness 增加 `MenuBar` 回调和记录；断言默认全关；点「CPU 占用」「内存占用」「↓↑」后设置文件 `MenuBar` 为 `["net-both","cpu-usage","mem"]` 且回调触发；点「仅下行」切换网速；再点「CPU 占用」移除；点「关闭」清空网速；`Open` 读回已保存项；写文件失败时显示「保存设置失败：」且状态不变。
- [ ] **Step 2: 运行测试确认失败** `go test ./internal/features/settings -run TestMenuBar -v`。
- [ ] **Step 3: 实现** `Panel` 加 `menuBar []string`、`menuBarErr string`；`Open` 读取 `NormalizeMenuBar(s.MenuBar)`；`View` 在 `langRow` 后加 `menuBarRow`；`menuBarRow` 用 `row(... extra ...)` 画网速分段（关闭/↓↑/仅下行/仅上行）和 chip（CPU 占用/CPU 温度/内存占用），选中态绿色；点击经 `store.Update` 写 `s.MenuBar` 并调 `Options.MenuBar`；`app.go` 装配；补 `en.go`/`ko.go` 新文案；README 中英文补充首批常驻读数和采集说明。
- [ ] **Step 4: 运行测试** `go test ./internal/features/settings -run TestMenuBar -v`；`go test ./internal/i18n -v`；`go test ./...` 全量通过。

## Verification

- `go test ./internal/core/settings ./internal/core/netrate ./internal/core/status/cpumem ./internal/features/menubar ./internal/features/settings ./internal/shell ./internal/i18n -v`
- `go test ./...`
- 可选真机：`VOLE_START_TAB=status go run .` 打开设置 → 勾选网速/CPU/温度/内存，观察菜单栏两行块、小标签、竖线；关掉全部恢复原图标。
