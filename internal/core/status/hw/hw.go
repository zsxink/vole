package hw

import "vole/internal/core/status"

// Reading 一次硬件读数：GPUUsage 为 -1 表示读不到；FanCount 为 0 表示没有风扇或读不到。
type Reading struct {
	GPUUsage float64
	GPUTemp  float64
	Power    float64 // 整机功耗（W）
	FanRPM   int
	FanCount int
}

func validGPUUsage(v float64) bool { return v >= 0 && v <= 100 }

func validTemp(v float64) bool { return v >= 1 && v <= 125 }

func validPower(v float64) bool { return v > 0 && v <= 500 }

func validFan(rpm, count int) bool { return count > 0 && rpm >= 0 && rpm <= 10000 }

func apply(r Reading, s *status.Snapshot) {
	if validGPUUsage(r.GPUUsage) && len(s.GPUs) > 0 && s.GPUs[0].Usage < 0 {
		s.GPUs[0].Usage = r.GPUUsage
	}
	if validTemp(r.GPUTemp) {
		s.Thermal.GPUTemp = r.GPUTemp
	}
	if validPower(r.Power) {
		s.Thermal.SystemPower = r.Power
	}
	if validFan(r.FanRPM, r.FanCount) {
		s.Thermal.FanRPM = r.FanRPM
		s.Thermal.FanCount = r.FanCount
	}
}
