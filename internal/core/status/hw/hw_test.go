package hw

import (
	"testing"

	"vole/internal/core/status"
)

func TestApplyOverlaysGPUTemp(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{GPUTemp: 61.5}, s)
	if s.Thermal.GPUTemp != 61.5 {
		t.Fatalf("GPUTemp = %v, want 61.5", s.Thermal.GPUTemp)
	}
}

func TestApplyKeepsGPUTempWhenUnavailable(t *testing.T) {
	s := &status.Snapshot{Thermal: status.Thermal{GPUTemp: 48}}
	apply(Reading{}, s)
	if s.Thermal.GPUTemp != 48 {
		t.Fatalf("不可用读数不应清空 GPU 温度：%v", s.Thermal.GPUTemp)
	}
}

func TestApplyRejectsOutOfRangeGPUTemp(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{GPUTemp: 200}, s)
	if s.Thermal.GPUTemp != 0 {
		t.Fatalf("超范围温度不应写入：%v", s.Thermal.GPUTemp)
	}
}

func TestApplyOverlaysSystemPower(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{Power: 11.4}, s)
	if s.Thermal.SystemPower != 11.4 {
		t.Fatalf("SystemPower = %v, want 11.4", s.Thermal.SystemPower)
	}
}

func TestApplyKeepsSystemPowerWhenUnavailable(t *testing.T) {
	s := &status.Snapshot{Thermal: status.Thermal{SystemPower: 7.5}}
	apply(Reading{}, s)
	if s.Thermal.SystemPower != 7.5 {
		t.Fatalf("不可用读数不应清空功耗：%v", s.Thermal.SystemPower)
	}
}

func TestApplyRejectsOutOfRangeSystemPower(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{Power: 900}, s)
	if s.Thermal.SystemPower != 0 {
		t.Fatalf("超范围功耗不应写入：%v", s.Thermal.SystemPower)
	}
}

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

func TestApplyOverlaysFanControlFields(t *testing.T) {
	s := &status.Snapshot{}
	apply(Reading{FanRPM: 2400, FanCount: 1, FanMin: 2317, FanMax: 6550, FanTarget: 3000, FanManual: true}, s)
	th := s.Thermal
	if th.FanRPM != 2400 || th.FanCount != 1 || th.FanMin != 2317 || th.FanMax != 6550 || th.FanTarget != 3000 || !th.FanManual {
		t.Fatalf("风扇控制字段不对：%+v", th)
	}
}

func TestApplyRejectsInvalidFan(t *testing.T) {
	s := &status.Snapshot{Thermal: status.Thermal{FanCount: 1, FanRPM: 1200}}
	apply(Reading{FanRPM: -1, FanCount: 1}, s)
	if s.Thermal.FanRPM != 1200 {
		t.Fatalf("负转速不应写入：%+v", s.Thermal)
	}
}
