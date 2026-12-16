# AI 工具清理与维护实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在清理 tab 下新增独立的「AI 工具清理与维护」整页：扫描并清理 Claude Code / Codex / Magpie 等 AI 工具的旧版本、缓存和临时文件、对话历史（带 30 / 60 / 90 天快捷勾选）和 AI 工具创建的 Git worktree。

**Architecture:** `internal/core/clean/ai_tools.go` 集中放新规则，`aiToolRules()` = 现有 `aiRules()` + 新规则，不进 `Categories()`；新增 `ScanAITools` 只扫这一个 `CatAI` 类别，`ruleByID` 同时查两类规则，使现有 `Run` 删前复核照常工作。`Candidate` / `Item` 增加 `Extra`（随主路径一起处理的附加路径）和 `ModTime`；`protectedPath` 加精确例外。界面在 `internal/features/clean/ai.go` 实现 AI 页面，入口放在清理首屏卡片和结果页「AI 工具」卡片里；确认后复用现有清理中 / 完成页。

**Tech Stack:** Go 1.27（标准库 + `golang.org/x/sys/unix`），`internal/core/clean`（纯后端，无 UI），`internal/features/clean`（mygo UI），`internal/i18n`（中文原文 + `en.go` / `ko.go` 译文表）。

**Spec:** `docs/superpowers/specs/2026-12-16-ai-tools-cleanup-design.md`

## Global Constraints

- 分支 `publish`；不改 `Categories()` 的 10 个类目和 `vole-cli clean` 行为；不改 `third_party/mole/`。
- 所有要删的路径必须在家目录下、过 `validatePath`；候选路径本身是 symlink 一律跳过；判断不了的不删。
- 删除方式：旧版本 `ToTrash`；缓存和临时文件 `Permanent`；对话历史 `ToTrash`；Worktree 用 `Command: [git, "-C", repo, "worktree", "remove", path]`，只移除干净的工作树，分支保留。
- 默认勾选：旧版本和缓存规则 `Default: true`；对话历史、Worktree 默认不勾（`Confirm: true`）。
- `protectedPath` 例外只放行精确路径：`~/Library/Application Support/Codex/{component_crx_cache,WasmTtsEngine,GraphiteDawnCache}` 及其子项，以及 Claude / Codex 会话文件（见 Task 1）；其余 Claude / Codex 数据照常受保护。
- 新增源码文案一律走 `i18n.T` / `i18n.Tf`，每个任务把本任务新增的原文同时补进 `internal/i18n/en.go` 和 `ko.go`（`TestTablesCoverSource`、`TestFormatVerbs` 会检查）；译文表里不要提前加源码还没用到的条目，也不要把已存在的键再加一遍（重复 map 键编译失败）。
- 测试只用 `newFakeEnv` + 临时目录，不碰本机真实目录；Worktree 测试用临时 git 仓库（建在假家目录下，`fsops.CheckPath` 要求路径在家目录下）。
- 每个任务结束跑 `go test ./internal/core/clean/... ./internal/features/clean/... ./internal/i18n/...` 全绿后再提交。

## Review Focus

- **受保护路径例外过宽**：`~/Library/Application Support/Codex/Default`、`~/.claude/projects/<项目>/memory/`、非 UUID 会话文件、没有同名 `.jsonl` 的目录都不能被放行或清理 → Task 1、Task 5 的测试直接断言 `protectedPath` / `aiCleanException`。
- **正在使用的数据被删**：Claude Code 会话 pid 仍存活、Codex 会话锁被 flock 持有、Worktree 扫描后变 dirty 或被程序占用 → Task 5、6、7 的测试断言跳过。
- **扫描后路径变化**：会话同名目录被替换 / 消失，主 `.jsonl` 与附加目录任一校验不过要整项跳过且主文件还在 → Task 4、Task 5 的测试断言整项跳过。
- **旧版本判定**：symlink 指向的版本、运行中进程用到的版本、symlink 缺失或悬空时保留的最高版本都不能被列出；目录只剩一个版本时不产生候选项 → Task 2 的测试覆盖。
- **i18n 覆盖与占位符**：每个新增 `Tf` 的 `%d` / `%s` 顺序与 en / ko 一致，且译文表与源码字面量一一对应 → 每个任务收尾跑 `go test ./internal/i18n/...`。

---

### Task 1: AI 工具规则框架、扫描入口、保护名单例外与 Env 字段

**Files:**
- Create: `internal/core/clean/ai_tools.go`
- Modify: `internal/core/clean/rules.go:54-62`（`ruleByID`）
- Modify: `internal/core/clean/protect.go:69-85`（`protectedPath` 的目录循环）
- Modify: `internal/core/clean/env.go:19-61`（`Env` 加字段，`DefaultEnv` 填默认值）
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: `aiRules()`、`Categories()`、`scanCategory`、`ScanWith`、`ScanOptions`（`scan.go:36-53`）。
- Produces:
  - `func aiToolRules() []Rule`（本任务返回 `aiRules()`；后续任务在末尾追加新规则）
  - `func AIToolRules() []Rule`（导出给界面按规则顺序聚合）
  - `func aiToolsCategory() CategoryDef`：`{ID: CatAI, Title: i18n.T("AI 工具清理与维护"), Rules: aiToolRules()}`
  - `func ScanAITools(ctx context.Context, env *Env, opts ScanOptions) (*ScanResult, error)`：`return ScanWith(ctx, env, ScanOptions{Categories: []CategoryDef{aiToolsCategory()}, Progress: opts.Progress})`
  - `Env.ProjectRoots []string`；`func existingProjectRoots(home string) []string`：按固定顺序 `Project`、`Projects`、`Developer`、`code`、`src`、`work`，只返回 `home/<名>` 存在且是目录的
  - `Env.PidAlive func(pid int) bool`（nil 时用 `syscall.Kill(pid, 0)`：返回 nil 或 `EPERM` 算存活，`pid <= 0` 为 false）；`func pidAlive(env *Env, pid int) bool`
  - `var aiToolCacheLeaves = []string{"component_crx_cache", "WasmTtsEngine", "GraphiteDawnCache"}`
  - `var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)`
  - `func aiCleanException(p, home string) bool`：为 true 表示是 AI 页面要清理的精确路径，`protectedPath` 对它放行：
    - `home/Library/Application Support/Codex/<leaf>` 及其子项（`<leaf>` ∈ `aiToolCacheLeaves`）
    - Claude 会话：`home/.claude/projects/<项目>/<uuid>.jsonl`（`uuid` 匹配 `uuidRe`）；或 `home/.claude/projects/<项目>/<uuid>/...`（`uuid` 匹配 `uuidRe`，且 `os.Lstat(home/.claude/projects/<项目>/<uuid>.jsonl)` 是普通文件）
    - Codex 会话：`home/.codex/sessions/` 下任意层、文件名为 `rollout-` 开头且以 `.jsonl` 或 `.jsonl.zst` 结尾；或 `home/.codex/archived_sessions/` 的直接子文件，同样文件名规则
  - `protectedPath` 的目录循环改为：`if (p == root || strings.HasPrefix(p, root+"/")) && !aiCleanException(p, home) { return true }`。

- [ ] **Step 1: 写失败测试** `internal/core/clean/ai_tools_test.go`：
  - 测试辅助（本文件后续任务共用）：`func scanAITools(t *testing.T, f *fakeEnv) *ScanResult`（调 `ScanAITools(context.Background(), f.Env, ScanOptions{})`，出错 `t.Fatal`）；`func itemsByRule(res *ScanResult, ruleID string) []Item`。
  - `TestAIToolFramework`：
    - `Categories()` 里 `CatAI` 的规则数等于 `len(aiRules())`，且没有 `ai.claude.versions` / `ai.worktrees` / `ai.history.claude` 这些新 ID；
    - `AIToolRules()` 的前 `len(aiRules())` 个 ID 与 `aiRules()` 逐一相同（后续任务只会在末尾追加）；
    - 假家目录建 `~/Library/Caches/Codex/Default/Cache/a`（1 KB），`scanAITools` 返回 1 个类别（`ID == CatAI`），用 `find` 找到 `ai.codex:~/Library/Caches/Codex/Default/Cache`。
  - `TestAICleanException`：
    - `protectedPath(home+"/Library/Application Support/Codex/component_crx_cache", home)` 为 false，子路径 `.../component_crx_cache/x` 也为 false；`WasmTtsEngine`、`GraphiteDawnCache` 同理；`.../Codex/Default` 与 `.../Codex/component_crx_cache2` 仍为 true。
    - `aiCleanException`（uuid 用 `11111111-2222-3333-4444-555555555555`）：`~/.claude/projects/-Users-a/<uuid>.jsonl` 为 true；`.../<uuid>/sub` 在 `f.file` 建出 `<uuid>.jsonl` 后为 true、未建时为 false；`.../memory/x` 为 false；`.../not-a-uuid.jsonl` 为 false；`~/.codex/sessions/2026/11/18/rollout-2026-11-18T10-42-05-x.jsonl.zst` 与 `.jsonl` 为 true、`notes.jsonl` 为 false；`~/.codex/archived_sessions/rollout-a.jsonl.zst` 为 true、`~/.codex/archived_sessions/sub/rollout-a.jsonl.zst` 为 false。
  - `TestProjectRootsDefault`：假家目录建 `Project`、`code` 两个目录，`existingProjectRoots(f.Home)` 只返回这两个（顺序 `Project`、`code`）。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run 'TestAIToolFramework|TestAICleanException|TestProjectRootsDefault'`，预期编译失败（未定义 `aiToolRules` 等）。
- [ ] **Step 3: 实现**：
  - `ai_tools.go`：`aiToolRules` 返回 `aiRules()`；`AIToolRules`、`aiToolsCategory`、`ScanAITools`；`aiCleanException` + 三个小函数 `codexCacheLeafException`、`claudeSessionException`、`codexSessionException`；`pidAlive`。
  - `rules.go` 的 `ruleByID`：先遍历 `Categories()`，找不到再遍历 `aiToolsCategory().Rules`。
  - `protect.go`：按 Interfaces 修改目录循环；在 `protectedPath` 上方加注释：`aiCleanException` 也是合并 master 后 `aiToolDataDirs` 放行 AI 页面路径的入口。
  - `env.go`：加 `ProjectRoots`、`PidAlive` 字段；`DefaultEnv` 里 `ProjectRoots: existingProjectRoots(home)`；加 `existingProjectRoots`。
- [ ] **Step 4: 补 i18n**：`"AI 工具清理与维护"`：en `"AI tool cleanup & maintenance"`；ko `"AI 도구 정리 및 유지 관리"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean -run 'TestAIToolFramework|TestAICleanException|TestProjectRootsDefault' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): AI 工具规则框架、扫描入口与保护名单例外"`。

---

### Task 2: 旧版本规则 `ai.claude.versions`

**Files:**
- Modify: `internal/core/clean/ai_tools.go`
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `aiToolRules`、`scanAITools`、`pidAlive`；`Env.Processes`、`ProcSnapshot.Paths`（小写路径）。
- Produces:
  - Rule 追加到 `aiToolRules()` 的 `aiRules()` 之后：`{ID: "ai.claude.versions", Title: i18n.T("Claude Code 旧版本"), Disposal: ToTrash, Default: true, Custom: claudeOldVersions, Note: i18n.T("Claude Code 的旧版本，当前使用的版本会保留。")}`。
  - `func claudeOldVersions(ctx context.Context, env *Env) ([]Candidate, error)`
  - `func compareVersions(a, b string) int`：按 `.` 分段 `strconv.Atoi` 数字比较（缺的段按 0）；任一方有空段或非数字段时返回 0。
  - `func runningClaudeVersions(snap *ProcSnapshot) map[string]bool`：对每个 `snap.Paths` 里的路径找 `"/claude/versions/"`，取其后到下一个 `/`（或结尾）的部分作为版本名（小写）。
