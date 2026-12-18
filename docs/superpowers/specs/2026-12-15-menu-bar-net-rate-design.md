# 菜单栏实时网速显示设计

日期：2026-12-15
状态：已被 `2026-12-18-menu-bar-readout-design.md` 取代（多段组合读数）

## 意图

在菜单栏图标右侧常驻显示实时网速（如 `↓1.2M/s  ↑300K/s`），不点开面板也能看到。用户可在设置里选择：关闭、双向、仅下行、仅上行。默认关闭，开启后才产生后台开销。

## 目标

- 菜单栏标题每秒刷新，数值来自系统网卡字节计数器。
- 设置改动立即生效并持久化到 `~/Library/Application Support/Vole/settings.json`。
- 采样开销可忽略：每秒一次 `netstat -ibdnW`（实测约 8ms），不常驻任何额外进程。
- 正确处理常见边界：VPN 默认路由、接口切换、睡眠唤醒、计数器回绕/重置。
- 英文、韩文界面同步翻译；README 中英文同步说明。

## 非目标

- 不做按进程流量排行、连接/监听端口列表、历史流量统计。
- 不在第一版加 CPU、内存、电池等其他菜单栏读数（结构上可后续扩展）。
- 不修改 `third_party/mole`（约定为未修改的上游源码）。

## 约束

- 现有 `core/status` 采集只在状态 tab 可见或菜单栏面板打开时运行；本功能不能依赖它常驻，否则会一直跑 Mole status（实测约 0.5% CPU、25MB 内存）。
- 不申请 root；只读系统计数器。
- `mygo.Tray.SetTitle` 支持菜单栏文字；菜单栏数字宽度会随内容变化，需用 figure space（U+2007）补齐到固定宽度，避免图标左右跳动。
- `i18n` 测试要求源码中每条中文字面量都有英文、韩文译文，否则测试失败。

## 方案对比

1. **复用 `status.Shared`**：把菜单栏作为常驻订阅者。数字与状态页/面板完全一致、代码最少；但会让 Mole status 常驻采集（约 0.5% CPU、25MB 内存，每 30 秒一次完整采集）。与「只在需要时采集」的现有取向冲突。
2. **轻量自采（采用）**：新增 `internal/core/netrate`，每秒执行一次 `netstat -ibdnW` 并解析接口字节数，自己算速率。资源几乎为零；代价是需要处理接口过滤、默认路由和计数器重置，需专门测试。
3. **给 Mole status 加 fast-only 模式**：可直接复用其采样，但 `third_party/mole` 约定不修改，放弃。

## 设计

### 采集：`internal/core/netrate`

- `Reader` 接口返回 `[]Counter{Name, In, Out uint64}`；生产实现执行 `/usr/bin/netstat -ibdnW`，只解析 `Network` 列为 `<Link#N>` 的链路级行（每个接口一行，避免地址行重复计数），接口名去掉末尾 `*`。
- `Sampler` 每秒采样：
  - 首次采样只建立基线，速率输出 0。
  - 后续按接口求增量；`cur < prev` 视为计数器重置/回绕，增量记 0。
  - 接口消失后再出现时按新基线处理。
- 接口过滤与 Mole 对齐：跳过 `lo`、`awdl`、`utun`、`llw`、`bridge`、`gif`、`stf`、`xhc`、`anpi`、`ap` 前缀。
- 默认路由：`route -n get default` 读取 `interface:`，缓存 10 秒。若默认路由是隧道（`utun`/`tun`/`ipsec`/`ppp`），只取该隧道计数；否则汇总所有保留接口。避免 VPN 时隧道与物理网卡重复计算。
- 读失败时本帧不更新标题（保持上一值），下一帧继续尝试；连续失败超过 3 秒清空标题，仅留图标。

### 菜单栏标题：`internal/features/menubar/title.go`

- `Title` 组件持有采样器和 `SetTitle` 回调，由 `task.Runner` 驱动；`SetMode(mode)` 启动/停止订阅，`Stop` 时清空标题。
- 模式：`off` / `both` / `down` / `up`。
- 格式化：十进制单位，紧凑写法（`B/s`、`K/s`、`M/s`、`G/s`），如 `↓1.2M/s  ↑300K/s`；单向模式省略另一方向。
- 每个速率字段补齐到固定显示宽度（U+2007 figure space），标题只在文本变化时调用 `SetTitle`，减少菜单栏重绘。

### 设置

- `core/settings.Settings` 新增 `NetRate string`（`json:"netRate,omitempty"`）；零值 `""` = 关闭。取值 `both` / `down` / `up`；未知值按关闭处理。
- 设置面板新增一行「菜单栏网速」，右侧四段选择：关闭 / ↓↑ / 仅下行 / 仅上行。写入设置后调用 `Options.MenuBarNet(mode)`，由外壳立即启停。
- `settings.Options` 增加 `MenuBarNet func(mode string)`；`shell.Controller` 增加同名方法。

### 外壳接线

- `shell.MenuBar` 增加 `Readout func(setTitle func(string)) Readout`，`Readout` 接口提供 `Init(tasks *task.Runner)` 与 `SetMode(mode string)`。
- `startMenuBar` 创建 tray 后构造 readout，用 `mygo.RunOnMain` 作为 `task.Runner` 的 post，并加入 `s.runners`，退出时统一取消。
- 启动时读取已保存模式并 `SetMode`；默认关闭则不启动采样。
- `app.go` 组装：`netrate.NewSampler()` → `menubar.NewTitle(...)` → `shell.MenuBar.Readout`；设置面板回调指向 `Shell.SetNetRate`。

### 错误与边界

- 采样失败不弹窗、不打扰：保持上一标题，超过 3 秒无有效帧则清空标题。
- 睡眠唤醒后计数器可能重置：下一次采样按重置处理，随后恢复正常。
- 无网络接口时显示 `↓0B/s ↑0B/s`（或单向的 0）。

## 测试

- `netrate`：fixture 解析（含地址行、`*` 接口、列数差异）、增量计算、计数器重置、首次采样、噪声接口过滤、默认路由为隧道时只取隧道。
- `menubar.Title`：模式切换、格式化（0/个位/K/M/G）、固定宽度、只在文本变化时更新、停止后清空。
- `core/settings`：默认零值关闭、模式往返、未知值按关闭。
- 设置面板：新行读写、回调触发（沿用现有 settings 测试模式）。
- 保持 `TestStatusProcessLifecycle` 不变：默认关闭且测试外壳没有 MenuBar，不应启动任何额外采集。

## 文档

- `README.md` / `README.zh-CN.md`：菜单栏面板条目补充「可选：在菜单栏常驻显示实时网速」；把「Data is collected only while the panel is open」改为「面板打开时，或开启网速常驻显示时（只读网卡计数器）」。
- 新增设置项的中英文与韩文文案。

## 留给实现者

- 具体接口命名与文件拆分可按现有代码风格微调。
- 菜单栏速率的小数位数/单位缩写可在实现时按实际宽度微调，保持固定宽度即可。
