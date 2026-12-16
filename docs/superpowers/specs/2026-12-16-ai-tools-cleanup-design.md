# AI 工具清理与维护（独立页面）设计

日期：2026-12-16
状态：初稿（待确认）

## 意图

清理页现在只有一个「AI 工具」类目（`internal/core/clean/rules.go` 的 `aiRules`），只扫 AI app 的缓存、一律永久删除；AI 工具留下的旧版本、临时文件、对话历史和 Worktree 都没有入口能看到和清理。本机实际占用很大：`~/.local/share/claude/versions` 里两个旧版本约 730 MB，`~/.claude/projects` 约 2.8 GB，`~/.codex/sessions` + `archived_sessions` 约 1.3 GB，`~/.cache/magpie` 约 766 MB，`~/.codex/.tmp` 约 112 MB。

参照 Mole app 的「AI 工具清理与维护」页，在 Vole 里做一个独立的整页功能，入口放在「清理」tab 下，扫描并清理 AI 工具的：旧版本、缓存和临时文件、对话历史（支持快速勾选 30 / 60 / 90 天前的会话）、Worktree。

## 目标

- 清理 tab 下有入口进入独立的「AI 工具清理与维护」整页；关闭后回到进入前的页面。
- 一页展示四类内容：旧版本、缓存和临时文件、对话历史（带 30 / 60 / 90 天快捷勾选）、Worktree。
- 复用现有的扫描 / 勾选 / 确认 / 删除 / 日志 / 删前复核流程：扫描只读，用户确认后才删，删前重新校验路径、身份、进程和规则。
- 运行中的 app 的缓存显示「使用中」不可选；正在使用的会话不列出；有未提交改动的 Worktree 不列出为可选；判断不了的不删。
- 通用清理的「AI 工具」类目、`vole-cli clean` 行为和现有 10 个类目都不变（AI 页面独立扫描）。

## 非目标

- 不改通用清理的类目和命令行参数；`vole-cli clean` 看不到 AI 页面的旧版本、对话历史、Worktree。
- 不解析、不展示会话内容；不碰 Claude Code 的 `memory/`、项目配置、登录态、`~/.claude/history.jsonl`、`~/.codex/history.jsonl`、`~/.claude/file-history`、`~/.claude/plans`、`~/.claude/sessions` 等非会话文件。
- 不删除 git 分支；不做 `git worktree prune` 批量清元数据。
- 不提供页面内退出 app 的按钮（沿用 Vole 现有的「关闭 X 后可再清理」提示）。
- 不扫描家目录之外的路径；不清理非 AI 工具创建的 Worktree。
- 不修改 `third_party/mole/`。

## 约束与分支兼容

- 当前分支 `publish` 没有 V1.77 的规则改动；`master` 上已经落地 Mole V1.77（`ai.cursor.agent` 列出 Claude Code 旧版本，保留在用版本 + 一个最新旧版本）并把 `~/.claude/projects`、`~/.codex/sessions`、`~/.codex/archived_sessions`、`~/.claude/history.jsonl` 等加入 `protectedPath`（`aiToolDataDirs`）。本设计按 `publish` 分支实现，同时提前兼容合并后的 `master`：
  - `protectedPath` 对 AI 页面要清理的路径加**精确例外**（只放行下列路径，其余 Claude / Codex 数据照常受保护）：`~/.claude/projects/<项目>/<会话 id>.jsonl` 及同名目录 `<项目>/<会话 id>/`（会话 id 为 UUID 形状且旁边有对应 `.jsonl`；`memory/` 等不在此列）、`~/.codex/sessions/**/rollout-*.jsonl` / `*.jsonl.zst`、`~/.codex/archived_sessions/rollout-*.json(l|.zst)`、`~/Library/Application Support/Codex/{component_crx_cache,WasmTtsEngine,GraphiteDawnCache}` 及其子项。
  - 合并 `master` 后，旧版本在通用清理的 `ai.cursor.agent`（保留一个最新旧版本）和 AI 页面（列出全部非在用版本）都会出现；届时可以把 Claude Code 旧版本从 `ai.cursor.agent` 拿掉、只留 AI 页面，或让两处共用同一套判定。本设计不阻塞在这一点上，先按下面的规则实现。
