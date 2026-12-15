# GPU 占用与风扇转速 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Vole 内部用无权限 IOKit/SMC 采集补上 GPU 占用与风扇转速，并让状态 tab 显示真实值而不是权限占位文案。

**Architecture:** 新增 `internal/core/status/hw` 包：`Reading{GPUUsage, FanRPM, FanCount}`、1 秒缓存 `Sensor`、`Wrap` 数据源叠加。darwin&&arm64 用 purego 读 `IOAccelerator.PerformanceStatistics` 与 SMC `FNum`/`F0Ac`，其他平台返回不可用。`status.Thermal` 增加 `FanCount`，`app.go` 与 `vole-cli` 串联 `hw.Wrap(thermal.Wrap(src))`，状态 UI 按数据状态显示。

**Tech Stack:** Go 1.27、purego v0.11.1、IOKit、CoreFoundation、SMC（AppleSMC）、mygo UI。

**Spec:** `docs/superpowers/specs/2026-12-16-gpu-usage-fan-speed-design.md`

## Global Constraints

- `CGO_ENABLED=0`；只允许 purego 动态绑定，不引入 CGO。
- 真实实现只放在 `//go:build darwin && arm64`；其他平台 stub 返回 `Reading{GPUUsage: -1}`。
- 1 秒读数缓存；状态 tab 与菜单栏共享进程内单例。
- GPU 占用只接受 0–100；风扇转速只接受 0–10000 RPM；范围外视为不可用。
- 不修改 `third_party/mole`。
- 新增中文文案必须同时补 `internal/i18n/en.go`、`ko.go`。
- 每个任务只 stage 本任务涉及的文件，按任务提交。

## Review Focus

- SMC `F0Ac` 返回 0 但 `FNum > 0`：这是风扇停转，必须显示 0 RPM，不能显示「读不到」。
- 首帧 `GPUs == nil`：叠加层不能伪造 GPU 条目，也不能崩溃。
- `IOAccelerator` 属性缺失/非数字，或 `Device Utilization %` 超范围：保留 `-1`，不显示假占用。
- SMC/IOKit 初始化失败：`Read()` 返回 `Reading{GPUUsage: -1}`，应用不崩溃、不重复初始化。
- CF/IOService 对象所有权：Copy/Create 规则对象必须 `CFRelease`/`IOObjectRelease`，失败路径不得泄漏。

---

### Task 1: `hw` 读数模型与叠加规则

**Files:**
- Create: `internal/core/status/hw/hw.go`
- Test: `internal/core/status/hw/hw_test.go`

**Interfaces:**
- Consumes: `vole/internal/core/status` 的 `Snapshot`、`GPU`、`Thermal`。
- Produces:
  - `type Reading struct { GPUUsage float64; FanRPM int; FanCount int }`
  - `func validGPUUsage(v float64) bool`
  - `func validFan(rpm, count int) bool`
  - `func apply(r Reading, s *status.Snapshot)`

- [ ] **Step 1: Write the failing test**

