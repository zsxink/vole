# GPU 温度采集补充设计

日期：2026-12-16
状态：已确认

## 意图

状态 tab 的 GPU 卡片目前只有占用百分比，没有温度。此前只查了 HID 温度传感器（没有 GPU 项），漏掉了 SMC 的 GPU 温度键。

## 已验证的事实（2026-12-16，MacBook Pro M5 / macOS 27.2.1，非 root）

- SMC 枚举到 23 个 `Tg*` 键（`Tg04`、`Tg0C`、`Tg0G` … `Tg1s`），类型均为 `flt `（little-endian float32，°C）。
- Metal GPU 压测 45 秒：GPU 温度从 60.2 °C 升到 85.4 °C，确认是 GPU 温度传感器，不是常量或无效键。
- `Tp*` 是 CPU 核心温度，`Tg*` 是 GPU 温度；`TG0*`（大写 G、`ioft` 类型）是另一组键，不纳入。

## 设计

- 扩展 `internal/core/status/hw` 的 `Reading`：新增 `GPUTemp float64`（0 = 读不到）。
- `read_darwin_arm64.go`：
  - 首次读取时枚举 SMC 键，缓存所有 `Tg*` 且类型为 `flt ` 的键；枚举失败缓存为空，不重复。
  - 每次读取遍历这些键，过滤 1–125 °C，取最大值。
- `apply`：`GPUTemp` 有效时写入 `status.Thermal.GPUTemp`；0 表示读不到，不覆盖。
- GPU 卡片已有 `ui2.TempTag(s.Thermal.GPUTemp)`，无需改 UI；读不到时不显示，不显示 `0°C`。

## 非目标

- GPU 占用、风扇转速（已在 `hw` 包实现）。
- Intel Mac。

## 测试

- `apply`：GPU 温度有效时写入；不可用时不覆盖。
- `isGPUTempKey`：`Tg04` 是，`Tp00` / `TG0B` 不是。
- 真机 `VOLE_HW_SENSORS=1`：GPU 温度在 1–125 °C（本机空闲约 60 °C）。
