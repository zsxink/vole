//go:build !darwin || !arm64

package hw

type unsupportedFanBackend struct{}

// NewFanBackend 在非 Apple Silicon 平台返回不可用实现。
func NewFanBackend() FanBackend { return unsupportedFanBackend{} }

func (unsupportedFanBackend) Fans() ([]FanInfo, error)     { return nil, ErrSMCUnavailable }
func (unsupportedFanBackend) SetManual(int, float64) error { return ErrSMCUnavailable }
func (unsupportedFanBackend) SetAuto(int) error            { return ErrSMCUnavailable }
