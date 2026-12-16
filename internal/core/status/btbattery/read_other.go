//go:build !darwin || !arm64

package btbattery

import "context"

func readBattery(context.Context) map[string]int { return nil }
