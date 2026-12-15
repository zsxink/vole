# 清理「卸载残留」类目实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在清理页新增第 10 个类目「卸载残留」，列出用户目录里属于已不在安装 / 运行中的 app 的 bundle id 数据，默认不勾、清理时移到废纸篓。

**Architecture:** 在 `internal/core/clean` 用一条 `Custom` 规则扫描用户 Library / XDG 目录的顶层条目，按各目录的名字规则还原 bundle id；扫描已安装 app（含 Cask 软链）和运行中进程的 bundle id 作为排除集合，送进现有扫描 / 勾选 / 删前复核流水线。界面只补新类目的图标和说明；命令行无需改动。

**Tech Stack:** Go，`internal/core/clean`（无 UI 依赖），`internal/features/clean`（mygo UI），`internal/i18n`。

**Spec:** `docs/superpowers/specs/2026-12-16-uninstall-residue-clean-design.md`

## Global Constraints

- 只扫用户目录，路径必须过 `validatePath`；候选路径本身是符号链接一律跳过。
- 已安装 app 发现要跟随 `.app` 软链（Homebrew Cask）；候选路径不跟随。
- 新类目所有项 `Default: false`、`Disposal: ToTrash`、`Target: Whole`，不设 `BundleGuard`。
- 不扫 `~/Library/Caches`、`~/Library/Logs`；`Application Support/<bundle id>` 顶层含 `electronLeaves` 缓存目录时不列。
- fail closed：`AppRoots` 中存在的目录读不了、或所有根目录合计 0 个 `.app`、或读不到进程列表时，整个类目不列项（`Custom` 返回 error）。
- 新增界面文案全部用 `i18n.T`，并补 `internal/i18n/en.go`、`ko.go`；中文原文保持和设计文档一致。
- 测试只用临时目录，不碰本机真实目录；plutil 可以用真的读临时 XML plist（同 `apps` 包测试做法）。
- 每个任务结束跑 `go test ./internal/core/clean/... ./internal/features/clean/... /internal/i18n/...` 后再提交。

## Review Focus

- 已安装 app 的判定出现假阴性（漏掉一个已装 app）会把该 app 的数据列成残留 → 覆盖软链 .app、父子 bundle id、运行中 app、`Group Containers` 厂商族。
- 现有类目已列出的 Caches / Logs 或 Electron 缓存被新类目重复列出 → 测试断言这些路径不在 residue 结果里。
- 删前复核时用户重装了对应 app，仍应跳过而不是删掉新 app 的数据。
- 失败策略：根目录不可读 / 没有 `.app` / 读不到进程列表时不能把全部数据当残留列出。
- 默认勾选与删除方式：任何残留项都不能默认勾选，必须走废纸篓（`Disposal == ToTrash`）。

---

### Task 1: 已安装 app 索引与 `Env.AppRoots`

**Files:**
- Create: `internal/core/clean/residue.go`
- Modify: `internal/core/clean/env.go`（`Env` 增加 `AppRoots`，`DefaultEnv` 填默认根目录）
- Test: `internal/core/clean/residue_test.go`

**Interfaces:**
- Produces:
  - `Env.AppRoots []string`
  - `type installedIndex struct { ids map[string]bool; vendor map[string]bool }`
  - `func scanInstalled(ctx context.Context, env *Env) (*installedIndex, error)`
  - `func (ix *installedIndex) owns(id string) bool`
  - `func (ix *installedIndex) ownsGroup(id string) bool`
  - `func readBundleID(ctx context.Context, env *Env, appPath string) (string, error)`
- `scanInstalled` 返回的小写集合：`ids` 存完整 bundle id，`vendor` 存每个 id 的前两段（`com.vendor`）。`owns` 判断相等或互为父子（`strings.HasPrefix(a, b+".")` / 反向）；`ownsGroup` 在 `owns` 之外还检查 `vendor[candidate first two segments]`。

