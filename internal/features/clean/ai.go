// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	core "vole/internal/core/clean"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// ── 分区结构 ──

type aiSection struct {
	key, title, note, tag string
	chips                 bool
	total                 int64
	groups                []aiGroup
}

type aiGroup struct {
	key, title, note string
	items            []core.Item
	rows             []aiCacheRow
	defOpen          bool
}

type aiCacheRow struct {
	rule       core.Rule
	items      []core.Item
	title      string
	sub        string
	dir        string
	blocked    string
	blockTip   string
	size       int64
	selectable bool
}

func (r aiCacheRow) selectableItems() []core.Item {
	if !r.selectable {
		return nil
	}
	return r.items
}

func (g aiGroup) allItems() []core.Item {
	if len(g.rows) > 0 {
		var out []core.Item
		for _, r := range g.rows {
			out = append(out, r.items...)
		}
		return out
	}
	return g.items
}

func (g aiGroup) selectableItems() []core.Item {
	if len(g.rows) > 0 {
		var out []core.Item
		for _, r := range g.rows {
			out = append(out, r.selectableItems()...)
		}
		return out
	}
	var out []core.Item
	for _, it := range g.items {
		if selectable(it) {
			out = append(out, it)
		}
	}
	return out
}

func (g aiGroup) isHistory() bool { return strings.HasPrefix(g.key, "history:") }

// aiSections 按规则顺序把 AI 页的项聚成「缓存与旧版本」「对话历史」「Worktree」三个分区。
func (m *Module) aiSections() []aiSection {
	items := m.aiItems()
	buckets := map[string][]core.Item{}
	for _, it := range items {
		buckets[it.RuleID] = append(buckets[it.RuleID], it)
	}

	var sections []aiSection
	var bundleGroups []aiGroup

	if oldItems := buckets["ai.claude.versions"]; len(oldItems) > 0 {
		bundleGroups = append(bundleGroups, aiGroup{
			key: "old", title: i18n.T("旧版本"), note: oldItems[0].Note,
			items: oldItems, defOpen: false,
		})
	}

	var rows []aiCacheRow
	for _, rule := range core.AIToolRules() {
		if rule.ID == "ai.claude.versions" || strings.HasPrefix(rule.ID, "ai.history.") || rule.ID == "ai.worktrees" {
			continue
		}
		ruleItems := buckets[rule.ID]
		if len(ruleItems) == 0 {
			continue
		}
		row := aiCacheRow{
			rule: rule, items: ruleItems, title: rule.Title,
			size: sizeOf(ruleItems), dir: commonDir(ruleItems),
		}
		if len(ruleItems) == 1 {
			_, pretty, _ := strings.Cut(ruleItems[0].ID, ":")
			row.sub = pretty
		} else {
			row.sub = i18n.Tf("共 %d 项，位于 %s", len(ruleItems), commonPrettyDir(ruleItems))
		}
		row.selectable = true
		for _, it := range ruleItems {
			if it.Blocked != "" {
				row.selectable = false
				row.blocked = shortBlockLabel(it)
				row.blockTip = it.Blocked
				break
			}
		}
		rows = append(rows, row)
	}
	if len(rows) > 0 {
		bundleGroups = append(bundleGroups, aiGroup{
			key: "cache", title: i18n.T("缓存和临时文件"),
			note: i18n.T("Codex、Claude 和 Magpie 的缓存，需要时自动重建"),
			rows: rows,
		})
	}
	if len(bundleGroups) > 0 {
		var total int64
		for _, g := range bundleGroups {
			total += sizeOf(g.selectableItems())
		}
		sections = append(sections, aiSection{
			key: "bundle", title: i18n.T("缓存与旧版本"),
			note:  i18n.T("缓存可重新生成，旧版本已不再使用"),
			total: total, groups: bundleGroups,
		})
	}

	var histItems []core.Item
	histBuckets := map[string][]core.Item{}
	for _, it := range items {
		if strings.HasPrefix(it.RuleID, "ai.history.") {
			histBuckets[it.RuleID] = append(histBuckets[it.RuleID], it)
		}
	}
	for _, rule := range core.AIToolRules() {
		if strings.HasPrefix(rule.ID, "ai.history.") {
			histItems = append(histItems, histBuckets[rule.ID]...)
		}
	}
	if len(histItems) > 0 {
		histNote := i18n.T("旧会话移到废纸篓，需要时可以找回")
		for _, it := range histItems {
			if it.Disposal != core.ToTrash {
				histNote = i18n.T("旧会话：文件型的移到废纸篓，数据库里的直接删除")
				break
			}
		}
		sections = append(sections, aiSection{
			key: "history", title: i18n.T("对话历史"),
			note:  histNote,
			tag:   i18n.T("需确认"),
			chips: true, total: selectableSize(histItems),
			groups: groupAIGroups(histItems, "history:", false),
		})
	}

	var wtItems []core.Item
	for _, it := range items {
		if it.RuleID == "ai.worktrees" {
			wtItems = append(wtItems, it)
		}
	}
	if len(wtItems) > 0 {
		sections = append(sections, aiSection{
			key: "worktree", title: i18n.T("Worktree"),
			note:   i18n.T("AI 工具创建的 Git worktree；只移除干净的工作树，分支保留"),
			tag:    i18n.T("需确认"),
			total:  selectableSize(wtItems),
			groups: groupAIGroups(wtItems, "worktree:", true),
		})
	}
	return sections
}