- 路径必须在家目录下；过 `validatePath`；保护名单 / 白名单 / 白名单小写比较等规则沿用。
- 新增文案走 `internal/i18n`，补英文、韩文（`TestTablesCoverSource` 会检查）。
- 测试不碰本机真实目录，用 `newFakeEnv` + 临时目录；Worktree 测试用临时 git 仓库。
- 交互状态只在主线程读写（沿用 clean 模块）。

## 反目标

- 没经过用户确认就删任何东西。
- 为了腾空间误删：正在写入的会话、运行中 app 的缓存、有未提交改动的 Worktree、受保护 / 白名单路径。
- 把判断不了的项默认勾选。

## 入口位置

参照 Mole：入口在「清理」tab 内，不新增顶部 tab。

- **清理首屏**（`homeView`）：白色「扫描」按钮下方加一个次要入口卡片：图标 +「AI 工具清理与维护」+ 说明「旧版本、缓存、临时文件、对话历史与 Worktree」+ 右箭头。点击直接进入 AI 页面并开始 AI 专用扫描。
- **清理结果页**（`resultsView`）：AI 工具类目卡片的标题行右侧加一个文字链接「清理与维护 ›」，打开同一个 AI 页面；关闭后回到清理结果页。
- AI 页面右上角 ✕ 关闭，回到进入前的页面（首屏或结果页）。

## 页面结构

整页铺满（同现有结果页，隐藏顶部 tab 条），顶部页头、中间滚动内容、底部固定操作栏。

```
AI 工具清理与维护                                                    ✕
可清理 829.3 MB · 旧版本、缓存和临时文件、对话历史与 Worktree
关闭 ChatGPT 后可再清理 156.4 MB · 5 项

缓存与旧版本                                              1.07 GB
缓存可重新生成，旧版本已不再使用

┌────────────────────────────────────────────────────────────────────┐
│ [☑] 旧版本  已选 2/2                                    730.1 MB ⌃ │
│      Claude Code 的旧版本，当前使用的是 2.1.347                      │
│  ────────────────────────────────────────────────────────────────  │
│  [☑] Claude Code 旧版本 2.1.337                                    │
│      ~/.local/share/claude/versions/2.1.337    412.4 MB      [📁]  │
│  [☑] Claude Code 旧版本 2.1.345                                    │
│      ~/.local/share/claude/versions/2.1.345    317.7 MB      [📁]  │
└────────────────────────────────────────────────────────────────────┘

┌────────────────────────────────────────────────────────────────────┐
│ [☑] 缓存和临时文件  已选 2/12                           338.1 MB ⌃ │
│      Codex、Claude 和 Magpie 的缓存，需要时自动重建                  │
│  ────────────────────────────────────────────────────────────────  │
│  [☑] Codex Temp                共 4 项，位于 ~/.codex/.tmp  97.6 MB │
│  [☑] Claude Code 缓存          ~/.claude/cache               1.6 MB │
│  [🔒] Magpie Cache 使用中      共 3 项，位于 ~             140.0 MB │
│  [🔒] Codex 组件缓存 使用中     ~/Library/Application Support/Codex/component_crx_cache  57 MB │
│  [🔒] Codex TTS Engine 使用中  ~/Library/Application Support/Codex/WasmTtsEngine  23 MB │
│  ...                                                                │
└────────────────────────────────────────────────────────────────────┘

对话历史                                                    2.97 GB
旧会话移到废纸篓，需要时可以找回            [30 天前] [60 天前] [90 天前]

┌────────────────────────────────────────────────────────────────────┐
│ [ ] Claude Code · ~/Project/tools/vole  已选 0/18         163 MB ⌄ │
│ [ ] Claude Code · ~/Project/editor/Aline 已选 0/42        1.6 GB ⌄ │
│ [ ] Codex · 2026-11  已选 0/320                           312 MB ⌄ │
└────────────────────────────────────────────────────────────────────┘

Worktree                                                     12 MB
AI 工具创建的 Git worktree；只移除干净的工作树，分支保留

┌────────────────────────────────────────────────────────────────────┐
│ [ ] vole  已选 0/2                                             ⌄ │
│     [ ] fix-login  ~/Project/tools/vole/.claude/worktrees/fix-login  12 MB │
│     [ ] 有未提交的改动  ~/Project/tools/vole/.worktrees/wip  —      │
└────────────────────────────────────────────────────────────────────┘

已选 7 项 · 全选 / 清空 / 推荐                     [清理 · 829.3 MB]
```

