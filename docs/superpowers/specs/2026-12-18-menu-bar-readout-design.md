# 菜单栏常驻读数（多段组合）设计

日期：2026-12-18
状态：待确认
取代：`2026-12-15-menu-bar-net-rate-design.md`（单一网速标题）

## 意图

在菜单栏图标右侧常驻显示实时读数，不点开面板也能看到。第一批包括：

- 网速（上下行同时显示）
- CPU 温度、GPU 温度、内置 SSD 温度
- 风扇转速、GPU 占用、整机功耗
- CPU 占用、内存占用
- 电池电量、磁盘已用

**本次先实现：网速、CPU 占用、CPU 温度（CPU 各传感器最高值）、内存占用**；其余段位按同一套块结构后续迭代开放。所有段位在设置里单独开关，默认全部关闭。开启后才产生采样开销，不常驻 Mole status 进程。

## 目标

- 菜单栏标题每秒刷新，按双行分块显示多个可独立开关的指标。
- 温度/风扇/GPU/功耗直接复用现有用户态传感器（`thermal.Shared()`、`hw.Shared()`），零额外进程、无 root。
- 其余段位用轻量采样器：CPU/内存走 Mach `host_statistics`（进程内），网速读 `netstat -ibdnW`，电池读 `pmset -g batt`，磁盘用现有 `sysenv.DiskUsage`。
- 设置改动立即生效并持久化；默认关闭。
- 英文、韩文界面同步翻译；README 中英文同步说明。

## 非目标

- 按进程流量排行、连接/监听端口列表、历史曲线。
- 蓝牙外设电量（偏小众，`btbattery` 留待以后）。
- 磁盘读写速率、健康分、进程数（健康分/进程数仍依赖 Mole status，不做常驻）。
- 电池温度常驻显示（已确认只放在面板电池卡片 Footer）。
- 与状态页 Finder 口径完全一致的磁盘百分比（见「磁盘已用」）。
- 修改 `third_party/mole`。

## 已验证事实

- 本机（MacBook Pro M5 / macOS 27，非 root）`thermal.Shared().Read()` 可读 CPU、SSD、电池温度；`hw.Shared().Read()` 可读 GPU 温度、GPU 占用、风扇转速、整机功耗。两者均为 1 秒缓存单例，注释已写明「状态叠加与菜单栏读数共用一次枚举与缓存」。
- 状态 tab / 面板只在可见时采集；本功能不能依赖 `status.Shared` 常驻（会让 Mole status 常驻：实测约 0.5% CPU、25MB 内存，每 30 秒完整采集）。
- 命令成本：`netstat -ibdnW` 约 8ms，`pmset -g batt` 约 11ms，`sysenv.DiskUsage("/")`（statfs）亚毫秒，`route -n get default` 约 3ms（缓存 10 秒）。
- 菜单栏图标只有一个图像槽位（`mygo.Tray.SetIcon`，mygo 会把图片按 18pt 高缩放）；`SetTitle` 只能单字号、单行，且 mygo v0.11.1 不暴露字号/多行选项。
- 用模板 PNG 画「图标 + 双行分块」可行：本机原型按 2x 渲染 36px 高图片，上行数值 9pt、下行标签 7pt，半粗体，图标与块间画贯穿全高的竖线，文字和竖线都清晰；图片只用 alpha，系统按菜单栏深浅色着色。
- 菜单栏高度 22pt；图标高度按 mygo 的约定用 18pt。
- `i18n` 测试要求源码里每条中文字面量都有英文、韩文译文。

## 方案对比

1. **复用 `status.Shared`**：把菜单栏作为常驻订阅者，所有指标一次拿全。实现最少、数字与状态页一致；但常驻 Mole status 进程（0.5% CPU / 25MB），与「只在需要时采集」冲突，放弃。
2. **轻量自采 + 多段组合器（采用）**：温度/风扇/GPU/功耗直接调现有传感器单例；其余用进程内 Mach 调用或低成本命令；各段只提供数值/标签，由同一个渲染器合成一张菜单栏图标图片。
3. **每段各持一个 `Readout`**：会每秒互相覆盖图标，且无法保证顺序与固定宽度，放弃。
4. **改 mygo 暴露多行/混合字号标题**：能给原生文字，但需要改第三方依赖并发版；本功能用模板图片即可做到同样效果且不动 mygo，放弃。