- 行为：
  - `versionsDir := env.expand("~/.local/share/claude/versions")`；不存在返回 `nil, nil`；其他读错误返回 error。只认 `Lstat` 为普通文件的条目（symlink、目录跳过），且必须 `validatePath(p, env, true) == nil`。
  - 少于 2 个版本时返回 `nil, nil`（永不清空目录）。
  - `env.Processes(ctx)` 报错时返回 error（判断不了运行中版本就不列）；`snap` 为 nil 时当作没有运行中进程。
  - 保留集合：① `os.Readlink(env.expand("~/.local/bin/claude"))` 的目标（相对路径相对 `~/.local/bin` 解析，`filepath.Clean` 后）的 `filepath.Dir` 等于 `versionsDir` 且该名字在扫到的普通文件里，保留该版本名；② `runningClaudeVersions(snap)` 里出现在扫到版本中的名字；③ 若 ① 没命中（symlink 缺失、悬空、或没指向 versions 目录），保留版本号最大的一个：`compareVersions` 更大者胜，相等或比不出来时取 mtime 较新者。
  - `current`：① 命中时用 ① 的版本名，否则用 ③ 选出的版本名。
  - 每个未保留的版本产出 `Candidate{Path: 绝对路径, Target: Whole, Title: i18n.Tf("Claude Code 旧版本 %s", name), Note: i18n.Tf("Claude Code 的旧版本，当前使用的是 %s", current)}`。
- [ ] **Step 1: 写失败测试** `TestClaudeOldVersions`：
  - 假家目录建 `~/.local/share/claude/versions/{2.1.337,2.1.345,2.1.347}`（普通文件，各 1 KB），`os.MkdirAll` 建 `~/.local/bin` 后 `os.Symlink("../share/claude/versions/2.1.347", filepath.Join(f.Home, ".local/bin/claude"))`，`f.procs.Paths = []string{"/users/test/.local/share/claude/versions/2.1.345"}`。
  - `scanAITools` 断言 `itemsByRule(res, "ai.claude.versions")` 只含 1 项（ID `ai.claude.versions:~/.local/share/claude/versions/2.1.337`）：`Disposal == ToTrash`、`Default == true`、`Target == Whole`、`Title == "Claude Code 旧版本 2.1.337"`、`Note == "Claude Code 的旧版本，当前使用的是 2.1.347"`。
  - 删掉 symlink 后重扫：列出 `2.1.337`、`2.1.345` 两项，`Note` 都是「当前使用的是 2.1.347」（最高版本）。
  - 重建 symlink 指向 `~/.local/share/other/9.9.9`（`os.MkdirAll` 建目录）后重扫：仍然只列 `2.1.337`、`2.1.345`，`Note` 指向 `2.1.347`。
  - 删掉 `2.1.337`、`2.1.345` 只剩 `2.1.347` 时 `itemsByRule` 为空；在 `versions` 目录放一个子目录 `old-dir` 和 symlink `9.9.9 -> 2.1.347`：都不列；删掉整个 `versions` 目录不报错。
  - `compareVersions` 表驱动：`2.1.10` 对 `2.1.9` 返回 >0；`2.2` 对 `2.2.0` 返回 0；`abc` 对 `2.1` 返回 0。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run TestClaudeOldVersions`。
- [ ] **Step 3: 实现** `claudeOldVersions`、`compareVersions`、`runningClaudeVersions`，在 `aiToolRules()` 末尾追加规则。
- [ ] **Step 4: 补 i18n**：
  - `"Claude Code 旧版本"`：en `"Claude Code old versions"`；ko `"Claude Code 이전 버전"`。
  - `"Claude Code 旧版本 %s"`：en `"Claude Code old version %s"`；ko `"Claude Code 이전 버전 %s"`。
  - `"Claude Code 的旧版本，当前使用的是 %s"`：en `"Old Claude Code versions; currently using %s"`；ko `"Claude Code의 이전 버전입니다. 현재 사용 중인 버전은 %s입니다"`。
  - `"Claude Code 的旧版本，当前使用的版本会保留。"`：en `"Old Claude Code versions; the version in use is kept."`；ko `"Claude Code의 이전 버전입니다. 현재 사용 중인 버전은 보관합니다."`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean -run 'TestClaudeOldVersions|TestAIToolFramework' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): 新增 Claude Code 旧版本规则"`。

---

### Task 3: 缓存和临时文件新规则

**Files:**
- Modify: `internal/core/clean/ai_tools.go`
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `aiToolRules`、`aiCleanException`。
- Produces：`var codexGuard = []string{"Codex", "ChatGPT", "Codex (Renderer)", "Codex (Service)"}`；`aiToolRules()` 在 `aiRules()` 之后依次追加 6 条规则（`Target` 默认 `Contents`，`Disposal` 默认 `Permanent`，`Default: true`；`Note` 用 `i18n.T("下次打开时会重新生成。")`，`ai.codex.tmp` 用 `i18n.T("Codex 的临时文件；需要时会重新生成。")`）：
  1. `ai.claude.cache`：`Title: i18n.T("Claude Code 缓存")`，`Paths: []string{"~/.claude/cache"}`。
  2. `ai.codex.tmp`：`Title: i18n.T("Codex Temp")`，`Paths: []string{"~/.codex/.tmp/*"}`，`Target: Whole`，`Exclude: []string{"*.lock", "plugins.sha"}`。
  3. `ai.codex.components`：`Title: i18n.T("Codex 组件缓存")`，`Paths: []string{"~/Library/Application Support/Codex/component_crx_cache"}`，`Guard: codexGuard`。
  4. `ai.codex.tts`：`Title: i18n.T("Codex TTS Engine")`，`Paths: []string{"~/Library/Application Support/Codex/WasmTtsEngine"}`，`Guard: codexGuard`。
  5. `ai.codex.graphite`：`Title: i18n.T("Codex Graphite Dawn Cache")`，`Paths: []string{"~/Library/Application Support/Codex/GraphiteDawnCache"}`，`Guard: codexGuard`。
  6. `ai.magpie.cache`：`Title: i18n.T("Magpie Cache")`，`Paths: []string{"~/.cache/magpie", "~/Library/Caches/magpie", "~/Library/Caches/com.yetone.magpie"}`，`BundleGuard: true`。
- 注意：`"Claude Code 缓存"` 这个原文已经被现有规则 `ai.claudecli` 使用，译文表里已有该键，**不要重复添加**（Go map 重复键编译失败）。
- [ ] **Step 1: 写失败测试** `TestAIToolCacheRules`：
  - 假家目录建：`~/.claude/cache/changelog.md`；`~/.codex/.tmp/plugins/a`、`~/.codex/.tmp/plugins.sha`、`~/.codex/.tmp/x.lock`（各 1 KB）；`~/Library/Application Support/Codex/{component_crx_cache/a,WasmTtsEngine/b,GraphiteDawnCache/c,Default/secret}`（各 1 KB）；`~/.cache/magpie/x`、`~/Library/Caches/magpie/y`、`~/Library/Caches/com.yetone.magpie/z`（各 1 KB）；`~/Library/Caches/Codex/Default/Cache/x`（1 KB）。
  - `scanAITools` 断言：`ai.claude.cache` 1 项（ID `ai.claude.cache:~/.claude/cache`，`Target == Contents`、`Default`、`Disposal == Permanent`）；`ai.codex.tmp` 只列 `ai.codex.tmp:~/.codex/.tmp/plugins`（`Target == Whole`），没有 `plugins.sha` / `x.lock` 的项；`ai.codex.components`、`ai.codex.tts`、`ai.codex.graphite` 各 1 项（`Target == Contents`）；`~/Library/Application Support/Codex/Default` 不出现在任何项里；`ai.magpie.cache` 3 项；`ai.codex` 项存在（现有规则也被扫到）。
  - 守卫：`f.procs.Names["Codex"] = true` 后重扫，三条 Codex 缓存项 `Block == BlockRunning`、`BlockApp == "Codex"`；清掉 `Names["Codex"]` 后恢复可选。`f.procs.Names["magpie"] = true` 时 `~/.cache/magpie` 与 `~/Library/Caches/magpie` 两项 `Block == BlockRunning`；再加 `f.procs.BundleIDs["com.yetone.magpie"] = "/Applications/Magpie.app"` 时 `com.yetone.magpie` 项也 `BlockRunning`；清空后全部恢复可选。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run TestAIToolCacheRules`。
- [ ] **Step 3: 实现**：在 `ai_tools.go` 里加 `codexGuard` 和 6 条规则，追加到 `aiToolRules()` 末尾（顺序：claude.cache、codex.tmp、codex.components、codex.tts、codex.graphite、magpie.cache）。
- [ ] **Step 4: 补 i18n**（`"Claude Code 缓存"` 已存在，跳过）：
  - `"Codex Temp"`：en `"Codex Temp"`；ko `"Codex Temp"`。
  - `"Codex 的临时文件；需要时会重新生成。"`：en `"Temporary files from Codex; recreated when needed."`；ko `"Codex의 임시 파일입니다. 필요할 때 다시 만들어져요."`。
  - `"Codex 组件缓存"`：en `"Codex component cache"`；ko `"Codex 구성 요소 캐시"`。
  - `"Codex TTS Engine"`：en `"Codex TTS Engine"`；ko `"Codex TTS Engine"`。
  - `"Codex Graphite Dawn Cache"`：en `"Codex Graphite Dawn Cache"`；ko `"Codex Graphite Dawn Cache"`。
  - `"Magpie Cache"`：en `"Magpie Cache"`；ko `"Magpie Cache"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean -run 'TestAIToolCacheRules|TestAICleanException' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): 新增 AI 工具缓存和临时文件规则"`。

---

### Task 4: 数据模型扩展 `Extra` / `ModTime`

**Files:**
- Modify: `internal/core/clean/rule.go`（`Candidate`、`Item`，新增 `ExtraPath`）
- Modify: `internal/core/clean/scan.go:116-186`（`measure`）
- Modify: `internal/core/clean/remove.go:92-193`（`runOne`）
- Test: `internal/core/clean/ai_tools_test.go`

**Interfaces:**
- Consumes: `identityOf(p) (Identity, os.FileInfo, error)`、`diskUsage`、`validatePath`、`MoveToTrash`、`removeAllWritable`、`slices`。
- Produces:
  - `type ExtraPath struct { Path string; Ident Identity }`
  - `Candidate.Extra []string`（随主路径一起处理的附加路径）
  - `Item.Extra []ExtraPath`、`Item.ModTime time.Time`（主路径及附加路径中较新的修改时间）
  - `func extraPaths(extra []ExtraPath) []string`（`remove.go` 内）
