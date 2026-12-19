// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	core "vole/internal/core/optimize"
	"vole/internal/i18n"
	"vole/internal/kit"
	"vole/internal/module"
)

var _ module.Module = (*Module)(nil)
var _ module.FullPage = (*Module)(nil)

var (
	blue   = ui.Hex("#4b9dff") // 勾选框、大小数字
	orange = ui.Hex("#f0a04b") // 「需要管理员权限」「需确认」等提示
	red    = ui.Hex("#f08a7a")
	white  = ui.Hex("#ffffff")
	ink    = ui.Hex("#111111")
	gray   = ui.RGBA(245, 241, 236, 0.62)
)

var (
	closeIcon = kit.CloseIcon
	chevDown  = kit.LineIcon(`<path d="m6 9 6 6 6-6"/>`)
	chevRight = kit.LineIcon(`<path d="m9 6 6 6-6 6"/>`)
)

const bottomBarH = 76

// taskTitles 与 taskDescs 是 23 项任务的标题与说明；标题和说明都用 i18n.T 字面量，测试能收集到。
var taskTitles = map[string]string{
	"cache_refresh":                  i18n.T("Finder 缓存刷新"),
	"saved_state_cleanup":            i18n.T("应用状态清理"),
	"fix_broken_configs":             i18n.T("损坏配置修复"),
	"network_optimization":           i18n.T("网络缓存刷新"),
	"sqlite_vacuum":                  i18n.T("数据库优化"),
	"prevent_network_dsstore":        i18n.T("阻止 Finder 写入 .DS_Store"),
	"legacy_overrides_audit":         i18n.T("旧覆盖项清理"),
	"network_stack_optimize":         i18n.T("网络栈刷新"),
	"disk_permissions_repair":        i18n.T("权限修复"),
	"spotlight_index_optimize":       i18n.T("Spotlight 优化"),
	"spotlight_orphan_rules_cleanup": i18n.T("Spotlight 孤立规则"),
	"periodic_maintenance":           i18n.T("定期维护"),
	"shared_file_list_repair":        i18n.T("共享文件列表修复"),
	"disk_verify":                    i18n.T("磁盘健康"),
	"login_items_audit":              i18n.T("登录项检查"),
	"quarantine_cleanup":             i18n.T("隔离数据库清理"),
	"launch_agents_cleanup":          i18n.T("启动代理检查"),
	"notification_cleanup":           i18n.T("通知清理"),
	"coreduet_cleanup":               i18n.T("使用数据清理"),
	"memory_purge":                   i18n.T("释放闲置物理内存"),
	"eject_stale_disk_images":        i18n.T("弹出闲置磁盘镜像"),
	"broken_command_links_audit":     i18n.T("检查已删除 App 留下的命令行工具"),
	"dead_app_registrations_cleanup": i18n.T("清理打开方式里已删除的 App"),
}

var taskDescs = map[string]string{
	"cache_refresh":                  i18n.T("重建 QuickLook 缩略图与图标缓存"),
	"saved_state_cleanup":            i18n.T("删除 30 天前的旧保存状态"),
	"fix_broken_configs":             i18n.T("修复损坏的偏好设置文件"),
	"network_optimization":           i18n.T("刷新 DNS 缓存"),
	"sqlite_vacuum":                  i18n.T("压缩 Mail、Safari 与 Messages 的 SQLite 数据库"),
	"prevent_network_dsstore":        i18n.T("在网络与 USB 卷上不再生成 .DS_Store"),
	"legacy_overrides_audit":         i18n.T("移除旧工具留下的 App Nap / 磁盘映像校验覆盖项"),
	"network_stack_optimize":         i18n.T("清空路由表和 ARP 缓存"),
	"disk_permissions_repair":        i18n.T("修复用户目录权限问题"),
	"spotlight_index_optimize":       i18n.T("搜索变慢时重建索引（智能检测）"),
	"spotlight_orphan_rules_cleanup": i18n.T("移除已卸载 app 留下的搜索规则"),
	"periodic_maintenance":           i18n.T("过期时运行 macOS 每日/每周/每月维护脚本"),
	"shared_file_list_repair":        i18n.T("修复损坏的 Finder 收藏和最近使用文档"),
	"disk_verify":                    i18n.T("校验文件系统完整性（只读，可能耗时）"),
	"login_items_audit":              i18n.T("检查失效的登录项"),
	"quarantine_cleanup":             i18n.T("清空 Gatekeeper 下载记录"),
	"launch_agents_cleanup":          i18n.T("报告程序已不存在的 LaunchAgents"),
	"notification_cleanup":           i18n.T("清理旧的已送达通知，减小数据库体积"),
	"coreduet_cleanup":               i18n.T("清理旧的使用跟踪数据"),
	"memory_purge":                   i18n.T("内存压力偏高或 swap 用量大时释放闲置内存"),
	"eject_stale_disk_images":        i18n.T("弹出已挂载的磁盘镜像（正在使用的卷会跳过）"),
	"broken_command_links_audit":     i18n.T("检查命令行目录里指向已删除 App 的符号链接"),
	"dead_app_registrations_cleanup": i18n.T("从打开方式里移除指向不存在 App 的注册"),
}

