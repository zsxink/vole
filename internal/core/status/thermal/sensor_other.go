//go:build !darwin || !arm64

package thermal

func readHIDSamples() ([]sample, bool) { return nil, false }