- 行为：
  - `measure`（顺序固定）：① 主路径 `id, info, err := identityOf(c.Path)`，`info.ModTime()` 写入 `item.ModTime`；② 保留现有的 `r.Tool.Estimate` 提前返回；③ 主路径 `diskUsage`，`item.Size = size`；④ 现有 `ctx.Err() != nil` 分支：`SizeUnknown = true` 并返回（不碰 Extra）；⑤ 仅当 `ctx.Err() == nil` 时遍历 `c.Extra`：`Lstat` 失败或是 symlink 跳过；`validatePath(ex, env, true)` 失败跳过；`identityOf` 失败跳过；通过则追加 `ExtraPath{ex, ident}`，`ModTime` 取较新值，`diskUsage(ctx, ex)` 累加到 `item.Size`（忽略错误）；⑥ 现有权限分支里 `size == 0` 改成 `item.Size == 0`（`item.SizeUnknown` 不变）；⑦ 最后「大小合计为 0 不列」也判断 `item.Size == 0`。`Item.ID` 仍用主路径。
  - `runOne`：第 1 步候选复核在 `c.Target != it.Target || !slices.Equal(c.Command, it.Command)` 之后追加：`if !slices.Equal(c.Extra, extraPaths(it.Extra)) { return skip(i18n.T("清理方式和扫描时不一致")) }`。主路径身份比对之后逐个校验 `it.Extra`：`validatePath(ex.Path, env, true)` 失败返回 `skip(err.Error())`；`identityOf` 失败返回 `skip(i18n.T("已经不存在"))`；身份不等返回 `skip(i18n.T("扫描后路径被替换成了别的文件或目录"))`（任一路径不过整项跳过）。
  - 删除（`switch` 分支）：`ToTrash` 分支**先移附加路径再移主路径**（`MoveToTrash` 会重新校验路径，Claude 同名目录的例外要求旁边的 `.jsonl` 还在）：每个 `it.Extra` 调 `MoveToTrash(work, env, ex.Path)`，失败返回 `Outcome{Item: it, Status: StatusFailed, Reason: err.Error()}`；然后 `MoveToTrash(work, env, it.Path)`，失败返回 `failed(work, it, err)`；成功返回 `StatusDone`、原因 `i18n.T("已移到废纸篓")`。`Whole`（永久）分支 `removeAllWritable(it.Path)` 后逐个 `removeAllWritable(ex.Path)`，失败走 `failed(work, it, err)`；成功 `StatusDone`、`Freed: it.Size`。`Contents` 分支不变（目前没有规则同时用 Contents 与 Extra）。
- [ ] **Step 1: 写失败测试** `TestScanExtraAndModTime`：
  - 假家目录建 `main.jsonl`（1 KB，`os.Chtimes` 设为 2026-11-01 12:00）和目录 `companion/`（内含 2 KB 文件，文件写完后再 `os.Chtimes` 把目录 mtime 设为 2026-11-05 12:00），以及一个指向 `main.jsonl` 的 symlink `link`。
  - 用 `scanCategory(ctx, f.Env, CategoryDef{ID: CatAI, Title: "t", Rules: []Rule{{ID: "test.extra", Title: "t", Disposal: ToTrash, Custom: func(ctx context.Context, env *Env) ([]Candidate, error) { return []Candidate{{Path: main, Target: Whole, Extra: []string{companion, link}, Confirm: true}}, nil }}}}, nil, nil)` 扫描：
    - 返回 1 项：`len(it.Extra) == 1`、`it.Extra[0].Path == companion`、`it.Extra[0].Ident` 非零；`it.Size` 等于 `diskUsage(ctx, main) + diskUsage(ctx, companion)`（大于单独 main）；`it.ModTime.Equal(2026-11-05 12:00 本地时间)`；`it.Default == false`。
  - 另建一个 `fakeEnv`：主文件正常，`Extra` 指向一个 symlink → `it.Extra` 为空、`it.Size` 只含主路径。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run TestScanExtraAndModTime`（编译失败：`Extra` / `ModTime` 未定义）。
- [ ] **Step 3: 实现** `rule.go`、`scan.go`、`remove.go` 的上述改动。
- [ ] **Step 4: 跑测试确认通过**：`go test ./internal/core/clean/...`（含现有测试，确认没有回归）。
- [ ] **Step 5: Commit**：`git add internal/core/clean && git commit -m "feat(clean): 扫描与删前复核支持附加路径和修改时间"`。

---

### Task 5: 对话历史规则 `ai.history.claude`

**Files:**
- Modify: `internal/core/clean/ai_tools.go`
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `uuidRe`、`pidAlive`、`aiCleanException`；Task 4 的 `Candidate.Extra`、`Item.Extra`、`Item.ModTime`。
- Produces:
  - Rule 追加在缓存规则之后：`{ID: "ai.history.claude", Title: i18n.T("Claude Code 对话历史"), Disposal: ToTrash, Custom: claudeHistory, Note: i18n.T("移到废纸篓后可以从废纸篓找回")}`。
  - `func claudeHistory(ctx context.Context, env *Env) ([]Candidate, error)`
  - `func activeClaudeSessions(env *Env) map[string]bool`：读 `env.expand("~/.claude/sessions")` 下的 `*.json`，解析 `{sessionId string; pid int}`，`pidAlive(env, pid)` 为 true 时把 `sessionId` 记入集合；目录不存在或文件读不了返回空 / 跳过。
  - `func claudeProjectPath(p string) string`：读文件开头 64 KiB，用正则 `"cwd"\s*:\s*("(?:[^"\\]|\\.)*")` 取第一个匹配组，`json.Unmarshal` 成字符串返回；失败返回空。
- 行为：
  - 扫 `env.expand("~/.claude/projects")` 下每个非 symlink 项目目录（`os.ReadDir`）；对目录内每个普通文件、名字以 `.jsonl` 结尾且去掉后缀后匹配 `uuidRe` 的会话：`id` 在 `activeClaudeSessions` 里则跳过；`validatePath(path, env, true) != nil` 跳过。
  - 项目路径按项目目录算一次：按文件名排序遍历该目录里的会话文件，第一个 `claudeProjectPath` 非空的作为 `project`；都没有就用项目目录名。
  - 候选项：`Path` 为 `.jsonl` 绝对路径，`Target: Whole`，`Confirm: true`，`Title` 为 `.jsonl` 的 `info.ModTime().Local().Format(i18n.T("1月2日 15:04"))`，`Group: i18n.Tf("Claude Code · %s", project)`，`Note: i18n.T("移到废纸篓后可以从废纸篓找回")`；若 `<项目目录>/<id>` 存在、`Lstat` 是目录（非 symlink）且 `validatePath(dir, env, true) == nil`，则 `Extra: []string{dir}`。`memory/` 和其他文件不碰。
- [ ] **Step 1: 写失败测试**：
  - `TestClaudeHistoryScan`：
    - 假家目录 `~/.claude/projects/-Users-x-Project-a/` 下：
      - `11111111-2222-3333-4444-555555555555.jsonl`（内容 `{"type":"x","cwd":"/Users/x/Project/a"}`，mtime 设为 2026-11-01 12:00）+ 同名目录 `11111111-2222-3333-4444-555555555555/`（内含 2 KB 文件，文件写完后把目录 mtime 设为 2026-11-05 12:00）；
      - `66666666-2222-3333-4444-555555555555.jsonl`（无 cwd，无同名目录）；
      - `77777777-2222-3333-4444-555555555555.jsonl`（活跃会话）；
      - `memory/notes.md`、`notes.txt`、`not-a-uuid.jsonl`（各 1 KB）。
    - `~/.claude/projects/-Users-x-Project-b/` 下：`88888888-2222-3333-4444-555555555555.jsonl`（无 cwd，无同名目录）。
    - `~/.claude/sessions/1.json` 写 `{"pid":111,"sessionId":"77777777-2222-3333-4444-555555555555"}`，`~/.claude/sessions/2.json` 写 `{"pid":222,"sessionId":"99999999-2222-3333-4444-555555555555"}`；`f.Env.PidAlive = func(pid int) bool { return pid == 111 }`。
    - `scanAITools` 断言：`itemsByRule(res, "ai.history.claude")` 恰有 3 项（`1111…`、`6666…`、`8888…`；`7777…` 活跃被跳过，`not-a-uuid.jsonl` 不列）；`1111…` 项：`Extra` 为同名目录绝对路径、`Size == diskUsage(jsonl)+diskUsage(dir)`、`ModTime` 等于 2026-11-05 12:00、`Group == "Claude Code · /Users/x/Project/a"`、`Title == jsonl mtime.Format("1月2日 15:04")`、`Disposal == ToTrash`、`Default == false`、`Target == Whole`；`6666…` 项无 Extra、同组（cwd 取自同目录的 `1111…`）；`8888…` 项 `Group == "Claude Code · -Users-x-Project-b"`；`7777…`、`memory/`、`notes.txt`、`not-a-uuid.jsonl` 不出现在结果里。
  - `TestClaudeHistoryRunExtra`：
    - 用上面的假家目录（`f.Env.Finder = false`），扫描取 `1111…` 项传给 `Run(context.Background(), f.Env, []Item{it}, RunOptions{})`：`Outcomes[0].Status == StatusDone`；`.jsonl` 和同名目录都不在原处，且 `exists(filepath.Join(f.Home, ".Trash", "11111111-2222-3333-4444-555555555555.jsonl"))` 与 `exists(filepath.Join(f.Home, ".Trash", "11111111-2222-3333-4444-555555555555"))` 为真；`memory/notes.md` 与 `6666…jsonl` 仍在。
    - 重新造一份：扫描后建 `other` 目录（含一个文件），`os.Rename(companion, companion+".old")`、`os.Rename(other, companion)`（inode 不同），`Run` → `StatusSkipped`，主 `.jsonl` 仍在原处。
    - 再重新造一份：扫描后 `os.RemoveAll(companion)`，`Run` → `StatusSkipped`，主 `.jsonl` 仍在原处。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run 'TestClaudeHistory'`。
- [ ] **Step 3: 实现** `claudeHistory`、`activeClaudeSessions`、`claudeProjectPath`，规则追加到 `aiToolRules()`（在 Task 3 的 6 条缓存规则之后）。
- [ ] **Step 4: 补 i18n**：
  - `"Claude Code 对话历史"`：en `"Claude Code conversation history"`；ko `"Claude Code 대화 기록"`。
  - `"移到废纸篓后可以从废纸篓找回"`：en `"Moved to the Trash, where you can get it back"`；ko `"휴지통으로 옮겨지며 휴지통에서 다시 찾을 수 있어요"`。
  - `"Claude Code · %s"`：en `"Claude Code · %s"`；ko `"Claude Code · %s"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean -run 'TestClaudeHistory|TestScanExtraAndModTime' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): 新增 Claude Code 对话历史规则"`。

---

### Task 6: 对话历史规则 `ai.history.codex`

**Files:**
- Modify: `internal/core/clean/ai_tools.go`
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `aiCleanException`；Task 4 的 `Item.ModTime`；`golang.org/x/sys/unix`。
- Produces:
  - Rule 追加在 `ai.history.claude` 之后：`{ID: "ai.history.codex", Title: i18n.T("Codex 对话历史"), Disposal: ToTrash, Custom: codexHistory, Note: i18n.T("移到废纸篓后可以从废纸篓找回")}`。
  - `func codexHistory(ctx context.Context, env *Env) ([]Candidate, error)`
  - `func codexThreadNames(env *Env) map[string]string`：逐行解析 `env.expand("~/.codex/session_index.jsonl")` 的 `{id, thread_name}`，跳过空行和解析失败的行；文件不存在返回 nil。
  - `func codexLockHeld(env *Env, id string) bool`：`path := env.expand("~/.codex/thread-writer-locks/" + id + ".lock")`；`os.Open` 失败：`fs.ErrNotExist` 返回 false，其他错误返回 true；`unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)` 失败返回 true；成功则 `unix.Flock(int(f.Fd()), unix.LOCK_UN)` 后返回 false（`defer f.Close()`）。
  - `var codexRolloutRe = regexp.MustCompile(`^rollout-(\d{4})-(\d{2})-(\d{2})T(\d{2})-(\d{2})-(\d{2})-([0-9a-fA-F-]+)\.jsonl(?:\.zst)?$`)`
