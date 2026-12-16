// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"github.com/egoist/mygo/ui"

	core "vole/internal/core/clean"
	"vole/internal/i18n"
	"vole/internal/kit"
)

// aiResultsView 是「AI 工具清理与维护」页（本任务先放最小占位，后续替换为完整页面）。
func (m *Module) aiResultsView(c *ui.Context, t kit.Theme) {
	ui.Box(c).Fill().Children(func() {
		ui.Text(c, i18n.T("AI 工具清理与维护")).FontSize(kit.TextLargeTitle).FontWeight(kit.WeightSemibold).SingleLine().
			Padding(kit.PageTop, kit.PageX)
		kit.IconButton(c.Key("close"), t, i18n.T("关闭"), closeIcon, 28).Background(t.Surface).
			Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeAI)
	})
}

// ── AI 页勾选 ──

func (m *Module) aiItems() []core.Item {
	if m.aiRes == nil {
		return nil
	}
	return m.aiRes.Items()
}

// aiSelected 是 AI 页勾选的项（按扫描结果顺序）。
func (m *Module) aiSelected() []core.Item {
	var out []core.Item
	for _, it := range m.aiItems() {
		if selectable(it) && m.aiSel[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

// aiRecommend 恢复 AI 页默认勾选。
func (m *Module) aiRecommend() {
	m.aiSel = map[string]bool{}
	for _, it := range m.aiItems() {
		if selectable(it) && it.Default {
			m.aiSel[it.ID] = true
		}
	}
}

func (m *Module) aiSelectAll() {
	for _, it := range m.aiItems() {
		if selectable(it) {
			m.aiSel[it.ID] = true
		}
	}
}

func (m *Module) aiClearAll() { m.aiSel = map[string]bool{} }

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

// aiToggleItems：一组项全选了就全部取消，否则全部选上（被挡住的不动）。
func (m *Module) aiToggleItems(items []core.Item) {
	all := aiItemsState(m.aiSel, items) == kit.Checked
	for _, it := range items {
		if selectable(it) {
			m.aiSel[it.ID] = !all
		}
	}
}

func (m *Module) aiToggleItem(it core.Item) {
	if selectable(it) {
		m.aiSel[it.ID] = !m.aiSel[it.ID]
	}
}