// groupAIGroups 按 Item.Group 首次出现顺序分组；allOpen 为 false 时全部默认收起。
func groupAIGroups(items []core.Item, prefix string, allOpen bool) []aiGroup {
	var out []aiGroup
	at := map[string]int{}
	for _, it := range items {
		i, ok := at[it.Group]
		if !ok {
			i = len(out)
			at[it.Group] = i
			out = append(out, aiGroup{
				key: prefix + it.Group, title: it.Group,
				defOpen: allOpen,
			})
		}
		out[i].items = append(out[i].items, it)
	}
	return out
}

func (m *Module) aiSectionSelectedSize(s aiSection) int64 {
	var n int64
	for _, g := range s.groups {
		for _, it := range g.selectableItems() {
			if m.aiSel[it.ID] {
				n += it.Size
			}
		}
	}
	return n
}

func selectableSize(items []core.Item) int64 {
	var n int64
	for _, it := range items {
		if selectable(it) {
			n += it.Size
		}
	}
	return n
}

func (m *Module) aiGroupOpen(g aiGroup) bool {
	if v, ok := m.aiOpen[g.key]; ok {
		return v
	}
	return g.defOpen
}

// ── 选择与快捷勾选 ──

func (m *Module) aiItems() []core.Item {
	if m.aiRes == nil {
		return nil
	}
	return m.aiRes.Items()
}

// aiSelectableIDs 返回 AI 页当前可勾选的项 ID 集合：由 aiSections() 的分组推导，
// 缓存行里只要有一项被挡住，整行（含其中未挡住的项）都不可勾选，与行级禁用的展示一致。
func (m *Module) aiSelectableIDs() map[string]bool {
	ids := make(map[string]bool)
	for _, s := range m.aiSections() {
		for _, g := range s.groups {
			for _, it := range g.selectableItems() {
				ids[it.ID] = true
			}
		}
	}
	return ids
}

