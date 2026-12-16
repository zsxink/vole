//go:build !darwin

package fan

import "errors"

// ConsoleUID 在非 macOS 平台不可用。
func ConsoleUID() (uint32, error) {
	return 0, errors.New("fan: console uid unavailable")
}