## 设计

### 段位与数据源

段位 ID 稳定、写进设置；标题按固定顺序排列（与下方表格顺序一致）：

| 段位 ID | 设置里名称 | 数据源 | 刷新 | 标题示例 |
|---|---|---|---|---|
| `net-both` | 网速（上下行同时显示，**首批**） | `core/netrate`（`netstat -ibdnW`） | 1s | `↑ 1.2 M/s` / `↓ 300 K/s` |
| `cpu-usage` | CPU 占用（**首批**） | `core/status/cpumem`（Mach `host_statistics`） | 1s | `12%` / `CPU` |
| `cpu-temp` | CPU 温度（**首批**） | `thermal.Shared()`（HID，CPU 传感器最高值） | 1s | `37°C` / `SEN` |
| `gpu-usage` | GPU 占用 | `hw.Shared()`（IOAccelerator） | 1s | `12%` / `GPU` |
| `gpu-temp` | GPU 温度 | `hw.Shared()`（SMC `Tg*`） | 1s | `60°C` / `GPU` |
| `disk-temp` | SSD 温度 | `thermal.Shared()`（HID NAND） | 1s | `32°C` / `SSD` |
| `fan` | 风扇转速 | `hw.Shared()`（SMC `F0Ac`） | 1s | `1200RPM` / `FAN` |
| `power` | 整机功耗 | `hw.Shared()`（SMC `PSTR`） | 1s | `12.3W` / `PWR` |
| `mem` | 内存占用（**首批**） | `core/status/cpumem`（Mach `host_statistics`） | 1s | `63%` / `MEM` |
| `disk-used` | 磁盘已用 | `sysenv.DiskUsage("/")` | 30s | `32%` / `DISK` |
| `battery` | 电池电量 | `core/status/battstat`（`pmset -g batt`） | 5s | `80%⚡` / `BAT` |

本次设置只暴露标了**首批**的段位；其余段位的数据源与块样式保留，后续迭代再加开关和采样器。

### 采样器

**`internal/core/netrate`**（沿用网速设计）

- `Reader` 接口返回 `[]Counter{Name, In, Out uint64}`；生产实现执行 `/usr/bin/netstat -ibdnW`，只解析 `Network` 列为 `<Link#N>` 的链路级行，接口名去掉末尾 `*`。
- `Sampler.Sample()` 按实际经过时间求速率：首次只建基线（返回 0）；`cur < prev` 视为计数器重置，增量记 0；接口消失再出现按新基线处理。
- 过滤与 Mole 对齐：跳过 `lo`、`awdl`、`utun`、`llw`、`bridge`、`gif`、`stf`、`xhc`、`anpi`、`ap` 前缀。
- 默认路由：`route -n get default` 读 `interface:`，缓存 10 秒；若默认路由是隧道（`utun`/`tun`/`ipsec`/`ppp`），只取该隧道计数；否则汇总所有保留接口。
- 读失败返回错误，本次不产生网速值。

**`internal/core/status/cpumem`**

- `Sensor` 单例（`Shared()`），1 秒缓存，返回 `Reading{CPUPercent, MemPercent float64}`（`< 0` = 本次读不到）。
- 通过 `purego` 绑定 `/usr/lib/libSystem.B.dylib` 的 `mach_host_self`、`host_statistics`；host port 缓存复用。
- CPU：`host_statistics(host, HOST_CPU_LOAD_INFO=3, ...)` 读 4 个 uint32 tick（user/system/idle/nice）；保存上次 tick，用 uint32 差值算 `(user+system+nice)/total*100`。首次调用只建基线，返回 -1；之后每秒一次。公式与 Mole/gopsutil 一致。
- 内存：`host_statistics(host, HOST_VM_INFO=2, ...)` 取 `free_count`、`inactive_count`（结构前四个 uint32 后补 44 字节，与 gopsutil 一致）；`available = (inactive + free) * pagesize`，`used = hw.memsize - available`，`percent = used / total * 100`。pagesize 用 `os.Getpagesize()`，总量用 `unix.SysctlUint64("hw.memsize")`。公式与 Mole/gopsutil 一致。
- 非 `darwin && arm64` 返回 -1。