- 行为：
  - 扫 `env.expand("~/.codex/sessions")`（`filepath.WalkDir`，不跟 symlink）和 `env.expand("~/.codex/archived_sessions")`（`os.ReadDir` 直接子文件）；目录不存在忽略；只收 `d.Type().IsRegular()` 且文件名匹配 `codexRolloutRe` 的项。
  - 从匹配组取 `id = m[7]`、`month = m[1]+"-"+m[2]`、文件名时间 `time.Date(y, mo, d, h, mi, s, 0, time.Local)`；`codexLockHeld(env, id)` 为 true 跳过；`validatePath(path, env, true) != nil` 跳过。
  - `Title` 优先 `codexThreadNames(env)[id]`，为空就用文件名时间 `Format(i18n.T("1月2日 15:04"))`；`Group: i18n.Tf("Codex · %s", month)`。
  - 候选项：`Path` 为文件绝对路径，`Target: Whole`，`Confirm: true`，`Note: i18n.T("移到废纸篓后可以从废纸篓找回")`。
- [ ] **Step 1: 写失败测试**：
  - `TestCodexHistoryScan`：
    - 假家目录建 `~/.codex/sessions/2026/11/18/rollout-2026-11-18T10-42-05-019f5470-a5f7-77a2-92ce-4e24b212c559.jsonl.zst`、同目录 `rollout-2026-11-18T11-00-00-019f5590-e421-7e52-9b8f-6ac7024aeacc.jsonl`、`~/.codex/archived_sessions/rollout-2026-09-02T09-00-00-019f5e25-2a24-7073-8b45-246f0f791e31.jsonl.zst`、`~/.codex/archived_sessions/notes.jsonl`（各 1 KB）、`~/.codex/sessions/2026/10/03/rollout-2026-10-03T08-05-00-019f0000-0000-7000-8000-000000000001.jsonl.zst`（1 KB）。
    - `~/.codex/session_index.jsonl` 写三行：`{"id":"019f5470-a5f7-77a2-92ce-4e24b212c559","thread_name":"整理笔记"}`、`{"id":"019f5590-e421-7e52-9b8f-6ac7024aeacc","thread_name":"被锁的会话"}`、`{"id":"019f5e25-2a24-7073-8b45-246f0f791e31","thread_name":"审查应用优化"}`。
    - `~/.codex/thread-writer-locks/019f5590-e421-7e52-9b8f-6ac7024aeacc.lock`（`f.file` 建 0 字节文件）：测试用 `os.OpenFile(path, os.O_RDWR, 0)` 打开后 `unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)` 持有，`t.Cleanup` 里 `LOCK_UN` 并关闭。
    - `scanAITools` 断言 `itemsByRule(res, "ai.history.codex")` 恰有 3 项：归档 `.zst` 项 `Title == "审查应用优化"`、`Group == "Codex · 2026-09"`、`Disposal == ToTrash`、`Default == false`、`Target == Whole`；`10月3日` 项（不在 index 里）`Title == "10月3日 08:05"`、`Group == "Codex · 2026-10"`；被锁的 `019f5590…` 项不在结果里；`notes.jsonl` 不在结果里。解锁后重扫出现 `019f5590…` 项，`Title == "被锁的会话"`、`Group == "Codex · 2026-11"`。
  - `TestCodexHistoryRun`：扫描取归档项，`f.Env.Finder = false`，`Run` → `StatusDone`，文件移到 `~/.Trash`，其他文件仍在。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run 'TestCodexHistory'`。
- [ ] **Step 3: 实现** `codexHistory`、`codexThreadNames`、`codexLockHeld`、`codexRolloutRe`（import `golang.org/x/sys/unix`），规则追加到 `aiToolRules()`。
- [ ] **Step 4: 补 i18n**：
  - `"Codex 对话历史"`：en `"Codex conversation history"`；ko `"Codex 대화 기록"`。
  - `"Codex · %s"`：en `"Codex · %s"`；ko `"Codex · %s"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean -run 'TestCodexHistory|TestClaudeHistory' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): 新增 Codex 对话历史规则"`。

---

### Task 7: Worktree 规则 `ai.worktrees`

**Files:**
- Modify: `internal/core/clean/ai_tools.go`
- Test: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `Env.ProjectRoots`；`noOpenFiles`（`rules.go:395`）；`Env.LookPath`、`Env.Run`。
- Produces:
  - Rule 追加在最后：`{ID: "ai.worktrees", Title: i18n.T("Worktree"), Custom: worktreeCandidates, PreDelete: noOpenFiles, Note: i18n.T("只移除干净的工作树，分支会保留。")}`。
  - `func worktreeCandidates(ctx context.Context, env *Env) ([]Candidate, error)`
- 行为：
  - `git, err := env.LookPath("git")`；失败返回 `nil, errors.New(i18n.T("没有找到 git，无法检查 Worktree"))`（`scanCategory` 会写成类别说明，规则不列项）。
  - 发现（按 worktree 绝对路径去重，保留首次发现的 repo 和 gitdir）：
    - 每个 `env.ProjectRoots` 下存在的目录：`filepath.WalkDir`，相对深度 > 4 时 `SkipDir`；跳过名字以 `.` 开头的目录和 `node_modules`；目录里 `.git` 是目录（`os.Lstat`，非 symlink）时视为仓库，读 `<repo>/.git/worktrees/*/gitdir` 每个文件的 trim 内容（相对路径相对该 gitdir 文件所在目录解析），worktree 路径 = 内容以 `/.git` 结尾时取 `filepath.Dir(content)`；只保留恰好是 `<repo>/.claude/worktrees/<name>` 或 `<repo>/.worktrees/<name>`（直接子目录）的路径；找到仓库后 `SkipDir` 不再往里走。
    - `env.expand("~/.codex/worktrees")`：`WalkDir` 最多 2 层目录，遇到 `.git` 是普通文件的目录，读第一行 `gitdir: <path>`（相对路径相对该 worktree 目录解析），从 `<repo>/.git/worktrees/<id>` 反推 `repo`（截取 `/.git/worktrees/` 之前的部分）；这类 worktree 路径本身在 `~/.codex/worktrees/` 下即保留。
  - 每项：`os.Lstat(path)` 必须是目录且不是 symlink，`validatePath(path, env, true) == nil`，否则跳过。
  - 分支名：读 `<gitdir>/HEAD`；`ref: refs/heads/<branch>` 取 `<branch>`；否则取 trim 内容前 7 位短 hash，空则用 `filepath.Base(path)`。
  - 挡住（写进 `Candidate.Blocked` / `Block`，`Block` 用 `BlockOther`）：先跑 `env.Run(ctx, git, "-C", path, "status", "--porcelain", "--untracked-files=normal")`：出错 → `i18n.T("无法确认是否有未提交的改动")`；输出 trim 后非空 → `i18n.T("有未提交的改动")`；否则若 `<gitdir>/locked` 存在 → `i18n.T("被 git 锁定")`。
  - 候选项：`Path: path`，`Target: Whole`，`Command: []string{git, "-C", repo, "worktree", "remove", path}`，`Title: branch`，`Group: filepath.Base(repo)`，`Confirm: true`，`Note: i18n.T("只移除干净的工作树，分支会保留。")`。
- [ ] **Step 1: 写失败测试**（辅助放在 `ai_tools_test.go`）：
  - `gitBin(t)`：`exec.LookPath("git")`，没有就 `t.Skip("没有 git")`。
  - `runGit(t, dir string, args ...string) string`：`exec.Command(gitBin(t), append([]string{"-C", dir}, args...)...)`，失败 `t.Fatalf`（带 CombinedOutput）。
  - `newRepo(t, f *fakeEnv, rel string) string`：在 `f.Home/rel` `os.MkdirAll`，`runGit(t, repo, "init", "-q")`，`runGit(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")`，返回 repo 路径。
  - 每个测试：`f.tools["git"] = gitBin(t)`，`f.runFn = func(name string, args []string) ([]byte, error) { return runCommand(context.Background(), name, args...) }`（让 `git status`、`lsof`、`git worktree remove` 都真实执行）。
  - `TestWorktreeScanAndRemove`：
    - `projects := filepath.Join(f.Home, "projects")`；`repo := newRepo(t, f, "projects/vole")`；`os.MkdirAll(filepath.Join(repo, ".claude", "worktrees"), 0o755)` 后 `runGit(t, repo, "worktree", "add", "-b", "fix-login", filepath.Join(repo, ".claude", "worktrees", "fix-login"))`；`os.MkdirAll(filepath.Join(repo, ".worktrees"), 0o755)` 后 `runGit(t, repo, "worktree", "add", "-b", "notes", filepath.Join(repo, ".worktrees", "notes"))`；`runGit(t, repo, "worktree", "add", "-b", "other", filepath.Join(f.Home, "other"))`。`f.Env.ProjectRoots = []string{projects}`。
    - `scanAITools` 断言 `itemsByRule(res, "ai.worktrees")` 恰 2 项：`Group == "vole"`，`Title` 分别为 `fix-login` / `notes`，`Command == []string{gitBin(t), "-C", repo, "worktree", "remove", wt}`，`Default == false`、`Disposal == Permanent`、`Blocked == ""`；`other` 与主仓库不列。
    - 把 2 项传给 `Run`：两个 `StatusDone`，两个目录都不存在；`runGit(t, repo, "branch", "--list", "fix-login")` 与 `--list notes` 输出非空。
  - `TestWorktreeBlocked`：
    - dirty：往 `fix-login` worktree 写未跟踪文件 `wip.txt` → 扫描项 `Blocked == "有未提交的改动"`、`Block == BlockOther`；删掉 `wip.txt`。
    - locked：遍历 `repo/.git/worktrees/*/gitdir`，找内容（trim）的 `filepath.Dir` 等于该 worktree 路径的目录，写 `locked` 文件（0 字节）→ 扫描项 `Blocked == "被 git 锁定"`；删掉 `locked`。
    - 扫描后变 dirty：干净时扫描拿项，再写未跟踪文件，`Run` → `StatusSkipped`、`Reason == "有未提交的改动"`，目录还在。
  - `TestWorktreeSymlinkSkipped`：`newRepo(t, f, "repo")` 后 `os.MkdirAll` 建 `repo/.claude/worktrees`，`runGit(t, repo, "worktree", "add", "-b", "link-wt", filepath.Join(repo, ".claude", "worktrees", "link-wt"))`；把 `link-wt` 目录 `os.Rename` 成 `real-wt`，再 `os.Symlink(filepath.Join(repo, ".claude", "worktrees", "real-wt"), filepath.Join(repo, ".claude", "worktrees", "link-wt"))`（gitdir 文件内容仍指向 `link-wt`）；`scanAITools` 的 `ai.worktrees` 项里没有 `Path` 为 `.../link-wt` 的项。
  - `TestCodexWorktreeDiscovery`：`f.Env.ProjectRoots = nil`；`repo := newRepo(t, f, "repo")`；`os.MkdirAll(filepath.Join(f.Home, ".codex", "worktrees"), 0o755)`；`runGit(t, repo, "worktree", "add", "-b", "ctx-menu", filepath.Join(f.Home, ".codex", "worktrees", "ctx-menu"))` → `scanAITools` 列出 1 项：`Group == "repo"`、`Title == "ctx-menu"`、`Path == filepath.Join(f.Home, ".codex", "worktrees", "ctx-menu")`。
  - `TestWorktreeGitMissing`：不设 `f.tools["git"]`，`scanAITools` 返回的类别 `Note` 含 `"Worktree：没有找到 git，无法检查 Worktree"`，没有 `ai.worktrees` 项。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/core/clean -run 'TestWorktree|TestCodexWorktree'`。
- [ ] **Step 3: 实现** `worktreeCandidates` 及发现 / 分支 / blocked 辅助函数，规则追加到 `aiToolRules()` 末尾。
- [ ] **Step 4: 补 i18n**：
  - `"Worktree"`：en `"Worktree"`；ko `"Worktree"`。
  - `"没有找到 git，无法检查 Worktree"`：en `"git not found; cannot check worktrees"`；ko `"git을 찾을 수 없어 Worktree를 확인할 수 없어요"`。
  - `"有未提交的改动"`：en `"Uncommitted changes"`；ko `"커밋되지 않은 변경 사항"`。
  - `"被 git 锁定"`：en `"Locked by git"`；ko `"git에 의해 잠김"`。
  - `"无法确认是否有未提交的改动"`：en `"Cannot confirm whether there are uncommitted changes"`；ko `"커밋되지 않은 변경 사항이 있는지 확인할 수 없어요"`。
  - `"只移除干净的工作树，分支会保留。"`：en `"Only clean worktrees are removed; branches are kept."`；ko `"깨끗한 작업 트리만 제거하며 브랜치는 유지해요."`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/core/clean/... && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/core/clean internal/i18n && git commit -m "feat(clean): 新增 AI 工具 Worktree 规则"`。