func taskTitle(id string) string {
	if s, ok := taskTitles[id]; ok {
		return s
	}
	return id
}

// View 按阶段画页面。
func (m *Module) View(c *ui.Context) {
	t := m.theme
	switch m.phase {
	case phaseChecking:
		m.checkingView(c, t)
	case phaseResults:
		m.resultsView(c, t)
	case phaseRunning:
		m.runningView(c, t)
	case phaseDone:
		m.doneView(c, t)
	default:
		m.homeView(c, t)
	}
}

// homeView 首屏：主视觉 + 标语 + 白色大按钮「检查」+ 只读说明。
func (m *Module) homeView(c *ui.Context, t kit.Theme) {
	ui.Column(c).Fill().Center().Gap(20).Padding(0, 0, 50, 0).Children(func() {
		kit.Art(c, kit.ArtCleanHome, kit.ArtL).Margin(0, 0, 4, 0) // 插画自带留白，和标语之间收紧一些
		ui.Text(c, i18n.T("给系统做一次小保养")).FontSize(kit.TextHeadline).TextColor(t.Muted).SingleLine()
		b := ui.ButtonBase(c.Key("scan")).Label(i18n.T("检查")).Width(240).Height(kit.ButtonL).Radius(kit.ButtonL/2).
			Background(white).TextColor(ink).Shadow(0, 6, 24, 0, ui.RGBA(0, 0, 0, 0.35)).Margin(8, 0, 0, 0)
		if b.Hovered() {
			b.Background(ui.Hex("#f0f2f7"))
		}
		b.Children(func() {
			ui.Text(c, i18n.T("检查")).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine()
		})
		b.OnClick(m.startCheck)
		ui.Text(c, i18n.T("检查只读，不会修改系统；确认后才会执行所选项目")).
			FontSize(kit.TextSecondary).TextColor(t.Faint).MaxWidth(520).TextAlign(ui.Center)
		if m.scanErr != nil {
			ui.Text(c, i18n.T("检查失败：")+m.scanErr.Error()).FontSize(kit.TextSecondary).TextColor(red).MaxWidth(480).TextAlign(ui.Center)
		}
	})
}

// checkingView 检查中：奔跑田鼠 + 「正在检查」+ 正在检查的任务 + 取消。
func (m *Module) checkingView(c *ui.Context, t kit.Theme) {
	ui.Column(c).Fill().Center().Gap(16).Padding(0, 0, 50, 0).Children(func() {
		kit.RunningVole(c, 2*kit.Hero, kit.RunningFPS, true).Margin(0, 0, 10, 0)
		ui.Text(c, i18n.T("正在检查")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
		ui.Row(c).Gap(8).Children(func() {
			kit.Dot(c, blue, 6)
			what := i18n.T("正在准备")
			if len(m.running) > 0 {
				titles := make([]string, len(m.running))
				for i, id := range m.running {
					titles[i] = taskTitle(id)
				}
				what = i18n.T("正在检查：") + strings.Join(titles, i18n.T("、"))
			}
			ui.Text(c, what).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine()
		})
		kit.PillButton(c.Key("cancel-scan"), t, i18n.T("取消"), false).Margin(10, 0, 0, 0).OnClick(m.cancelCheck)
	})
}

// resultsView 结果清单：整页铺满，三组卡片逐项勾选，底部固定操作栏。
func (m *Module) resultsView(c *ui.Context, t kit.Theme) {
	ui.Box(c).Fill().Children(func() {
		ui.Column(c).Fill().Children(func() {
			m.resultsHeader(c, t)
			ui.Scroll(c.Key("groups")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(10).Padding(4, kit.PageX, 16, kit.PageX).Children(func() {
					m.groupCard(c, t, core.GroupUser)
					m.groupCard(c, t, core.GroupAdmin)
					m.groupCard(c, t, core.GroupAudit)
					m.repairCard(c, t)
				})
			})
			m.bottomBar(c, t)
		})
		if m.confirm {
			m.confirmDialog(c, t)
		}
	})
}

