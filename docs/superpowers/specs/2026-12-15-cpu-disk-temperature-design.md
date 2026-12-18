# CPU 与内置硬盘温度采集设计

日期：2026-12-15
状态：已确认

## 意图

状态 tab 的 CPU 和磁盘卡片现在显示不出温度：Mole 的 `collectThermalWith` 只采风扇、电池温度和功耗，注释明确拒绝用电池传感器或 `cpu_thermal_level` 顶替 CPU 温度，所以 `Thermal.CPUTemp` / `GPUTemp` 恒为 0，界面上的 `TempTag` 一直为空。

本设计在 Vole 内部直接读 Apple Silicon 的 HID 温度传感器，把 CPU 和内置硬盘温度补上。只支持 macOS Apple Silicon，不改 `third_party/mole`。

## 已验证的事实（2026-12-15，MacBook Pro M5 / macOS 27.2.1，非 root）

| 路线 | 结果 |
|---|---|
| SMC 键（`Tp01`、`Tg0f`、`TH0x` 等） | `IOServiceOpen` 成功，但所有键查询失败，连 `#KEY` 都读不到 |
| `system_profiler SPThermalDataType` | 输出为空 |
| `powermetrics --samplers smc` | 需要 root |
| `smartctl` | 未安装，且需要 root |
| **`IOHIDEventSystemClient`** | **成功，47 个温度传感器** |

HID 传感器实测：

- `PMU tdie1..14`、`PMU2 tdie1..10`：CPU die 温度，空闲 37 °C 左右；8 线程压满后升到 45 °C，停止后回落。取最大值。
- `NAND CH0 temp`：内置 SSD（挂在 ANS2 NVMe 控制器下），32 °C，不随 CPU 负载变化。
- `gas gauge battery`：电池温度，26–27 °C（Mole 通过 ioreg 读到 27.09 °C，两者一致）。
- **没有 GPU 传感器**：47 个传感器里没有 GPU/AGX/GFX 命名的，`tdie` 只是 CPU 簇的 die 温度。
- 必须排除：`tcal` 是恒定 51.8 °C 的校准参考值；`PMU tdev1` 实测返回 −9202 °C。
- `als-temp` 取不到事件（`CopyEvent` 返回 0）。

Mole 的 `battery_temp`（ioreg `AppleSmartBattery` → `Temperature`，单位 0.01 °C）已经可用，状态 tab 的电池卡片 Footer 已经显示（`internal/features/status/view.go:182`），本设计不重复采。

## 目标

- 状态 tab 的 CPU 卡片右上角显示 CPU 温度（最大 die 温度）。
- 状态 tab 的磁盘卡片 Footer 显示内置 SSD 温度。
- 读不到时字段保持 0，界面不显示，**绝不显示成 0 °C**。
- 不依赖 root，不启动额外进程，不常驻后台。
- 传感器只枚举一次并缓存句柄；每次读取微秒级。
- 新增中文文案补齐英文、韩文译文。

## 非目标

- GPU 温度（原设计基于 HID 探测认为没有 GPU 传感器；2026-12-16 补充设计改为 SMC `Tg*` 采集，见 `2026-12-16-gpu-temperature-design.md`）。
- Intel Mac（Intel 走 SMC，本设计不覆盖）。
- 外置盘温度（USB/SATA 桥接盘通常不暴露 SMART 温度）。
- 菜单栏常驻标题与菜单栏面板的改动（归菜单栏变更，本设计只提供可复用的读取接口）。
- 温度历史曲线、高温告警、健康分重算（Vole 的健康分直接用 Mole 的 `health_score`，不受影响）。
- 修改 `third_party/mole`。

## 约束

- `scripts/build-mole.sh` 用 `CGO_ENABLED=0` 构建；Vole 主模块也不能引入 CGO。只能用 `purego` 动态绑定 IOKit / CoreFoundation。
- `purego` 目前在 Vole 的 `go.mod` 里是 indirect（v0.11.1），需要提成直接依赖。
- 状态 tab 和菜单栏面板共用一个 `core/status.Shared` 采集进程；在 `Source` 层叠加温度，两处界面自然都生效。
- `i18n` 测试要求源码里每条中文字面量都有英文、韩文译文，否则 `TestTablesCoverSource` 失败。
- 菜单栏的 `SetTitle` 只有一个槽位；网速和温度不能各自持有。

