package fan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"vole/internal/core/binloc"
	"vole/internal/core/leftovers"
	"vole/internal/core/status/hw"
)

const scriptOKMarker = "VOLE_FAN_HELPER_OK"

// State 是 helper 的安装/运行状态。
type State int

const (
	StateNotInstalled State = iota
	StateRunning
	StateOutdated
	StateStopped
)

// HelperStatus 是设置页和安装判断使用的 helper 状态。
type HelperStatus struct {
	State   State
	Version int
	Mode    Mode
	Fans    []FanStatus
	Err     error
}

// ManagerOptions 配置 Manager；测试里替换路径、授权执行和 helper 来源。
type ManagerOptions struct {
	SocketPath   string
	HelperPath   string
	PlistPath    string
	HelperSource func() (string, error)
	RunAdmin     func(ctx context.Context, script string) ([]byte, error)
	Client       *Client
	ReadFan      func() (count int, manual bool)
	PollInterval time.Duration
	PollTimeout  time.Duration
}

// DefaultManagerOptions 是应用使用的默认配置。
func DefaultManagerOptions() ManagerOptions {
	return ManagerOptions{
		SocketPath: SocketPath,
		HelperPath: HelperPath,
		PlistPath:  PlistPath,
		HelperSource: func() (string, error) {
			return binloc.Locate(binloc.FanHelperName, binloc.FanHelperEnv)
		},
		RunAdmin: leftovers.RunAdminScript,
		ReadFan: func() (int, bool) {
			r := hw.Shared().Read()
			return r.FanCount, r.FanManual
		},
		PollInterval: 100 * time.Millisecond,
		PollTimeout:  3 * time.Second,
	}
}

// Manager 负责安装/更新/移除 helper，并向状态页和设置页提供统一入口。
type Manager struct {
	o  ManagerOptions
	c  *Client
	op sync.Mutex
}

func NewManager(o ManagerOptions) *Manager {
	d := DefaultManagerOptions()
	if o.SocketPath == "" {
		o.SocketPath = d.SocketPath
	}
	if o.HelperPath == "" {
		o.HelperPath = d.HelperPath
	}
	if o.PlistPath == "" {
		o.PlistPath = d.PlistPath
	}
	if o.HelperSource == nil {
		o.HelperSource = d.HelperSource
	}
	if o.RunAdmin == nil {
		o.RunAdmin = d.RunAdmin
	}
	if o.ReadFan == nil {
		o.ReadFan = d.ReadFan
	}
	if o.PollInterval <= 0 {
		o.PollInterval = d.PollInterval
	}
	if o.PollTimeout <= 0 {
		o.PollTimeout = d.PollTimeout
	}
	c := o.Client
	if c == nil {
		c = NewClient(o.SocketPath)
	}
	return &Manager{o: o, c: c}
}

// Status 查询 helper 当前状态（运行/需要更新/未运行/未安装）。
func (m *Manager) Status(ctx context.Context) HelperStatus {
	resp, err := m.c.Status(ctx)
	if err == nil {
		st := HelperStatus{Version: resp.Version, Mode: resp.Mode, Fans: resp.Fans}
		if resp.Version == HelperVersion {
			st.State = StateRunning
		} else {
			st.State = StateOutdated
		}
		return st
	}
	st := HelperStatus{State: StateNotInstalled, Err: err}
	if _, err := os.Stat(m.o.HelperPath); err == nil {
		st.State = StateStopped
	} else if _, err := os.Stat(m.o.PlistPath); err == nil {
		st.State = StateStopped
	}
	return st
}

// NeedsInstall 报告是否需要安装或更新 helper。
func (m *Manager) NeedsInstall() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	return m.Status(ctx).State != StateRunning
}

// Ensure 确保 helper 正在运行且版本匹配；需要时触发一次管理员授权安装。
func (m *Manager) Ensure(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.ensureLocked(ctx)
}

func (m *Manager) ensureLocked(ctx context.Context) error {
	if m.Status(ctx).State == StateRunning {
		return nil
	}
	return m.installLocked(ctx)
}

// Install 强制安装/更新 helper（设置页的安装、重新安装）。
func (m *Manager) Install(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.installLocked(ctx)
}

