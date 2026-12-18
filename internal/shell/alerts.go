package shell

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"vole/internal/core/runaway"
	"vole/internal/task"
)

// Alerts 是失控进程提醒：外壳在后台巡检（主窗口关着、只在菜单栏常驻时也跑），
// 发现可疑进程时菜单栏图标换成提醒样式，并对每个新发现的进程发一条系统通知；点通知打开状态 tab 并定位到那一行。
type Alerts struct {
	Board   *runaway.Board                                             // 当前结果，状态 tab 和菜单栏面板也读它
	Watch   func(ctx context.Context, emit func(runaway.Report)) error // 巡检（runaway.Monitor.Watch）
	Enabled bool                                                       // 启动时开不开（设置里的开关，默认开）
	Icon    []byte                                                     // 提醒状态的菜单栏图标（彩色，不是 template）
	Notice  func(s runaway.Suspect) (title, body string)               // 通知的文字
	Tooltip func(n int) string                                         // 提醒状态时菜单栏图标的提示
}

// notifyPrefix 是失控进程通知的 ID 前缀，后面接 PID；点通知时据此定位（上次运行留下的通知也认）。
const notifyPrefix = "vole-runaway-"

// alertKey 标识一个已经通知过的进程（PID + 启动时间，防 PID 复用）。
type alertKey struct {
	pid     int
	started time.Time
}

// startAlerts 开始巡检（设置里打开、或启动时开着）；结果经 alertTasks 排到主线程。
func (s *Shell) startAlerts() {
	a := s.opts.Alerts
	if a == nil || s.alertTasks == nil || s.alertsOn {
		return
	}
	s.alertsOn = true
	task.Stream(s.alertTasks, "runaway", a.Watch, s.onReport, func(err error) {
		// ps 出错（极少见）：半分钟后重试
		s.alertsOn = false
		task.Go(s.alertTasks, "runaway-restart", func(ctx context.Context) (struct{}, error) {
			select {
			case <-time.After(30 * time.Second):
			case <-ctx.Done():
			}
			return struct{}{}, ctx.Err()
		}, func(_ struct{}, err error) {
			if err == nil && s.alertsWanted {
				s.startAlerts()
			}
		})
	})
}

// SetAlerts 打开 / 关闭失控进程提醒（设置面板的开关）。关掉时停止巡检、清空结果、图标恢复。
func (s *Shell) SetAlerts(on bool) {
	if s.opts.Alerts == nil {
		return
	}
	s.alertsWanted = on
	if on {
		s.startAlerts()
		return
	}
	if s.alertTasks != nil {
		s.alertTasks.Cancel("runaway")
		s.alertTasks.Cancel("runaway-restart")
	}
	s.alertsOn = false
	s.opts.Alerts.Board.Clear()
	s.refreshAlerts()
}

// onReport 在主线程收下一轮巡检结果：更新结果、刷新图标、对新发现的进程发通知、重画窗口和面板。
func (s *Shell) onReport(r runaway.Report) {
	a := s.opts.Alerts
	a.Board.Set(r) // 会触发 refreshAlerts
	if s.notified == nil {
		s.notified = map[alertKey]bool{}
	}
	for _, sp := range r.Suspects {
		k := alertKey{sp.PID, sp.Started}
		if s.notified[k] { // 同一个进程只通知一次
			continue
		}
		s.notified[k] = true
		if s.notify != nil && a.Notice != nil {
			title, body := a.Notice(sp)
			s.notify(notifyPrefix+strconv.Itoa(sp.PID), title, body)
		}
	}
	s.redraw()
}

// refreshAlerts 按当前结果切换菜单栏图标（有可疑进程 = 提醒样式）。
func (s *Shell) refreshAlerts() {
	a := s.opts.Alerts
	if a == nil || s.tray == nil {
		return
	}
	n := len(a.Board.Report().Suspects)
	if alerting := n > 0; alerting != s.alerting {
		s.alerting = alerting
		s.applyIcon()
	}
	tip := s.opts.Name
	if n > 0 && a.Tooltip != nil {
		tip = a.Tooltip(n)
	}
	s.tray.SetToolTip(tip)
}

// redraw 让主窗口和菜单栏面板按新结果重画。
func (s *Shell) redraw() {
	if s.win != nil {
		s.win.Invalidate()
	}
	if s.fly != nil {
		s.fly.Update(func() {})
	}
}

// openSuspect 点了失控进程的通知：打开主窗口的状态 tab，并让它定位到这个进程。
func (s *Shell) openSuspect(pid int) {
	if s.opts.Alerts != nil {
		s.opts.Alerts.Board.Focus(pid)
	}
	s.ShowMain("status")
}

// notificationPID 从通知 ID 里取 PID；不是失控进程的通知时 ok 为 false。
func notificationPID(id string) (int, bool) {
	rest, ok := strings.CutPrefix(id, notifyPrefix)
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(rest)
	return pid, err == nil
}

// showNotification 发一条系统通知。第一次会弹系统的「是否允许通知」，Show 要等用户回答，所以放到后台。
// 开发时跑的不是 .app，系统不让发通知，直接跳过。
func showNotification(id, title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body})
	go func() {
		if err := n.Show(); err != nil {
			fmt.Fprintln(os.Stderr, "vole: notification:", err) // 用户没允许通知等：不影响菜单栏图标的提醒
		}
	}()
}