## 方案对比

1. **SMC 键**：本机所有键查询失败，仓库现有的 `readSMCDesktopPower` 只对无电池台式机生效。不可用，放弃。
2. **外部命令**（`system_profiler` / `powermetrics` / `smartctl`）：一个输出为空、一个要 root、一个未安装且要 root，也不适合每秒采样。放弃。
3. **`IOHIDEventSystemClient`（采用）**：无 root、纯用户态、进程内调用、一次枚举 47 个传感器、微秒级读取。GPU 没有传感器是硬件限制，不是路线的缺点。

## 设计

### 包 `internal/core/status/thermal`

```go
// Reading 一次温度读数，单位 °C；0 = 读不到。
type Reading struct {
    CPU     float64
    Disk    float64
    Battery float64
}
```

**`Sensor`**：HID 传感器句柄的持有者，进程内单例（`thermal.Shared()`）。

- 首次 `Read()` 时初始化：`IOHIDEventSystemClientCreate` → `IOHIDEventSystemClientCopyServices` → 过滤 `PrimaryUsagePage == 0xff00 && PrimaryUsage == 5` → 按 `Product` 分类并缓存句柄。
- 缓存句柄前对每个 `IOHIDServiceClient` 调 `CFRetain`，再释放 services 数组；否则数组释放后句柄悬空（探测程序的 bug，实现时必须修）。
- 分类规则（按 `Product` 名字，正则）：
  - CPU：`^PMU2? tdie\d+$`，取最大值。
  - 硬盘：`^NAND CH\d+ temp$`，取最大值（多通道时）。
  - 电池：`^gas gauge battery$`，取最大值（仅作兜底，见 `Source`）。
  - 排除：`tcal`（校准值）、`tdev`（异常值多）。
- 每次读取：`IOHIDServiceClientCopyEvent(svc, 15, 0, 0)` → 事件非空时 `IOHIDEventGetFloatValue(ev, 15<<16)` → `CFRelease(ev)`。
- 范围过滤：只接受 1–125 °C，其余丢弃。
- 1 秒结果缓存：多个调用方（状态叠加、将来的菜单栏标题）在同一秒内共享一次读取。
- `sync.Mutex` 保护初始化和缓存；初始化失败时缓存为不可用，`Read()` 返回零值，不 panic。
- 若连续多次读取全部为 0，可重建客户端；这是实现细节，不写入接口。

**`Source`**：包装 `status.Source`，把温度叠加到 Mole 每帧上。

```go
func Wrap(src status.Source) status.Source
```

- `CPUTemp`：Mole 恒为 0，直接用 HID 的值（> 0 时）。
- `DiskTemp`：HID 的值（> 0 时）。
- `BatteryTemp`：保留 Mole 的值；Mole 为 0 时才用 HID 的兜底。
- 任何字段读不到都保留原值，不覆盖成 0。

### 文件与构建标签

| 文件 | 内容 |
|---|---|
| `thermal.go` | `Reading`、`Sensor`、`Shared()`、`Wrap`、分类/聚合纯函数 |
| `sensor_darwin_arm64.go` | purego 绑定、HID 枚举与读取（`//go:build darwin && arm64`） |
| `sensor_other.go` | 空实现，`Read()` 返回零值（`//go:build !darwin \|\| !arm64`） |

### 数据模型

`internal/core/status/status.go` 的 `Thermal` 新增：

```go
DiskTemp float64 // 内置 SSD 温度（°C），0 = 拿不到
```

`parse.go` 的 `rawSnapshot.Thermal` 不变：Mole 不输出磁盘温度，温度由 `thermal.Source` 在解析后叠加。

### 接线

- `internal/app/app.go:148` 的 `statusSource()`：`thermal.Wrap(&statusmole.Source{Binary: bin})`。
- `cmd/vole-cli/main.go:184`：同样包一层，命令行调试能看到温度。
- 状态 tab（`internal/features/status/module.go`）和菜单栏面板（`internal/features/menubar/panel.go`）都通过 `core/status.Shared` 拿帧，不需要改动。

### 界面