func (m *Module) resultsHeader(c *ui.Context, t kit.Theme) {
	sel := m.selected()
	var selSize int64
	for _, ck := range sel {
		selSize += ck.Size
	}
	ui.Box(c.Key("header")).FillWidth().Shrink(0).Children(func() {
		// 拖动区只铺页头最上面一条（标题上方），下面的内容才能接到点击；✕ 用绝对定位叠在上面
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()
		ui.Row(c).FillWidth().Padding(kit.PageTop, kit.PageX+44, 18, kit.PageX).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
				ui.Text(c, i18n.T("准备开始优化")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
				ui.Text(c, fmt.Sprintf(i18n.T("已选 %d 项 · 预计释放 %s"), len(sel), kit.HumanSize(selSize))).
					Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine()
			})
		})
		kit.IconButton(c.Key("close"), t, i18n.T("关闭，回到首屏"), closeIcon, 28).Background(t.Surface).
			Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeResults)
	})
}

func groupInfo(g core.Group) (title, desc string) {
	switch g {
	case core.GroupAdmin:
		return i18n.T("需要管理员权限"), i18n.T("执行时会弹一次管理员密码框")
	case core.GroupAudit:
		return i18n.T("只读检查"), i18n.T("只读检查，不会修改系统")
	default:
		return i18n.T("用户级"), i18n.T("不需要管理员权限，只处理缓存、数据库和配置")
	}
}

func (m *Module) groupCard(c *ui.Context, t kit.Theme, g core.Group) {
	title, desc := groupInfo(g)
	ui.Column(c.Key("group-"+string(g))).FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Padding(12, 16, 8, 16).Children(func() {
			ui.Text(c, title).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine()
			ui.Text(c, desc).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine()
		})
		for _, ck := range m.checks {
			if ck.Task.Group == g {
				m.checkRow(c, t, ck)
			}
		}
	})
}

func (m *Module) checkRow(c *ui.Context, t kit.Theme, ck core.Check) {
	title := taskTitle(ck.Task.ID)
	id := ck.Task.ID
	ok := selectable(ck)
	open := m.expanded[id]
	ui.Column(c.Key("row-" + id)).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).Gap(12).AlignItems(ui.Center).Children(func() {
			state := kit.Unchecked
			if ok && m.sel[id] {
				state = kit.Checked
			}
			check := kit.Check(c.Key("check"), t, i18n.T("勾选 ")+title, state, blue, !ok)
			if ok {
				check.OnClick(func() { m.toggle(id) })
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(kit.TextBody).SingleLine().Ellipsis("…").FillWidth()
				if ck.Note != "" {
					ui.Text(c, ck.Note).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine().Ellipsis("…").FillWidth()
				}
			})
			if label, color := checkTag(ck); label != "" {
				tag(c, label, color)
			}
			if ck.Size > 0 {
				ui.Text(c, kit.HumanSize(ck.Size)).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).
					Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
			}
			if len(ck.Detail) > 0 {
				icon := chevRight
				if open {
					icon = chevDown
				}
				kit.IconButton(c.Key("detail"), t, i18n.T("展开明细 ")+title, icon, 24).Background(t.Surface).
					OnClick(func() { m.expanded[id] = !open })
			}
		})
		if open {
			ui.Column(c.Key("details")).FillWidth().Padding(0, 12, 10, 44).Gap(3).Children(func() {
				for _, line := range ck.Detail {
					ui.Text(c, line).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(t.Faint).SingleLine().Ellipsis("…").FillWidth()
				}
			})
		}
	})
}

func checkTag(c core.Check) (string, ui.Color) {
	if c.Status != core.StatusReady {
		color := gray
		switch c.Status {
		case core.StatusFailed:
			color = red
		case core.StatusAttention:
			color = orange
		}
		return c.Status.Label(), color
	}
	if c.Task.Group == core.GroupAdmin {
		return i18n.T("需要管理员权限"), orange
	}
	if c.Task.Group == core.GroupUser && !c.Task.Default {
		return i18n.T("需确认"), orange
	}
	return "", ui.Color{}
}