---

### Task 8: 界面入口、Backend 接口、AI 扫描阶段与选择辅助

**Files:**
- Modify: `internal/features/clean/module.go`
- Modify: `internal/features/clean/view.go:24-62`（`View` 加 AI 阶段；`homeView` 加入口卡片）
- Modify: `internal/features/clean/results.go:157-186`（`categoryCard` 头部加链接）
- Modify: `internal/features/clean/module_test.go`（`fakeBackend` 补 `ScanAITools`、`aiRes`、`aiScanGate`）
- Create: `internal/features/clean/ai.go`（本任务只放最小占位 `aiResultsView`）
- Create: `internal/features/clean/ai_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `core.ScanAITools`、`core.ScanResult`、`core.CatAI`；现有 `ui.Tester` / harness（`module_test.go:162-256`）。
- Produces:
  - `Backend` 接口新增：`ScanAITools(ctx context.Context, progress func(category string, done bool)) (*core.ScanResult, error)`；`coreBackend.ScanAITools` 调 `core.ScanAITools(ctx, b.env, core.ScanOptions{Progress: progress})`；`errBackend.ScanAITools` 返回 `nil, b.err`。
  - `phase` 新增 `phaseAIScanning`、`phaseAIResults`（放在 `phaseDone` 之后）；`FullPage()` 对这两个阶段也返回 true。
  - `Module` 字段：`aiRes *core.ScanResult`、`aiSel map[string]bool`、`aiOpen map[string]bool`、`aiChip int`、`aiReturn phase`；`New` 初始化 `aiSel: map[string]bool{}, aiOpen: map[string]bool{}`。
  - `func (m *Module) openAI()`：仅当 `m.phase` 为 `phaseHome` 或 `phaseResults` 时：`m.aiReturn = m.phase; m.startAIScan()`。
  - `func (m *Module) startAIScan()`：`m.phase, m.running, m.scanErr = phaseAIScanning, nil, nil`；`task.Stream(m.tasks, "ai-scan", func(ctx, emit) error { res, err := be.ScanAITools(ctx, func(title string, done bool) { emit(scanEvent{title: title, done: done}) }); emit(scanEvent{result: res, err: err, final: true}); return nil }, m.onAIScanEvent, nil)`。
  - `func (m *Module) onAIScanEvent(e scanEvent)`：非 final 时与 `onScanEvent` 一样维护 `m.running`；final 且 `e.result == nil` → `m.phase, m.scanErr = m.aiReturn, e.err`；否则 `m.aiRes = e.result; m.aiOpen = map[string]bool{}; m.aiSel = map[string]bool{}; m.aiChip = 0; m.confirm = false; m.aiRecommend(); m.phase = phaseAIResults`。
  - `func (m *Module) closeAI()`：`m.phase = m.aiReturn`；清空 `aiRes`（nil）、`aiSel` / `aiOpen`（新 map）、`aiChip = 0`、`m.confirm = false`、`m.scanErr = nil`；`m.phase == phaseHome` 时 `m.refreshLast()`。
  - `cancelScan`：`m.phase == phaseAIScanning` 时 `m.tasks.Cancel("ai-scan"); m.phase, m.running = m.aiReturn, nil; return`；其余保持原逻辑。
  - 选择辅助（放在 `ai.go`，操作 `m.aiRes` / `m.aiSel`）：
    - `func (m *Module) aiItems() []core.Item`（`m.aiRes == nil` 返回 nil，否则 `m.aiRes.Items()`）
    - `func (m *Module) aiSelected() []core.Item`（`aiItems()` 中 `selectable(it) && m.aiSel[it.ID]`，保持顺序）
    - `func (m *Module) aiRecommend()`：`m.aiSel = map[string]bool{}`，把 `selectable(it) && it.Default` 的项设为 true
    - `func (m *Module) aiSelectAll()`：所有 `selectable` 项设为 true
    - `func (m *Module) aiClearAll()`：`m.aiSel = map[string]bool{}`
    - `func aiItemsState(sel map[string]bool, items []core.Item) kit.CheckState`：同 `itemsState`（`module.go:233-250`）但用传入的 `sel`
    - `func (m *Module) aiToggleItems(items []core.Item)`：`all := aiItemsState(m.aiSel, items) == kit.Checked`；对每个 `selectable(it)` 设 `m.aiSel[it.ID] = !all`
    - `func (m *Module) aiToggleItem(it core.Item)`：`if selectable(it) { m.aiSel[it.ID] = !m.aiSel[it.ID] }`
  - `fakeBackend`（`module_test.go`）新增字段 `aiRes *core.ScanResult`、`aiScanGate chan struct{}`；`ScanAITools`：`progress("AI 工具清理与维护", false)`；`aiScanGate != nil` 时 `select { case <-f.aiScanGate: case <-ctx.Done(): return nil, ctx.Err() }`；`progress(..., true)`；`f.aiRes != nil` 返回它，否则返回 `&core.ScanResult{}`。
  - 首屏入口卡片（`view.go` 的 `homeView`，放在「扫描」按钮之后、「上次清理」文字之前）：`b := ui.ButtonBase(c.Key("ai-entry")).Label(i18n.T("AI 工具清理与维护")).Width(420).Padding(12, 14).Gap(12).Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.07)).Margin(6, 0, 0, 0)`，`if b.Hovered() { b.Background(t.Selected) }`，`b.OnClick(m.openAI)`；children：`ui.Row(c).Gap(12).AlignItems(ui.Center)`：`ui.Box(c).Width(34).Height(34).Radius(10).Background(blue.Alpha(0.18)).Center().Shrink(0).Children(func() { ui.Icon(c, catIcons[core.CatAI]).Size(18, 18).TextColor(blue) })`；`ui.Column(c).Grow(1).MinWidth(0).Gap(2)`：`ui.Text(c, i18n.T("AI 工具清理与维护")).FontSize(kit.TextTitle).FontWeight(kit.WeightSemibold).SingleLine()` + `ui.Text(c, i18n.T("旧版本、缓存、临时文件、对话历史与 Worktree")).FontSize(kit.TextSecondary).TextColor(t.Muted).SingleLine().Ellipsis("…")`；`ui.Icon(c, chevRight).Size(kit.IconM, kit.IconM).Shrink(0).TextColor(t.Muted)`。
  - 结果页链接（`results.go` 的 `categoryCard` 头部，`cat.ID == core.CatAI` 时放在大小文字之前）：`link := ui.ButtonBase(c.Key("ai-maint")).Label(i18n.T("清理与维护 ›")).TextColor(blue).FontSize(kit.TextSecondary).Shrink(0)`，hover 时 `TextColor(white)`，children `ui.Text(c, i18n.T("清理与维护 ›")).SingleLine()`，`link.OnClick(m.openAI)`。mygo 支持 ButtonBase 嵌套（现有 `kit.Check` 就是 head ButtonBase 的 children 里的 ButtonBase，点它不会触发 head 的 OnClick），所以直接作为 head 的 children Row 里的兄弟节点放在 `ui.Text(size)` 前面，不需要改外层布局。
  - `ai.go` 占位：`func (m *Module) aiResultsView(c *ui.Context, t kit.Theme)` 画页头标题 `AI 工具清理与维护`（`TextLargeTitle` semibold）与右上角 `kit.IconButton(c.Key("close"), t, i18n.T("关闭"), closeIcon, 28).Background(t.Surface).Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeAI)`（Task 9 替换为完整页面）。
  - `View`（`view.go`）：加 `case phaseAIScanning: m.scanningView(c, t)` 与 `case phaseAIResults: m.aiResultsView(c, t)`。
  - `ai_test.go`：`func aiResult() *core.ScanResult`（完整测试数据，内容见 Task 9 Step 1 的 fixture 说明——本任务先按 Task 9 的 fixture 建好，字段包括 `Disposal`、`Group`、`Note`、`ModTime`、`Command`）；`func enterAI(h *harness)`：`h.click("AI 工具清理与维护"); h.drain(100 * time.Millisecond)`；若 `h.m.phase != phaseAIResults` 则 `h.t.Fatalf`；然后 `h.tt.SetSize(1194, 1800); h.tt.Frame()`。
- [ ] **Step 1: 写失败测试**（`ai_test.go`；本任务先建好 `aiResult()` 与 `enterAI()`）：
  - `TestAIEntryFromHomeAndClose`：`be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}`，`h := newHarness(t, be)`，`h.tt.Frame()`；`h.want("AI 工具清理与维护", "旧版本、缓存、临时文件、对话历史与 Worktree", "扫描")`；`h.click("AI 工具清理与维护")`；`h.drain(100 * time.Millisecond)`；断言 `h.m.phase == phaseAIResults`、`h.m.FullPage()`、`h.m.aiReturn == phaseHome`；`h.want("AI 工具清理与维护")`；`h.click("关闭")`；断言 `h.m.phase == phaseHome`、`h.m.aiRes == nil`、`!h.m.FullPage()`。
  - `TestAIEntryFromResultsAndClose`：`be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}`；`h.click("扫描")`；`h.drain(100 * time.Millisecond)`；`h.click("清空")`；`h.click("展开 AI 工具")`；`h.click("清理与维护 ›")`；`h.drain(100 * time.Millisecond)`；断言 `h.m.phase == phaseAIResults`、`h.m.aiReturn == phaseResults`、`h.m.expanded[core.CatAI] == true`（点链接不应收起卡片）；`h.click("关闭")`；断言 `h.m.phase == phaseResults`、`len(h.m.selected()) == 0`、`h.m.aiRes == nil`、`h.m.FullPage()`。
  - `TestAIScanCancel`：`be := &fakeBackend{res: fakeResult(), aiRes: aiResult(), aiScanGate: make(chan struct{})}`；`h.click("AI 工具清理与维护")`；`h.drain(50 * time.Millisecond)`；`h.want("扫描中", "正在查找AI 工具清理与维护", "取消")`；`h.click("取消")`；断言 `h.m.phase == phaseHome`、`h.m.aiRes == nil`、`h.m.scanErr == nil`。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/features/clean -run 'TestAIEntry|TestAIScanCancel'`。