- **CPU 卡片**：不用改。`ui2.TempTag(s.Thermal.CPUTemp)` 已在右上角标签位，0 时返回空串。
- **磁盘卡片**（`internal/features/status/view.go:193`）：Footer 追加 `ui2.TempTag(s.Thermal.DiskTemp)`。`Footer` 会自动跳过空串并用「 · 」连接，读不到时与现在完全一样：

  ```
  ┌─────────────────────────────┐
  │ 磁盘                 926 GB │
  │                             │
  │  642 GB                     │
  │  可用                       │
  │  ▓▓▓▓░░░░░░░░░░░░░░░░░░░░   │
  │  已用 284 GB · 32°C         │
  └─────────────────────────────┘
  ```

- **菜单栏面板的磁盘卡片**：属菜单栏变更，本设计不改。

### 性能

- 初始化：一次枚举 144 个 HID 服务，挑出 47 个温度传感器。
- 每帧：读取其中 25 个（24 个 CPU + 1 个磁盘），实测微秒级；无子进程、无文件 IO。
- 只在有订阅者（状态 tab / 菜单栏面板打开）时随帧读取，和现有采集生命周期一致。

### 菜单栏（后续变更的接口约定）

> 已由 `2026-12-18-menu-bar-readout-design.md` 统一为多段组合器；段位设置以新 spec 的 `MenuBar []string` 为准。

网速功能目前只有设计稿（`2026-12-15-menu-bar-net-rate-design.md`，状态待确认），代码尚未实现。其设计的 `Readout` 接口只有一个 `SetTitle` 回调；如果温度另起一个 `Readout`，两者会每秒互相覆盖。因此：

- **菜单栏标题必须做成组合器**：网速段和温度段分别注册，任一变化时合成一次 `SetTitle`。网速那份 spec 需要相应修订（`Readout` 从「单一网速标题」改为「多段组合」）。
- 温度段直接调用 `thermal.Shared().Read()`，**不经过 Mole、不依赖 status 进程常驻**。
- 设置沿用网速的形状：`Settings.MenuBarTemp string`（`json:"menuBarTemp,omitempty"`，空 = 关闭），取值 `cpu` / `cpu+disk`；设置面板加一行「菜单栏温度」分段选择；`Options.MenuBarTemp func(mode string)` + `shell.Controller` 同名方法 + `Readout.SetMode`。
- **电池温度**：已由 Mole 采集。放在菜单栏面板的电池卡片 Footer（面板打开时 Mole 已在跑，零成本）；**确认不放进常驻标题**。

## 测试

- **纯函数单测**（无 build tag，所有平台可跑）：名字分类（tdie/tdev/tcal/NAND/gas gauge/未知）、1–125 °C 范围过滤、按类取最大值的聚合。
- **包装层单测**：fake `status.Source` 发帧，验证 `thermal.Wrap` 覆盖 CPU/Disk、保留 Mole 的 BatteryTemp、读不到时保留原值、ctx 取消后正常返回。
- **实机手动验证**：状态 tab 的 CPU 卡片出现温度、磁盘卡片 Footer 出现「· 32°C」；压 CPU 后温度上升、停止后回落；磁盘温度稳定。
- **i18n**：新增文案补 `en.go` / `ko.go`。

## 风险

- **私有 API**：HID 事件系统不是公开文档 API。Vole 不走 App Store、当前也未公证（README 有说明），可接受；系统升级后传感器名字可能变化，靠名字前缀 + 范围过滤容错，读不到就隐藏。
- **跨芯片差异**：只在 M5 / macOS 27 上验证过。`PMU tdie*` / `PMU2 tdie*` 是 Stats、macmon 等工具在 M 系列上的通用命名，但仍需在 M1–M4 上抽验。
- **purego 调用**：任何返回指针都要判空，`CFRelease` 配对，读 `CFNumber` 必须用 `CFNumberGetValue`（直接解引用指针会段错误，探测时已踩过）。

## 文档

- README 不需要改：状态 tab 的采集方式没变，也没有新增常驻开销说明。

## 留给实现者

- 包内文件拆分、`Sensor` 单例的具体形式可微调。
- 温度读取是否严格跟随 1 秒帧（当前设计是），还是单独节流，可按实现顺手的来。
- 磁盘卡片 Footer 的具体排版可微调，保持现有 Footer 风格即可。
