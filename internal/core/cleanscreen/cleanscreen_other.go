// SPDX-License-Identifier: GPL-3.0-only

//go:build !darwin

package cleanscreen

import "time"

// Trusted 在非 macOS 平台恒为 false。
func Trusted() bool { return false }

// OpenAccessibilitySettings 在非 macOS 平台无操作。
func OpenAccessibilitySettings() {}

// BlockKeyboard 在非 macOS 平台不可用。
func BlockKeyboard(time.Duration, func()) (func(), error) { return nil, ErrNotTrusted }

// HideSystemUI 在非 macOS 平台无操作。
func HideSystemUI() func() { return func() {} }

// RaiseWindow 在非 macOS 平台无操作。
func RaiseWindow(uintptr) {}
