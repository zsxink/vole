//go:build darwin && arm64

package hw

import (
	"math"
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

func TestDecodePower(t *testing.T) {
	// 'flt ' + little-endian float32，来自 PSTR 的实测值 11.368 W。
	if got, ok := decodePower(0x666c7420, []byte{0x11, 0xe3, 0x35, 0x41}); !ok || math.Abs(got-11.368) > 0.01 {
		t.Fatalf("flt 解码 = %v, %v; want 11.368, true", got, ok)
	}
	if _, ok := decodePower(0x75693820, []byte{0x0b}); ok {
		t.Fatal("ui8 不应被当成功耗")
	}
	if _, ok := decodePower(0x666c7420, []byte{0x00, 0x00, 0xc0, 0x7f}); ok {
		t.Fatal("NaN 不应被当成功耗")
	}
	if _, ok := decodePower(0x666c7420, []byte{0x00, 0x00, 0xfa, 0x44}); ok {
		t.Fatal("超范围功耗不应通过")
	}
}

func TestIsGPUTempKey(t *testing.T) {
	for _, name := range []string{"Tg04", "Tg0C", "Tg1s"} {
		if !isGPUTempKey(name) {
			t.Fatalf("%q 应识别为 GPU 温度键", name)
		}
	}
	for _, name := range []string{"Tp00", "TG0B", "F0Ac", "Tg"} {
		if isGPUTempKey(name) {
			t.Fatalf("%q 不应识别为 GPU 温度键", name)
		}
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
	if r.GPUTemp < 1 || r.GPUTemp > 125 {
		t.Fatalf("GPU 温度不合法：%+v", r)
	}
	if !validPower(r.Power) {
		t.Fatalf("功耗不合法：%+v", r)
	}
}