// aiSelected 是 AI 页勾选的项（按扫描结果顺序）。
func (m *Module) aiSelected() []core.Item {
	ids := m.aiSelectableIDs()
	var out []core.Item
	for _, it := range m.aiItems() {
		if ids[it.ID] && m.aiSel[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

// aiRecommend 恢复 AI 页默认勾选。
func (m *Module) aiRecommend() {
	m.aiChip = 0
	m.aiSel = map[string]bool{}
	ids := m.aiSelectableIDs()
	for _, it := range m.aiItems() {
		if ids[it.ID] && it.Default {
			m.aiSel[it.ID] = true
		}
	}
}

func (m *Module) aiSelectAll() {
	m.aiChip = 0
	ids := m.aiSelectableIDs()
	for _, it := range m.aiItems() {
		if ids[it.ID] {
			m.aiSel[it.ID] = true
		}
	}
}

func (m *Module) aiClearAll() {
	m.aiChip = 0
	m.aiSel = map[string]bool{}
}

// aiItemsState 是一组项在 sel 下的三态勾选状态（被挡住的不算）。
func aiItemsState(sel map[string]bool, items []core.Item) kit.CheckState {
	n, picked := 0, 0
	for _, it := range items {
		if selectable(it) {
			n++
			if sel[it.ID] {
				picked++
			}
		}
	}
	switch {
	case picked == 0:
		return kit.Unchecked
	case picked == n:
		return kit.Checked
	}
	return kit.Mixed
}

func anyHistory(items []core.Item) bool {
	for _, it := range items {
		if strings.HasPrefix(it.RuleID, "ai.history.") {
			return true
		}
	}
	return false
}

// aiToggleItems：一组项全选了就全部取消，否则全部选上（被挡住或所在缓存行被挡住的不动）。
func (m *Module) aiToggleItems(items []core.Item) {
	if anyHistory(items) {
		m.aiChip = 0
	}
	ids := m.aiSelectableIDs()
	var eligible []core.Item
	for _, it := range items {
		if ids[it.ID] {
			eligible = append(eligible, it)
		}
	}
	if len(eligible) == 0 {
		return
	}
	all := aiItemsState(m.aiSel, eligible) == kit.Checked
	for _, it := range eligible {
		m.aiSel[it.ID] = !all
	}
}

func (m *Module) aiToggleItem(it core.Item) {
	if strings.HasPrefix(it.RuleID, "ai.history.") {
		m.aiChip = 0
	}
	if m.aiSelectableIDs()[it.ID] {
		m.aiSel[it.ID] = !m.aiSel[it.ID]
	}
}

// aiHistoryItems 是 AI 页里对话历史的项。
func (m *Module) aiHistoryItems() []core.Item {
	var out []core.Item
	for _, it := range m.aiItems() {
		if strings.HasPrefix(it.RuleID, "ai.history.") {
			out = append(out, it)
		}
	}
	return out
}

// historyOlderThan 判断项是否早于 days 天前（刚好等于不算）。
func historyOlderThan(it core.Item, days int, now time.Time) bool {
	return now.Sub(it.ModTime) > time.Duration(days)*24*time.Hour
}

// applyAIChip 按时间快捷勾选历史项；再点同一个 chip 取消。
func (m *Module) applyAIChip(days int) {
	hist := m.aiHistoryItems()
	ids := m.aiSelectableIDs()
	if m.aiChip == days {
		m.aiChip = 0
		for _, it := range hist {
			if ids[it.ID] {
				delete(m.aiSel, it.ID)
			}
		}
		return
	}
	m.aiChip = days
	now := time.Now()
	for _, it := range hist {
		if !ids[it.ID] {
			continue
		}
		if historyOlderThan(it, days, now) {
			m.aiSel[it.ID] = true
		} else {
			delete(m.aiSel, it.ID)
		}
	}
}

// ── 页头与底栏 ──

func (m *Module) aiHeader(c *ui.Context, t kit.Theme) {
	ui.Box(c.Key("header")).FillWidth().Shrink(0).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()
		ui.Row(c).FillWidth().Padding(kit.PageTop, kit.PageX+44, 18, kit.PageX).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
				ui.Text(c, i18n.T("AI 工具清理与维护")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
				if s := m.aiSubtitle(); s != "" {
					ui.Text(c, s).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine().Ellipsis("…").FillWidth()
				}
				if s := m.aiSkippedSummary(); s != "" {
					ui.Text(c, s).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).MaxLines(2).FillWidth()
				}
				if s := m.aiCatNote(); s != "" {
					ui.Text(c, s).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).MaxLines(2).FillWidth()
				}
			})
		})
		kit.IconButton(c.Key("close"), t, i18n.T("关闭"), closeIcon, 28).Background(t.Surface).
			Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeAI)
	})
}