说明：

- 页头副标题显示「可清理 X · 本次扫到的类别名」；有被运行中 app 挡住的项时沿用现有 `skippedSummary` 的句式「关闭 ChatGPT 后可再清理 156.4 MB · 5 项」。
- 空类别（比如没有旧版本、没有 Worktree）整段不显示；全空时显示「没有发现可以清理的内容」。
- 底部主按钮文字按选中项的删除方式变化：全部是移到废纸篓时显示「移到废纸篓 · X」；包含永久删除或 Worktree 时显示「清理 · X」。`全选 / 清空 / 推荐` 沿用现有行为，推荐 = 各规则的默认勾选。
- 确认框按删除方式分类汇总：永久删除的缓存和临时文件、移到废纸篓的旧版本和对话历史、用 `git worktree remove` 移除的 Worktree，以及「正在使用的会被跳过」提示。
- 清理中 / 完成页复用现有 `cleaningView` / `doneView`；完成后回到清理首屏。

## 各分区的规则

### 1. 旧版本

| 规则 | 扫描位置 | 做法 | 默认勾选 |
|---|---|---|---|
| `ai.claude.versions`（Claude Code 旧版本） | `~/.local/share/claude/versions/*` | 每个旧版本文件一项，`Target: Whole`，移到废纸篓 | 是 |

- **当前版本判定**：`~/.local/bin/claude` 是 symlink，指向 `~/.local/share/claude/versions/<ver>`，指向的版本保留；另外正在运行的进程可执行文件路径里含 `/claude/versions/<ver>` 的版本也保留（`ProcSnapshot.Paths`）。
- symlink 不存在或没指向 versions 目录时，保留版本号最大的一个（按点分数字比较，比不出来按 mtime 最新的）；任何情况下都不会把 versions 目录清空。
- 只认普通文件，跳过 symlink 和目录；版本目录读不了就不列。
- 项标题「Claude Code 旧版本 2.1.337」，副标题是完整路径；分组说明「Claude Code 的旧版本，当前使用的是 2.1.347」。

### 2. 缓存和临时文件

新规则（都默认勾选、永久删除；除 `ai.codex.tmp` 删 `.tmp` 下各临时目录本身外，其余删目录里的内容并保留目录）：

| 规则 | 标题 | 扫描位置 | 守卫 / 排除 |
|---|---|---|---|
| `ai.claude.cache` | Claude Code 缓存 | `~/.claude/cache`（本机内容只有 `changelog.md`、`my-closed-issues.json`，可重新生成） | 无守卫（Claude Code 常驻运行，与截图一致不标「使用中」） |
| `ai.codex.tmp` | Codex Temp | `~/.codex/.tmp/*` | 排除 `*.lock` 和 `plugins.sha`；不按进程挡 |
| `ai.codex.components` | Codex 组件缓存 | `~/Library/Application Support/Codex/component_crx_cache` | `Guard` 同 `ai.codex`（Codex / ChatGPT 进程在运行就挡住） |
| `ai.codex.tts` | Codex TTS Engine | `~/Library/Application Support/Codex/WasmTtsEngine` | 同上 |
| `ai.codex.graphite` | Codex Graphite Dawn Cache | `~/Library/Application Support/Codex/GraphiteDawnCache` | 同上 |
| `ai.magpie.cache` | Magpie Cache | `~/.cache/magpie`、`~/Library/Caches/magpie`、`~/Library/Caches/com.yetone.magpie` | `BundleGuard`（magpie 在运行就挡住） |

