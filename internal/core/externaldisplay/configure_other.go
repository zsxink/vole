// SPDX-License-Identifier: GPL-3.0-only

//go:build !darwin

package externaldisplay

// DefaultConfigure 在非 macOS 平台不可用。
func DefaultConfigure(uint32, bool) error { return ErrUnsupported }