func (m *Module) aiSubtitle() string {
	hasOld, hasCache, hasHist, hasWT := false, false, false, false
	var total int64
	for _, s := range m.aiSections() {
		total += s.total
		switch s.key {
		case "bundle":
			for _, g := range s.groups {
				switch g.key {
				case "old":
					hasOld = true
				case "cache":
					hasCache = true
				}
			}
		case "history":
			hasHist = true
		case "worktree":
			hasWT = true
		}
	}
	var names []string
	if hasOld {
		names = append(names, i18n.T("旧版本"))
	}
	if hasCache {
		names = append(names, i18n.T("缓存和临时文件"))
	}
	if hasHist {
		names = append(names, i18n.T("对话历史"))
	}
	if hasWT {
		names = append(names, i18n.T("Worktree"))
	}
	if len(names) == 0 {
		return ""
	}
	return i18n.Tf("可清理 %s · %s", kit.HumanSize(total), strings.Join(names, i18n.T("、")))
}

func (m *Module) aiSkippedSummary() string {
	var apps []string
	var runSize int64
	runN := 0
	for _, it := range m.aiItems() {
		if it.Block != core.BlockRunning {
			continue
		}
		runN++
		runSize += it.Size
		seen := false
		for _, a := range apps {
			if strings.EqualFold(a, it.BlockApp) {
				seen = true
				break
			}
		}
		if !seen {
			apps = append(apps, it.BlockApp)
		}
	}
	if runN == 0 {
		return ""
	}
	sort.Strings(apps)
	return fmt.Sprintf(i18n.T("关闭 %s 后可再清理 %s · %d 项"), strings.Join(apps, i18n.T("、")), kit.HumanSize(runSize), runN)
}

func (m *Module) aiCatNote() string {
	if m.aiRes != nil && len(m.aiRes.Categories) > 0 {
		return m.aiRes.Categories[0].Note
	}
	return ""
}

func shortBlockLabel(it core.Item) string {
	switch it.Block {
	case core.BlockRunning:
		return i18n.T("使用中")
	case core.BlockProtected:
		return i18n.T("受保护")
	case core.BlockWhitelist:
		return i18n.T("在白名单里")
	case core.BlockSystem:
		return i18n.T("系统占用")
	case core.BlockFDA:
		return i18n.T("需要完全磁盘访问")
	}
	return it.Blocked
}

// prettyDir 返回 pretty 路径的上一级目录；`~` 和 `/` 到头。
func prettyDir(p string) string {
	if p == "~" || p == "/" {
		return p
	}
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return p
	}
	if i == 0 {
		return "/"
	}
	return p[:i]
}

// commonPrettyDir 在 ID 冒号后的 pretty 路径上找共同上级目录。
func commonPrettyDir(items []core.Item) string {
	if len(items) == 0 {
		return ""
	}
	_, first, _ := strings.Cut(items[0].ID, ":")
	dir := prettyDir(first)
	for _, it := range items[1:] {
		_, p, _ := strings.Cut(it.ID, ":")
		for dir != "~" && dir != "/" && dir != "" && p != dir && !strings.HasPrefix(p, dir+"/") {
			dir = prettyDir(dir)
		}
	}
	return dir
}

func aiRunLabel(sel []core.Item) string {
	if len(sel) == 0 {
		return i18n.T("清理 · ") + kit.HumanSize(0)
	}
	trash := true
	for _, it := range sel {
		if it.Disposal != core.ToTrash || len(it.Command) > 0 {
			trash = false
			break
		}
	}
	if trash {
		return i18n.T("移到废纸篓 · ") + kit.HumanSize(sizeOf(sel))
	}
	return i18n.T("清理 · ") + kit.HumanSize(sizeOf(sel))
}