- [ ] **Step 3: 实现** `module.go`、`view.go`、`results.go`、`module_test.go` 的 `fakeBackend`、`ai.go` 占位。
- [ ] **Step 4: 补 i18n**：
  - `"旧版本、缓存、临时文件、对话历史与 Worktree"`：en `"Old versions, caches, temp files, conversation history & worktrees"`；ko `"이전 버전, 캐시, 임시 파일, 대화 기록, Worktree"`。
  - `"清理与维护 ›"`：en `"Clean & maintain ›"`；ko `"정리 및 유지 관리 ›"`。
  - `"关闭"`：en `"Close"`；ko `"닫기"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/features/clean -run 'TestAIEntry|TestAIScanCancel|TestCleanFlow|TestStateKeptAcrossTabsAndClose' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/features/clean internal/i18n && git commit -m "feat(clean): AI 工具清理与维护入口、扫描阶段与返回逻辑"`。

---

### Task 9: AI 结果页：页头、三个分区、分组、快捷勾选与底栏

**Files:**
- Modify: `internal/features/clean/ai.go`
- Modify: `internal/features/clean/ai_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 8 的 `aiRes`、`aiSel`、`aiOpen`、`aiChip`、选择辅助、`enterAI`、`aiResult`；`core.AIToolRules()`；`commonDir`（`results.go:273`）；`tag`、`chevDown`、`chevUp`、`folderIcon`、`bottomBarH`、`blue`、`orange`、`white`、`ink`（`results.go` / `view.go`）；`sizeOf`（`module.go:270`）。
- Produces（都在 `ai.go`）：
  - 类型：
    - `type aiSection struct { key, title, note, tag string; chips bool; total int64; groups []aiGroup }`
    - `type aiGroup struct { key, title, note string; items []core.Item; rows []aiCacheRow; defOpen bool }`
    - `type aiCacheRow struct { rule core.Rule; items []core.Item; title, sub, dir, blocked, blockTip string; size int64; selectable bool }`
    - 方法：`func (g aiGroup) allItems() []core.Item`（有 rows 时拼接所有 rows 的 items，否则 `g.items`）；`func (g aiGroup) selectableItems() []core.Item`（有 rows 时取 `row.selectable` 的 rows 的 items，否则 `g.items` 里 `selectable` 的项）；`func (g aiGroup) isHistory() bool`（`strings.HasPrefix(g.key, "history:")`）。
  - `func (m *Module) aiSections() []aiSection`：
    - 按 `core.AIToolRules()` 顺序把 `m.aiItems()` 按 `RuleID` 分桶。
    - 旧版本：`ai.claude.versions` 的项 → 组 `{key: "old", title: i18n.T("旧版本"), note: 首个 item.Note, items: 这些项, defOpen: true}`。
    - 缓存：其余非 history / 非 `ai.worktrees` 规则按规则顺序，每条有项的规则一行 `aiCacheRow`：`rule`、`items`、`title: rule.Title`、`size: sizeOf(items)`、`dir: commonDir(items)`、`sub`：1 项时用该项 ID 冒号后的 `pretty` 路径，多项时 `i18n.Tf("共 %d 项，位于 %s", len(items), commonPrettyDir(items))`；若有任一项 `Blocked != ""`：`selectable = false`、`blocked = shortBlockLabel(首个被挡项)`、`blockTip = 该项 Blocked`；否则 `selectable = true`。有行时组成组 `{key: "cache", title: i18n.T("缓存和临时文件"), note: i18n.T("Codex、Claude 和 Magpie 的缓存，需要时自动重建"), rows: rows}`。
    - 分区 `缓存与旧版本`（key `"bundle"`，note `i18n.T("缓存可重新生成，旧版本已不再使用")`）：按旧版本组、缓存组的顺序放有内容的组；`total` = 该分区所有 `selectableItems()` 的 `sizeOf` 之和；没有组则不产出。
    - 分区 `对话历史`（key `"history"`，note `i18n.T("旧会话移到废纸篓，需要时可以找回")`，`tag: i18n.T("需确认")`，`chips: true`）：取 `ai.history.` 前缀的项，按 `Item.Group` 首次出现顺序分组（key `"history:"+group`，`title: group`，第一组 `defOpen: true`，其余 false）；`total` = 可选历史项大小之和；没有项不产出。
    - 分区 `Worktree`（key `"worktree"`，note `i18n.T("AI 工具创建的 Git worktree；只移除干净的工作树，分支保留")`，`tag: i18n.T("需确认")`）：`ai.worktrees` 的项按 `Item.Group` 分组（key `"worktree:"+group`，全部 `defOpen: true`）；`total` = 可选 Worktree 项大小之和；没有项不产出。
  - `func (m *Module) aiGroupOpen(g aiGroup) bool`：`m.aiOpen[g.key]` 存在时返回它，否则 `g.defOpen`。
  - 选择与快捷勾选：
    - `func (m *Module) aiHistoryItems() []core.Item`：`aiItems()` 里 `RuleID` 前缀 `ai.history.` 的项。
    - `func historyOlderThan(it core.Item, days int, now time.Time) bool`：`now.Sub(it.ModTime) > time.Duration(days)*24*time.Hour`（刚好等于为 false）。
    - `func (m *Module) applyAIChip(days int)`：`hist := m.aiHistoryItems()`；若 `m.aiChip == days` → `m.aiChip = 0` 并把 `hist` 里可选项目从 `m.aiSel` 删除，返回；否则 `m.aiChip = days`，`now := time.Now()`，对 `hist` 里每个可选项目：`historyOlderThan(it, days, now)` 为 true 则 `m.aiSel[it.ID] = true`，否则 `delete(m.aiSel, it.ID)`。不动其他分区。
    - 手动改勾选时清 `m.aiChip`：`aiToggleItems` 涉及历史项时（新增 `anyHistory(items) bool` 辅助）、`aiToggleItem` 的项是历史项时、`aiSelectAll` / `aiClearAll` / `aiRecommend` 里都设 `m.aiChip = 0`。
  - 页头与底栏：
    - `func (m *Module) aiHeader(c *ui.Context, t kit.Theme)`：结构同 `resultsHeader`（拖动区只铺最上面 `kit.PageTop` 高；内容 Row `Padding(kit.PageTop, kit.PageX+44, 18, kit.PageX)`；右上角关闭按钮 `kit.IconButton(c.Key("close"), t, i18n.T("关闭"), closeIcon, 28).Background(t.Surface).Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeAI)`）。Column：标题 `AI 工具清理与维护`（`TextLargeTitle` semibold）；`aiSubtitle()` 非空时 mono `TextSecondary` muted 单行省略；`aiSkippedSummary()` 非空时 mono `TextSecondary` muted `MaxLines(2)`；`aiCatNote()` 非空时 mono `TextSecondary` muted `MaxLines(2)`。
    - `func (m *Module) aiSubtitle() string`：统计可选总大小与有内容的组名（按顺序：有旧版本组 → `旧版本`；有缓存组 → `缓存和临时文件`；有历史分区 → `对话历史`；有 Worktree 分区 → `Worktree`）；没有名字时返回 `""`；否则 `i18n.Tf("可清理 %s · %s", kit.HumanSize(total), strings.Join(names, i18n.T("、")))`。
    - `func (m *Module) aiSkippedSummary() string`：只统计 `Block == core.BlockRunning` 的项（`aiItems()` 里），apps 按 `BlockApp` 不区分大小写去重后 `sort.Strings`，`runSize += it.Size`，`runN++`；`runN == 0` 返回 `""`；否则 `fmt.Sprintf(i18n.T("关闭 %s 后可再清理 %s · %d 项"), strings.Join(apps, i18n.T("、")), kit.HumanSize(runSize), runN)`。
    - `func (m *Module) aiCatNote() string`：`m.aiRes != nil && len(m.aiRes.Categories) > 0` 时返回 `m.aiRes.Categories[0].Note`，否则 `""`。
    - `func shortBlockLabel(it core.Item) string`：`BlockRunning` → `i18n.T("使用中")`；`BlockProtected` → `i18n.T("受保护")`；`BlockWhitelist` → `i18n.T("在白名单里")`；`BlockSystem` → `i18n.T("系统占用")`；`BlockFDA` → `i18n.T("需要完全磁盘访问")`；其他返回 `it.Blocked`。
    - `func commonPrettyDir(items []core.Item) string` / `func prettyDir(p string) string`：在 ID 冒号后的 `pretty` 路径上找共同上级目录（`prettyDir` 取最后一个 `/` 之前；`~` 或 `/` 到头），如 `~/.codex/.tmp/plugins` 与 `~/.codex/.tmp/tmp-1` → `~/.codex/.tmp`；`~/.cache/magpie` 与 `~/Library/Caches/magpie` → `~`。
    - `func aiRunLabel(sel []core.Item) string`：空 → `i18n.T("清理 · ") + kit.HumanSize(0)`；全部项 `Disposal == core.ToTrash && len(Command) == 0` → `i18n.T("移到废纸篓 · ") + kit.HumanSize(sizeOf(sel))`；否则 `i18n.T("清理 · ") + kit.HumanSize(sizeOf(sel))`。
    - `func (m *Module) aiBottomBar(c *ui.Context, t kit.Theme)`：结构同 `bottomBar`（`results.go:370-400`）：`已选 %d 项`（`len(m.aiSelected())`）；`全选` / `清空` / `推荐` 链接分别调 `aiSelectAll` / `aiClearAll` / `aiRecommend`；右侧白色胶囊按钮 `Label(label)`（`label := aiRunLabel(sel)`）、`Disabled(len(sel) == 0)`、`Opacity(0.4)`（空时）、`OnClick(func() { m.confirm = true })`。
  - 渲染：
    - `func (m *Module) aiResultsView(c *ui.Context, t kit.Theme)`：同 `resultsView` 骨架（`ui.Box(c).Fill()` → `ui.Column(c).Fill()` → `aiHeader` → `ui.Scroll(c.Key("ai-cards")).Grow(1).FillWidth().MinHeight(0)` 内 `ui.Column(c).FillWidth().Gap(10).Padding(4, kit.PageX, 16, kit.PageX)` → 分区列表，空时 `kit.Art(c, kit.ArtCleanDone, kit.ArtS)` + `i18n.T("没有发现可以清理的内容")` → `aiBottomBar`）。
    - 分区渲染 `aiSectionView(c, t, s)`：标题行（`TextHeadline` semibold + 可选 `tag(c, s.tag, orange)` + `ui.Spacer(c)` + 总大小 mono `TextTitle` semibold blue）；说明行（`TextSecondary` muted 单行省略 `Grow(1).MinWidth(0)` + `s.chips` 时三个 `kit.Segment(c.Key(fmt.Sprintf("chip-%d", n)), t, i18n.Tf("%d 天前", n), m.aiChip == n)`，n 取 30 / 60 / 90，`OnClick(func() { m.applyAIChip(n) })`，闭包变量先拷贝到循环内局部变量）；卡片 `ui.Column(c).FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip()` 内逐个 `aiGroupRow(c, t, g)`。
    - `aiGroupRow(c, t, g)`：头部 `ui.ButtonBase(c.Key("head")).Label(i18n.T("展开 ")+g.title).FillWidth().Height(52).Padding(0, 14).Gap(12).Justify(ui.Start)`，hover 背景 `t.Hover`，`OnClick(func() { m.aiOpen[g.key] = !open })`；children：`kit.Check(c.Key("check"), t, i18n.T("勾选 ")+g.title, aiItemsState(m.aiSel, g.selectableItems()), blue, len(g.selectableItems()) == 0).OnClick(func() { m.aiToggleItems(g.selectableItems()) })`；列（`Grow(1).MinWidth(0).Gap(2)`）：标题 `TextBody` semibold 单行省略 + `g.note` 非空时 `TextSecondary` muted 单行省略；计数 `fmt.Sprintf(i18n.T("已选 %d/%d"), picked, len(g.allItems()))`（`picked` = `g.allItems()` 里可选且已勾的数量，mono `TextSecondary` faint）；组大小 `kit.HumanSize(sizeOf(g.selectableItems()))`（mono `TextSecondary` muted，`Width(76)` 右对齐）；chevron（`open` → `chevUp`，否则 `chevDown`，`kit.IconM`，`t.Muted`）。展开时（`m.aiGroupOpen(g)`）：`ui.Column(c.Key("items")).FillWidth().Padding(0, 0, 0, 28).Gap(2)` 内：有 rows 的组逐行 `aiCacheRowView(c, t, row)`，否则逐项 `aiItemRow(c, t, it)`。
    - `aiItemRow(c, t, it)`：结构同 `itemRow`（`results.go:284-337`）：行高 52、`Padding(0, 12)`、`Gap(12)`，选中可选行背景 `rgba(255,255,255,0.04)`，`it.Note != ""` 时 `Tooltip(it.Note)`；`kit.Check(c.Key("check"), t, i18n.T("勾选 ")+it.Title, state, blue, !ok).OnClick(func() { m.aiToggleItem(it) })`；列：`it.Title`（`TextBody` 单行省略，被挡时 `TextFaint`）+ ID 冒号后的 `pretty` 路径（mono `TextCaption` faint 单行省略）；被挡时 `tag(c, shortBlockLabel(it), t.Muted).Tooltip(it.Blocked).MaxWidth(420).Ellipsis("…")`；大小（被挡或 `SizeUnknown` 显示 `"—"`，否则 `kit.HumanSize(it.Size)`，mono `TextSecondary` muted `Width(76)` 右对齐）；`kit.IconButton(c.Key("reveal"), t, i18n.T("在 Finder 中显示"), folderIcon, 26).Background(t.Surface).OnClick(func() { m.reveal(it.Path) })`。不渲染「需确认」行标签（该标签在分区块头）。
    - `aiCacheRowView(c, t, row)`：行高 44、`Padding(0, 12)`、`Gap(12)`；`kit.Check(c.Key("check"), t, i18n.T("勾选 ")+row.title, aiItemsState(m.aiSel, row.items), blue, !row.selectable).OnClick(func() { m.aiToggleItems(row.items) })`；标题 `row.title`（`TextBody` 单行省略）；`row.blocked != ""` 时 `tag(c, row.blocked, t.Muted).Tooltip(row.blockTip)`；副标题 `row.sub`（mono `TextCaption` faint，`Grow(1).MinWidth(0)` 单行省略）；大小 `kit.HumanSize(row.size)`（mono `TextSecondary` muted `Width(76)` 右对齐）；`row.selectable` 时文件夹按钮 `kit.IconButton(c.Key("reveal"), t, i18n.T("在 Finder 中显示"), folderIcon, 26).Background(t.Surface).OnClick(func() { m.reveal(row.dir) })`。
- [ ] **Step 1: 写失败测试**（`ai_test.go`；先补齐 Task 8 里 `aiResult()` 的 fixture，若 Task 8 未按下列数值建好则按此修正）：
  - `aiResult()` fixture（`item()` 来自 `module_test.go:82`，`Note` 默认是「测试说明」，需要时在返回后覆盖）：
    - 旧版本：`ai.claude.versions:~/.local/share/claude/versions/2.1.337`（Title `Claude Code 旧版本 2.1.337`，1_400_000_000，Default，无 Blocked）与 `…/2.1.345`（`Claude Code 旧版本 2.1.345`，1_000_000_000，Default）；两项 `Disposal = core.ToTrash`、`Note = "Claude Code 的旧版本，当前使用的是 2.1.347"`。
    - 缓存：`ai.codex:~/Library/Caches/Codex/Default/Cache`（Title `Cache`，10_000_000，Default）、`ai.codex.tmp:~/.codex/.tmp/plugins`（`plugins`，2_000_000，Default）、`ai.codex.tmp:~/.codex/.tmp/tmp-1`（`tmp-1`，1_500_000，Default）、`ai.codex.components:~/Library/Application Support/Codex/component_crx_cache`（`component_crx_cache`，57_000_000，Default，Blocked `"ChatGPT 正在运行"`）、`ai.magpie.cache:~/.cache/magpie`（`magpie`，140_000_000，Default，Blocked `"magpie 正在运行"`）。
    - 历史（全部 `Disposal = core.ToTrash`、Default false、`Group` 如下、`ModTime` 相对 `now := time.Now()`）：`ai.history.claude:~/.claude/projects/-Users-test-Project-a/11111111-2222-3333-4444-555555555555.jsonl`（`11月6日 10:00`，10_000_000，`now-40d`，Group `"Claude Code · /Users/test/Project/a"`）；`…/22222222-2222-3333-4444-555555555555.jsonl`（`12月6日 10:00`，5_000_000，`now-10d`，同组）；`ai.history.claude:~/.claude/projects/-Users-test-Project-b/33333333-3333-3333-3333-333333333333.jsonl`（`9月7日 10:00`，30_000_000，`now-100d`，Group `"Claude Code · /Users/test/Project/b"`）；`ai.history.codex:~/.codex/archived_sessions/rollout-2026-10-03T08-05-00-019f0000-0000-7000-8000-000000000001.jsonl.zst`（`重构清理规则`，20_000_000，`now-70d`，Group `"Codex · 2026-10"`）。
    - Worktree（Default false）：`ai.worktrees:~/Project/tools/vole/.claude/worktrees/fix-login`（`fix-login`，8_000_000，无 Blocked，`Group = "vole"`，`Command = []string{"/usr/bin/git", "-C", "/Users/test/Project/tools/vole", "worktree", "remove", "/Users/test/Project/tools/vole/.claude/worktrees/fix-login"}`）；`ai.worktrees:~/Project/tools/vole/.worktrees/wip`（`wip`，4_000_000，Blocked `"有未提交的改动"`，`Group = "vole"`）。
    - 返回 `&core.ScanResult{Categories: []core.CategoryResult{{ID: core.CatAI, Title: "AI 工具清理与维护", Items: items}}}`。
  - `TestAIResultsView`：`be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}`，`h := newHarness(t, be)`，`enterAI(h)`；`h.want`：`"AI 工具清理与维护"`、`"可清理 2.49 GB · 旧版本、缓存和临时文件、对话历史、Worktree"`、`"关闭 ChatGPT、magpie 后可再清理 197 MB · 2 项"`、`"缓存与旧版本"`、`"2.41 GB"`、`"缓存可重新生成，旧版本已不再使用"`、`"旧版本"`、`"已选 2/2"`、`"2.40 GB"`、`"Claude Code 的旧版本，当前使用的是 2.1.347"`、`"Claude Code 旧版本 2.1.337"`、`"~/.local/share/claude/versions/2.1.337"`、`"1.40 GB"`、`"Claude Code 旧版本 2.1.345"`、`"1.00 GB"`、`"缓存和临时文件"`、`"已选 3/5"`、`"13.5 MB"`、`"对话历史"`、`"65.0 MB"`、`"旧会话移到废纸篓，需要时可以找回"`、`"30 天前"`、`"60 天前"`、`"90 天前"`、`"需确认"`、`"已选 0/2"`、`"15.0 MB"`、`"11月6日 10:00"`、`"Worktree"`、`"8.00 MB"`、`"fix-login"`、`"有未提交的改动"`、`"—"`、`"已选 4 项"`、`"清理 · 2.41 GB"`；`h.click("展开 缓存和临时文件")` 后 `h.want`：`"Codex 网页缓存"`、`"~/Library/Caches/Codex/Default/Cache"`、`"10.0 MB"`、`"Codex Temp"`、`"共 2 项，位于 ~/.codex/.tmp"`、`"3.50 MB"`、`"Codex 组件缓存"`、`"使用中"`、`"57.0 MB"`、`"Magpie Cache"`、`"140 MB"`；点击 `勾选 Codex 组件缓存`（禁用）后 `len(h.m.aiSelected()) == 4`；点击 `勾选 Codex Temp`（原来已选）后 `len(h.m.aiSelected()) == 2`（旧版本 2 项）。
  - `TestAIQuickSelectChips`：
    - `enterAI(h)`；`h.click("清空")` → `h.want("已选 0 项", "清理 · 0 B")`。
    - `h.click("30 天前")` → `h.m.aiChip == 30`，选中的历史项 ID 为 `1111…`（a）、`3333…`（c）、codex rollout（3 项），`2222…`（b）未选；`h.want("已选 3 项", "移到废纸篓 · 60.0 MB")`。
    - `h.click("60 天前")` → `h.m.aiChip == 60`，选中 `3333…` 与 codex（2 项）；`h.want("已选 2 项", "移到废纸篓 · 50.0 MB")`。
    - 再 `h.click("60 天前")` → `h.m.aiChip == 0`、历史项全不选；`h.want("已选 0 项", "清理 · 0 B")`。
    - `h.click("30 天前")` 后 `h.click("勾选 11月6日 10:00")` → `h.m.aiChip == 0`，`1111…` 取消，`3333…` 与 codex 仍选（2 项）；`h.want("移到废纸篓 · 50.0 MB")`。
    - `h.click("推荐")` → 旧版本 2 + 缓存 `ai.codex` + `ai.codex.tmp` 2 项共 4 项；`h.click("30 天前")` → 旧版本仍选（`h.m.aiSel["ai.claude.versions:~/.local/share/claude/versions/2.1.337"]` 为 true），历史 3 项也选，共 7 项。
  - `TestHistoryOlderThan`（单元测试）：`now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)`；`it.ModTime = now.Add(-30*24*time.Hour)` → `historyOlderThan(it, 30, now) == false`；再减 1 秒 → true；加 1 秒 → false；`days=60` 与 `90` 同理各断言一条。
  - `TestAISelectionControls`：
    - `enterAI(h)`：`len(h.m.aiSelected()) == 4`；旧版本 2 项、`ai.codex`、`ai.codex.tmp` 两项选中；历史、Worktree 均未选；`h.want("已选 4 项")`。
    - `h.click("全选")`：`len(h.m.aiSelected()) == 10`（旧版本 2 + 缓存可选 3 项 + 历史 4 项 + Worktree 干净 1 项）；被挡的 `ai.codex.components`、`ai.magpie.cache`、`wip` 未选；`h.want("已选 10 项")`。
    - `h.click("清空")`：`len(h.m.aiSelected()) == 0`；`h.click("清理 · 0 B")` 后 `h.m.confirm == false`。
    - `h.click("展开 缓存和临时文件")`；`h.click("勾选 Codex 组件缓存")`（禁用）后 `len(h.m.aiSelected()) == 0`；`h.click("勾选 缓存和临时文件")` → `len(h.m.aiSelected()) == 3`（`ai.codex` 1 + `ai.codex.tmp` 2）；`h.want("清理 · 13.5 MB")`；再 `h.click("勾选 缓存和临时文件")` → 0。
    - `h.click("勾选 Codex Temp")` → 2 项选中、`h.want("清理 · 3.50 MB")`；再点一次 `勾选 Codex Temp` → 0。
    - `h.click("勾选 fix-login")` → 1 项选中、`h.want("清理 · 8.00 MB")`。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/features/clean -run 'TestAIResultsView|TestAIQuickSelectChips|TestHistoryOlderThan|TestAISelectionControls'`。
