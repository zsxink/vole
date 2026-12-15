//go:build darwin && arm64

package thermal

import (
	"os"
	"testing"
)

func TestLoadHIDClientCachesFailure(t *testing.T) {
	oldFn, oldInit := newHIDClientFn, hidInit
	t.Cleanup(func() { newHIDClientFn, hidInit = oldFn, oldInit })
	hidInit = &initCache[*hidClient]{}
	calls := 0
	newHIDClientFn = func() *hidClient { calls++; return nil }
	for i := 0; i < 3; i++ {
		if loadHIDClient() != nil {
			t.Fatal("loadHIDClient() != nil，want nil")
		}
	}
	if calls != 1 {
		t.Fatalf("初始化失败后尝试了 %d 次，want 1", calls)
	}
}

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