```go
package hw

import (
	"testing"

	"vole/internal/core/status"
)

func TestApplyOverlaysGPUUsage(t *testing.T) {
	s := &status.Snapshot{GPUs: []status.GPU{{Usage: -1}}}
	apply(Reading{GPUUsage: 42}, s)
	if s.GPUs[0].Usage != 42 {
		t.Fatalf("GPU Usage = %v, want 42", s.GPUs[0].Usage)
	}
}

func TestApplyKeepsKnownGPUUsage(t *testing.T) {
	s := &status.Snapshot{GPUs: []status.GPU{{Usage: 17}}}
	apply(Reading{GPUUsage: 42}, s)
	if s.GPUs[0].Usage != 17 {
		t.Fatalf("已有 GPU 占用被覆盖：%v", s.GPUs[0].Usage)
	}
}

func TestApplySkipsEmptyGPUList(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{GPUUsage: 42}, s)
	if len(s.GPUs) != 0 {
		t.Fatalf("不应伪造 GPU：%+v", s.GPUs)
	}
}

func TestApplyRejectsOutOfRangeGPU(t *testing.T) {
	s := &status.Snapshot{GPUs: []status.GPU{{Usage: -1}}}
	apply(Reading{GPUUsage: 150}, s)
	if s.GPUs[0].Usage != -1 {
		t.Fatalf("超范围占用不应写入：%v", s.GPUs[0].Usage)
	}
}

func TestApplyFanZeroRPMWithFanPresent(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{FanRPM: 0, FanCount: 1}, s)
	if s.Thermal.FanRPM != 0 || s.Thermal.FanCount != 1 {
		t.Fatalf("风扇停转状态不对：%+v", s.Thermal)
	}
}

func TestApplyKeepsFanWhenUnavailable(t *testing.T) {
	s := &status.Snapshot{Thermal: status.Thermal{FanRPM: 1200, FanCount: 2}}
	apply(Reading{FanRPM: 0, FanCount: 0}, s)
	if s.Thermal.FanRPM != 1200 || s.Thermal.FanCount != 2 {
		t.Fatalf("不可用读数不应清空风扇：%+v", s.Thermal)
	}
}

func TestApplyRejectsInvalidFan(t *testing.T) {
	s := &status.Snapshot{Thermal: status.Thermal{FanCount: 1, FanRPM: 1200}}
	apply(Reading{FanRPM: -1, FanCount: 1}, s)
	if s.Thermal.FanRPM != 1200 {
		t.Fatalf("负转速不应写入：%+v", s.Thermal)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/status/hw -count=1`
Expected: FAIL with `undefined: apply` / `undefined: Reading`

- [ ] **Step 3: Implement `Reading` and `apply` in `internal/core/status/hw/hw.go`**

```go
package hw

import "vole/internal/core/status"

// Reading 一次硬件读数：GPUUsage 为 -1 表示读不到；FanCount 为 0 表示没有风扇或读不到。
type Reading struct {
	GPUUsage float64
	FanRPM   int
	FanCount int
}

func validGPUUsage(v float64) bool { return v >= 0 && v <= 100 }

func validFan(rpm, count int) bool { return count > 0 && rpm >= 0 && rpm <= 10000 }

func apply(r Reading, s *status.Snapshot) {
	if validGPUUsage(r.GPUUsage) && len(s.GPUs) > 0 && s.GPUs[0].Usage < 0 {
		s.GPUs[0].Usage = r.GPUUsage
	}
	if validFan(r.FanRPM, r.FanCount) {
		s.Thermal.FanRPM = r.FanRPM
		s.Thermal.FanCount = r.FanCount
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/core/status/hw -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/core/status/hw/hw.go internal/core/status/hw/hw_test.go
git commit -m "feat(hw): 硬件读数模型与 GPU/风扇叠加规则"
```

---

### Task 2: darwin&&arm64 采集实现

**Files:**
- Create: `internal/core/status/hw/read_darwin_arm64.go`
- Create: `internal/core/status/hw/read_other.go`
- Test: `internal/core/status/hw/read_darwin_arm64_test.go`

**Interfaces:**
- Consumes: Task 1 的 `Reading`、`validGPUUsage`、`validFan`。
- Produces:
  - `func readHardware() Reading`
  - `func readGPUUsage() (float64, bool)`
  - `func readFan() (rpm, count int, ok bool)`
  - `func decodeFanRPM(dataType uint32, data []byte) (int, bool)`

- [ ] **Step 1: Write the failing test**

`internal/core/status/hw/read_darwin_arm64_test.go`:

```go
//go:build darwin && arm64

package hw

import (
	"os"
	"testing"
)

// decodeFanRPM 的输入是 SMC 原始字节。
func TestDecodeFanRPM(t *testing.T) {
	// 'flt ' + little-endian float32 2317.0
	if got, ok := decodeFanRPM(0x666c7420, []byte{0x00, 0xd0, 0x10, 0x45}); !ok || got != 2317 {
		t.Fatalf("flt 解码 = %d, %v; want 2317, true", got, ok)
	}
	// 'fpe2'：big-endian 0x090E = 2318 / 4 = 579
	if got, ok := decodeFanRPM(0x66706532, []byte{0x09, 0x0e}); !ok || got != 579 {
		t.Fatalf("fpe2 解码 = %d, %v; want 579, true", got, ok)
	}
	if _, ok := decodeFanRPM(0x75693820, []byte{0x00}); ok {
		t.Fatal("ui8 不应被当成转速")
	}
}

// 默认跳过；在真机上用 VOLE_HW_SENSORS=1 go test ./internal/core/status/hw -run TestReadHardware -v 运行。
func TestReadHardware(t *testing.T) {
	if os.Getenv("VOLE_HW_SENSORS") == "" {
		t.Skip("设置 VOLE_HW_SENSORS=1 在真机上运行")
	}
	r := readHardware()
	if !validGPUUsage(r.GPUUsage) {
		t.Fatalf("GPU 占用不可用：%+v", r)
	}
	if r.FanCount < 0 || (r.FanCount > 0 && !validFan(r.FanRPM, r.FanCount)) {
		t.Fatalf("风扇读数不合法：%+v", r)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/status/hw -run TestDecodeFanRPM -count=1`
