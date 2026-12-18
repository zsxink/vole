//go:build !(darwin && arm64)

package cpumem

import "errors"

func readRaw() (raw, error) { return raw{}, errors.New("cpumem unavailable on this platform") }
