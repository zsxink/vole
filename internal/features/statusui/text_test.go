package statusui

import (
	"math"
	"testing"

	core "vole/internal/core/status"
)

func TestFanTexts(t *testing.T) {
	for _, c := range []struct {
		rpm int
		max float64
		pct int
		tag string
	}{
		{0, 6550, 0, "转速 0%"},
		{3275, 6550, 50, "转速 50%"},
		{7000, 6550, 100, "转速 100%"},
		{0, 0, 0, ""},
	} {
		if got := FanPercent(c.rpm, c.max); got != c.pct {
			t.Errorf("FanPercent(%d, %v) = %d, want %d", c.rpm, c.max, got, c.pct)
		}
		if got := FanSpeedTag(c.rpm, c.max); got != c.tag {
			t.Errorf("FanSpeedTag(%d, %v) = %q, want %q", c.rpm, c.max, got, c.tag)
		}
	}
	if got := FanFloor(2317, 6550); got != 35 {
		t.Errorf("FanFloor = %d, want 35", got)
	}
}

func TestPowerText(t *testing.T) {
	for _, c := range []struct {
		w    float64
		want string
	}{{11.368, "功耗 11.4 W"}, {7.0, "功耗 7.0 W"}, {0, ""}, {-1, ""}} {
		if got := PowerText(c.w); got != c.want {
			t.Fatalf("%v：%q 应为 %q", c.w, got, c.want)
		}
	}
}

func TestBatteryState(t *testing.T) {
	for _, c := range []struct {
		b    *core.Battery
		want string
	}{
		{nil, ""},
		{&core.Battery{Status: "charging"}, "充电中"},
		{&core.Battery{Status: "discharging"}, "放电中"},
		{&core.Battery{Status: "charged"}, "已充满"},
		{&core.Battery{Status: "AC"}, "已接电源"},
		{&core.Battery{Status: "AC Attached"}, "已接电源"},
		{&core.Battery{}, ""},
	} {
		if got := BatteryState(c.b); got != c.want {
			t.Errorf("BatteryState(%+v) = %q, want %q", c.b, got, c.want)
		}
	}
}

func TestBatteryTimeAndSummary(t *testing.T) {
	dis := &core.Battery{Status: "discharging", TimeLeft: "1:03"}
	if got := BatteryTime(dis); got != "可用 1:03" {
		t.Fatalf("BatteryTime = %q", got)
	}
	if got := BatterySummary(dis); got != "放电中 · 可用 1:03" {
		t.Fatalf("BatterySummary = %q", got)
	}
	if got := BatteryTime(&core.Battery{Status: "charging", TimeLeft: "1:03"}); got != "" {
		t.Fatalf("充电中不应显示剩余时间：%q", got)
	}
	if got := BatterySummary(&core.Battery{Status: "AC"}); got != "已接电源" {
		t.Fatalf("BatterySummary(AC) = %q", got)
	}
}

func TestChargerPower(t *testing.T) {
	ac := core.Snapshot{Batteries: []core.Battery{{Status: "AC"}}, Thermal: core.Thermal{AdapterPower: 68}}
	if got := ChargerPower(&ac); got != 68 {
		t.Fatalf("ChargerPower(AC) = %v, want 68", got)
	}
	if got := AdapterPowerText(68); got != "⚡68W" {
		t.Fatalf("AdapterPowerText(68) = %q", got)
	}
	if got := AdapterPowerText(0); got != "" {
		t.Fatalf("AdapterPowerText(0) = %q", got)
	}
	charging := core.Snapshot{Batteries: []core.Battery{{Status: "charging"}}, Thermal: core.Thermal{AdapterPower: 30}}
	if got := ChargerPower(&charging); got != 30 {
		t.Fatalf("ChargerPower(charging) = %v, want 30", got)
	}
	discharging := core.Snapshot{Batteries: []core.Battery{{Status: "discharging"}}, Thermal: core.Thermal{AdapterPower: 68}}
	if got := ChargerPower(&discharging); got != 0 {
		t.Fatalf("放电时不应显示充电器功率：%v", got)
	}
	noBattery := core.Snapshot{Thermal: core.Thermal{AdapterPower: 68}}
	if got := ChargerPower(&noBattery); got != 0 {
		t.Fatalf("没有电池不应显示充电器功率：%v", got)
	}
	if got := ChargerPower(nil); got != 0 {
		t.Fatalf("nil = %v", got)
	}
}

