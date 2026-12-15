# GPU 占用与风扇转速采集设计

日期：2026-12-16
状态：已确认

## 意图

状态 tab 的 GPU 卡片显示「占用需要管理员权限才能读取」，风扇卡片显示「当前权限下读不到风扇转速」。这两条都是 Mole 采集方式的限制：

- GPU：Mole 的 `getMacGPUUsage()` 调 `powermetrics --samplers gpu_power`，需要 root，失败时 `Usage = -1`。
- 风扇：Mole 从 `system_profiler SPPowerDataType` 解析 `Fan Speed`，Apple Silicon 不输出该字段，`fan_speed = 0`、`fan_count = 0`。

本设计在 Vole 内部用用户态 IOKit API 补上这两项，不需要管理员权限，不改 `third_party/mole`。

## 已验证的事实（2026-12-16，MacBook Pro M5 / macOS 27.2.1，非 root）

| 指标 | 路线 | 实测 |
|---|---|---|
| GPU 占用 | `IOAccelerator` 服务的 `PerformanceStatistics` → `Device Utilization %` | 可读，59%（运行中 10–59%） |
| 风扇数量 | SMC `FNum`（`ui8`） | 1 |
| 风扇转速 | SMC `F0Ac`（`flt `，float32） | 0 RPM（空闲停转；`F0Mn=2317`、`F0Mx=6550`） |

SMC 用 `AppleSMC` 服务 + `IOConnectCallStructMethod`（selector 2）读取，`smcParamStruct` 布局必须与探测程序一致；此前「SMC 所有键都读不到」的结论是探测程序结构体/`mach_task_self` 用法有误，不是平台限制。

## 目标

- GPU 卡片在拿得到时显示占用百分比；拿不到时才显示「读不到 GPU 占用」，不再暗示需要 root。
- 风扇卡片：有风扇时显示转速（0 RPM 显示为停转，不是不可用）；没有风扇或读不到时显示「没有读到风扇转速」。
- 所有读取在用户态完成，不依赖 root、不启动额外进程。
- 读取失败时保留 Mole 原值（GPU `-1`、风扇 0），不 panic、不把未知显示成 0。

## 非目标

- GPU 温度（这台机器没有 GPU 温度传感器）。
- 风扇控制/调速。
- Intel Mac。
- 菜单栏常驻标题改动。
- 修改 `third_party/mole`。

## 约束

- `CGO_ENABLED=0`，沿用 `purego` 动态绑定 IOKit / CoreFoundation。
- 1 秒读数缓存，状态 tab 与菜单栏共用进程内单例。
- 新增中文字面量必须补 `internal/i18n/en.go`、`ko.go`，否则 `TestTablesCoverSource` 失败。
- 只在 `darwin && arm64` 提供真实实现，其他平台返回不可用。

## 方案对比

1. **继续用 Mole 的 `powermetrics` / `system_profiler`**：一个要 root，一个在 Apple Silicon 没有风扇字段。放弃。
2. **IOAccelerator + SMC（采用）**：`IOAccelerator.PerformanceStatistics` 提供 GPU 占用；SMC `FNum`/`F0Ac` 提供风扇数量与转速。均为用户态、进程内、微秒级，和现有 HID 温度同一类路线。

## 设计

### 新包 `internal/core/status/hw`

```go
// Reading 一次硬件读数：GPU 占用百分比（-1 = 读不到）与风扇信息（FanCount = 0 = 没有风扇/读不到）。
type Reading struct {
    GPUUsage float64
    FanRPM   int
    FanCount int
}
```

- `Sensor`：进程内单例（`hw.Shared()`），1 秒缓存，`sync.Mutex` 保护。
- `Read()`：读 GPU 占用 + SMC 风扇；任一项失败不影响另一项。
- `Wrap(src status.Source) status.Source`：在每帧 `Watch` 回调里应用：