func tag(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(kit.TextCaption).FontWeight(kit.WeightSemibold).Padding(2, 8).Radius(kit.RadiusS).
		Background(color.Alpha(0.16)).TextColor(color).Shrink(0).SingleLine()
}

type repairItem struct {
	id, title, button string
}

var repairItems = []repairItem{
	{"input_method", i18n.T("输入法切换"), i18n.T("重启输入法")},
	{"spotlight", i18n.T("Spotlight"), i18n.T("重启 Spotlight")},
	{"notifications", i18n.T("通知中心"), i18n.T("重启通知中心")},
	{"universal_clipboard", i18n.T("通用剪贴板"), i18n.T("重启通用剪贴板")},
}

func (m *Module) repairStatus(id string) (string, ui.Color) {
	if m.repairBusy[id] {
		return i18n.T("重启中…"), gray
	}
	o, ok := m.repairs[id]
	if !ok {
		return i18n.T("正常"), gray
	}
	switch o.Status {
	case core.RepairRefreshed:
		return i18n.T("已刷新"), blue
	case core.RepairFailed:
		return i18n.T("重启失败"), red
	default:
		return i18n.T("正常"), gray
	}
}

// repairCard 快速修复卡片：单独重启输入法、Spotlight、通知中心、通用剪贴板。
func (m *Module) repairCard(c *ui.Context, t kit.Theme) {
	ui.Column(c.Key("repair-card")).FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Padding(12, 16, 8, 16).Children(func() {
			ui.Text(c, i18n.T("修复小毛病")).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine()
			ui.Text(c, i18n.T("输入法、Spotlight、通知中心或通用剪贴板异常时，可以单独重启对应服务")).
				FontSize(kit.TextSecondary).TextColor(t.Muted).FillWidth()
		})
		for _, item := range repairItems {
			m.repairRow(c, t, item)
		}
	})
}

func (m *Module) repairRow(c *ui.Context, t kit.Theme, item repairItem) {
	busy := m.repairBusy[item.id]
	ui.Row(c.Key("repair-"+item.id)).FillWidth().Padding(8, 12).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, item.title).FontSize(kit.TextBody).Grow(1).SingleLine()
		label, color := m.repairStatus(item.id)
		tag(c, label, color)
		btn := kit.PillButton(c.Key("repair-btn-"+item.id), t, item.button, false).Disabled(busy)
		if !busy {
			btn.OnClick(func() { m.restartRepair(item.id) })
		}
	})
}

// bottomBar 底部固定栏：已选 N 项 · 全选 / 清空 / 推荐 + 右侧白色胶囊「开始优化」。
func (m *Module) bottomBar(c *ui.Context, t kit.Theme) {
	sel := m.selected()
	ui.Row(c.Key("bottom")).FillWidth().Height(bottomBarH).Shrink(0).Padding(0, kit.PageX).Gap(14).
		Background(t.BgBottom.Alpha(0.92)).Border(1, ui.RGBA(255, 255, 255, 0.06)).BorderWidth(1, 0, 0, 0).Children(func() {
		ui.Text(c, fmt.Sprintf(i18n.T("已选 %d 项"), len(sel))).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).SingleLine()
		link := func(label string, fn func()) {
			b := ui.ButtonBase(c.Key("link-" + label)).Label(label).TextColor(blue).FontSize(kit.TextBody)
			if b.Hovered() {
				b.TextColor(white)
			}
			b.Children(func() { ui.Text(c, label).SingleLine() })
			b.OnClick(fn)
		}
		ui.Row(c).Gap(6).Children(func() {
			link(i18n.T("全选"), m.selectAll)
			ui.Text(c, "·").TextColor(t.Faint)
			link(i18n.T("清空"), m.clearAll)
			ui.Text(c, "·").TextColor(t.Faint)
			link(i18n.T("推荐"), m.recommend)
		})
		ui.Spacer(c)
		b := ui.ButtonBase(c.Key("run")).Label(i18n.T("开始优化")).Height(kit.ButtonL).Padding(0, 34).Radius(kit.ButtonL / 2).
			Background(white).TextColor(ink).Disabled(len(sel) == 0)
		if len(sel) == 0 {
			b.Opacity(0.4)
		}
		b.Children(func() {
			ui.Text(c, i18n.T("开始优化")).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine()
		})
		b.OnClick(func() {
			if len(sel) > 0 {
				m.confirm = true
			}
		})
	})
}