- [ ] **Step 1: 在 `env.go` 的 `Env` 里加 `AppRoots []string`，`DefaultEnv` 填** `/Applications`、`~/Applications`、`/System/Applications`、`/System/Library/CoreServices`、`/Library/Input Methods`、`~/Library/Input Methods`。
- [ ] **Step 2: 写失败测试**（`residue_test.go`）：
  - `TestScanInstalledApps`：临时 `Applications` 根下放普通 `Foo.app`、下一层 `Utilities/Bar.app`、软链 `Link.app -> ../../Caskroom/Baz.app`；各写 XML `Contents/Info.plist`（`CFBundleIdentifier` 分别为 `com.example.foo`、`com.example.bar`、`com.example.baz`）。断言 `scanInstalled` 找到三个小写 id，`owns("com.example.foo")`、`owns("com.example.foo.helper")`、`owns("com.example")` 为真，`owns("com.other.app")` 为假，`ownsGroup("com.example.shared")` 为真而 `ownsGroup("com.other.shared")` 为假。
  - `TestScanInstalledErrors`：根目录存在但没有 `.app` → 返回 error；根目录不存在（只有一个不存在的 `AppRoots`）→ 也返回 error；单个 `.app` 的 Info.plist 坏掉只跳过它自己，不影响其他 app。
  - `newFakeEnv` 的 `Run` 默认给 `plutil` 调真实 `runCommand`（只读临时文件）；`fakeEnv` 设置 `AppRoots` 指向临时 `Applications` 目录。
- [ ] **Step 3: 跑测试确认失败** `go test ./internal/core/clean -run 'TestScanInstalled'`：编译失败或找不到 `scanInstalled`。
- [ ] **Step 4: 实现** `residue.go`：
  - `readBundleID`：调 `env.Run(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", filepath.Join(appPath, "Contents", "Info.plist"))`，解析 `CFBundleIdentifier`。
  - `scanInstalled`：遍历 `env.AppRoots`，用 `filepath.WalkDir` 找 `.app`（深度 3，跳过 `.` 开头目录和嵌套在已找到 `.app` 里的目录；`.app` 是目录或符号链接都算，软链用 `os.Stat` 跟随读 Info.plist），忽略不存在的根目录（`os.IsNotExist`），其他根目录读取错误直接返回 error；合计 0 个 app 返回 error。每个 Info.plist 读取失败的 app 跳过；成功的小写 id 放进 `ids` 和前两段 `vendor`。
- [ ] **Step 5: 跑测试确认通过** `go test ./internal/core/clean -run 'TestScanInstalled'`。
- [ ] **Step 6: Commit** `git add internal/core/clean/env.go internal/core/clean/residue.go internal/core/clean/residue_test.go && git commit -m "feat(clean): 已安装 app 索引与 AppRoots"`

### Task 2: 卸载残留规则、类目与扫描

**Files:**
- Modify: `internal/core/clean/residue.go`、`internal/core/clean/rules.go`（`CatResidue` 常量 + `Categories()` 末尾注册）
- Test: `internal/core/clean/residue_test.go`、`internal/core/clean/clean_test.go`（类别数 9 → 10、进度数 9 → 10）

**Interfaces:**
- Consumes: Task 1 的 `scanInstalled` / `installedIndex` / `readBundleID`
- Produces:
  - `const CatResidue = "residue"`
  - `func residueRules() []Rule`（`inCategory(CatResidue, ...)`，含 `ID: "residue.bundles"`、`Title: i18n.T("卸载残留")`、`Target: Whole`、`Disposal: ToTrash`、`Default: false`、`Custom: residueCandidates`）
  - `func residueCandidates(ctx context.Context, env *Env) ([]Candidate, error)`