func TestDischargePower(t *testing.T) {
	if got := DischargePower(&core.Snapshot{Thermal: core.Thermal{BatteryPower: 8.5}}); got != 8.5 {
		t.Fatalf("优先用电池放电功率：%v", got)
	}
	fallback := core.Snapshot{Batteries: []core.Battery{{Status: "discharging"}}, Thermal: core.Thermal{SystemPower: 11.4}}
	if got := DischargePower(&fallback); got != 11.4 {
		t.Fatalf("放电时用整机功耗兜底：%v", got)
	}
	charging := core.Snapshot{Batteries: []core.Battery{{Status: "charging"}}, Thermal: core.Thermal{SystemPower: 11.4}}
	if got := DischargePower(&charging); got != 0 {
		t.Fatalf("充电时不应算放电功率：%v", got)
	}
	ac := core.Snapshot{Batteries: []core.Battery{{Status: "AC"}}, Thermal: core.Thermal{SystemPower: 4}}
	if got := DischargePower(&ac); got != 0 {
		t.Fatalf("接电源未放电不应算放电功率：%v", got)
	}
	if got := DischargePower(nil); got != 0 {
		t.Fatalf("nil = %v", got)
	}
}

func TestPowerTop(t *testing.T) {
	if got := PowerTop(nil); got != 10 {
		t.Fatalf("PowerTop(nil) = %v, want 10", got)
	}
	if got := PowerTop([]float64{8, 12}); math.Abs(got-14.4) > 1e-9 {
		t.Fatalf("PowerTop = %v, want 14.4", got)
	}
}

func TestParseBatteryPercent(t *testing.T) {
	for _, c := range []struct {
		raw string
		pct int
		ok  bool
	}{
		{"80%", 80, true},
		{"Main 80%, Left 70%, Case 60%", 80, true},
		{"94.6%", 95, true},
		{"80 %", 80, true},
		{"150%", 100, true},
		{"", 0, false},
		{"N/A", 0, false},
	} {
		pct, ok := ParseBatteryPercent(c.raw)
		if pct != c.pct || ok != c.ok {
			t.Errorf("ParseBatteryPercent(%q) = %d, %v; want %d, %v", c.raw, pct, ok, c.pct, c.ok)
		}
	}
}

func TestBluetoothBatteries(t *testing.T) {
	got := BluetoothBatteries([]core.BluetoothDevice{
		{Name: "Xiaoxin Mouse 5.0", Connected: true, Battery: "94%"},
		{Name: "Keyboard", Connected: true, Battery: ""},
		{Name: "Phone", Connected: false, Battery: "50%"},
		{Name: "AirPods", Connected: true, Battery: "Main 80%, Left 70%"},
		{Name: " ", Connected: true, Battery: "60%"},
	})
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Name != "Xiaoxin Mouse 5.0" || got[0].Percent != 94 {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Name != "AirPods" || got[1].Percent != 80 {
		t.Errorf("got[1] = %+v", got[1])
	}
	if got[2].Name != "设备" || got[2].Percent != 60 {
		t.Errorf("got[2] = %+v", got[2])
	}
}

func TestDeviceIconFor(t *testing.T) {
	for _, c := range []struct {
		name string
		icon any
	}{
		{"Xiaoxin Mouse 5.0", MouseIcon},
		{"Keychron Keyboard", KeyboardIcon},
		{"AirPods Pro", HeadphonesIcon},
		{"iPhone", PhoneIcon},
		{"MacBook Pro", LaptopIcon},
		{"Unknown", DeviceIcon},
	} {
		if got := DeviceIconFor(c.name); got != c.icon {
			t.Errorf("DeviceIconFor(%q) 图标不对", c.name)
		}
	}
}

func TestDeviceShortName(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"Xiaoxin Mouse 5.0", "鼠标"},
		{"Magic Trackpad", "触控板"},
		{"Keychron Keyboard", "键盘"},
		{"AirPods Pro", "耳机"},
		{"iPhone", "手机"},
		{"MacBook Pro", "笔记本"},
		{"Unknown", "设备"},
	} {
		if got := DeviceShortName(c.name); got != c.want {
			t.Errorf("DeviceShortName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}