// confirmDialog 确认框：写明将执行多少项、管理员任务数，以及不可逆 / 耗时 / 断网提示；确认后才开始执行。
func (m *Module) confirmDialog(c *ui.Context, t kit.Theme) {
	sel := m.selected()
	adminN := 0
	picked := make(map[string]bool, len(sel))
	for _, ck := range sel {
		picked[ck.Task.ID] = true
		if ck.Task.Group == core.GroupAdmin {
			adminN++
		}
	}
	destructive := false
	for _, id := range []string{"saved_state_cleanup", "fix_broken_configs", "shared_file_list_repair", "quarantine_cleanup", "notification_cleanup", "coreduet_cleanup"} {
		if picked[id] {
			destructive = true
			break
		}
	}
	ui.Box(c.Key("confirm")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
		// 遮罩：点遮罩等于取消
		ui.ButtonBase(c.Key("scrim")).Label(i18n.T("取消优化")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.55)).OnClick(func() { m.confirm = false })
		// 对话框也脱离文档流，才会叠在（绝对定位的）遮罩上面
		ui.Column(c.Key("dialog")).Attach(ui.AnchorCenter, ui.AnchorCenter).Width(460).Padding(26, 28).Gap(14).Radius(18).Background(ui.Hex("#1d2333")).
			Border(1, ui.RGBA(255, 255, 255, 0.08)).Shadow(0, 20, 60, 0, ui.RGBA(0, 0, 0, 0.5)).Children(func() {
			ui.Text(c, fmt.Sprintf(i18n.T("优化 %d 项？"), len(sel))).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
			ui.Text(c, fmt.Sprintf(i18n.T("将执行 %d 项（其中管理员任务 %d 项）"), len(sel), adminN)).
				Font(kit.Mono).FontSize(kit.TextTitle).TextColor(blue).SingleLine()
			line := func(text string, color ui.Color) {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, "•").FontSize(kit.TextBody).TextColor(color).Shrink(0)
					ui.Text(c, text).FontSize(kit.TextBody).TextColor(color).Grow(1).MinWidth(0)
				})
			}
			ui.Column(c).FillWidth().Gap(8).Margin(4, 0, 6, 0).Children(func() {
				if adminN > 0 {
					line(i18n.T("包含需要管理员权限的任务：会弹一次管理员密码框。"), orange)
				}
				if destructive {
					line(i18n.T("旧保存状态、损坏配置、共享文件列表、下载记录、旧通知和使用数据会直接删除，不进废纸篓，删除后无法恢复。"), orange)
				}
				if picked["spotlight_index_optimize"] {
					line(i18n.T("Spotlight 索引重建可能需要 1–2 小时。"), t.Muted)
				}
				if picked["network_optimization"] || picked["network_stack_optimize"] {
					line(i18n.T("刷新 DNS 或网络栈时网络可能短暂中断。"), t.Muted)
				}
				if picked["disk_verify"] {
					line(i18n.T("磁盘校验只读，最多等待 30 秒；卷有问题时可能更久。"), t.Muted)
				}
				if picked["eject_stale_disk_images"] {
					line(i18n.T("弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。"), t.Muted)
				}
				line(i18n.T("执行前会重新检查；过程中可以取消，当前这一项做完就停。"), t.Muted)
			})
			ui.Row(c).FillWidth().Gap(10).Justify(ui.End).Children(func() {
				kit.PillButton(c.Key("no"), t, i18n.T("取消"), false).OnClick(func() { m.confirm = false })
				kit.PillButton(c.Key("yes"), t, i18n.T("开始优化"), true).Label(i18n.T("确认开始优化")).OnClick(m.startRun)
			})
		})
	})
}

// runningView 优化中：奔跑田鼠 + 进度 + 当前项 + 取消（当前这一项做完就停）。
func (m *Module) runningView(c *ui.Context, t kit.Theme) {
	total := len(m.plan)
	ui.Column(c).Fill().Center().Gap(14).Padding(kit.PageTop, kit.PageX, 50, kit.PageX).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()
		kit.RunningVole(c, 1.6*kit.Hero, kit.RunningFPS, true)
		ui.Text(c, i18n.T("优化中")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
		frac := float32(0)
		if total > 0 {
			frac = float32(m.runDone) / float32(total)
		}
		ui.Box(c).Width(360).Height(6).Radius(3).Background(t.Surface).Margin(6, 0, 0, 0).Children(func() {
			ui.Box(c).WidthPercent(max(frac, 0.02) * 100).FillHeight().Radius(3).Background(blue)
		})
		ui.Text(c, fmt.Sprintf(i18n.T("第 %d / %d 项 · 已释放 %s"), min(m.runDone+1, total), total, kit.HumanSize(m.runFreed))).
			Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine()
		if m.runDone < total {
			ui.Text(c, taskTitle(m.plan[m.runDone].Task.ID)).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(t.Faint).
				SingleLine().Ellipsis("…").MaxWidth(560)
		}
		label := i18n.T("取消")
		if m.cancelling {
			label = i18n.T("正在完成当前这一项…")
		}
		b := kit.PillButton(c.Key("cancel-run"), t, label, false).Margin(10, 0, 0, 0).Disabled(m.cancelling)
		b.OnClick(m.cancelRun)
	})
}