```go
func apply(r Reading, s *status.Snapshot) {
    if r.GPUUsage >= 0 && len(s.GPUs) > 0 && s.GPUs[0].Usage < 0 {
        s.GPUs[0].Usage = r.GPUUsage
    }
    if r.FanCount > 0 {
        s.Thermal.FanRPM = r.FanRPM
        s.Thermal.FanCount = r.FanCount
    }
}
```

- GPU 只在 Mole 给 `Usage < 0` 时覆盖；首帧 `GPUs == nil` 时保持原样，不伪造 GPU 条目。
- 风扇：`FanCount > 0` 时 `FanRPM` 即使是 0 也写入；否则保留 Mole 的值。

### darwin&&arm64 实现

`hw_darwin_arm64.go`：

- **GPU**：`IOServiceMatching("IOAccelerator")` → `IOServiceGetMatchingService` → `IORegistryEntryCreateCFProperty(service, "PerformanceStatistics")` → `CFDictionaryGetValue(dict, "Device Utilization %")` → `CFNumberGetValue`。结果限定 0–100，否则视为不可用。所有 Copy 规则对象 `CFRelease`；service `IOObjectRelease`。
- **风扇**：`IOServiceMatching("AppleSMC")` → `IOServiceOpen`，连接缓存为单例、进程生命周期不关闭；`IOConnectCallStructMethod(selector 2)` 读 `FNum` 与 `F0Ac`。`F0Ac` 支持 `flt `（4 字节 little-endian float32）与 `fpe2`（2 字节 big-endian，值 = raw/4）。`FNum` 为 0 或读取失败 → `FanCount = 0`。SMC 调用在一把互斥锁内串行化。
- 初始化失败缓存为不可用，不每次重试；`Read()` 返回 `Reading{GPUUsage: -1}`。

`hw_other.go`：`//go:build !darwin || !arm64`，返回 `Reading{GPUUsage: -1}`。

### 数据模型

`internal/core/status/status.go` 的 `Thermal` 新增：

```go
FanCount int // 风扇数量；0 = 未知或没有风扇
```

`internal/core/status/mole/parse.go` 的 raw `thermal` 增加 `fan_count` 映射到 `FanCount`（Mole 当前恒为 0，SMC 读到后覆盖）。

### 接线

`internal/app/app.go` 的 `statusSource()` 与 `cmd/vole-cli/main.go` 的 status 链路：

```go
thermal.Wrap(hw.Wrap(&statusmole.Source{Binary: bin}))
```

或 `hw.Wrap(thermal.Wrap(src))` —— 两个 Wrap 都是纯叠加，顺序不影响结果。推荐 `hw.Wrap(thermal.Wrap(src))`。

### 界面

- **GPU 卡片**（`internal/features/status/view.go:138`）：`Usage >= 0` 时正常显示百分比；`Usage < 0` 时文案改为「读不到 GPU 占用」。
- **风扇卡片**（`view.go:235`）：
  - `FanCount > 0`：显示 `FanRPM`，单位 RPM；`FanRPM == 0` 时备注「风扇停转」。
  - `FanCount == 0` 且 `full`：显示「没有读到风扇转速」。
  - 首次加载仍显示「采集中…」。
- 新增文案：「读不到 GPU 占用」「没有读到风扇转速」「风扇停转」，补英文、韩文。

## 测试

- `hw` 纯函数/Wrap 测试：GPU 覆盖、GPU 不可用保留 -1、首帧 GPUs 为空不崩溃、风扇 0 转且 FanCount>0 时写入 0、风扇不可用保留 Mole 值。
- `Sensor` 缓存测试：1 秒内只读一次。
- `darwin && arm64` 真机测试（`VOLE_HW_SENSORS=1`）：GPU 占用在 0–100，风扇 `FNum >= 0`，`F0Ac` 可读。
- 状态 UI 测试：GPU 有值时显示百分比、无值显示新文案；风扇运行/停转/不可用三种状态。