- [ ] **Step 3: 实现** `ai.go` 的构建、渲染、选择与快捷勾选逻辑（并给 Task 8 的选择辅助补上 `m.aiChip = 0`）。
- [ ] **Step 4: 补 i18n**：
  - `"旧版本"`：en `"Old versions"`；ko `"이전 버전"`。
  - `"缓存和临时文件"`：en `"Caches & temp files"`；ko `"캐시 및 임시 파일"`。
  - `"缓存与旧版本"`：en `"Caches & old versions"`；ko `"캐시 및 이전 버전"`。
  - `"对话历史"`：en `"Conversation history"`；ko `"대화 기록"`。
  - `"缓存可重新生成，旧版本已不再使用"`：en `"Caches can be regenerated; old versions are no longer used"`；ko `"캐시는 다시 만들 수 있고, 이전 버전은 더 이상 사용하지 않아요"`。
  - `"Codex、Claude 和 Magpie 的缓存，需要时自动重建"`：en `"Caches from Codex, Claude and Magpie; rebuilt automatically when needed"`；ko `"Codex, Claude, Magpie의 캐시이며 필요할 때 자동으로 다시 만들어져요"`。
  - `"旧会话移到废纸篓，需要时可以找回"`：en `"Old sessions are moved to the Trash so you can recover them if needed"`；ko `"오래된 세션은 휴지통으로 옮겨져 필요할 때 되찾을 수 있어요"`。
  - `"AI 工具创建的 Git worktree；只移除干净的工作树，分支保留"`：en `"Git worktrees created by AI tools; only clean worktrees are removed, branches are kept"`；ko `"AI 도구가 만든 Git worktree입니다. 깨끗한 작업 트리만 제거하며 브랜치는 유지해요"`。
  - `"可清理 %s · %s"`：en `"Cleanable %s · %s"`；ko `"정리 가능 %s · %s"`。
  - `"%d 天前"`：en `"%d days ago"`；ko `"%d일 전"`。
  - `"共 %d 项，位于 %s"`：en `"%d items in %s"`；ko `"%d개 항목, 위치 %s"`。
  - `"使用中"`：en `"In use"`；ko `"사용 중"`。
  - `"清理 · "`：en `"Clean · "`；ko `"정리 · "`。
  - `"移到废纸篓 · "`：en `"Move to Trash · "`；ko `"휴지통으로 이동 · "`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/features/clean -run 'TestAI' && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/features/clean internal/i18n && git commit -m "feat(clean): AI 工具清理与维护结果页、分组与快捷勾选"`。

---

### Task 10: AI 确认框、清理与完成流程

**Files:**
- Modify: `internal/features/clean/ai.go`
- Modify: `internal/features/clean/module.go`（`startRun`、`finish`）
- Modify: `internal/features/clean/ai_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 9 的 `aiResultsView`、`aiSelected`、`aiSections`；现有 `confirmDialog` 样式（`results.go:403-458`）、`kit.PillButton`、`startRun` / `finish`（`module.go:287-329`）。
- Produces:
  - `aiResultsView` 末尾：`if m.confirm { m.aiConfirmDialog(c, t) }`（在 `ui.Box(c).Fill()` 的 Children 内、`ui.Column(c).Fill()` 之后，同 `resultsView`）。
  - `func (m *Module) aiConfirmDialog(c *ui.Context, t kit.Theme)`：
    - `sel := m.aiSelected()`；分类：`cmds`（`len(it.Command) > 0`）、`trash`（否则 `Disposal == core.ToTrash`）、`perm`（其余）。
    - 标题：`len(perm) == 0 && len(cmds) == 0` → `i18n.Tf("移到废纸篓 %d 项？", len(sel))`，主按钮文字 `primary := i18n.T("移到废纸篓")`；否则 `i18n.Tf("清理 %d 项？", len(sel))`，`primary := i18n.T("确认清理")`。
    - 对话框骨架照抄 `confirmDialog`（scrim 点取消、`dialog` 460 宽、背景 `#1d2333`、圆角 18）：标题（`TextLargeTitle` semibold）、`i18n.T("将释放约 ") + kit.HumanSize(sizeOf(sel))`（mono `TextTitle` blue）、圆点行（同 `confirmDialog` 的 `line` 闭包）依次为：
      - `len(perm) > 0`：`i18n.Tf("永久删除 %d 项（%s）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。", len(perm), kit.HumanSize(sizeOf(perm)))`，颜色 `t.Text`。
      - `len(trash) > 0`：`what` 按 `trash` 里是否有 `RuleID == "ai.claude.versions"`（`hasOld`）和非该规则的项（`hasHist`）：两者都有 → `i18n.T("旧版本和对话历史")`，只有旧版本 → `i18n.T("旧版本")`，否则 → `i18n.T("对话历史")`；文本 `i18n.Tf("移到废纸篓 %d 项（%s）：%s，需要时可以从废纸篓找回。", len(trash), kit.HumanSize(sizeOf(trash)), what)`，颜色 `t.Muted`。
      - `len(cmds) > 0`：`i18n.Tf("移除 %d 个 Worktree（%s）：用 git worktree remove 移除干净的工作树，分支保留。", len(cmds), kit.HumanSize(sizeOf(cmds)))`，颜色 `t.Muted`。
      - 最后一行沿用 `i18n.T("清理时相关 app 如果正在运行，会自动跳过；过程中可以取消，当前这一项做完就停。")`（`t.Muted`）。
    - 按钮行：`kit.PillButton(c.Key("no"), t, i18n.T("取消"), false).OnClick(func() { m.confirm = false })`；`kit.PillButton(c.Key("yes"), t, primary, true).Label(primary).OnClick(m.startRun)`。
  - `startRun`（`module.go`）：`plan := m.selected(); if m.phase == phaseAIResults { plan = m.aiSelected() }`；其余不变。
  - `finish`（`module.go`）：在现有重置之外，把 `m.aiRes, m.aiSel, m.aiOpen, m.aiChip, m.confirm = nil, map[string]bool{}, map[string]bool{}, 0, false`。