Expected: FAIL with `undefined: decodeFanRPM`

- [ ] **Step 3: Implement the platform files**

`internal/core/status/hw/read_other.go`:

```go
//go:build !darwin || !arm64

package hw

// readHardware 在非 Apple Silicon 平台返回不可用读数。
func readHardware() Reading { return Reading{GPUUsage: -1} }
```

`internal/core/status/hw/read_darwin_arm64.go` implements:

- purego `Dlopen` IOKit 与 CoreFoundation，绑定：`IOServiceMatching`、`IOServiceGetMatchingService`、`IORegistryEntryCreateCFProperty`、`IOServiceOpen`、`IOConnectCallStructMethod`、`IOObjectRelease`、`mach_task_self`、`CFStringCreateWithCString`、`CFDictionaryGetValue`、`CFNumberGetValue`、`CFRelease`。
- `readGPUUsage`: match `IOAccelerator`, read property `PerformanceStatistics`, then dictionary value `Device Utilization %`; accept `CFNumber` as float64 (type 6) or int64 (type 4); return `(v, true)` only when `validGPUUsage(v)`. Release every Copy/Create-rule object; `IOObjectRelease` the service.
- SMC structs must be copied byte-for-byte from the probe:

```go
type smcVersion struct {
	major, minor, build, reserved byte
	release                       uint16
}
type smcPLimitData struct {
	version, length                 uint16
	cpuPLimit, gpuPLimit, memPLimit uint32
}
type smcKeyInfoData struct {
	dataSize, dataType uint32
	dataAttributes     uint8
}
type smcParamStruct struct {
	key        uint32
	vers       smcVersion
	plimitData smcPLimitData
	keyInfo    smcKeyInfoData
	result     uint8
	status     uint8
	data8      uint8
	data32     uint32
	bytes      [32]byte
}
```