- 现有的 `aiRules()` 缓存规则全部复用进本分区（Codex 网页缓存、Codex 过期更新包、ChatGPT 缓存、Claude 缓存、Claude 日志、Claude Code 缓存（claude-cli-nodejs）、Grok Bot 缓存、Cursor 编译缓存、OpenCode 缓存、AI app 缓存等），规则和守卫不变；它们的项也归到「缓存和临时文件」分组里。
- **保护名单例外**：`protectedPath` 现在保护整个 `~/Library/Application Support/Codex`。给三个叶子缓存目录 `component_crx_cache`、`WasmTtsEngine`、`GraphiteDawnCache` 加精确路径例外（只放行这三个目录本身及其子项），Codex 的其他数据（`Default`、登录态等）仍然受保护。
- **分组行展示**：本分区按规则聚合成一行（一个规则 = 一行）：标题用规则标题；只有 1 个路径时副标题显示路径，多个路径时显示「共 N 项，位于 <共同上级目录>」；大小是这一行全部项之和；文件夹按钮打开共同上级目录。勾选这一行等于勾选该规则下所有可选项；只要有被挡住的项，整行显示「使用中」等原因标签并不可勾选（保守）。
- 规则项（`Item.Group`）在本分区不再按 app 拆小组，统一归在「缓存和临时文件」这一组里。

### 3. 对话历史

新规则（默认不勾，移到废纸篓，项说明「移到废纸篓后可以从废纸篓找回」）：

| 规则 | 扫描位置 | 分组 |
|---|---|---|
| `ai.history.claude`（Claude Code 对话历史） | `~/.claude/projects/<项目目录>/*.jsonl`，以及同名会话目录 `<项目目录>/<会话 id>/`（子代理、工具结果） | 按项目分组：`Claude Code · <项目路径>` |
| `ai.history.codex`（Codex 对话历史） | `~/.codex/sessions/**/rollout-*.jsonl`、`*.jsonl.zst`；`~/.codex/archived_sessions/*.jsonl`、`*.jsonl.zst` | 按月份分组：`Codex · 2026-11` |

- **Claude Code 一个会话 = 一项**：`Path` 是 `<会话 id>.jsonl`，若旁边存在同名目录 `<会话 id>/` 则作为 `Extra` 一起处理（移到废纸篓时两个都移）；大小为两者之和；`ModTime` 取两者 mtime 的较大值。`memory/`、项目目录里其他非会话文件不碰。
- **Codex 一个会话文件 = 一项**：`sessions` 下现在同时有未压缩的 `.jsonl` 和压缩的 `.jsonl.zst`，两种都扫；`archived_sessions` 同样两种都扫。`ModTime` 取文件 mtime。
- **活跃会话不列出**：
  - Claude Code：读 `~/.claude/sessions/*.json` 里的 `sessionId` 和 `pid`，`pid` 仍存活时跳过该会话。
  - Codex：会话 id 在 `~/.codex/thread-writer-locks/<会话 id>.lock` 有锁文件且当前被 flock 持有时跳过（非阻塞 `flock` 试锁判断）。
- **标题与分组**：
  - Claude Code 项目名：从项目目录里任一会话文件开头找 `"cwd":"..."`，找不到就用目录名；项标题用会话时间（mtime 本地时间，如「12月15日 18:45」）。
  - Codex 会话 id 从文件名解析；标题优先用 `~/.codex/session_index.jsonl` 里的 `thread_name`，没有就用文件名里的日期时间；月份按文件名里的时间（没有就用 mtime）。
- **快捷勾选**：对话历史分区标题右侧有三个按钮「30 天前」「60 天前」「90 天前」。点击某个按钮：把对话历史分区里所有可选、且 `env.Now() - ModTime > N×24h` 的项勾上，该分区里其余项取消勾选；不影响其他分区的勾选。当前生效的按钮高亮；再点一次同一个按钮清空对话历史的勾选。手动勾选单项不改变其他分区。
- 只扫会话文件；`history.jsonl`、`memory/`、`file-history/`、`plans/`、`sessions/*.json`、`shell-snapshots` 等都不算对话历史，不碰。

### 4. Worktree

| 规则 | 扫描位置 | 做法 | 默认勾选 |
|---|---|---|---|
| `ai.worktrees`（Worktree） | 项目仓库里的 `<repo>/.claude/worktrees/*`、`<repo>/.worktrees/*`；`~/.codex/worktrees/**` | 每个 Worktree 一项，用 `git -C <repo> worktree remove <path>` 移除 | 否（需确认） |