- [ ] **Step 1: 写失败测试** `TestAIConfirmDialogAndDone`：
  - `be := &fakeBackend{res: fakeResult(), aiRes: aiResult()}`（`runGate` 为 nil，清理立即完成）；`h := newHarness(t, be)`；`enterAI(h)`。
  - 默认勾选 4 项（旧版本 2 + 缓存 `ai.codex`、`ai.codex.tmp` 2 项）：`h.click("清理 · 2.41 GB")`；`h.want("清理 4 项？", "将释放约 2.41 GB", "永久删除 2 项（13.5 MB）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。", "移到废纸篓 2 项（2.40 GB）：旧版本，需要时可以从废纸篓找回。", "清理时相关 app 如果正在运行，会自动跳过；过程中可以取消，当前这一项做完就停。", "取消", "确认清理")`；断言 `h.m.confirm == true`；`h.click("取消")` → `h.m.confirm == false`、`len(h.runs()) == 0`。
  - 再点 `清理 · 2.41 GB` → `h.click("确认清理")` → `h.drain(150 * time.Millisecond)`；断言 `h.m.phase == phaseDone`、`len(h.runs()) == 1`，`runs[0]` 的 ID 集合等于清理前选中项（旧版本 2 + `ai.codex` + `ai.codex.tmp` 2 项，共 4 项）；`h.want("已释放 2.41 GB", "清理了 4 项", "完成")`；`h.click("完成")` → 断言 `h.m.phase == phaseHome`、`h.m.aiRes == nil`、`len(h.m.aiSel) == 0`、`h.m.aiChip == 0`、`!h.m.FullPage()`。
  - 全移到废纸篓的确认框：重新 `enterAI(h)`；`h.click("清空")`；`h.click("30 天前")` → `h.want("已选 3 项", "移到废纸篓 · 60.0 MB")`；`h.click("移到废纸篓 · 60.0 MB")`；`h.want("移到废纸篓 3 项？", "将释放约 60.0 MB", "移到废纸篓 3 项（60.0 MB）：对话历史，需要时可以从废纸篓找回。")`；`h.click("取消")`；断言 `h.m.confirm == false`。
  - 混合 + Worktree + 「旧版本和对话历史」：`h.click("推荐")`；`h.click("30 天前")`；`h.click("勾选 fix-login")`；`h.want("已选 8 项")`；点底栏按钮 `h.click("清理 · 2.48 GB")`；`h.want("清理 8 项？", "将释放约 2.48 GB", "永久删除 2 项（13.5 MB）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。", "移到废纸篓 5 项（2.46 GB）：旧版本和对话历史，需要时可以从废纸篓找回。", "移除 1 个 Worktree（8.00 MB）：用 git worktree remove 移除干净的工作树，分支保留。", "确认清理")`；`h.click("取消")`。
- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/features/clean -run TestAIConfirmDialogAndDone`。
- [ ] **Step 3: 实现** `aiConfirmDialog`、`aiResultsView` 里的 `if m.confirm` 分支、`startRun` 与 `finish` 改动。
- [ ] **Step 4: 补 i18n**：
  - `"清理 %d 项？"`：en `"Clean %d items?"`；ko `"%d개 항목을 정리할까요?"`。
  - `"移到废纸篓 %d 项？"`：en `"Move %d items to the Trash?"`；ko `"%d개 항목을 휴지통으로 옮길까요?"`。
  - `"移到废纸篓 %d 项（%s）：%s，需要时可以从废纸篓找回。"`：en `"Move %d items (%s) to the Trash: %s; you can recover them from the Trash if needed."`；ko `"%d개 항목(%s)을 휴지통으로 옮깁니다: %s. 필요할 때 휴지통에서 되찾을 수 있어요."`。
  - `"旧版本和对话历史"`：en `"old versions and conversation history"`；ko `"이전 버전과 대화 기록"`。
  - `"移除 %d 个 Worktree（%s）：用 git worktree remove 移除干净的工作树，分支保留。"`：en `"Remove %d worktrees (%s): use git worktree remove to remove clean worktrees; branches are kept."`；ko `"Worktree %d개 제거(%s): git worktree remove로 깨끗한 작업 트리를 제거하며 브랜치는 유지해요."`。
  - `"确认清理"`：en `"Confirm clean"`；ko `"정리 확인"`。
- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/features/clean/... && go test ./internal/i18n/...`。
- [ ] **Step 6: Commit**：`git add internal/features/clean internal/i18n && git commit -m "feat(clean): AI 工具清理确认框与清理完成流程"`。

---

### Task 11: 文档与全量验证

**Files:**
- Modify: `README.md`、`README.zh-CN.md`（功能列表补一句 AI 工具清理与维护）

- [ ] **Step 1: 补 README**：在清理功能描述里加一句：清理 tab 下的「AI 工具清理与维护」页可以清理 Claude Code / Codex / Magpie 的旧版本、缓存和临时文件、对话历史（30 / 60 / 90 天快捷选择）以及 AI 工具创建的 Worktree。
- [ ] **Step 2: 全量测试与构建**：`go test ./... && go vet ./... && go build ./...`，预期全部通过。
- [ ] **Step 3: 只读实测（可选，人工）**：`go run ./cmd/vole-cli clean --help` 确认命令行未变；启动 app 进入清理首屏点「AI 工具清理与维护」做一次只读扫描（不勾、不点清理），核对本机旧版本、缓存、对话历史、Worktree 的数量与大小。
- [ ] **Step 4: Commit**：`git add README.md README.zh-CN.md && git commit -m "docs: README 补充 AI 工具清理与维护"`。