// doneView 完成页：释放了多少；无需处理、跳过、失败、取消的项及原因；查看日志；返回首屏。
func (m *Module) doneView(c *ui.Context, t kit.Theme) {
	rep := m.report
	appliedN, unchangedN, skippedN, canceledN := 0, 0, 0, 0
	var problems []core.Outcome
	for _, o := range rep.Outcomes {
		switch o.Status {
		case core.StatusApplied:
			appliedN++
		case core.StatusUnchanged:
			unchangedN++
		case core.StatusSkipped:
			skippedN++
		case core.StatusCanceled:
			canceledN++
		}
		switch o.Status {
		case core.StatusFailed, core.StatusSkipped, core.StatusUnavailable, core.StatusAttention, core.StatusCanceled:
			problems = append(problems, o)
		}
	}
	title := i18n.T("优化完成")
	if rep.Freed > 0 {
		title = i18n.T("已释放 ") + kit.HumanSize(rep.Freed)
	}
	ui.Column(c).Fill().Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()
		ui.Scroll(c.Key("done-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(12).Padding(kit.PageTop, kit.PageX, 12, kit.PageX).Children(func() {
				kit.Art(c, kit.ArtCleanDone, kit.ArtM)
				ui.Text(c, title).Font(kit.Mono).FontSize(kit.TextDisplay).FontWeight(kit.WeightSemibold).SingleLine()
				sub := fmt.Sprintf(i18n.T("执行 %d 项 · 无需处理 %d 项 · 跳过 %d 项"), appliedN, unchangedN, skippedN)
				if rep.Canceled {
					sub += fmt.Sprintf(i18n.T("；已取消，剩下 %d 项没有处理"), canceledN)
				}
				ui.Text(c, sub).FontSize(kit.TextBody).TextColor(t.Muted).SingleLine()
				if len(problems) > 0 {
					ui.Column(c.Key("problems")).Width(640).MaxHeight(260).Margin(10, 0, 0, 0).Radius(kit.RadiusL).Background(t.Surface).Clip().Children(func() {
						ui.Text(c, fmt.Sprintf(i18n.T("%d 项需要留意"), len(problems))).FontSize(kit.TextSecondary).FontWeight(kit.WeightSemibold).
							TextColor(t.Muted).Padding(12, 16, 6, 16)
						ui.Scroll(c.Key("list")).FillWidth().MinHeight(0).Grow(1).Children(func() {
							ui.Column(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
								for _, o := range problems {
									m.problemRow(c, t, o)
								}
							})
						})
					})
				}
				ui.Column(c).Width(640).Children(func() { m.repairCard(c, t) })
			})
		})
		ui.Row(c).FillWidth().Shrink(0).Justify(ui.Center).Gap(10).Padding(0, kit.PageX, 24, kit.PageX).Children(func() {
			kit.PillButton(c.Key("log"), t, i18n.T("查看日志"), false).OnClick(func() { m.openPath(m.be.LogDir()) })
			kit.PillButton(c.Key("ok"), t, i18n.T("完成"), true).OnClick(m.finish)
		})
	})
}

func (m *Module) problemRow(c *ui.Context, t kit.Theme, o core.Outcome) {
	color := t.Muted
	switch o.Status {
	case core.StatusFailed:
		color = red
	case core.StatusAttention:
		color = orange
	}
	ui.Row(c.Key(o.Check.Task.ID)).FillWidth().Gap(10).Padding(7, 8).Children(func() {
		tag(c, o.Status.Label(), color)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, taskTitle(o.Check.Task.ID)).FontSize(kit.TextBody).SingleLine().Ellipsis("…").FillWidth()
			if o.Note != "" {
				ui.Text(c, o.Note).FontSize(kit.TextCaption).TextColor(t.Faint).MaxLines(2).FillWidth()
			}
		})
	})
}
