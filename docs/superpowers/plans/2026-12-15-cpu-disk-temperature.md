# CPU 与内置硬盘温度采集 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 状态 tab 的 CPU 卡片显示 CPU 温度、磁盘卡片显示内置 SSD 温度；读不到时安静隐藏。

**Architecture:** 新建 `internal/core/status/thermal` 包。纯函数把 HID 传感器读数聚合成 `Reading`；`Sensor` 用 purego 绑定 IOKit / CoreFoundation，进程内单例、1 秒缓存；`Wrap` 给 `status.Source` 叠加温度。界面复用现有 `TempTag`，只在磁盘卡片 Footer 加一项。

**Tech Stack:** Go 1.27、purego v0.11.1（`CGO_ENABLED=0`）、`IOHIDEventSystemClient`、mygo UI。

**Spec:** `docs/superpowers/specs/2026-12-15-cpu-disk-temperature-design.md`

## Global Constraints

- 只有 `darwin && arm64` 有真实实现；其他平台编译 stub，`Read()` 恒返回零值。
- 不允许 CGO；`purego` 从 indirect 提升为直接依赖，版本保持 v0.11.1。
- 温度只接受 1–125 °C；读不到 = 0，界面不得显示 `0°C`。
- CPU 只认 `^PMU2? tdie\d+$`；磁盘只认 `^NAND CH\d+ temp$`；`tcal`、`tdev` 一律排除。
- 不改 `third_party/mole`。
- 不重算健康分（继续使用 Mole 的 `health_score`）。
- 菜单栏常驻标题与菜单栏面板改动不在本计划内（归后续菜单栏变更）。
- 每个 Task 的 commit 只暂存本任务涉及的文件；不要中途 push，全部任务验证通过后统一处理。

## Review Focus

- 传感器名不匹配（其他 M 系列芯片）→ 不显示温度、不 panic（Task 1 `TestClassify`）。
- 异常读数（−9202、200、0）→ 被 1–125 过滤，不污染最大值（Task 1 `TestAggregate`）。
- `tcal` 恒定约 51.8 °C → 必须排除（Task 1 `TestClassify`、`TestAggregate`）。
- HID 初始化失败（dlopen / 符号缺失 / 无服务）→ `Read()` 返回零值，应用不崩溃（Task 2 `TestSensorReturnsZeroWhenReaderFails`、Task 3 空客户端判断）。
- 同一秒内状态 tab 与菜单栏同时读数 → 只读一次 HID（Task 2 `TestSensorCachesWithinOneSecond`）。
- Mole 已有电池温度 → 不被 HID 覆盖（Task 4 `TestWrapOverlaysTemperatures`）。

---

### Task 1: 读数模型与聚合纯函数

**Files:**
- Create: `internal/core/status/thermal/thermal.go`
- Test: `internal/core/status/thermal/thermal_test.go`

**Interfaces:**
- Produces:
  - `type Reading struct { CPU, Disk, Battery float64 }`
  - `type sample struct { name string; value float64 }`
  - `type sensorClass int`，常量 `classOther`、`classCPU`、`classDisk`、`classBattery`
  - `func classify(name string) sensorClass`
  - `func Aggregate(samples []sample) Reading`

- [ ] **Step 1: 写失败的测试**

```go
package thermal

import "testing"

func TestClassify(t *testing.T) {
	cases := map[string]sensorClass{
		"PMU tdie1":         classCPU,
		"PMU2 tdie14":       classCPU,
		"NAND CH0 temp":     classDisk,
		"gas gauge battery": classBattery,
		"PMU tcal":          classOther,
		"PMU2 tcal":         classOther,
		"PMU tdev1":         classOther,
		"PMU2 tdev8":        classOther,
		"als-temp":          classOther,
		"PMU tdieX":         classOther,
	}
	for name, want := range cases {
		if got := classify(name); got != want {
			t.Errorf("classify(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestAggregate(t *testing.T) {
	samples := []sample{
		{"PMU tdie1", 37.2},
		{"PMU tdie2", 39.5},
		{"PMU2 tdie3", 33.4},
		{"PMU2 tdie4", 200},  // 超出范围
		{"PMU2 tdie5", -5},   // 超出范围
		{"NAND CH0 temp", 32},
		{"NAND CH1 temp", 34.5},
		{"gas gauge battery", 27},
		{"PMU tcal", 51.82},  // 校准值，必须排除
		{"PMU tdev1", -9202.86},
		{"als-temp", 0},
	}
	got := Aggregate(samples)
	want := Reading{CPU: 39.5, Disk: 34.5, Battery: 27}
	if got != want {
		t.Fatalf("Aggregate() = %+v, want %+v", got, want)
	}
}

func TestAggregateEmpty(t *testing.T) {
	if got := Aggregate(nil); got != (Reading{}) {
		t.Fatalf("Aggregate(nil) = %+v, want zero", got)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/core/status/thermal -run 'TestClassify|TestAggregate' -v`
