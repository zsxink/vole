// Package fan 实现风扇控制的协议、降温曲线、常驻 helper 服务端、客户端与安装管理。
package fan

import (
	"errors"
	"time"
)

// Mode 是三档风扇模式。
type Mode string

const (
	ModeAuto Mode = "auto"
	ModeCool Mode = "cool"
	ModeMax  Mode = "max"
)

// Valid 报告模式是否是三档之一。
func (m Mode) Valid() bool {
	return m == ModeAuto || m == ModeCool || m == ModeMax
}

const (
	// HelperVersion 是协议/功能版本；Vole 用它判断 helper 是否需要更新。
	HelperVersion = 1

	SocketPath = "/private/var/run/dev.vole.fan.sock"
	HelperPath = "/Library/PrivilegedHelperTools/dev.vole.fan-helper"
	PlistPath  = "/Library/LaunchDaemons/dev.vole.fan-helper.plist"
	Label      = "dev.vole.fan-helper"
	LogPath    = "/var/log/vole-fan-helper.log"
)

const (
	LeaseTTL              = 5 * time.Second
	HeartbeatInterval     = 2 * time.Second
	TickInterval          = time.Second
	RestoreRetryInterval  = 200 * time.Millisecond
	ShutdownRestoreWindow = 2 * time.Second
	DialTimeout           = 500 * time.Millisecond
	RequestTimeout        = 2 * time.Second
)

var (
	// ErrCanceled 表示用户取消管理员授权。
	ErrCanceled = errors.New("canceled")
	// ErrHelperUnavailable 表示 helper 未安装、未运行或连接失败。
	ErrHelperUnavailable = errors.New("fan helper unavailable")
	// ErrSMC 表示 SMC 读写失败。
	ErrSMC = errors.New("SMC error")
	// ErrNoFans 表示没有可控风扇。
	ErrNoFans = errors.New("no controllable fans")
	// ErrBadRequest 表示 helper 拒绝了请求。
	ErrBadRequest = errors.New("bad request")
)
