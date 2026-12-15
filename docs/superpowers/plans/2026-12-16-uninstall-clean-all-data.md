# 卸载快捷「清理全部数据」实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在软件 tab 选中 app 的行里加一个「清理全部数据」快捷按钮，一键勾选该 app 全部可清理关联文件（含个人数据），再点恢复默认。

**Architecture:** 勾选状态仍只存在 `filesState.sel` 里，按钮状态由 `fs.files` + `fs.sel` 实时推导，不加新字段；模块层提供 `toggleCleanAll` 和三个纯判断 helper，视图层在 `appRow` 里渲染按钮；确认框补个人数据总大小。

**Tech Stack:** Go、`internal/features/apps`（自研 UI 树 + `ui.NewTester` 无头测试）、`internal/i18n` 译文表。

**Spec:** `docs/superpowers/specs/2026-12-16-uninstall-clean-all-data-design.md`

## Global Constraints

- 实现落在当前 `publish` 分支；恢复默认逐项写 `f.Default`，不硬编码缓存/个人数据。
- 可勾选的文件仅 `core.KindCache`、`core.KindData`；`core.KindSystem` 永远不参与（`publish` 分支没有 `KindLocked`，不要引用）。
- 不自动展开关联文件列表；不新增全局入口；不改 CLI。
- 新文案走 `internal/i18n`，同时补 `internal/i18n/en.go` 和 `internal/i18n/ko.go`，否则 `internal/i18n` 的 `TestTablesCoverSource` 会失败。

## Review Focus

- 没有个人数据的 app（没关联文件、只有缓存、只有系统级项）：不显示按钮。
- 已选状态下再点按钮：恢复各项 `Default`（默认勾的仍勾、默认不勾的取消、系统级仍不勾），不是全部取消。
- 系统级文件：点「清理全部数据」后仍不可勾。
- 展开列表手动勾选/取消个人数据后，按钮文字在「清理全部数据」与「✓ 已选全部数据」之间正确切换。
- 确认框包含个人数据时显示项数与总大小（如约 792 KB / 79.7 GB）。

---

### Task 1: 模块层「清理全部数据」勾选逻辑

**Files:**
- Modify: `internal/features/apps/module.go`（`pickedFiles` 附近）
- Test: `internal/features/apps/module_test.go`

**Interfaces:**
- Consumes: `filesState{loading, files, sel}`、`core.File{Kind, Default, Size}`、`core.KindCache`、`core.KindData`、`core.KindSystem`。
- Produces:
  - `func selectableFile(f core.File) bool` — 仅 `KindCache` / `KindData` 为 true
  - `func hasPersonalData(files []core.File) bool` — 至少有一个 `selectableFile` 且 `KindData` 的项
  - `func (fs *filesState) allSelected() bool` — 至少有一个可勾选项，且所有可勾选项都已在 `sel` 中
  - `func (m *Module) toggleCleanAll(appPath string)` — 全选时逐项恢复 `f.Default`，否则把所有可勾选项设为已选；`fs` 为空或 `loading` 时什么都不做

- [ ] **Step 1: 写失败测试**

在 `internal/features/apps/module_test.go` 末尾加：