Expected: FAIL，`undefined: classify` / `undefined: Aggregate`

- [ ] **Step 3: 实现 `thermal.go`**

```go
package thermal

import "regexp"

// Reading 一次温度读数，单位 °C；0 = 读不到。
type Reading struct{ CPU, Disk, Battery float64 }

type sample struct {
	name  string
	value float64
}

type sensorClass int

const (
	classOther sensorClass = iota
	classCPU
	classDisk
	classBattery
)

var (
	cpuTempRe     = regexp.MustCompile(`^PMU2? tdie\d+$`)
	diskTempRe    = regexp.MustCompile(`^NAND CH\d+ temp$`)
	batteryTempRe = regexp.MustCompile(`^gas gauge battery$`)
)

func classify(name string) sensorClass {
	switch {
	case cpuTempRe.MatchString(name):
		return classCPU
	case diskTempRe.MatchString(name):
		return classDisk
	case batteryTempRe.MatchString(name):
		return classBattery
	}
	return classOther
}

func validTemp(v float64) bool { return v >= 1 && v <= 125 }

// Aggregate 把传感器读数按类别取最大值，忽略不认识的传感器和范围外的值。
func Aggregate(samples []sample) Reading {
	var r Reading
	for _, s := range samples {
		if !validTemp(s.value) {
			continue
		}
		switch classify(s.name) {
		case classCPU:
			r.CPU = max(r.CPU, s.value)
		case classDisk:
			r.Disk = max(r.Disk, s.value)
		case classBattery:
			r.Battery = max(r.Battery, s.value)
		}
	}
	return r
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/core/status/thermal -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/status/thermal/thermal.go internal/core/status/thermal/thermal_test.go
git commit -m "feat(thermal): 温度读数聚合与传感器名分类"
```

---

### Task 2: Sensor 单例与 1 秒缓存

**Files:**
- Create: `internal/core/status/thermal/sensor.go`
- Create: `internal/core/status/thermal/sensor_darwin_arm64.go`（本任务先放返回空的 stub）
- Create: `internal/core/status/thermal/sensor_other.go`
- Test: `internal/core/status/thermal/sensor_test.go`

**Interfaces:**
- Consumes: `sample`、`Aggregate`（Task 1）
- Produces:
  - `type Sensor struct`
  - `func Shared() *Sensor`
  - `func (s *Sensor) Read() Reading`
  - `func newSensor(read func() ([]sample, bool), now func() time.Time) *Sensor`（测试接缝）
  - `func readHIDSamples() ([]sample, bool)`（平台层，本任务先 stub）

- [ ] **Step 1: 写失败的测试**