- `smcRead(key uint32) (dataType uint32, data []byte, ok bool)`: call selector 2 with `data8 = 9` (GetKeyInfo), then `data8 = 5` (ReadKey); check `result == 0`; return `keyInfo.dataType` and `bytes[:keyInfo.dataSize]`.
- `readFan`: read `FNum` (`ui8`); count = `int(data[0])`; if count == 0 return `(0, 0, false)`. Read `F0Ac`, decode with `decodeFanRPM`; return `(rpm, count, true)` only if `validFan(rpm, count)`. `decodeFanRPM`: `flt ` (0x666c7420) = `math.Float32frombits(binary.LittleEndian.Uint32(data[:4]))`; `fpe2` (0x66706532) = `(uint16(data[0])<<8|uint16(data[1]))/4`; anything else false. Validate 0–10000.
- SMC connection: `IOServiceMatching("AppleSMC")` → `IOServiceOpen(service, mach_task_self(), 0, &conn)`. Cache the connection in a package-level `sync.Mutex`-guarded value; attempt initialization once, failure cached; serialise all `IOConnectCallStructMethod` calls under that mutex. Never `IOServiceClose` per read.
- `readHardware()` returns `Reading{GPUUsage: -1}` by default; sets GPUUsage when `readGPUUsage` ok; sets FanRPM/FanCount when `readFan` ok.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/core/status/hw -run TestDecodeFanRPM -count=1`
Expected: PASS

Run: `VOLE_HW_SENSORS=1 go test ./internal/core/status/hw -run TestReadHardware -v -count=1`
Expected: PASS on this Mac (GPU 0–100; fan count 1, RPM 0 or greater)

Run: `GOOS=darwin GOARCH=amd64 go build ./internal/core/status/hw`
Expected: no output

- [ ] **Step 5: Commit**

```bash
git add internal/core/status/hw/read_darwin_arm64.go internal/core/status/hw/read_other.go internal/core/status/hw/read_darwin_arm64_test.go
git commit -m "feat(hw): 读取 IOAccelerator GPU 占用与 SMC 风扇转速"
```

---

### Task 3: 单例 Sensor 与 1 秒缓存

**Files:**
- Create: `internal/core/status/hw/sensor.go`
- Test: `internal/core/status/hw/sensor_test.go`

**Interfaces:**
- Consumes: Task 2 的 `readHardware() Reading`。
- Produces:
  - `type Sensor struct { ... }`
  - `func newSensor(read func() Reading, now func() time.Time) *Sensor`
  - `func Shared() *Sensor`
  - `func (s *Sensor) Read() Reading`

- [ ] **Step 1: Write the failing test**

```go
package hw

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSensorCachesWithinOneSecond(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	calls := 0
	s := newSensor(func() Reading {
		calls++
		return Reading{GPUUsage: 42, FanRPM: 0, FanCount: 1}
	}, func() time.Time { return now })

	if got := s.Read(); got.GPUUsage != 42 {
		t.Fatalf("first Read = %+v", got)
	}
	if got := s.Read(); got.GPUUsage != 42 {
		t.Fatalf("cached Read = %+v", got)
	}
	if calls != 1 {
		t.Fatalf("同一秒内读了 %d 次，want 1", calls)
	}

	now = now.Add(1100 * time.Millisecond)
	s.Read()
	if calls != 2 {
		t.Fatalf("缓存过期后读了 %d 次，want 2", calls)
	}
}

func TestSensorCachesUnavailable(t *testing.T) {
	calls := 0
	s := newSensor(func() Reading { calls++; return Reading{GPUUsage: -1} }, time.Now)
	for i := 0; i < 3; i++ {
		if got := s.Read(); got.GPUUsage != -1 {
			t.Fatalf("Read() = %+v", got)
		}
	}
	if calls != 1 {
		t.Fatalf("失败读数应缓存，实际读了 %d 次", calls)
	}
}

