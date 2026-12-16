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

func TestDecodeFanValueAndEncode(t *testing.T) {
	if got, ok := decodeFanValue(0x666c7420, []byte{0x00, 0xd0, 0x10, 0x45}); !ok || math.Abs(got-2317) > 0.01 {
		t.Fatalf("flt 解码 = %v, %v; want 2317", got, ok)
	}
	if got, ok := decodeFanValue(0x66706532, []byte{0x09, 0x0e}); !ok || math.Abs(got-579.5) > 0.01 {
		t.Fatalf("fpe2 解码 = %v, %v; want 579.5", got, ok)
	}
	if _, ok := decodeFanValue(0x75693820, []byte{0x00}); ok {
		t.Fatal("ui8 不应被当成转速")
	}
	if _, ok := decodeFanValue(0x666c7420, []byte{0x00, 0x00, 0xc0, 0x7f}); ok {
		t.Fatal("NaN 不应通过")
	}
	flt, ok := encodeFanValue(0x666c7420, 2317)
	if !ok || len(flt) != 4 {
		t.Fatalf("flt 编码 = %v, %v", flt, ok)
	}
	if got, ok := decodeFanValue(0x666c7420, flt); !ok || math.Abs(got-2317) > 0.01 {
		t.Fatalf("flt 编码往返 = %v, %v", got, ok)
	}
	fpe, ok := encodeFanValue(0x66706532, 579.5)
	if !ok || len(fpe) != 2 || fpe[0] != 0x09 || fpe[1] != 0x0e {
		t.Fatalf("fpe2 编码 = %v, %v; want 09 0e", fpe, ok)
	}
	if _, ok := encodeFanValue(0x75693820, 1); ok {
		t.Fatal("未知类型不应编码")
	}
	if _, ok := encodeFanValue(0x666c7420, -1); ok {
		t.Fatal("负值不应编码")
	}
}

func TestDecodeFanMode(t *testing.T) {
	if manual, ok := decodeFanMode(0x75693820, []byte{1}); !ok || !manual {
		t.Fatalf("mode 1 应识别为手动：%v %v", manual, ok)
	}
	if manual, ok := decodeFanMode(0x75693820, []byte{0}); !ok || manual {
		t.Fatalf("mode 0 应识别为自动：%v %v", manual, ok)
	}
	if manual, ok := decodeFanMode(0x75693820, []byte{3}); !ok || manual {
		t.Fatal("mode 3 不应识别为手动")
	}
	if _, ok := decodeFanMode(0x75693820, nil); ok {
		t.Fatal("空数据不应通过")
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
	if r.FanCount > 0 {
		if r.FanMin <= 0 || r.FanMax <= r.FanMin {
			t.Fatalf("风扇范围不合法：%+v", r)
		}
		if r.FanTarget < 0 || r.FanTarget > r.FanMax {
			t.Fatalf("风扇目标转速不合法：%+v", r)
		}
	}
	if r.GPUTemp < 1 || r.GPUTemp > 125 {
		t.Fatalf("GPU 温度不合法：%+v", r)
	}
	if !validPower(r.Power) {
		t.Fatalf("功耗不合法：%+v", r)
	}
}

// 默认跳过；在真机上用 VOLE_HW_SENSORS=1 go test ./internal/core/status/hw -run TestReadFanBackend -v 运行。
func TestReadFanBackend(t *testing.T) {
	if os.Getenv("VOLE_HW_SENSORS") == "" {
		t.Skip("设置 VOLE_HW_SENSORS=1 在真机上运行")
	}
	fans, err := NewFanBackend().Fans()
	if err != nil {
		t.Fatal(err)
	}
	if len(fans) == 0 {
		t.Fatal("没有读到风扇")
	}
	f := fans[0]
	if f.Min <= 0 || f.Max <= f.Min || f.ModeKey == "" {
		t.Fatalf("风扇信息不完整：%+v", f)
	}
	t.Logf("fan: %+v", f)
}
