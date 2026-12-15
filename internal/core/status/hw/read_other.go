//go:build !darwin || !arm64

package hw

// readHardware 在非 Apple Silicon 平台返回不可用读数。
func readHardware() Reading { return Reading{GPUUsage: -1} }