func TestSensorConcurrentReads(t *testing.T) {
	var calls atomic.Int32
	s := newSensor(func() Reading {
		calls.Add(1)
		time.Sleep(time.Millisecond)
		return Reading{GPUUsage: 42}
	}, time.Now)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := s.Read(); got.GPUUsage != 42 {
				t.Errorf("Read() = %+v", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("并发读取调用了 %d 次，want 1", calls.Load())
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/status/hw -run 'TestSensor' -count=1`
Expected: FAIL with `undefined: newSensor`

- [ ] **Step 3: Implement `Sensor` in `internal/core/status/hw/sensor.go`**

Same shape as `thermal.Sensor`: mutex covers cache check + read + store; 1 second TTL; failure results cached too. `var shared = newSensor(readHardware, time.Now)`. `Shared()` returns it.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/core/status/hw -run 'TestSensor' -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/core/status/hw/sensor.go internal/core/status/hw/sensor_test.go
git commit -m "feat(hw): 硬件读数单例与一秒缓存"
```

---

### Task 4: `Wrap` 数据源叠加

**Files:**
- Create: `internal/core/status/hw/source.go`
- Test: `internal/core/status/hw/source_test.go`

**Interfaces:**
- Consumes: Task 3 的 `Sensor` / `Read()`；Task 1 的 `apply`。
- Produces: `func Wrap(src status.Source) status.Source`

- [ ] **Step 1: Write the failing test**

```go
package hw

import (
	"context"
	"testing"
	"time"

	"vole/internal/core/status"
)

type fakeSource struct{ snap status.Snapshot }

func (f fakeSource) Watch(ctx context.Context, _ time.Duration, emit func(status.Snapshot)) error {
	emit(f.snap)
	return ctx.Err()
}

type fakeReader struct{ r Reading }

func (f fakeReader) Read() Reading { return f.r }

func collectOne(t *testing.T, src status.Source) status.Snapshot {
	t.Helper()
	var got []status.Snapshot
	err := src.Watch(context.Background(), time.Second, func(s status.Snapshot) { got = append(got, s) })
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("收到 %d 帧，want 1", len(got))
	}
	return got[0]
}

func TestWrapOverlaysGPUAndFan(t *testing.T) {
	base := status.Snapshot{GPUs: []status.GPU{{Name: "Apple M5", Usage: -1}}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{GPUUsage: 55, FanRPM: 0, FanCount: 1}}))
	if got.GPUs[0].Usage != 55 {
		t.Fatalf("GPU Usage = %v", got.GPUs[0].Usage)
	}
	if got.Thermal.FanRPM != 0 || got.Thermal.FanCount != 1 {
		t.Fatalf("Fan = %+v", got.Thermal)
	}
}

func TestWrapKeepsValuesWhenUnavailable(t *testing.T) {
	base := status.Snapshot{
		GPUs:    []status.GPU{{Usage: -1}},
		Thermal: status.Thermal{FanRPM: 1200, FanCount: 1},
	}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{GPUUsage: -1}}))
	if got.GPUs[0].Usage != -1 || got.Thermal.FanRPM != 1200 {
		t.Fatalf("不可用读数改变了原值：%+v", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/status/hw -run TestWrap -count=1`
Expected: FAIL with `undefined: wrapWith`

- [ ] **Step 3: Implement `source.go`**

Same pattern as `thermal/source.go`: `reader interface { Read() Reading }`, `Wrap(src)` = `wrapWith(src, Shared())`, `wrapWith` loops `src.Watch` and calls `apply(s.r.Read(), &snap)` before `emit`.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/core/status/hw -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/core/status/hw/source.go internal/core/status/hw/source_test.go
git commit -m "feat(hw): 把 GPU 与风扇读数叠加到状态帧"
```

---

### Task 5: 数据模型、解析与接线

**Files:**
- Modify: `internal/core/status/status.go` (`Thermal` struct)
- Modify: `internal/core/status/mole/parse.go` (raw thermal + mapping)
- Modify: `internal/core/status/mole/mole_test.go`
- Modify: `internal/app/app.go` (`statusSource()`)
- Modify: `cmd/vole-cli/main.go`

**Interfaces:**
- Consumes: Task 4 的 `hw.Wrap(status.Source)`；Task 1 的 `Reading`。
- Produces: `status.Thermal.FanCount int`；解析 `fan_count`；status 链路包上 `hw.Wrap`。

- [ ] **Step 1: Write the failing test**

In `internal/core/status/mole/mole_test.go`, add:

```go
func TestParseFanCount(t *testing.T) {
	s, err := parse([]byte(`{"collected_at":"2026-12-16T10:00:00Z","thermal":{"fan_count":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Thermal.FanCount != 2 {
		t.Fatalf("FanCount = %d, want 2", s.Thermal.FanCount)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/status/mole -run TestParseFanCount -count=1`
Expected: FAIL with `s.Thermal.FanCount undefined`

- [ ] **Step 3: Implement model + parse + wiring**

- `status.Thermal`: add `FanCount int // 风扇数量；0 = 未知或没有风扇`.
- `parse.go` raw thermal: add `FanCount int \`json:"fan_count"\`` and map `FanCount: raw.Thermal.FanCount`.
- `internal/app/app.go`: import `"vole/internal/core/status/hw"`; `statusSource()` returns `hw.Wrap(thermal.Wrap(&statusmole.Source{Binary: bin}))`.
- `cmd/vole-cli/main.go`: import `"vole/internal/core/status/hw"`; status watch becomes `hw.Wrap(thermal.Wrap(&statusmole.Source{Binary: bin}))`.

- [ ] **Step 4: Run tests and build to verify**

Run: `go test ./internal/core/status/mole -run TestParseFanCount -count=1`
Expected: PASS

Run: `go build ./...`
Expected: no output

- [ ] **Step 5: Commit**

```bash
git add internal/core/status/status.go internal/core/status/mole/parse.go internal/core/status/mole/mole_test.go internal/app/app.go cmd/vole-cli/main.go
git commit -m "feat(status): 接入 GPU 占用与风扇转速采集"
```

---

### Task 6: 状态界面文案与风扇状态

**Files:**
- Modify: `internal/features/status/view.go`
- Modify: `internal/features/status/module_test.go`
- Modify: `internal/i18n/en.go`
- Modify: `internal/i18n/ko.go`

**Interfaces:**
- Consumes: `status.Thermal.FanCount` / `FanRPM`；`status.GPU.Usage`。
- Produces: 新的 GPU/风扇文案与状态显示。

- [ ] **Step 1: Write the failing test**

In `internal/features/status/module_test.go`:

- Update existing expectation in `TestFramesFillCardsProgressively` from `"占用需要管理员权限才能读取", "当前权限下读不到风扇转速"` to `"读不到 GPU 占用", "没有读到风扇转速"`.
- Add:

```go
func TestFanCardShowsZeroRPMWhenFanPresent(t *testing.T) {
	h := newHarness(t)
	h.m.OnActivate()
	s := fullFrame()
	s.Thermal = core.Thermal{FanRPM: 0, FanCount: 1}
	h.push(step{snap: s}, 1)
	h.want("0", "RPM", "风扇停转")
	h.wantNot("没有读到风扇转速")
}

func TestGPUCardShowsUsageWhenAvailable(t *testing.T) {
	h := newHarness(t)
	h.m.OnActivate()
	s := fullFrame()
	s.GPUs = []core.GPU{{Name: "Apple M5", Usage: 23, Cores: 10}}
	h.push(step{snap: s}, 1)
	h.want("23")
	h.wantNot("读不到 GPU 占用")
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/features/status -run 'TestFramesFillCardsProgressively|TestFanCardShowsZeroRPMWhenFanPresent|TestGPUCardShowsUsageWhenAvailable' -count=1`
Expected: FAIL — old texts still rendered / new texts missing.

- [ ] **Step 3: Implement UI and translations**

`view.go` GPU branch: change fallback note to `i18n.T("读不到 GPU 占用")`.

`fanCard`:

```go
if s.Thermal.FanCount > 0 {
	ui2.Value(c, t, ui2.Large, fmt.Sprint(s.Thermal.FanRPM), "RPM", "")
	if s.Thermal.FanRPM == 0 {
		ui2.Note(c, t, i18n.T("风扇停转"))
	} else {
		ui2.Note(c, t, "")
	}
	ui2.Footer(c, t, i18n.T("由 macOS 调节"))
	return
}
ui2.Value(c, t, ui2.Large, ui2.Dash, "RPM", "")
if m.full {
	ui2.Note(c, t, i18n.T("没有读到风扇转速"))
} else {
	ui2.Note(c, t, ui2.Waiting)
}
ui2.Footer(c, t, i18n.T("由 macOS 调节"))
```

`en.go` / `ko.go`: replace old `"占用需要管理员权限才能读取"` and `"当前权限下读不到风扇转速"` entries with:

- `"读不到 GPU 占用"` → EN `"Can't read GPU usage"`, KO `"GPU 사용률을 읽을 수 없어요"`
- `"没有读到风扇转速"` → EN `"No fan speed reading"`, KO `"팬 속도를 읽지 못했어요"`
- `"风扇停转"` → EN `"Fan stopped"`, KO `"팬 정지"`

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/features/status -count=1`
Expected: PASS

Run: `go test ./internal/i18n -count=1`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/features/status/view.go internal/features/status/module_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(status): GPU 占用与风扇转速的真实状态显示"
```

---

## Final Verification

- [ ] `gofmt -l` on all touched files → no output.
- [ ] `go vet ./...` → exit 0.
- [ ] `GOOS=darwin GOARCH=amd64 go build ./internal/core/status/hw` → no output.
- [ ] `GOPROXY=off go test ./... -count=1` → all packages pass.
- [ ] `VOLE_HW_SENSORS=1 go test ./internal/core/status/hw -run TestReadHardware -v` → PASS.
- [ ] `scripts/package.sh` → Vole.app + dmg built.
- [ ] Install `/Applications/Vole.app`, relaunch, verify status tab shows GPU percentage and fan RPM (0 RPM with 「风扇停转」 while idle).