- **发现方式**：
  - `Env` 新增 `ProjectRoots []string`，默认填存在的常见项目目录（`~/Project`、`~/Projects`、`~/Developer`、`~/code`、`~/src`、`~/work`）；测试里指向临时目录。
  - 在项目根目录下最多向下 4 层找 git 仓库（有 `.git` 目录的目录；跳过隐藏目录和 `node_modules`），读 `<repo>/.git/worktrees/*/gitdir` 得到各链接 Worktree 的路径。
  - 直接扫 `~/.codex/worktrees`（最多 2 层）里带 `.git` 文件的目录；从 `.git` 文件里的 `gitdir: <repo>/.git/worktrees/<id>` 反推仓库路径。
  - 只保留位于 AI 工具 Worktree 位置的路径：`<repo>/.claude/worktrees/`、`<repo>/.worktrees/`、`~/.codex/worktrees/`。主工作树不列；路径不存在、是 symlink 或过不了 `validatePath` 的不列。
  - 不扫 `~/WorkBuddy/Worktrees`：本机 `~/WorkBuddy` 是符号链接（指向 `~/.workbuddy/workspaces`），`fsops.CheckPath` 拒绝上级目录是 symlink 的路径，而且现在也没有 `Worktrees/` 子目录。
- **每项信息**：路径、仓库名（分组用，如 `vole`）、分支名（读 gitdir 的 `HEAD`，detached 时用短 hash 或目录名）、大小（目录磁盘占用）。
- **可选条件**（扫描时判断，写进项的 `Blocked`）：
  - 有未提交改动（`git -C <path> status --porcelain --untracked-files=normal` 非空）→ 挡住，原因「有未提交的改动」。
  - 被 git 锁定（gitdir 下存在 `locked` 文件）→ 挡住，原因「被 git 锁定」。
  - 干净且未锁定的才可选；默认不勾、标「需确认」。
- **删除**：项的 `Command` 是 `[git, "-C", repo, "worktree", "remove", path]`；`PreDelete` 再查一次：有程序开着里面的文件（复用 `noOpenFiles` 的 lsof 检查）就跳过。删前复核沿用 `Run`：重新发现候选、路径校验、身份比对、命令一致；如果扫描后变 dirty，重新算出的候选会带 `Blocked`，于是跳过。只移除工作树，分支保留。
- 机器上找不到 git 时整条规则不列，并在类别说明里注明。

## 后端设计

### 数据模型扩展

- `Candidate` / `Item` 新增：
  - `Extra []string`：和主路径一起处理的附加路径（如 Claude 会话的同名目录）。扫描时逐项校验路径和身份，大小、身份一起记；`Run` 里每个附加路径都重新校验路径、比对身份，再随主路径一起移入废纸篓 / 删除，任一路径校验不过就整项跳过。
  - `ModTime time.Time`：主路径（及 `Extra`）的较新修改时间，给快捷勾选和界面显示用。
- `Rule` 不变；新规则集中放在 `internal/core/clean/ai_tools.go` 的 `aiToolRules()` 里，返回「现有 `aiRules()` + 新规则」；不加入 `Categories()`，所以通用扫描和 CLI 不受影响。`ruleByID` 同时查 `Categories()` 和 `aiToolRules()`，保证 `Run` 能找到新规则并复核。
- 新增 `ScanAITools(ctx, env, opts) (*ScanResult, error)`：只扫描 `aiToolRules()` 组成的一个类别（`Category: CatAI`），沿用 `scanCategory` 的并发、大小统计、超时和进程快照逻辑；界面按 `RuleID` 把项归到三个分区 / 分组里。
- `protectedPath`：加精确例外路径——三个 Codex Application Support 缓存叶子目录（`component_crx_cache`、`WasmTtsEngine`、`GraphiteDawnCache`），以及合并 `master` 后需要的 Claude / Codex 会话文件路径（见「约束与分支兼容」）。例外只覆盖这些具体路径，其余 Claude / Codex 数据仍然受保护。

### 删除方式汇总

| 分区 | 删除方式 |
|---|---|
| 旧版本 | 移到废纸篓（`ToTrash`） |
| 缓存和临时文件 | 永久删除（`Permanent`，沿用现有 AI 缓存规则口径） |
| 对话历史 | 移到废纸篓（`ToTrash`） |
| Worktree | `git worktree remove`（`Command`，只移除干净的工作树，分支保留） |

## 界面与代码落点