```go
func TestCleanAllSelectionLogic(t *testing.T) {
	be := fakeData()
	h := newHarness(t, be)
	h.m.OnActivate()
	h.drain(100 * time.Millisecond)
	h.click("勾选 Docker")

	fs := h.m.files["/Applications/Docker.app"]
	if fs == nil || fs.loading {
		t.Fatal("Docker 关联文件应已加载")
	}
	if !hasPersonalData(fs.files) {
		t.Fatal("Docker 应有个人数据")
	}
	if fs.allSelected() {
		t.Fatal("默认只勾缓存，不应是全选")
	}

	// 全选：缓存、个人数据都勾，系统级不碰
	h.m.toggleCleanAll("/Applications/Docker.app")
	h.tt.Frame()
	for _, f := range fs.files {
		want := selectableFile(f)
		if fs.sel[f.Path] != want {
			t.Fatalf("%s sel=%v want %v", f.Path, fs.sel[f.Path], want)
		}
	}
	if !fs.allSelected() {
		t.Fatal("全选后 allSelected 应为 true")
	}
	h.want("5 个文件 · 81.8 GB")
	if got := len(h.m.pickedFiles(mustApp(t, h.m, "/Applications/Docker.app"))); got != 4 {
		t.Fatalf("应勾 4 个可清理项，实际 %d", got)
	}

	// 再点一次：恢复默认（缓存勾、个人数据不勾、系统级不勾）
	h.m.toggleCleanAll("/Applications/Docker.app")
	h.tt.Frame()
	for _, f := range fs.files {
		want := selectableFile(f) && f.Default
		if fs.sel[f.Path] != want {
			t.Fatalf("恢复默认后 %s sel=%v want %v", f.Path, fs.sel[f.Path], want)
		}
	}
	if fs.allSelected() {
		t.Fatal("恢复默认后 allSelected 应为 false")
	}
	h.want("5 个文件 · 2.11 GB")

	// 没有个人数据的 app：hasPersonalData 为 false
	be.files["/Applications/CacheOnly.app"] = []core.File{
		file("~/Library/Caches/com.test.cacheonly", core.KindCache, 1000, ""),
		file("/Library/PrivilegedHelperTools/com.test.cacheonly", core.KindSystem, 0, ""),
	}
	if hasPersonalData(be.files["/Applications/CacheOnly.app"]) {
		t.Fatal("只有缓存和系统级项不算有个人数据")
	}
	// 默认全勾时 allSelected 从一开始就是 true
	all := &filesState{sel: map[string]bool{}}
	all.files = []core.File{{Path: "/x", Kind: core.KindData, Default: true}}
	all.sel["/x"] = true
	if !all.allSelected() {
		t.Fatal("可勾选项都已勾时 allSelected 应为 true")
	}
}

func mustApp(t *testing.T, m *Module, path string) core.App {
	t.Helper()
	for _, a := range m.apps {
		if a.Path == path {
			return a
		}
	}
	t.Fatalf("app not found: %s", path)
	return core.App{}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/features/apps/ -run TestCleanAllSelectionLogic -v`
Expected: 编译失败（`hasPersonalData` / `allSelected` / `toggleCleanAll` 未定义）。

- [ ] **Step 3: 实现 helper 和 toggle**

在 `internal/features/apps/module.go` 的 `pickedFiles` 后加：

```go
// selectableFile：能勾的关联文件（缓存、个人数据）；系统级不参与。
func selectableFile(f core.File) bool {
	return f.Kind == core.KindCache || f.Kind == core.KindData
}

// hasPersonalData：关联文件里有可勾选的个人数据。
func hasPersonalData(files []core.File) bool {
	for _, f := range files {
		if f.Kind == core.KindData {
			return true
		}
	}
	return false
}

// allSelected：至少有一个可勾选项，且所有可勾选项都已勾。
func (fs *filesState) allSelected() bool {
	seen := false
	for _, f := range fs.files {
		if !selectableFile(f) {
			continue
		}
		seen = true
		if !fs.sel[f.Path] {
			return false
		}
	}
	return seen
}

// toggleCleanAll：未全选时勾上全部可清理项（含个人数据）；已全选时逐项恢复默认勾选。
func (m *Module) toggleCleanAll(appPath string) {
	fs := m.files[appPath]
	if fs == nil || fs.loading {
		return
	}
	if fs.allSelected() {
		for _, f := range fs.files {
			if selectableFile(f) {
				fs.sel[f.Path] = f.Default
			}
		}
		return
	}
	for _, f := range fs.files {
		if selectableFile(f) {
			fs.sel[f.Path] = true
		}
	}
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/features/apps/ -run TestCleanAllSelectionLogic -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/features/apps/module.go internal/features/apps/module_test.go
git commit -m "feat(apps): 增加清理全部数据的勾选逻辑"
```

---

### Task 2: 行内「清理全部数据」按钮与译文

**Files:**
- Modify: `internal/features/apps/view.go`（`appRow`、`filesSummary` 附近）
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Test: `internal/features/apps/module_test.go`