**`internal/core/status/battstat`**

- `Sensor` 单例，5 秒缓存；执行 `/usr/bin/pmset -g batt`。
- 解析首行 `AC Power` / `Battery Power` 与电池行 `<n>%; <状态>`；返回 `Reading{Present bool, Percent float64, Charging bool}`（无电池时 `Present=false`）。
- 状态含 `charging` 时 `Charging=true`；`discharging` / `charged` / `AC attached; not charging` 均不算充电。
- 输出与系统语言无关（固定英文关键词）；解析失败时 `Present=false`，不显示该段。

**磁盘已用**

- 复用 `sysenv.DiskUsage("/")`：`UsedPercent = (Total - Free) / Total * 100`，30 秒缓存。
- 口径是 statfs（`Total - Bavail`）；与状态页使用 Finder/diskutil 修正后的口径可能差约 1%，不在本功能里追求完全一致。

**已有传感器**

- 仅在对应段位开启时调用：有温度段调用 `thermal.Shared().Read()`；有 GPU 占用/GPU 温度/风扇/功耗段调用 `hw.Shared().Read()`。两者内部 1 秒缓存，与状态页共用。
- 读不到（温度为 0、`GPUUsage < 0`、`FanCount == 0`、功耗为 0）时该段视为不可用，不显示 `0°C` / `0 RPM` 等假值。

### 双行分块图标

菜单栏不用文字标题（`SetTitle` 只能单字号、单行），而是用 `Tray.SetIcon(png, true)` 画一张模板 PNG：mygo 会把图片按 18pt 高缩放。图片从左到右是 Vole 图标、竖线、若干指标块、块间竖线。示意（首批四个块）：

```
🐭 │ ↑ 1.2 M/s │ 12% │ 37°C │ 63%
   │ ↓ 300 K/s │ CPU │ SEN  │ MEM
```

- 图片按 2x 渲染：36px 高（18pt × 2），宽度按内容测量；文字用系统字体 `/System/Library/Fonts/SFNS.ttf`（`golang.org/x/image/font/opentype`），读不到时退回 `/System/Library/Fonts/SFNSMono.ttf`；两个字体都读不到时保留原图标，不显示读数。
- 字号：网速数值 9pt（18px @2x）；CPU 占用、CPU 温度、内存占用的上行数值稍大，10pt（20px @2x）；下行标签（`CPU`、`SEN`、`MEM` 等）7pt（14px @2x），比数值小。网络块的下行 `↓ 300 K/s` 是数值，和上行同字号。
- 字重：SFNS.ttf 是可变字体，但 `opentype` 不暴露字重轴；用极小水平偏移（≈0.7px @2x）重绘一遍文字模拟半粗体，贴近系统菜单栏其他读数的观感。
- 每个块：宽度 = max(上行宽, 下行宽)，两行各自在块内水平居中（网络块上下两行左对齐）；上行与下行之间留至少 2px 空隙。
- 图标：把 `MenuBar.Icon` 的 PNG 缩放到 16pt（32px @2x）画在左侧，垂直居中；整张图作为 template，系统只取 alpha 并按菜单栏深浅色着色。
- 竖线：2px（@2x，即 1pt）宽、alpha≈190 的像素直线，贯穿整张图的高度；图标与首块之间、每两个块之间各画一条，末块后不画。块与竖线之间留 2px 固定间距。
- 块顺序固定为：网速 → CPU 占用 → CPU 温度 → GPU 占用 → GPU 温度 → SSD 温度 → 风扇 → 功耗 → 内存 → 磁盘 → 电池；本次实现只产生前四个块（网速、CPU 占用、CPU 温度、内存），其余后续加入。未开启或读不到数值的块整块省略；一个块都没有时清空图片，恢复原图标。
- 同一帧文本与上一帧相同时不重新渲染、不调用 `SetIcon`。

首批块映射：

| 块 | 上行 | 下行 |
|---|---|---|
| 网速 | `↑ 1.2 M/s` | `↓ 300 K/s` |
| CPU 占用 | `12%` | `CPU` |
| CPU 温度（取 CPU 各传感器最高值） | `37°C` | `SEN` |
| 内存占用 | `63%` | `MEM` |

