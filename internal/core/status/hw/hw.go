package hw

import (
	"errors"

	"vole/internal/core/status"
)

var (
	// ErrSMCUnavailable 表示当前平台或机器读不到 SMC。
	ErrSMCUnavailable = errors.New("SMC unavailable")
	// ErrNoFans 表示没有可控风扇。
	ErrNoFans = errors.New("no controllable fans")
)

// Reading 一次硬件读数：GPUUsage 为 -1 表示读不到；FanCount 为 0 表示没有风扇或读不到。
type Reading struct {
	GPUUsage  float64
	GPUTemp   float64
	Power     float64 // 整机功耗（W）
	FanRPM    int
	FanCount  int
	FanMin    float64
	FanMax    float64
	FanTarget float64
	FanManual bool
}

// FanInfo 是一个风扇的当前状态。ModeKey 是实际存在的模式键名（F0md 或 F0Md）。
type FanInfo struct {
	Index   int
	RPM     float64
	Min     float64
	Max     float64
	Target  float64
	Manual  bool
	ModeKey string
}

// FanBackend 是风扇 SMC 读写接口，供 root helper 使用。
type FanBackend interface {
	Fans() ([]FanInfo, error)
	SetManual(index int, targetRPM float64) error
	SetAuto(index int) error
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
		s.Thermal.FanMin = r.FanMin
		s.Thermal.FanMax = r.FanMax
		s.Thermal.FanTarget = r.FanTarget
		s.Thermal.FanManual = r.FanManual
	}
}