**Interfaces:**
- Consumes: Task 1 的 `selectableFile`、`hasPersonalData`、`(*filesState).allSelected`、`(*Module).toggleCleanAll`。
- Produces: `func (m *Module) cleanAllButton(c *ui.Context, t kit.Theme, a core.App)`；按钮可见文本 `清理全部数据` / `✓ 已选全部数据`，无障碍 label 为 `清理全部数据（%s）` / `已选全部数据（%s）`（%s 为 app 名，测试点击用）。

- [ ] **Step 1: 写失败测试**

在 `internal/features/apps/module_test.go` 加：

```go
func TestCleanAllButton(t *testing.T) {
	be := fakeData()
	h := newHarness(t, be)
	h.m.OnActivate()
	h.drain(100 * time.Millisecond)

	// 未选中的 app 不显示按钮；没有关联文件的 app 也不显示
	h.click("勾选 Google Chrome")
	if h.tt.HasText("清理全部数据") {
		t.Fatal("没有个人数据时不应显示清理全部数据按钮")
	}
	h.click("勾选 Google Chrome") // 取消 Chrome

	// 选中 Docker：默认缓存已勾，按钮显示「清理全部数据」
	h.click("勾选 Docker")
	h.want("清理全部数据", "5 个文件 · 2.11 GB")
	if h.m.expanded["/Applications/Docker.app"] {
		t.Fatal("默认不应展开关联文件列表")
	}

	// 点击：全选个人数据，列表仍收起，大小更新
	h.click("清理全部数据（Docker）")
	h.want("✓ 已选全部数据", "5 个文件 · 81.8 GB")
	if h.m.expanded["/Applications/Docker.app"] {
		t.Fatal("点清理全部数据不应自动展开列表")
	}
	if h.tt.HasText("~/Library/Containers/com.docker.docker") {
		t.Fatal("列表未展开时不应显示关联文件明细")
	}

	// 再点：恢复默认
	h.click("已选全部数据（Docker）")
	h.want("清理全部数据", "5 个文件 · 2.11 GB")
	fs := h.m.files["/Applications/Docker.app"]
	if fs.sel["/Users/test/Library/Containers/com.docker.docker"] {
		t.Fatal("恢复默认后个人数据应取消勾选")
	}

	// 展开后手动勾一项个人数据：不是全选，按钮仍显示「清理全部数据」
	h.click("展开 Docker 的关联文件")
	h.click("勾选 ~/Library/Containers/com.docker.docker")
	h.want("清理全部数据")
	if h.tt.HasText("✓ 已选全部数据") {
		t.Fatal("只勾了一部分个人数据，不应显示已选全部数据")
	}
	// 点按钮全选，再手动取消一项 → 回到「清理全部数据」
	h.click("清理全部数据（Docker）")
	h.want("✓ 已选全部数据")
	h.click("勾选 ~/.docker/buildx")
	h.want("清理全部数据")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/features/apps/ -run TestCleanAllButton -v`
Expected: FAIL（找不到文字「清理全部数据」）。

- [ ] **Step 3: 实现按钮并挂到 appRow**

在 `internal/features/apps/view.go` 的 `filesSummary` 后加：

```go
// cleanAllButton：选中行里「清理全部数据」快捷按钮。有可勾选个人数据时显示；
// 未全选时点击全选，已全选时点击恢复默认。
func (m *Module) cleanAllButton(c *ui.Context, t kit.Theme, a core.App) {
	fs := m.files[a.Path]
	if fs == nil || fs.loading || !hasPersonalData(fs.files) {
		return
	}
	active := fs.allSelected()
	text, label := i18n.T("清理全部数据"), i18n.Tf("清理全部数据（%s）", a.Name)
	if active {
		text, label = i18n.T("✓ 已选全部数据"), i18n.Tf("已选全部数据（%s）", a.Name)
	}
	b := ui.ButtonBase(c.Key("clean-all")).Label(label).Height(kit.ControlL).Padding(0, 12).
		Radius(kit.ControlL / 2).TextColor(orange).Shrink(0)
	if active {
		b.Background(orange.Alpha(0.16))
	} else {
		b.Border(1, orange.Alpha(0.45))
		if b.Hovered() {
			b.Background(orange.Alpha(0.12))
		}
	}
	b.Children(func() { ui.Text(c, text).FontSize(kit.TextSecondary).SingleLine() })
	path := a.Path
	b.OnClick(func() { m.toggleCleanAll(path) })
}
```

