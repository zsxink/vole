package fan

import (
	"vole/internal/core/status/hw"
	"vole/internal/core/status/thermal"
)

// SystemTemp 返回 CPU 与 GPU 温度的较大值（℃）；都读不到时返回 0。
func SystemTemp() float64 {
	cpu := thermal.Shared().Read().CPU
	gpu := hw.Shared().Read().GPUTemp
	if gpu > cpu {
		return gpu
	}
	return cpu
}
