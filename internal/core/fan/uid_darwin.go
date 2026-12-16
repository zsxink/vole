//go:build darwin

package fan

import (
	"fmt"
	"os"
	"syscall"
)

// ConsoleUID 返回当前控制台（登录图形会话）用户的 UID；/dev/console 的属主即当前用户。
func ConsoleUID() (uint32, error) {
	st, err := os.Stat("/dev/console")
	if err != nil {
		return 0, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("fan: /dev/console has no stat")
	}
	if sys.Uid == 0 {
		return 0, fmt.Errorf("fan: no logged-in console user")
	}
	return sys.Uid, nil
}