- [ ] **Step 1: 写失败测试** `TestResidueScan`：在临时家目录造以下条目并写非空文件：
  - 应列出且 `Group` 为还原 id：`Library/Application Support/com.gone.app/data`、`Library/Containers/com.gone.cont/Data/x`、`Library/Preferences/com.gone.pref.plist`、`Library/Preferences/ByHost/com.gone.host.12345678-1234-1234-1234-123456789ABC.plist`、`Library/Group Containers/group.com.gone.shared/x`、`Library/Saved Application State/com.gone.state.savedState/x`、`Library/HTTPStorages/com.gone.http/x`、`Library/WebKit/com.gone.webkit/x`、`Library/Cookies/com.gone.cookie.binarycookies`、`Library/LaunchAgents/com.gone.agent.plist`、`Library/Application Scripts/com.gone.script/x`、`.config/com.gone.config/x`、`.cache/com.gone.cache/x`、`.local/share/com.gone.share/x`。
  - 不列出：已安装 app 的 `com.installed.app`、它的子 id `com.installed.app.helper`、运行中 `f.procs.BundleIDs["com.running.app"]` 的数据、`com.apple.*`、保护/白名单项、名字非 bundle-like（`Library/Application Support/Foo`、`Library/Preferences/plain.plist`）、以 `.` 开头的 `Library/Application Support/.com.hidden.app`、符号链接 `Library/Application Support/com.link.app`、`Library/Caches/com.gone.app`、`Library/Logs/com.gone.app`、`Application Support/com.gone.electron`（顶层放 `Cache` 目录）、`Containers/com.gone.stub`（只有 `.com.apple.containermanagerd.metadata.plist`）、`Group Containers/group.com.installed.shared`（已装 `com.installed.app` 的厂商族）。
  - 读不出 bundle id 的运行中 app：`f.procs.Uncertain = []string{"/Applications/Ghost App.app"}`，`Library/Preferences/com.ghost.app.plist` 不列出。
  - 所有列出的项：`Category == residue`、`RuleID == "residue.bundles"`、`Default == false`、`Disposal == ToTrash`、`Target == Whole`、`Size > 0`。
- [ ] **Step 2: 写失败测试** `TestResidueFailClosed`：`f.procErr = errors.New("ps failed")` 时 residue 类别 `Items` 为空且 `Note != ""`；`AppRoots` 指向存在但没有 `.app` 的目录时同样为空且有 `Note`。
- [ ] **Step 3: 更新既有断言**：`clean_test.go` 里 `len(res.Categories) != 10`、`TestScanProgressAndLastClean` 里 `len(started) != 10 || len(done) != 10`。
- [ ] **Step 4: 跑测试确认失败** `go test ./internal/core/clean -run 'TestResidue|TestScanFindsMVPCategories|TestScanProgressAndLastClean'`。
- [ ] **Step 5: 实现**：
  - `rules.go` 加常量与 `Categories()` 末尾条目 `{ID: CatResidue, Title: i18n.T("卸载残留"), Rules: residueRules()}`。
  - `residueRules()` 的规则 `Note: i18n.T("对应 app 已不在安装列表里，也可能是命令行工具或系统组件的数据；确认不再需要再清理，会移到废纸篓。")`。
  - `residueCandidates`：
    1. `env.Processes(ctx)` 失败直接返回 error；`scanInstalled` 出错也返回 error。
    2. 把 `ProcSnapshot.BundleIDs` 的 key（小写）加入已安装索引；用 `ProcSnapshot.Uncertain` 每个路径的文件名去 `.app`、去空格、取首词（长度 ≥ 3）做 token 列表。
    3. 扫描设计文档表格里的根目录（不含 `Library/Caches`、`Library/Logs`），顶层 `os.ReadDir`；按目录还原候选 id（小写比较），要求原名字不以 `.` 开头且 `bundleLike.MatchString` 通过（ByHost 末尾 UUID 段用 `^[0-9A-Fa-f-]{8,}$` 识别后去掉；Group Containers 去掉 `group.` 和 `^[A-Z0-9]{10}\.`）。
    4. 跳过所有 `Lstat` 是符号链接 / 非常规文件或目录的项；`Containers` 用 `containerStub`（从 `apps/files.go` 复制同逻辑的本地函数，勿从 `apps` 导入）跳过空壳；`Application Support/<id>` 顶层存在 `electronLeaves` 任一目录时跳过整个目录。
    5. 排除：`ix.owns(id)`（Group Containers 用 `ix.ownsGroup(id)`）、`protectedName(name)`（对还原后的 bundle id 和原文件名都查）、`protectedPath(path, env.Home)`、`whitelisted(path, env)`、`validatePath(path, env, true) != nil`、候选 id 含 uncertain token（小写包含判断）。
    6. 输出 `Candidate{Path: abs, Target: Whole, Group: id}`，`Title` 留空由规则标题补齐；`Default` 由规则 `false` 给出。