```go
package thermal

import (
	"testing"
	"time"
)

func TestSensorCachesWithinOneSecond(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	calls := 0
	s := newSensor(func() ([]sample, bool) {
		calls++
		return []sample{{"PMU tdie1", 40}}, true
	}, func() time.Time { return now })

	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("first Read = %+v", got)
	}
	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("cached Read = %+v", got)
	}
	if calls != 1 {
		t.Fatalf("同一秒内读了 %d 次，want 1", calls)
	}

	now = now.Add(1100 * time.Millisecond)
	if got := s.Read(); got.CPU != 40 {
		t.Fatalf("after expiry Read = %+v", got)
	}
	if calls != 2 {
		t.Fatalf("缓存过期后读了 %d 次，want 2", calls)
	}
}

func TestSensorReturnsZeroWhenReaderFails(t *testing.T) {
	s := newSensor(func() ([]sample, bool) { return nil, false }, time.Now)
	if got := s.Read(); got != (Reading{}) {
		t.Fatalf("Read() = %+v, want zero", got)
	}
}

func TestSensorConcurrentReads(t *testing.T) {
	var calls atomic.Int32
	s := newSensor(func() ([]sample, bool) {
		calls.Add(1)
		time.Sleep(time.Millisecond)
		return []sample{{"PMU tdie1", 40}}, true
	}, time.Now)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := s.Read(); got.CPU != 40 {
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

测试文件的 import 相应为：

```go
import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/core/status/thermal -run 'TestSensor' -v`
Expected: FAIL，`undefined: newSensor`

- [ ] **Step 3: 实现 `sensor.go` 与两个平台文件**

`sensor.go`：

```go
package thermal

import (
	"sync"
	"time"
)

// Sensor 持有 HID 传感器句柄，进程内共享。
type Sensor struct {
	mu     sync.Mutex
	lastAt time.Time
	last   Reading
	read   func() ([]sample, bool)
	now    func() time.Time
}

func newSensor(read func() ([]sample, bool), now func() time.Time) *Sensor {
	return &Sensor{read: read, now: now}
}

var shared = newSensor(readHIDSamples, time.Now)

// Shared 返回进程内单例：状态叠加与菜单栏读数共用一次枚举与缓存。
func Shared() *Sensor { return shared }

// Read 返回当前温度；1 秒内重复调用返回缓存。
func (s *Sensor) Read() Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.lastAt.IsZero() && !now.Before(s.lastAt) && now.Sub(s.lastAt) < time.Second {
		return s.last
	}
	var r Reading
	if samples, ok := s.read(); ok {
		r = Aggregate(samples)
	}
	s.lastAt, s.last = now, r
	return r
}
```

`sensor_darwin_arm64.go`（本任务先 stub，Task 3 替换）：

```go
//go:build darwin && arm64

package thermal

func readHIDSamples() ([]sample, bool) { return nil, false }
```

`sensor_other.go`：

```go
//go:build !darwin || !arm64

package thermal

func readHIDSamples() ([]sample, bool) { return nil, false }
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/core/status/thermal -v`
Expected: PASS

- [ ] **Step 5: 验证非 arm64 平台能编译**

Run: `GOOS=darwin GOARCH=amd64 go build ./internal/core/status/thermal`
Expected: 退出码 0

- [ ] **Step 6: 提交**

```bash
git add internal/core/status/thermal/sensor.go internal/core/status/thermal/sensor_darwin_arm64.go internal/core/status/thermal/sensor_other.go internal/core/status/thermal/sensor_test.go
git commit -m "feat(thermal): 传感器单例与一秒读数缓存"
```

---

### Task 3: HID 传感器读取（darwin && arm64）

**Files:**
- Modify: `internal/core/status/thermal/sensor_darwin_arm64.go`
- Modify: `go.mod`（`purego` 变为直接依赖）
- Test: `internal/core/status/thermal/sensor_darwin_arm64_test.go`（真机冒烟，默认跳过）

**Interfaces:**
- Consumes: `sample`
- Produces: `func readHIDSamples() ([]sample, bool)` 的真实实现

- [ ] **Step 1: 实现 HID 绑定**

替换 `sensor_darwin_arm64.go`。关键点全部照抄：

```go
//go:build darwin && arm64

package thermal

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type hidService struct {
	name string
	svc  uintptr
}

type hidClient struct {
	services []hidService
	copyEvent func(uintptr, int64, int32, int64) uintptr
	getFloat  func(uintptr, int32) float64
	release   func(uintptr)
}

const (
	hidUsagePage  = 0xff00 // kHIDPage_AppleVendor
	hidUsageTemp  = 5      // kHIDUsage_AppleVendor_TemperatureSensor
	hidEventTemp  = 15     // kIOHIDEventTypeTemperature
	hidTempField  = hidEventTemp << 16
	cfUTF8        = 0x08000100
)