func (m *Module) aiBottomBar(c *ui.Context, t kit.Theme) {
	sel := m.aiSelected()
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
			link(i18n.T("全选"), m.aiSelectAll)
			ui.Text(c, "·").TextColor(t.Faint)
			link(i18n.T("清空"), m.aiClearAll)
			ui.Text(c, "·").TextColor(t.Faint)
			link(i18n.T("推荐"), m.aiRecommend)
		})
		ui.Spacer(c)
		label := aiRunLabel(sel)
		b := ui.ButtonBase(c.Key("run")).Label(label).Height(kit.ButtonL).Padding(0, 34).Radius(kit.ButtonL / 2).
			Background(white).TextColor(ink).Disabled(len(sel) == 0)
		if len(sel) == 0 {
			b.Opacity(0.4)
		}
		b.Children(func() { ui.Text(c, label).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine() })
		b.OnClick(func() { m.confirm = true })
	})
}

// ── 渲染 ──

func (m *Module) aiResultsView(c *ui.Context, t kit.Theme) {
	ui.Box(c).Fill().Children(func() {
		ui.Column(c).Fill().Children(func() {
			m.aiHeader(c, t)
			ui.Scroll(c.Key("ai-cards")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(10).Padding(4, kit.PageX, 16, kit.PageX).Children(func() {
					sections := m.aiSections()
					for _, s := range sections {
						m.aiSectionView(c, t, s)
					}
					if len(sections) == 0 {
						ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(40, 0).Children(func() {
							kit.Art(c, kit.ArtCleanDone, kit.ArtS)
							ui.Text(c, i18n.T("没有发现可以清理的内容")).FontSize(kit.TextHeadline)
						})
					}
				})
			})
			m.aiBottomBar(c, t)
		})
		if m.confirm {
			m.aiConfirmDialog(c, t)
		}
	})
}

// aiConfirmDialog 是 AI 页的确认框：写明多少项、多少空间，哪些永久删除、哪些移到废纸篓、哪些移除 Worktree。
func (m *Module) aiConfirmDialog(c *ui.Context, t kit.Theme) {
	sel := m.aiSelected()
	var perm, trash, cmds, permHist []core.Item
	for _, it := range sel {
		switch {
		case len(it.Command) > 0:
			cmds = append(cmds, it)
		case it.Disposal == core.ToTrash:
			trash = append(trash, it)
		case strings.HasPrefix(it.RuleID, "ai.history."):
			permHist = append(permHist, it)
		default:
			perm = append(perm, it)
		}
	}
	title := i18n.Tf("清理 %d 项？", len(sel))
	primary := i18n.T("确认清理")
	if len(perm) == 0 && len(cmds) == 0 && len(permHist) == 0 {
		title = i18n.Tf("移到废纸篓 %d 项？", len(sel))
		primary = i18n.T("移到废纸篓")
	}
	ui.Box(c.Key("confirm")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
		// 遮罩：点遮罩等于取消
		ui.ButtonBase(c.Key("scrim")).Label(i18n.T("取消清理")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.55)).OnClick(func() { m.confirm = false })
		// 对话框也脱离文档流，才会叠在（绝对定位的）遮罩上面
		ui.Column(c.Key("dialog")).Attach(ui.AnchorCenter, ui.AnchorCenter).Width(460).Padding(26, 28).Gap(14).Radius(18).Background(ui.Hex("#1d2333")).
			Border(1, ui.RGBA(255, 255, 255, 0.08)).Shadow(0, 20, 60, 0, ui.RGBA(0, 0, 0, 0.5)).Children(func() {
			ui.Text(c, title).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine()
			ui.Text(c, i18n.T("将释放约 ")+kit.HumanSize(sizeOf(sel))).Font(kit.Mono).FontSize(kit.TextTitle).TextColor(blue).SingleLine()
			line := func(text string, color ui.Color) {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, "•").FontSize(kit.TextBody).TextColor(color).Shrink(0)
					ui.Text(c, text).FontSize(kit.TextBody).TextColor(color).Grow(1).MinWidth(0)
				})
			}
			ui.Column(c).FillWidth().Gap(8).Margin(4, 0, 6, 0).Children(func() {
				if len(perm) > 0 {
					line(i18n.Tf("永久删除 %d 项（%s）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。", len(perm), kit.HumanSize(sizeOf(perm))), t.Text)
				}
				if len(permHist) > 0 {
					line(i18n.Tf("永久删除 %d 项（%s）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。", len(permHist), kit.HumanSize(sizeOf(permHist))), t.Text)
				}
				if len(trash) > 0 {
					hasOld, hasHist := false, false
					for _, it := range trash {
						if it.RuleID == "ai.claude.versions" {
							hasOld = true
						} else {
							hasHist = true
						}
					}
					what := i18n.T("对话历史")
					if hasOld && hasHist {
						what = i18n.T("旧版本和对话历史")
					} else if hasOld {
						what = i18n.T("旧版本")
					}
					line(i18n.Tf("移到废纸篓 %d 项（%s）：%s，需要时可以从废纸篓找回。", len(trash), kit.HumanSize(sizeOf(trash)), what), t.Muted)
				}
				if len(cmds) > 0 {
					line(i18n.Tf("移除 %d 个 Worktree（%s）：用 git worktree remove 移除干净的工作树，分支保留。", len(cmds), kit.HumanSize(sizeOf(cmds))), t.Muted)
				}
				line(i18n.T("清理时相关 app 如果正在运行，会自动跳过；过程中可以取消，当前这一项做完就停。"), t.Muted)
			})
			ui.Row(c).FillWidth().Gap(10).Justify(ui.End).Children(func() {
				kit.PillButton(c.Key("no"), t, i18n.T("取消"), false).OnClick(func() { m.confirm = false })
				kit.PillButton(c.Key("yes"), t, primary, true).Label(primary).OnClick(m.startRun)
			})
		})
	})
}