- `internal/features/clean/ai.go`（新）：AI 页面状态（扫描、选择、展开、快捷勾选、确认）、页头、三个分区的渲染、底部栏、确认框。
- `internal/features/clean/module.go` / `view.go`：`Backend` 接口加 `ScanAITools`；`Module` 加 AI 页面阶段（扫描中 / 结果）和进入前页面记录；`FullPage()` 包含 AI 阶段；关闭 / 完成后的返回逻辑。
- `internal/features/clean/results.go`：清理首屏加入口卡片；结果页 AI 工具类目卡片加「清理与维护 ›」链接。
- `internal/core/clean/`：`ai_tools.go`（新，规则和 Custom 函数）、`rule.go` / `scan.go` / `remove.go`（`Extra`、`ModTime`）、`protect.go`（例外）、`env.go`（`ProjectRoots`）。
- `internal/i18n/en.go`、`ko.go`：新文案补齐（`TestTablesCoverSource` 会检查）。
- `README.md` / `README.zh-CN.md`：功能列表补一句 AI 工具清理与维护（可选）。

## 测试

后端（`newFakeEnv` + 临时目录，不碰本机真实目录）：

- 旧版本：保留 symlink 指向的版本和运行中进程用到的版本，其余列出；symlink 缺失时保留最高版本；空目录 / 不存在不报错；项是 `ToTrash`、`Default`。
- 缓存和临时文件：新规则路径能扫到；`.tmp` 里的 `*.lock`、`plugins.sha` 不列；Codex 三个 Application Support 缓存能过保护名单例外，Codex 其他受保护路径仍挡住；Codex / Magpie 运行中时对应项被 `Guard` / `BundleGuard` 挡住。
- 对话历史：Claude 会话的 jsonl 和同名目录作为一项、大小为两者之和、一起移到废纸篓；`memory/` 和项目里其他文件保留；活跃会话跳过；项目分组和标题；Codex 两种后缀、`sessions` 和 `archived_sessions` 都能扫到；被锁的 Codex 会话跳过；月份分组；`session_index.jsonl` 标题。
- 快捷勾选：30 / 60 / 90 天边界（刚好等于 cutoff、刚超过 cutoff）；只改对话历史的勾选；再点一次清空。
- Worktree：用临时 git 仓库创建干净 Worktree，能扫到并 `git worktree remove` 移除、分支还在；dirty / locked 的被挡住；主工作树不列；不在 AI Worktree 位置的不列；扫描后变 dirty 的清理时跳过；路径是 symlink 的不列。
- 删前复核：`Extra` 路径被替换 / 消失时整项跳过；缓存被占用时跳过。

界面（`module_test.go` 风格，假 Backend）：

- 清理首屏出现「AI 工具清理与维护」入口并能进入；结果页 AI 工具类目有「清理与维护 ›」链接并能返回。
- AI 页展示三个分区、旧版本默认勾选、对话历史和 Worktree 默认不勾；快捷勾选按钮选中对应会话；确认框按删除方式汇总；清理完成后回到清理首屏。
- i18n 测试覆盖所有新文案。

## 做法比较

- **独立页面（采用，用户选定）**：入口在清理 tab 下，独立扫描与布局，适合按类型分组的展示和 30 / 60 / 90 天快捷勾选，也不拖慢通用扫描。
- **并入现有「AI 工具」类目**：改动小，但类目卡片装不下三段式分组和快捷勾选，还会让通用扫描变慢、结果页列表爆炸。未采用。
- **新顶部 tab**：用户要求放在清理 tab 下。未采用。

## 已做的决定（可改）

- 删除方式沿用 Vole 口径：缓存和临时文件永久删除；旧版本、对话历史移到废纸篓；Worktree 用 `git worktree remove`（只移除干净的，分支保留）。
- 旧版本默认勾选（与截图一致）；对话历史、Worktree 默认不勾、标「需确认」。
- 快捷勾选只作用于对话历史分区，按 mtime 判断。
- 会话标题不解析内容：Claude Code 用时间，Codex 优先用 `session_index.jsonl` 的 thread_name。
- 不提供页面内退出 app 的按钮，沿用现有「关闭 X 后可再清理」提示。
- 通用清理的「AI 工具」类目和 CLI 保持不变。