var (
	hidMu    sync.Mutex
	hidCache *hidClient
)

// loadHIDClient 惰性初始化；失败不缓存，下次 Read 会重试。
func loadHIDClient() *hidClient {
	hidMu.Lock()
	defer hidMu.Unlock()
	if hidCache != nil {
		return hidCache
	}
	hidCache = newHIDClient()
	return hidCache
}

func newHIDClient() *hidClient {
	iokit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	var (
		clientCreate func(uintptr) uintptr
		copyServices func(uintptr) uintptr
		copyProperty func(uintptr, uintptr) uintptr
		copyEvent    func(uintptr, int64, int32, int64) uintptr
		getFloat     func(uintptr, int32) float64
		arrayCount   func(uintptr) int64
		arrayAt      func(uintptr, int64) uintptr
		strCreate    func(uintptr, string, uint32) uintptr
		strGet       func(uintptr, unsafe.Pointer, int64, uint32) bool
		numGet       func(uintptr, uint32, unsafe.Pointer) bool
		retain       func(uintptr) uintptr
		release      func(uintptr)
	)
	bind := func(lib uintptr, name string, fn any) bool {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			return false
		}
		purego.RegisterFunc(fn, addr)
		return true
	}
	if !(bind(iokit, "IOHIDEventSystemClientCreate", &clientCreate) &&
		bind(iokit, "IOHIDEventSystemClientCopyServices", &copyServices) &&
		bind(iokit, "IOHIDServiceClientCopyProperty", &copyProperty) &&
		bind(iokit, "IOHIDServiceClientCopyEvent", &copyEvent) &&
		bind(iokit, "IOHIDEventGetFloatValue", &getFloat) &&
		bind(cf, "CFArrayGetCount", &arrayCount) &&
		bind(cf, "CFArrayGetValueAtIndex", &arrayAt) &&
		bind(cf, "CFStringCreateWithCString", &strCreate) &&
		bind(cf, "CFStringGetCString", &strGet) &&
		bind(cf, "CFNumberGetValue", &numGet) &&
		bind(cf, "CFRetain", &retain) &&
		bind(cf, "CFRelease", &release)) {
		return nil
	}

	numValue := func(ref uintptr) int64 {
		if ref == 0 {
			return 0
		}
		defer release(ref)
		var v int64
		if !numGet(ref, 4 /* kCFNumberSInt64Type */, unsafe.Pointer(&v)) {
			return 0
		}
		return v
	}
	strValue := func(ref uintptr) string {
		if ref == 0 {
			return ""
		}
		defer release(ref)
		buf := make([]byte, 256)
		if !strGet(ref, unsafe.Pointer(&buf[0]), int64(len(buf)), cfUTF8) {
			return ""
		}
		if i := strings.IndexByte(string(buf), 0); i >= 0 {
			return string(buf[:i])
		}
		return string(buf)
	}

	client := clientCreate(0)
	if client == 0 {
		return nil
	}
	svcs := copyServices(client)
	if svcs == 0 {
		return nil
	}
	defer release(svcs)

	productKey := strCreate(0, "Product", cfUTF8)
	pageKey := strCreate(0, "PrimaryUsagePage", cfUTF8)
	usageKey := strCreate(0, "PrimaryUsage", cfUTF8)
	if productKey == 0 || pageKey == 0 || usageKey == 0 {
		return nil
	}
	defer release(productKey)
	defer release(pageKey)
	defer release(usageKey)

	out := &hidClient{copyEvent: copyEvent, getFloat: getFloat, release: release}
	n := arrayCount(svcs)
	for i := int64(0); i < n; i++ {
		svc := arrayAt(svcs, i)
		if svc == 0 {
			continue
		}
		if numValue(copyProperty(svc, pageKey)) != hidUsagePage {
			continue
		}
		if numValue(copyProperty(svc, usageKey)) != hidUsageTemp {
			continue
		}
		name := strValue(copyProperty(svc, productKey))
		if name == "" {
			continue
		}
		retain(svc) // services 数组释放后句柄仍然有效
		out.services = append(out.services, hidService{name: name, svc: svc})
	}
	if len(out.services) == 0 {
		return nil
	}
	return out
}