后续段位按同一规则：GPU 占用 `12%`/`GPU`、GPU 温度 `60°C`/`GPU`、SSD 温度 `32°C`/`SSD`、风扇 `1200RPM`/`FAN`、功耗 `12.3W`/`PWR`、磁盘 `32%`/`DISK`、电池 `80%⚡`/`BAT`。

- 数值格式沿用统一宽度，避免每秒刷新时块宽抖动：
  - 百分比：整数 + `%`，数字部分补到 3 个字符宽；温度：整数 + `°C`，数字部分补到 3 个字符宽。
  - 风扇：整数 + `RPM`，数字部分补到 4 个字符宽；功耗：`%.1fW`，数字部分补到 5 个字符宽。
  - 网速：十进制紧凑单位 `B/s` / `K/s` / `M/s` / `G/s`，数值与单位之间加空格（如 `1.2 M/s`、`300.0 K/s`）；块宽用 `↑ 888.8 M/s` 等稳定模板占位，避免每秒抖动。

### 图标协调

- `Shell` 保存当前读数图片 `readoutIcon []byte`（nil = 没有读数）与提醒状态 `alerting`。
- 菜单栏图标优先级：`alerting` → 提醒图标；否则 `readoutIcon != nil` → 读数图片；否则基础图标 `MenuBar.Icon`。
- `Readout` 只通过回调更新 `readoutIcon`，由 `Shell` 统一调用 `tray.SetIcon`；读数为空时清掉 `readoutIcon` 并恢复基础图标。
- 提醒状态变化时也走同一优先级，不会把读数图片误恢复成基础图标。

### 设置

- `core/settings.Settings` 新增 `MenuBar []string`（`json:"menuBar,omitempty"`）；零值/空 = 全部关闭。值为上表段位 ID；读取时去重、忽略未知 ID，旧版本保存的 `net-down` / `net-up` 归一成 `net-both`。
- `core/settings` 导出首批段位 ID 常量与 `NormalizeMenuBar([]string) []string`；首批只接受 `net-both`、`cpu-usage`、`cpu-temp`、`mem`，其余 ID 暂忽略。
- 设置面板新增「菜单栏显示」一行（放在「开机自动启动」之前或之后均可）：
  - 标题「菜单栏显示」，说明「在菜单栏图标右侧常驻显示实时读数；每个指标为上下两行的小块，块间以竖线分隔，选得越多占用宽度越大」。
  - 四个选项各用一个胶囊开关（复用 `loginRow` 的 `switchView`）：网速（打开即同时显示上下行）、CPU 占用、CPU 温度、内存占用；切换立即写设置并生效。
  - 其余指标用可换行的 chip 组（`ui.Row(...).Wrap()`）：CPU 占用、CPU 温度、内存占用。选中态绿色高亮，点击切换。
  - 每次切换立即 `store.Update` 写文件并调用 `Options.MenuBar(items)`；保存失败在行内显示错误。
- `settings.Options` 新增 `MenuBar func(items []string)`；`shell.Controller` 新增 `SetMenuBar(items []string)`。

### 外壳接线

- `shell.MenuBar` 新增：
  - `Readout func(setIcon func([]byte) error) Readout`
  - `ReadoutItems func() []string`（启动时读取已保存段位）
- `shell.Readout` 接口：`Init(tasks *task.Runner)`、`SetItems(items []string)`。
- `startMenuBar` 建好 tray 后：若 `mb.Readout != nil`，构造 readout，用 `task.NewRunner(s.post)` 驱动并加入 `s.runners`；`Init` 后以 `ReadoutItems()` 调 `SetItems`。`SetMenuBar(items)` 转发给 readout。
- `internal/features/menubar/readout.go`：
  - `Readout.SetItems` 规范化 items；为空则取消名为 `readout` 的 `task.Stream` 并传 nil 图片清空读数；非空则用 `task.Stream` 启动每秒循环（立即采一帧，再每 1 秒一帧），每帧在后台采样、排版并渲染 PNG，主线程回调里与上次排版结果比较后更新图标。
  - 段位变化时重启 stream（新配置立即生效）；关闭再开启网速/CPU 占用时重新建基线，第一帧不显示对应数值。
  - 回调由 `task.Runner` 的 post（即 `s.post`）保证在主线程调用。
