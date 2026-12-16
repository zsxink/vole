package status

import (
	"context"
	"errors"
	"time"

	"vole/internal/core/fan"
	core "vole/internal/core/status"
	"vole/internal/i18n"
	"vole/internal/task"
)

// fanSyncGrace 是切换成功后忽略旧 SMC 读数的时长（状态源和 SMC 缓存都有约 1 秒延迟）。
const fanSyncGrace = 2 * time.Second

// fanController 是状态页需要的风扇控制能力；app 里由 *fan.Manager 实现。
type fanController interface {
	NeedsInstall() bool
	SetMode(ctx context.Context, mode fan.Mode) error
}

// WithFan 接上风扇控制；nil 时卡片保持只读。
func (m *Module) WithFan(f fanController) *Module {
	m.fan = f
	return m
}

// syncFanMode 按 SMC 读回的手动标志/目标转速校正本地选中状态。
func (m *Module) syncFanMode(s core.Snapshot) {
	th := s.Thermal
	if th.FanCount == 0 || m.fanBusy {
		return
	}
	recent := !m.fanSetAt.IsZero() && time.Since(m.fanSetAt) < fanSyncGrace
	if !th.FanManual {
		if recent && m.fanMode != fan.ModeAuto {
			return
		}
		m.fanMode = fan.ModeAuto
		return
	}
	if recent && m.fanMode == fan.ModeAuto {
		return
	}
	if m.fanMode == fan.ModeCool || m.fanMode == fan.ModeMax {
		return
	}
	if th.FanMax > 0 && th.FanTarget >= th.FanMax*0.99 {
		m.fanMode = fan.ModeMax
	} else {
		m.fanMode = fan.ModeCool
	}
}

// setFanMode 切换模式：需要时先确认安装助手，异步执行，失败弹框并恢复原选择。
func (m *Module) setFanMode(mode fan.Mode) {
	if m.fan == nil || m.fanBusy || mode == m.fanMode {
		return
	}
	prev := m.fanMode
	m.fanPending, m.fanBusy = mode, true
	f := m.fan
	a := m.act
	manual := m.snap != nil && m.snap.Thermal.FanManual
	task.Go(m.tasks, "fan-mode", func(ctx context.Context) (fan.Mode, error) {
		needsConfirm := mode == fan.ModeCool || mode == fan.ModeMax || (mode == fan.ModeAuto && manual)
		if needsConfirm && f.NeedsInstall() {
			if !a.confirm(i18n.T("安装风扇助手？"),
				i18n.T("调节风扇转速需要管理员授权安装后台助手，安装一次后切换模式不再询问；可在设置里移除。"),
				i18n.T("安装"), false) {
				return mode, fan.ErrCanceled
			}
		}
		if err := f.SetMode(ctx, mode); err != nil {
			return mode, err
		}
		return mode, nil
	}, func(got fan.Mode, err error) {
		m.fanBusy = false
		m.fanPending = ""
		if err == nil {
			m.fanMode = got
			m.fanSetAt = time.Now()
			return
		}
		m.fanMode = prev
		if errors.Is(err, fan.ErrCanceled) {
			return
		}
		a.spawn(func() { a.alert(i18n.T("无法切换风扇模式"), fanErrorText(err)) })
	})
}

func fanErrorText(err error) string {
	switch {
	case errors.Is(err, fan.ErrSMC):
		return i18n.T("写入风扇控制失败")
	case errors.Is(err, fan.ErrNoFans):
		return i18n.T("没有可控风扇")
	case errors.Is(err, fan.ErrHelperUnavailable):
		return i18n.T("风扇助手不可用")
	case errors.Is(err, fan.ErrBadRequest):
		return i18n.T("风扇请求无效")
	default:
		return err.Error()
	}
}