func readHIDSamples() ([]sample, bool) {
	c := loadHIDClient()
	if c == nil {
		return nil, false
	}
	out := make([]sample, 0, len(c.services))
	for _, s := range c.services {
		event := c.copyEvent(s.svc, hidEventTemp, 0, 0)
		if event == 0 {
			continue
		}
		v := c.getFloat(event, hidTempField)
		c.release(event)
		out = append(out, sample{name: s.name, value: v})
	}
	return out, true
}
```

注意：`copyProperty`、`copyServices`、`copyEvent` 都遵循 Copy 规则，返回值必须 `CFRelease`；`CFNumber` 必须用 `CFNumberGetValue` 读取，**不要**把指针直接当数字解引用。`hidClient` 与 retain 的 service 句柄是进程生命周期单例，故意不释放（进程退出时由系统回收），评审时不要当成泄漏。

- [ ] **Step 2: 写真机冒烟测试**

```go
//go:build darwin && arm64

package thermal

import (
	"os"
	"testing"
)

// 默认跳过；在真机上用 VOLE_THERMAL_HW=1 go test ./internal/core/status/thermal -run TestReadHIDSamples -v 运行。
func TestReadHIDSamples(t *testing.T) {
	if os.Getenv("VOLE_THERMAL_HW") == "" {
		t.Skip("设置 VOLE_THERMAL_HW=1 在真机上运行")
	}
	samples, ok := readHIDSamples()
	if !ok {
		t.Fatal("HID 客户端不可用")
	}
	cpu := 0
	for _, s := range samples {
		if classify(s.name) == classCPU && validTemp(s.value) {
			cpu++
		}
	}
	if cpu == 0 {
		t.Fatalf("没有读到 CPU 温度传感器，共 %d 个传感器", len(samples))
	}
}
```

- [ ] **Step 3: 更新依赖并验证编译**

Run:
```bash
go mod tidy
go build ./internal/core/status/thermal
grep -n 'purego' go.mod
```
Expected: 编译通过；`go.mod` 主 `require` 块里出现 `github.com/ebitengine/purego v0.11.1`，不带 `// indirect`。

- [ ] **Step 4: 真机冒烟（可选但推荐）**

Run: `VOLE_THERMAL_HW=1 go test ./internal/core/status/thermal -run TestReadHIDSamples -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/status/thermal/sensor_darwin_arm64.go internal/core/status/thermal/sensor_darwin_arm64_test.go go.mod go.sum
git commit -m "feat(thermal): 读取 Apple Silicon HID 温度传感器"
```

---

### Task 4: `status.Thermal.DiskTemp` 与 Source 叠加

**Files:**
- Modify: `internal/core/status/status.go:94-100`
- Create: `internal/core/status/thermal/source.go`
- Test: `internal/core/status/thermal/source_test.go`

**Interfaces:**
- Consumes: `Reading`、`Sensor`、`Shared()`（Task 1、2）
- Produces:
  - `status.Thermal.DiskTemp float64`
  - `type reader interface { Read() Reading }`
  - `func Wrap(src status.Source) status.Source`
  - `func wrapWith(src status.Source, r reader) status.Source`
  - `func apply(r Reading, t *status.Thermal)`

- [ ] **Step 1: 加字段**

`internal/core/status/status.go` 的 `Thermal` 改为：

```go
// Thermal 温度（℃）与功耗（W），0 = 拿不到。
type Thermal struct {
	CPUTemp, GPUTemp, BatteryTemp float64
	DiskTemp                      float64 // 内置 SSD 温度；0 = 拿不到
	FanRPM                        int
	SystemPower, BatteryPower     float64
	AdapterPower                  float64
}
```

- [ ] **Step 2: 写失败的测试**