在 `appRow` 里 `if on { m.filesSummary(c, t, a) }` 之后加：

```go
if on {
	m.cleanAllButton(c, t, a)
}
```

- [ ] **Step 4: 补英文、韩文译文**

在 `internal/i18n/en.go` 加：

```go
"清理全部数据":         "Clean all data",
"✓ 已选全部数据":       "✓ All data selected",
"清理全部数据（%s）":    "Clean all data (%s)",
"已选全部数据（%s）":    "All data selected (%s)",
```

在 `internal/i18n/ko.go` 加：

```go
"清理全部数据":         "모든 데이터 정리",
"✓ 已选全部数据":       "✓ 모든 데이터 선택됨",
"清理全部数据（%s）":    "모든 데이터 정리 (%s)",
"已选全部数据（%s）":    "모든 데이터 선택됨 (%s)",
```

- [ ] **Step 5: 运行相关测试**

Run: `go test ./internal/features/apps/ -run TestCleanAll -v && go test ./internal/i18n/`
Expected: PASS；`TestTablesCoverSource` 没有缺译/多余译文报错。

- [ ] **Step 6: 提交**

```bash
git add internal/features/apps/view.go internal/features/apps/module_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(apps): 选中 app 行增加清理全部数据按钮"
```

---

### Task 3: 确认框显示个人数据总大小

**Files:**
- Modify: `internal/features/apps/view.go`（`confirmDialog`）
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Test: `internal/features/apps/module_test.go`

**Interfaces:**
- Consumes: `core.KindData`、`m.pickedFiles(a)`、`kit.HumanSize`。
- Produces: 确认框文案 `包括 %d 项个人数据（约 %s）：重装 app 后找不回，确认不再需要再移除。`

- [ ] **Step 1: 改测试断言**

在 `TestSelectFilesConfirmRunDone` 里把 `"包括 1 项个人数据"` 改为 `"包括 1 项个人数据（约 792 KB）"`。

在 `module_test.go` 加：

```go
func TestConfirmShowsPersonalDataSize(t *testing.T) {
	be := fakeData()
	h := newHarness(t, be)
	h.m.OnActivate()
	h.drain(100 * time.Millisecond)
	h.click("勾选 Docker")
	h.click("清理全部数据（Docker）")
	h.click("移除")
	h.want("包括 3 项个人数据（约 79.7 GB）", "重装 app 后找不回")
	h.click("取消")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/features/apps/ -run 'TestSelectFilesConfirmRunDone|TestConfirmShowsPersonalDataSize' -v`
Expected: FAIL（确认框里没有「（约 792 KB）」「（约 79.7 GB）」）。

- [ ] **Step 3: 实现大小统计与文案**

`internal/features/apps/view.go` 的 `confirmDialog`：
- 声明 `var data int` 旁加 `var dataSize int64`。
- `if f.Kind == core.KindData { data++ }` 改成 `if f.Kind == core.KindData { data++; dataSize += f.Size }`。
- 文案改为：

```go
line(fmt.Sprintf(i18n.T("包括 %d 项个人数据（约 %s）：重装 app 后找不回，确认不再需要再移除。"), data, kit.HumanSize(dataSize)), orange)
```

- [ ] **Step 4: 更新译文表**

- `internal/i18n/en.go`：删掉旧 key `"包括 %d 项个人数据：重装 app 后找不回，确认不再需要再移除。"`，换成
  `"包括 %d 项个人数据（约 %s）：重装 app 后找不回，确认不再需要再移除。": "Includes %d personal data items (~%s): reinstalling the app won't bring them back, so remove them only if you no longer need them.",`
- `internal/i18n/ko.go`：删掉旧 key，换成
  `"包括 %d 项个人数据（约 %s）：重装 app 后找不回，确认不再需要再移除。": "개인 데이터 %d개(약 %s)가 포함돼요. 앱을 다시 설치해도 되찾을 수 없으니 더 이상 필요 없는지 확인한 뒤 제거하세요.",`

- [ ] **Step 5: 运行全量测试**

Run: `go test ./internal/...`
Expected: 全部 PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/features/apps/view.go internal/features/apps/module_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(apps): 确认框注明个人数据总大小"
```