- `app.go` 组装：`bar.Readout = func(set func([]byte) error) shell.Readout { return menubar.NewReadout(set) }`；`bar.ReadoutItems` 从 `corestore.Load(prefsPath)` 读 `s.MenuBar`；设置面板 `MenuBar: ctl.SetMenuBar`。
- 默认关闭：`ReadoutItems()` 为空时不启动 stream，不读任何传感器，不跑任何命令；现有 `TestStatusProcessLifecycle` 不受影响。

### 错误与边界

- 任一采样器失败只影响对应段位（该段省略），不弹窗、不阻塞其他段。
- 睡眠唤醒后网速/CPU 计数器可能重置：增量按重置处理；恢复后下一帧正常。
- 菜单栏图标创建失败（`noMenuBar`）时不启动 readout。
- 退出时 `s.runners` 统一 `Close`，stream 与子进程被取消。

## 测试

- `netrate`：fixture 解析（地址行、`*` 接口、列数差异）、增量与重置、首次采样、噪声过滤、默认路由为隧道。
- `cpumem`：tick 差值计算（含 uint32 回绕）、内存百分比计算、不可用返回 -1；真机可选测试验证数值范围（`VOLE_QUICK_SENSORS=1`）。
- `menubar` 排版：首批四块（网速双向、CPU 占用、CPU 温度、内存）、块顺序、不可用块省略、全空、CPU 温度标 `SEN`、数值宽度格式、旧 `net-down`/`net-up` 归一成双向。
- `menubar` 渲染：生成的 PNG 高度为 36px、宽度随块变化；每两个块之间及图标后的竖线为 2px 宽、在整张图高度范围内都有不透明像素；网络块上下两行之间至少留 2px 空白；上行文字墨迹高度大于下行标签（字号更小）；相同排版不重复渲染；无字体时返回错误且不清空原图标。
- `menubar.Readout`：`SetItems` 启停 stream、空列表清空图片、相同排版不重复 `SetIcon`、段位变更立即重启。
- `core/settings`：`MenuBar` 往返、默认空、规范化（去重/未知/旧网速 ID 归一）。
- 设置面板：四个胶囊开关切换写文件并触发回调、默认全关。
- 现有 `TestStatusProcessLifecycle` 保持不变；新增外壳测试验证默认关闭不启动 readout、`SetMenuBar` 可启停、提醒状态与读数图片的图标优先级。
- i18n：所有新增中文文案补 `en.go` / `ko.go`。

## 文档

- `README.md` / `README.zh-CN.md`：菜单栏面板条目补充可选常驻读数（首批：网速、CPU 占用、CPU 温度、内存）；把「数据只在面板打开时采集」改为「面板打开时，或开启菜单栏常驻读数时（只读网卡/主机计数器和本机传感器，不常驻 Mole status 进程）」。

## 风险

- Mach `host_statistics` 结构体布局与 `vm_statistics_data_t` 绑定；按 gopsutil 已验证的字段与 44 字节填充实现，并用真机测试兜底。
- 读数用模板 PNG 绘制，菜单栏图标不再是原生文字：系统放大字号、旁白读标题等辅助功能拿不到读数文本；`SetToolTip` 仍保留应用名/提醒提示。默认关闭，接受这个取舍。
- 依赖系统字体文件 `/System/Library/Fonts/SFNS.ttf`（回退 `SFNSMono.ttf`）；macOS 未来改名或移除时只影响读数文字，不影响原图标。
- 网速 9pt、CPU/温度/内存 10pt 数值配 7pt 标签、半粗体与 2px 间距，接近系统菜单栏其他读数的可读性；默认关闭，由用户自行选择需要的块。首批四块全开约 155pt 宽。
- `Tray.SetIcon` 每次会重新解码 PNG 并设置 NSImage 尺寸；只在排版变化时调用，且每秒最多一次，实测开销可忽略。若宽度变化后状态栏没有自动重排，需要在设置图标后重新测量（实现时验证）。

## 留给实现者

- 具体接口命名、缓存封装位置（readout 内或小包）可按现有风格微调。
- 段位标签/单位缩写可按实际菜单栏宽度微调，但必须保持固定宽度和固定顺序。