- [ ] **Step 6: 跑测试确认通过** `go test ./internal/core/clean/...`。
- [ ] **Step 7: Commit** `git add internal/core/clean && git commit -m "feat(clean): 新增卸载残留类目与扫描规则"`

### Task 3: 清理执行与删前复核测试

**Files:**
- Test: `internal/core/clean/residue_test.go`
- Modify: `internal/core/clean/residue.go`（仅当测试暴露问题）

**Interfaces:**
- Consumes: Task 2 的 `residue.bundles` 项与 `Run`
- Produces: 无新导出符号

- [ ] **Step 1: 写测试** `TestResidueRunMovesToTrash`：用 `TestMoveToTrash` 同样的方式扫描出一个 `Library/Preferences/com.gone.pref.plist` 残留项，`Run(ctx, env, []Item{it}, RunOptions{})` 后 `Status == StatusDone`，原路径不在，文件在废纸篓里（或 `Freed == 0`、日志写「已移到废纸篓」）。
- [ ] **Step 2: 写测试** `TestResidueReinstalledBeforeRunSkipped`：先扫描得到残留项；然后在 `AppRoots[0]` 下创建 `Returned.app/Contents/Info.plist`（`com.gone.pref`）再 `Run`；断言 `Status == StatusSkipped`、原文件仍在。
- [ ] **Step 3: 跑测试** `go test ./internal/core/clean -run 'TestResidueRun|TestResidueReinstalled'`；若失败按原因修正 `residueCandidates`（例如路径校验或排除顺序），不改变 Task 2 的规则语义。
- [ ] **Step 4: Commit** `git add internal/core/clean && git commit -m "test(clean): 卸载残留清理与重装跳过"`

### Task 4: 界面、翻译与 README

**Files:**
- Modify: `internal/features/clean/results.go`（`catIcons`、`catNotes` 增加 `core.CatResidue`）
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Modify: `README.md`、`README.zh-CN.md`
- Test: `internal/features/clean/module_test.go`

**Interfaces:**
- Consumes: `core.CatResidue`、规则/说明文案

- [ ] **Step 1: 写测试** `TestResidueCategoryRegistered`（`module_test.go`）：`core.Categories()` 含 `ID == core.CatResidue`、标题 `卸载残留`；`catIcons[core.CatResidue] != nil`、`catNotes[core.CatResidue] != ""`；用一个 `Default: false` 的 residue 项构造结果页，断言文本树含 `需确认` 和分组名。
- [ ] **Step 2: 跑测试确认失败**。
- [ ] **Step 3: 实现**：
  - `results.go`：新增一个线条图标（如 <code>&lt;path d="M5 7h14l-1 13H6L5 7Z"/&gt;&lt;path d="M9 7V4h6v3"/&gt;</code> 风格）和说明 `i18n.T("已卸载 app 留下的数据，默认不勾，确认后再清理")`。
  - `en.go` / `ko.go` 为所有新增字面量补译文：`卸载残留`、`对应 app 已不在安装列表里，也可能是命令行工具或系统组件的数据；确认不再需要再清理，会移到废纸篓。`、`已卸载 app 留下的数据，默认不勾，确认后再清理`。
  - README 两处：`9 类` → `10 类`（英文 `9 categories` → `10 categories`），列表加「卸载残留 / uninstall leftovers」。
- [ ] **Step 4: 跑全量相关测试** `go test ./internal/core/clean/... ./internal/features/clean/... ./internal/i18n/...`。
- [ ] **Step 5: 跑 `go test ./...`（至少编译通过）**，确认没影响别的包。
- [ ] **Step 6: Commit** `git add internal/features/clean internal/i18n README.md README.zh-CN.md && git commit -m "feat(clean): 卸载残留类目界面与文案"`