```go
package thermal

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

func TestWrapOverlaysTemperatures(t *testing.T) {
	base := status.Snapshot{Thermal: status.Thermal{BatteryTemp: 27}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{Reading{CPU: 45, Disk: 32, Battery: 26}}))
	if got.Thermal.CPUTemp != 45 || got.Thermal.DiskTemp != 32 {
		t.Fatalf("Thermal = %+v", got.Thermal)
	}
	if got.Thermal.BatteryTemp != 27 {
		t.Fatalf("Mole 的电池温度被覆盖：%+v", got.Thermal)
	}
}

func TestWrapFillsBatteryOnlyWhenMissing(t *testing.T) {
	got := collectOne(t, wrapWith(fakeSource{status.Snapshot{}}, fakeReader{Reading{CPU: 45, Battery: 26}}))
	if got.Thermal.BatteryTemp != 26 {
		t.Fatalf("BatteryTemp = %v, want 26", got.Thermal.BatteryTemp)
	}
}

func TestWrapKeepsValuesWhenUnavailable(t *testing.T) {
	base := status.Snapshot{Thermal: status.Thermal{BatteryTemp: 27}}
	got := collectOne(t, wrapWith(fakeSource{base}, fakeReader{}))
	if got.Thermal.CPUTemp != 0 || got.Thermal.DiskTemp != 0 || got.Thermal.BatteryTemp != 27 {
		t.Fatalf("Thermal = %+v", got.Thermal)
	}
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/core/status/thermal -run 'TestWrap' -v`
Expected: FAIL，`undefined: wrapWith`

- [ ] **Step 4: 实现 `source.go`**

```go
package thermal

import (
	"context"
	"time"

	"vole/internal/core/status"
)

type reader interface{ Read() Reading }

type source struct {
	src status.Source
	r   reader
}

// Wrap 返回一个在每帧上叠加 HID 温度的数据源。
func Wrap(src status.Source) status.Source { return wrapWith(src, Shared()) }

func wrapWith(src status.Source, r reader) status.Source { return &source{src: src, r: r} }

func (s *source) Watch(ctx context.Context, interval time.Duration, emit func(status.Snapshot)) error {
	return s.src.Watch(ctx, interval, func(snap status.Snapshot) {
		apply(s.r.Read(), &snap.Thermal)
		emit(snap)
	})
}

func apply(r Reading, t *status.Thermal) {
	if r.CPU > 0 {
		t.CPUTemp = r.CPU
	}
	if r.Disk > 0 {
		t.DiskTemp = r.Disk
	}
	if t.BatteryTemp == 0 && r.Battery > 0 {
		t.BatteryTemp = r.Battery
	}
}
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/core/status/thermal -v`
Expected: PASS（Task 3 的真机测试默认跳过）

- [ ] **Step 6: 提交**

```bash
git add internal/core/status/status.go internal/core/status/thermal/source.go internal/core/status/thermal/source_test.go
git commit -m "feat(thermal): 把温度叠加到状态帧"
```

---

### Task 5: 接入 app 与 vole-cli

**Files:**
- Modify: `internal/app/app.go`（import 与 `statusSource`）
- Modify: `cmd/vole-cli/main.go`（import 与 status 命令）

**Interfaces:**
- Consumes: `thermal.Wrap`（Task 4）

- [ ] **Step 1: 修改 `internal/app/app.go`**

import 块加 `"vole/internal/core/status/thermal"`，`statusSource` 改为：

```go
func statusSource() corestatus.Source {
	bin, err := binloc.Locate(binloc.StatusName, binloc.StatusEnv)
	if err != nil {
		return missingStatus{err}
	}
	return thermal.Wrap(&statusmole.Source{Binary: bin})
}
```

- [ ] **Step 2: 修改 `cmd/vole-cli/main.go`**

import 块加 `"vole/internal/core/status/thermal"`，第 184 行改为：

```go
err = thermal.Wrap(&statusmole.Source{Binary: bin}).Watch(ctx, *interval, func(s status.Snapshot) {
```

- [ ] **Step 3: 编译**

Run: `go build ./...`
Expected: 退出码 0

- [ ] **Step 4: 用 CLI 验证真实读数**

Run: `VOLE_STATUS_BIN="$PWD/build/dev-bin/status" go run ./cmd/vole-cli status --frames 1 --json`
Expected: JSON 的 `"Thermal"` 里 `"CPUTemp"` 在 1–125 之间（非 0）、`"DiskTemp"` 在 1–125 之间。示例片段：