func (m *Module) aiSectionView(c *ui.Context, t kit.Theme, s aiSection) {
	ui.Column(c.Key("section-" + s.key)).FillWidth().Gap(10).Children(func() {
		sizeText := kit.HumanSize(s.total)
		if picked := m.aiSectionSelectedSize(s); picked > 0 {
			if selText := kit.HumanSize(picked); selText != sizeText {
				sizeText = i18n.Tf("%s / %s", selText, sizeText)
			}
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.title).FontSize(kit.TextHeadline).FontWeight(kit.WeightSemibold).SingleLine()
			if s.tag != "" {
				tag(c, s.tag, orange)
			}
			ui.Spacer(c)
			ui.Text(c, sizeText).Font(kit.Mono).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).TextColor(blue).SingleLine()
		})
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.note).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if s.chips {
				for _, n := range []int{15, 30, 60, 90} {
					n := n
					kit.Segment(c.Key(fmt.Sprintf("chip-%d", n)), t, i18n.Tf("%d 天前", n), m.aiChip == n).
						OnClick(func() { m.applyAIChip(n) })
				}
			}
		})
		ui.Column(c).FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip().Children(func() {
			for _, g := range s.groups {
				m.aiGroupRow(c, t, g)
			}
		})
	})
}

func (m *Module) aiGroupRow(c *ui.Context, t kit.Theme, g aiGroup) {
	open := m.aiGroupOpen(g)
	ui.Column(c.Key(g.key)).FillWidth().Gap(2).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(i18n.T("展开 ")+g.title).FillWidth().Height(52).Padding(0, 14).Gap(12).Justify(ui.Start)
		if head.Hovered() {
			head.Background(t.Hover)
		}
		head.OnClick(func() { m.aiOpen[g.key] = !open })
		head.Children(func() {
			items := g.selectableItems()
			kit.Check(c.Key("check"), t, i18n.T("勾选 ")+g.title, aiItemsState(m.aiSel, items), blue, len(items) == 0).
				OnClick(func() { m.aiToggleItems(items) })
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, g.title).FontSize(kit.TextBody).FontWeight(kit.WeightSemibold).SingleLine().Ellipsis("…")
				if g.note != "" {
					ui.Text(c, g.note).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine().Ellipsis("…")
				}
			})
			all := g.allItems()
			picked := 0
			var pickedSize int64
			for _, it := range items {
				if m.aiSel[it.ID] {
					picked++
					pickedSize += it.Size
				}
			}
			label := i18n.Tf("已选 %d/%d", picked, len(all))
			if picked > 0 {
				label = i18n.Tf("已选 %d/%d · %s", picked, len(all), kit.HumanSize(pickedSize))
			}
			ui.Text(c, label).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Faint).Shrink(0).SingleLine()
			ui.Text(c, kit.HumanSize(sizeOf(items))).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
			icon := chevDown
			if open {
				icon = chevUp
			}
			ui.Icon(c, icon).Size(kit.IconM, kit.IconM).Shrink(0).TextColor(t.Muted)
		})
		if open {
			ui.Column(c.Key("items")).FillWidth().Padding(0, 0, 0, 28).Gap(2).Children(func() {
				if len(g.rows) > 0 {
					for _, row := range g.rows {
						m.aiCacheRowView(c, t, row)
					}
				} else {
					for _, it := range g.items {
						m.aiItemRow(c, t, it)
					}
				}
			})
		}
	})
}