func (m *Manager) installLocked(ctx context.Context) error {
	src, err := m.o.HelperSource()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHelperUnavailable, err)
	}
	out, err := m.o.RunAdmin(ctx, installScript(src))
	if err != nil {
		return mapAdminError(err)
	}
	if !strings.Contains(string(out), scriptOKMarker) {
		return fmt.Errorf("fan helper install failed: %s", strings.TrimSpace(string(out)))
	}
	deadline := time.Now().Add(m.o.PollTimeout)
	for {
		if m.Status(ctx).State == StateRunning {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w: helper did not start", ErrHelperUnavailable)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.o.PollInterval):
		}
	}
}

// Remove 恢复自动并卸载 helper。
func (m *Manager) Remove(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	_ = m.c.SetMode(ctx, ModeAuto)
	out, err := m.o.RunAdmin(ctx, removeScript())
	if err != nil {
		return mapAdminError(err)
	}
	if !strings.Contains(string(out), scriptOKMarker) {
		return fmt.Errorf("fan helper remove failed: %s", strings.TrimSpace(string(out)))
	}
	m.c.disconnect()
	deadline := time.Now().Add(m.o.PollTimeout)
	for {
		if m.Status(ctx).State != StateRunning {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w: helper still running", ErrHelperUnavailable)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.o.PollInterval):
		}
	}
}

// SetMode 切换模式：需要时自动安装/更新 helper；auto 且本来就没开手动时无需 helper。
func (m *Manager) SetMode(ctx context.Context, mode Mode) error {
	if !mode.Valid() {
		return ErrBadRequest
	}
	if mode == ModeAuto {
		err := m.c.SetMode(ctx, ModeAuto)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrHelperUnavailable) {
			return err
		}
		if count, manual := m.o.ReadFan(); count == 0 || !manual {
			return nil
		}
		if err := m.Ensure(ctx); err != nil {
			return err
		}
		return m.c.SetMode(ctx, ModeAuto)
	}
	if err := m.Ensure(ctx); err != nil {
		return err
	}
	err := m.c.SetMode(ctx, mode)
	if errors.Is(err, ErrHelperUnavailable) {
		if err2 := m.Ensure(ctx); err2 != nil {
			return err2
		}
		return m.c.SetMode(ctx, mode)
	}
	return err
}

// Close 关闭客户端连接；helper 会恢复自动。
func (m *Manager) Close() { m.c.Close() }

func mapAdminError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "-1743"), strings.Contains(msg, "Not authorized"):
		return ErrCanceled
	case strings.Contains(msg, "-128"), strings.Contains(msg, "User canceled"):
		return ErrCanceled
	}
	return err
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func plistContent() string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, Label, HelperPath, LogPath, LogPath)
}

func installScript(src string) string {
	return fmt.Sprintf(`#!/bin/sh
set -e
SRC=%s
HELPER=%s
PLIST=%s
LABEL=%s
mkdir -p /Library/PrivilegedHelperTools
launchctl bootout system/"$LABEL" >/dev/null 2>&1 || true
rm -f "$HELPER.new"
cp "$SRC" "$HELPER.new"
chown root:wheel "$HELPER.new"
chmod 755 "$HELPER.new"
mv -f "$HELPER.new" "$HELPER"
cat > "$PLIST" <<'PLIST_EOF'
%s
PLIST_EOF
chown root:wheel "$PLIST"
chmod 644 "$PLIST"
launchctl enable system/"$LABEL" >/dev/null 2>&1 || true
if ! launchctl bootstrap system "$PLIST" >/dev/null 2>&1; then
	launchctl kickstart -k system/"$LABEL" >/dev/null 2>&1 || true
fi
echo %s
`, shellQuote(src), shellQuote(HelperPath), shellQuote(PlistPath), shellQuote(Label), plistContent(), scriptOKMarker)
}

func removeScript() string {
	return fmt.Sprintf(`#!/bin/sh
set -e
launchctl bootout system/%s >/dev/null 2>&1 || true
rm -f %s
rm -f %s
rm -f %s
rm -f %s
echo %s
`, Label, shellQuote(PlistPath), shellQuote(HelperPath), shellQuote(LogPath), shellQuote(SocketPath), scriptOKMarker)
}