```json
"Thermal":{"CPUTemp":37.5,"GPUTemp":0,"BatteryTemp":27.1,"DiskTemp":32,"FanRPM":0,...}
```

- [ ] **Step 5: 提交**

```bash
git add internal/app/app.go cmd/vole-cli/main.go
git commit -m "feat(status): 接入 HID 温度采集"
```

---

### Task 6: 状态 tab 磁盘卡片显示 SSD 温度

**Files:**
- Modify: `internal/features/status/view.go:209`
- Test: `internal/features/status/module_test.go`

**Interfaces:**
- Consumes: `status.Thermal.DiskTemp`（Task 4）

- [ ] **Step 1: 写失败的测试**

在 `internal/features/status/module_test.go` 末尾加：

```go
func TestDiskCardShowsTemperature(t *testing.T) {
	h := newHarness(t)
	h.m.OnActivate()
	s := fullFrame()
	s.Thermal.CPUTemp = 59
	s.Thermal.DiskTemp = 34
	h.push(step{snap: s}, 1)
	h.want("59°C", "34°C")
	h.wantNot("0°C")
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/features/status -run TestDiskCardShowsTemperature -v`
Expected: FAIL，`界面上应有 "34°C"`

- [ ] **Step 3: 修改磁盘卡片 Footer**

`internal/features/status/view.go` 第 209 行改为：

```go
ui2.Footer(c, t, i18n.T("已用 ")+kit.HumanSize(int64(d.Used)), fmt.Sprintf("%.0f%%", d.UsedPercent), ui2.TempTag(s.Thermal.DiskTemp))
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/features/status -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/features/status/view.go internal/features/status/module_test.go
git commit -m "feat(status): 磁盘卡片显示内置 SSD 温度"
```

---

### Task 7: 全量验证

**Files:** 无新增改动。

- [ ] **Step 1: 格式与静态检查**

Run: `gofmt -l internal/core/status/thermal internal/features/status internal/app cmd/vole-cli`
Expected: 无输出

Run: `go vet ./...`
Expected: 退出码 0

- [ ] **Step 2: 主模块全部测试**

Run: `go test ./...`
Expected: PASS

- [ ] **Step 3: 跨架构编译检查**

Run: `GOOS=darwin GOARCH=amd64 go build ./internal/core/status/thermal`
Expected: 退出码 0（stub 生效）

- [ ] **Step 4: 真机验收**

Run: `VOLE_THERMAL_HW=1 go test ./internal/core/status/thermal -run TestReadHIDSamples -v`
Expected: PASS

Run: `VOLE_STATUS_BIN="$PWD/build/dev-bin/status" go run ./cmd/vole-cli status --frames 2 --json`
Expected: 两帧的 `CPUTemp`、`DiskTemp` 都非 0；数值在 1–125 之间。

启动 `scripts/dev.sh`，打开状态 tab，确认：

- CPU 卡片右上角显示温度（如 `37°C`）。
- 磁盘卡片 Footer 显示「已用 … · 84% · 32°C」。
- 断开/不可用时（可临时把 `Sensor.read` 换成返回 `nil,false` 验证）不显示温度，也不显示 `0°C`。

- [ ] **Step 5: 最终提交（如果前面漏了文件）**

```bash
git status --short
```
Expected: 只包含本计划涉及的文件；无遗漏。

---

## Self-Review

- **Spec 覆盖**：CPU 温度（Task 4 叠加 + 现有 `TempTag`）、磁盘温度（Task 4 字段 + Task 6 界面）、读不到隐藏（Task 1/2/4 测试 + `TempTag` 现有行为）、无 root（Task 3 HID）、不改 vendor（全程未动 `third_party/mole`）、菜单栏留给后续（Global Constraints 声明）。
- **类型一致性**：`Reading`、`sample`、`Sensor.Read`、`wrapWith`、`status.Thermal.DiskTemp` 在各任务间命名一致。
- **Review Focus 对应测试**：六条均已落到 Task 1/2/3/4 的具体测试。