func (m *Module) aiItemRow(c *ui.Context, t kit.Theme, it core.Item) {
	ok := selectable(it)
	row := ui.Row(c.Key(it.ID)).FillWidth().Height(52).Padding(0, 12).Gap(12).Radius(kit.RadiusM)
	if ok && m.aiSel[it.ID] {
		row.Background(ui.RGBA(255, 255, 255, 0.04))
	}
	if it.Note != "" {
		row.Tooltip(it.Note)
	}
	_, pretty, _ := strings.Cut(it.ID, ":")
	row.Children(func() {
		state := kit.Unchecked
		if ok && m.aiSel[it.ID] {
			state = kit.Checked
		}
		kit.Check(c.Key("check"), t, i18n.T("勾选 ")+it.Title, state, blue, !ok).OnClick(func() { m.aiToggleItem(it) })
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			name := ui.Text(c, it.Title).FontSize(kit.TextBody).SingleLine().Ellipsis("…").FillWidth()
			if !ok {
				name.TextColor(t.Faint)
			}
			ui.Text(c, pretty).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(t.Faint).SingleLine().Ellipsis("…").FillWidth()
		})
		if !ok {
			tag(c, shortBlockLabel(it), t.Muted).Tooltip(it.Blocked).MaxWidth(420).Ellipsis("…")
		}
		size := kit.HumanSize(it.Size)
		if !ok || it.SizeUnknown {
			size = "—"
		}
		ui.Text(c, size).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
		path := it.Path
		kit.IconButton(c.Key("reveal"), t, i18n.T("在 Finder 中显示"), folderIcon, 26).Background(t.Surface).OnClick(func() { m.reveal(path) })
	})
}

func (m *Module) aiCacheRowView(c *ui.Context, t kit.Theme, row aiCacheRow) {
	r := ui.Row(c.Key("row-"+row.rule.ID)).FillWidth().Height(44).Padding(0, 12).Gap(12)
	r.Children(func() {
		kit.Check(c.Key("check"), t, i18n.T("勾选 ")+row.title, aiItemsState(m.aiSel, row.selectableItems()), blue, !row.selectable).
			OnClick(func() { m.aiToggleItems(row.items) })
		ui.Text(c, row.title).FontSize(kit.TextBody).SingleLine().Ellipsis("…")
		if row.blocked != "" {
			tag(c, row.blocked, t.Muted).Tooltip(row.blockTip)
		}
		ui.Text(c, row.sub).Font(kit.Mono).FontSize(kit.TextCaption).TextColor(t.Faint).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		ui.Text(c, kit.HumanSize(row.size)).Font(kit.Mono).FontSize(kit.TextSecondary).TextColor(t.Muted).Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
		if row.selectable {
			dir := row.dir
			kit.IconButton(c.Key("reveal"), t, i18n.T("在 Finder 中显示"), folderIcon, 26).Background(t.Surface).OnClick(func() { m.reveal(dir) })
		}
	})
}
