# AI 工具清理与维护：对话历史按 agent 分组、支持更多 agent（设计）

日期：2026-12-16
状态：已确认（用户确认了下面列出的选项）
前序设计：`2026-12-16-ai-tools-cleanup-design.md`（仍然有效；本文件只写这次的变更）

## 意图

「AI 工具清理与维护」页上线后，用户反馈四点：

1. 对话历史分组现在会自动展开第一组，希望默认全部不展开。
2. 对话历史要按 agent 分组（如 Claude、Codex、OpenCode），并支持更多常用 agent。
3. 快捷勾选加「15 天前」。
4. 勾选（或点快捷勾选）之后，分组行和分区标题也要显示选中的大小（要清理的大小）。

用户已经确认的决定：

- **OpenCode 对话历史选方案 C**：直接删数据库记录并压缩数据库（`VACUUM`），不进废纸篓、删除后无法恢复。
- **其他常见 agent 即使本机没有数据也要配置规则**（能确认存储格式的文件型 agent 直接移到废纸篓；数据库型的按已确认的表结构删记录 + 压缩；格式不确定或需要登出/共享全局状态的不加）。
- **按 agent 分组后组内平铺会话**，不再按项目 / 月份分小层。
- **分组行和分区标题都显示选中项的大小**：分组行如 `已选 3/5 · 60.0 MB`，分区标题如 `60.0 MB / 65.0 MB`。

## 目标

- 对话历史分区按 agent 分组（一级分组就是 agent），组内平铺会话；所有历史分组默认收起。
- 新增 OpenCode 对话历史规则：扫描 `~/.local/share/opencode/opencode.db` 的 `session_v2`，按会话列出，清理时在事务里删记录（FK 级联 + 非 FK 的 session 关联表），然后 `wal_checkpoint(TRUNCATE)` + `VACUUM`。
- 新增一批常见 agent 的对话历史规则（以第二个调研结果为准，见「各 agent 规则」）。
- 对话历史快捷勾选按钮改为 `15 / 30 / 60 / 90 天前`。
- 每个分区标题在有选中项时显示 `<选中大小> / <总大小>`；每个分组行在有选中项时显示 `已选 x/y · <选中大小>`。
- 确认框把「永久删除的数据库对话历史」和「永久删除的可再生缓存」分开写；历史分区说明在包含数据库型会话时改成对应的说法。

## 非目标

- 不改通用清理的 10 个类目、`vole-cli clean` 和 `third_party/mole/`。
- 不解析、不展示会话内容（只读元数据：标题、时间、大小估算；Claude 的项目路径沿用从文件头读 `cwd` 的既有做法）。
- 不引入 Go SQLite 驱动；统一用系统自带的 `/usr/bin/sqlite3`（通过 `Env.LookPath("sqlite3")` 查）。
- 不清理数据库里的共享 blob 表（`blob`、`codemode_repl_blob`、`instruction_blob`）：可能被其他会话共享，判断不了的不删；只删会话自己的行。
- 不改 Worktree、旧版本、缓存和临时文件分区的规则与默认勾选；Worktree 分组仍默认展开（旧版本分组后续按用户反馈改为默认收起，见文末「后续追加」）。
- 不碰本机之外的数据、不处理加密/共享全局状态数据库（Cursor `state.vscdb`、Windsurf、VS Code `agentSessionData` 等）。

## 约束

沿用前序设计的全部安全约束（路径在家目录下、过 `validatePath`、symlink 跳过、判断不了的不删、测试只用 `newFakeEnv` + 临时目录、新增文案走 `i18n.T/Tf` 并同步 `en.go`/`ko.go`、交互状态只在主线程读写）。补充：

- **数据库规则**：
  - 只对明确知道表结构的数据库执行 SQL；数据库不存在就不列；表 / 列不存在或查询失败时返回错误（类别说明里注明），不列出任何项、不删。
  - 数据库文件本身必须是家目录下的普通文件（不是 symlink），并过 `validatePath`。
  - 删除前 `PRAGMA foreign_keys=ON`（必须在事务外设置），在 `BEGIN IMMEDIATE` 事务里先删没有 FK 到 `session_v2` 的 session 关联表（`job`、`automation`、`artifact`、`blob_v2`、`event_sequence`），再删 `session_v2`（其余子表靠 `ON DELETE CASCADE`）；`COMMIT` 后另起一次 sqlite3 调用执行 `PRAGMA wal_checkpoint(TRUNCATE); VACUUM; PRAGMA wal_checkpoint(TRUNCATE);` 压缩数据库（压缩失败不回滚已提交的删除）。
  - sqlite3 命令行统一加 `-cmd ".bail on"` 和 `-cmd ".timeout 5000"`，任何语句失败就退出非 0；删除事务里的语句失败会回滚事务。
  - 会话 id 先按形状校验（`^ses_[A-Za-z0-9]+$`）再拼进 SQL，并做单引号转义。
  - `Guard`：OpenCode 相关进程（`opencode`、`opencode2`、`OpenCode`）在运行时整条规则的使用中项被挡住；`PreDelete` 再用 `lsof -t -- <db 文件>` 看数据库文件有没有被别的进程打开，判断不了也跳过。
  - 释放量 = 删除前数据库文件（`opencode.db` + `opencode.db-wal`）大小 − 删除并压缩后的大小（不小于 0）。
- **文件型 agent**：只把整个会话文件 / 会话目录移到废纸篓；跳过 symlink、非普通文件 / 非目录；目录结构不认识的路径不碰。
- i18n 表里不要留不再使用的键（改成按 agent 分组后 `Claude Code · %s`、`Codex · %s` 会变成未用键，要从 `en.go` / `ko.go` 删掉）。

## 方案比较

- **分组方式**：
  - 用现有 `Item.Group` 存 agent 显示名（采用）：core 产出什么、界面就按什么分组，改动最小。
  - 新增 `Item.Agent` 字段：和 `Group` 重复，还要同步所有构造点。未采用。
  - 界面从 `RuleID` 反推 agent：core 数据和界面各维护一份映射，容易漂移。未采用。
- **OpenCode 清理**：
  - A：先 `opencode session export` 到废纸篓再 `opencode session delete`：依赖 CLI 可用、每个会话起一次 CLI、恢复需要 import。
  - B：只支持文件型 agent：不满足「支持 OpenCode」。
  - C：直接用 sqlite3 删记录 + `VACUUM`（用户选定）：不依赖 opencode CLI，空间确实回收；不可恢复，用确认框文案写明。
- **其他 agent**：按存储格式分文件型（移到废纸篓，安全）和 SQLite 型（删记录 + `VACUUM`）；格式不确定、需要登出或共享全局状态库的不加。
- **选中大小**：分组行显示 `已选 x/y · <size>`、分区标题显示 `<sel> / <total>`（用户确认）；只改底栏不满足要求。

## 后端设计

### 数据模型扩展（`internal/core/clean`）

- `Candidate` 新增：
  - `Key string`：可选的规则内唯一键；空 = 用 `Path`。同一路径下有多项时用（如数据库里的会话，`~/.local/share/opencode/opencode.db#ses_xxx`）。
  - `Size int64`：非 0 时直接用作项大小（数据库会话按记录估算的大小），不再按路径统计、不处理 `Extra`。
  - `ModTime time.Time`：非零时用作项的修改时间（数据库会话的 `time_updated`），否则用文件 mtime。
- `Item` 新增 `Key string`；`Item.ID = r.ID + ":" + (Key 非空 ? Key : env.pretty(Path))`。`measure` 应用 `Candidate.Size` / `Candidate.ModTime` 覆盖（`Size > 0` 时直接 `return item, true, ""`）。
- `Rule` 新增 `Delete func(ctx context.Context, env *Env, it Item) Outcome`：非 nil 时 `runOne` 在删前复核、dry-run 之后调用它（`o.Item = it`），代替按路径删除 / `Command`。
- `runOne` 的候选 map 改用 `candidateKey(c) = Key 非空 ? Key : Path`，匹配时用 `it.Key` / `it.Path`；并比对 `c.Key == it.Key`。如果候选和项的 `ModTime` 都非零且不相等，跳过（原因「扫描后会话有更新」）。
- 新增 `noOpenFile(ctx, env, path) string`：`lsof -t -- <path>` 检查单个文件有没有被进程打开（`+D` 只能用于目录，不能复用 `noOpenFiles`）；有输出 → 「有程序正在使用这些文件」；`lsof` 出错且不是 exit 1 → 「无法确认是否有程序正在使用这些文件」。
- 以上改动都在 `rule.go`、`scan.go`、`remove.go` 里，不影响现有规则的候选（`Key`、`Size`、`ModTime` 为零值）。

### OpenCode 对话历史（`ai.history.opencode`）

本机 OpenCode v2.5.1：`~/.local/share/opencode/opencode.db`（WAL，约 78 MB + 2 MB WAL），85 个会话在 `session_v2`；`time_updated` 是 13 位 Unix 毫秒。

- 规则：`Title: "OpenCode 对话历史"`，`Custom: opencodeHistory`，`Disposal: Permanent`（不设 `Command`，用 `Rule.Delete`），`Guard: []string{"opencode", "opencode2", "OpenCode"}`，`PreDelete: noOpenFile`，`Note: "从数据库删除并压缩数据库，删除后无法恢复"`。
  - `noOpenFile` 对 `it.Path`（数据库文件）跑 `lsof -t -- <path>`：能查到持有数据库连接的进程（连接同时打开 db 文件），不需要扫整个目录；`+D` 只能用于目录，不能复用 `noOpenFiles`。
- 扫描 `opencodeHistory`：
  1. `dbPath = ~/.local/share/opencode/opencode.db`；不存在返回空；不是普通文件 / 是 symlink / `validatePath(dbPath, env, true) != nil` 返回空。
  2. `sqlite3` 用 `env.LookPath("sqlite3")`；找不到返回错误（「没有找到 sqlite3」）。
  3. 查询（`sqlite3 -json -cmd ".bail on" -cmd ".timeout 5000" <db> <SQL>`）：
     - 从 `session_v2` 取 `id, title, time_updated`，过滤 `time_compacting IS NULL`；
     - 同时算 `has_children`：`EXISTS (SELECT 1 FROM session_v2 c WHERE c.parent_id = s.id OR c.fork_session_id = s.id)`；有子会话 / 分支的会话列出来但 `Blocked: "还有子会话"`、`Block: BlockOther`（保守，不删父会话）；
     - `size` 用会话关联表内容字节数之和估算（`length(CAST(x AS BLOB))`，兼容旧版 SQLite）：`session_message.data`、`session_part.data`、`instruction_entry`（key+value）、`instruction_state`（initial+current）、`session_inbox.payload`、`job`（session_id / child_session_id 的 output+error+recovery+title）、`artifact`（title+entry+url+manifest+receipt）、`blob_v2`（metadata+name+bytes）、`event`（aggregate_id 的 data）、`session_v2` 自身的文本列（title/metadata/summary_diffs/revert/permission/agent/model/directory/path/share_url/fork_boundary/idle_outcome/slug/version）。共享 blob 表不计入（不删）。
     - 估算大小为 0 的会话不列（`measure` 也会丢掉 0 大小的项）。
  4. 每个会话生成 `Candidate`：
     - `Path: dbPath`，`Key: env.pretty(dbPath) + "#" + id`（`Item.ID` 即 `ai.history.opencode:~/.local/share/opencode/opencode.db#ses_xxx`，唯一且稳定）；
     - `Target: Whole`，`Confirm: true`，`Group: "OpenCode"`，`Disposal: Permanent`（规则级）；
     - `Title`: 会话 `title` 非空用它，否则用 `time_updated` 本地时间格式化（`1月2日 15:04`）；
     - `ModTime: time.UnixMilli(time_updated)`，`Size: 估算字节数`，`Note` 用规则 Note。
- 删除 `opencodeDelete(ctx, env, it)` 分两步执行：
  - 从 `it.Key` 取 `#` 后的 session id，校验 `^ses_[A-Za-z0-9]+$`；不合法返回 Failed。
  - `sqlite3` 找不到返回 Failed（「没有找到 sqlite3」）。
  - 删除前 `before = 文件大小(opencode.db) + 文件大小(opencode.db-wal)`。
  - 第一步：执行删除事务 SQL（`-cmd ".bail on" -cmd ".timeout 5000"`）：
    ```sql
    PRAGMA foreign_keys=ON;
    BEGIN IMMEDIATE;
    DELETE FROM job        WHERE session_id='<id>' OR child_session_id='<id>';
    DELETE FROM automation WHERE session_id='<id>';
    DELETE FROM artifact   WHERE session_id='<id>';
    DELETE FROM blob_v2    WHERE session_id='<id>';
    DELETE FROM event_sequence WHERE aggregate_id='<id>';
    DELETE FROM session_v2 WHERE id='<id>';
    COMMIT;
    ```
    （`session_message`、`session_part`、`session_inbox`、`instruction_entry`、`instruction_state`、`blob_ref`、`codemode_repl_blob_ref`、`codemode_repl_session` 由 `session_v2` 的 `ON DELETE CASCADE` 级联删除。）
    失败：事务回滚、会话还在，`after` 同上，返回 `Outcome{Status: Failed, Reason: "命令失败：" + err, Freed: max(before-after, 0)}`。
  - 第二步：`COMMIT` 后另起一次 sqlite3 调用（同样带 `-cmd ".bail on" -cmd ".timeout 5000"`）执行压缩：
    ```sql
    PRAGMA wal_checkpoint(TRUNCATE);
    VACUUM;
    PRAGMA wal_checkpoint(TRUNCATE);
    ```
    成功：`after` 同上，返回 `Outcome{Status: Done, Freed: max(before-after, 0)}`。
    失败：删除已提交、无法回滚，仍返回 `Outcome{Status: Done, Reason: "已删除，但压缩数据库失败：" + err, Freed: max(before-after, 0)}`。
  - 多选会话时逐项删除、逐项 `VACUUM`（本机实测 80 MB 库一次删除 + `VACUUM` 约 0.14 秒）；`VACUUM` 不改数据库文件 inode（已验证），后续项的删前身份比对不受影响。
  - 扫描后会话被更新（`time_updated` 变了）时，`runOne` 的 `ModTime` 比对会跳过它。

### 其他 agent 规则

调研结论（2026-12-16，以官方源码 / 文档确认的为准；没有从一手来源确认路径或格式的不做）：

- **文件型 agent（移到废纸篓）**：
  - **Gemini CLI**（规则 `ai.history.gemini`，Group `Gemini CLI`）：扫描 `~/.gemini/tmp/*/chats/session-*.jsonl` 和 `session-*.json`（普通文件、非 symlink、过 `validatePath`）。从文件开头 4 KiB 里读 `"sessionId"`（`[A-Za-z0-9_-]{1,128}`，排除 `chats`/`logs`/`tool-outputs`），把同项目目录下存在的 `logs/session-<id>.jsonl`、`tool-outputs/session-<id>/`、`chats/<id>/` 作为 `Extra` 一起移走。标题用文件 mtime 格式化（`1月2日 15:04`），`ModTime` 用文件 mtime。
  - **Qwen Code**（规则 `ai.history.qwen`，Group `Qwen Code`）：扫描 `~/.qwen/projects/*/chats/` 和 `~/.qwen/tmp/*/chats/` 下匹配 `^[0-9a-fA-F-]{32,36}\.jsonl$` 的普通文件。标题优先读同目录 `<sessionId>.title.json` 的 `displayName`（`version == 1`、非空、≤256 字符），否则用 mtime 格式化。`Extra` 带上存在的同 stem sidecar：`.title.json`、`.recency.json`、`.prompt-time.json`、`.artifacts.json`、`.attribution.json`、`.branch.json`、`.goal.json`。
  - **GitHub Copilot CLI**（规则 `ai.history.copilot`，Group `GitHub Copilot`）：扫描 `~/.copilot/session-state/*/` 下含普通文件 `events.jsonl` 的真实目录（非 symlink、过 `validatePath`）；整个会话目录 `Target: Whole` 移到废纸篓。`ModTime` 和标题时间用 `events.jsonl` 的 mtime（目录 mtime 不会随追加更新），标题 `1月2日 15:04`。
  - **Pi**（规则 `ai.history.pi`，Group `Pi`）：扫描 `~/.pi/agent/sessions/<project>/` 下匹配 `^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z_[A-Za-z0-9._-]+\.jsonl$` 的普通文件（非 symlink、过 `validatePath`；本机有一个非 UUID 后缀的 `review-361-*.jsonl` 也匹配）。标题用 mtime 格式化加文件开头读到的 `cwd`（`<时间> · <cwd>`，读不到 cwd 时只用时间）；`ModTime` 用文件 mtime；没有配套目录或锁文件。
  - **OMP**（规则 `ai.history.omp`，Group `OMP`）：扫描 `~/.omp/agent/sessions/<project>/` 下同样文件名模式的普通文件。锁文件 `<project>/.<文件名>.lock.os` 的 flock 被持有时跳过。标题优先取第一行 `{"type":"title","title":"..."}` 的非空标题（≤256 字符），否则回退到 `<时间> · <cwd>` 或时间。同 stem（去掉 `.jsonl`）的真实配套目录作为 `Extra` 一起移走（非 symlink、过 `validatePath`）。`ModTime` 固定用主会话文件 mtime（`measure` 在候选自带 `ModTime` 时不再让 `Extra` 的 mtime 覆盖它，保证历史天数按会话文件算）。
  - **DeepSeek Harness**（规则 `ai.history.dsh`，Group `DeepSeek Harness`）：扫描 `~/.dsh/sessions/<project>/<session-dir>/` 下含普通文件 `session.v4.jsonl.zstd` 或 `session.jsonl.zstd` 的真实目录（两者都有时取 mtime 较新的；不引入 zstd 依赖、不解压）。`<session-dir>/session.lock` 的 flock 被持有时跳过。整个会话目录 `Target: Whole` 移到废纸篓；`ModTime` 和标题时间用最新转录文件的 mtime，标题 `1月2日 15:04`。
- **不支持的**：Cursor / Windsurf（共享 `state.vscdb`、专有格式，删除风险高）、Crush（会话库在项目目录 `.crush/crush.db`，没有固定全局路径）、Roo Code / Kilo Code（需要改 VS Code 的 `state.vscdb` Memento 或格式未确认）、Aider（每个仓库只有一个共享 markdown，没有按会话的删除）、Amp / Devin（闭源、格式未确认）、Cursor / Windsurf（闭源、共享 `state.vscdb`）、OpenClaw / Hermes（官方删除依赖 Gateway/CLI 生命周期与运行时保护，直接改 SQL 不安全）。以后确认了格式再按同样方式加规则。
- 文件型规则统一：`Disposal: ToTrash`，`Confirm: true`，`Note: "移到废纸篓后可以从废纸篓找回"`；symlink 和非普通文件 / 目录跳过；`Extra` 也逐个 `Lstat` + `validatePath`（`measure` 里已做）。

## 界面设计（`internal/features/clean/ai.go`）

- **对话历史分组**：`aiSections()` 里历史项按 `core.AIToolRules()` 的规则顺序收集（Claude Code、Codex、OpenCode、……），`groupAIGroups(histItems, "history:", false)` 按 `Item.Group`（agent 名）分组，组内平铺会话；`groupAIGroups` 改成 `defOpen: allOpen`（不再让第一组默认展开）：历史分组全部默认收起，Worktree 分组仍全部展开。
- **会话标题**：
  - Claude Code：`Group: "Claude Code"`，`Title: "<时间> · <项目路径>"`（保留原来分组里的项目信息；没有项目路径时只用时间）。
  - Codex：`Group: "Codex"`，`Title` 不变（thread_name 或时间）。
  - OpenCode：`Group: "OpenCode"`，`Title` 用会话标题或时间。
  - 其他 agent：`Group` 用 agent 名，`Title` 用时间（或该格式能稳定读到的标题元数据）。
- **快捷勾选**：`aiSectionView` 的按钮改为 `[]int{15, 30, 60, 90}`（文案 `%d 天前` 沿用）；`historyOlderThan` 不变。
- **选中大小**：
  - 分组行（`aiGroupRow`）：`picked > 0` 时显示 `已选 %d/%d · %s`（`picked` 是选中数，分母是 `len(allItems())`，`%s` 是选中项大小之和），否则仍显示 `已选 %d/%d`；右侧总大小不变。
  - 分区标题（`aiSectionView`）：有选中项且格式化后的选中大小与总大小不同，显示 `%s / %s`（`<选中> / <总>`）；否则仍显示总大小。所有分区（缓存与旧版本、对话历史、Worktree）都适用。
- **分区说明**：历史项里有非 `ToTrash`（数据库型）的项时，分区说明用 `旧会话：文件型的移到废纸篓，数据库里的直接删除`；否则保持 `旧会话移到废纸篓，需要时可以找回`。
- **确认框**：把选中项分成 `perm`（永久删除的缓存）、`permHist`（永久删除的数据库对话历史：`RuleID` 以 `ai.history.` 开头且 `Disposal != ToTrash` 且没有 `Command`）、`trash`、`cmds`。`permHist` 单独一行：
  `永久删除 %d 项（%s）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。`
  只有 `perm` / `cmds` / `permHist` 都为空时，标题才是「移到废纸篓 N 项？」。
- **i18n**：新增 `"%s · %s"`（Claude 标题）、`"%s / %s"`、`"已选 %d/%d · %s"`、`"旧会话：文件型的移到废纸篓，数据库里的直接删除"`、`"永久删除 %d 项（%s）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。"`、`"扫描后会话有更新"`、`"没有找到 sqlite3"`、`"无法读取对话数据库："`、`"会话编号不合法"`、`"已删除，但压缩数据库失败："`、`"还有子会话"`、`"从数据库删除并压缩数据库，删除后无法恢复"`、`"OpenCode 对话历史"`、`"Gemini CLI 对话历史"`、`"Qwen Code 对话历史"`、`"GitHub Copilot 对话历史"`；删除不再使用的 `"Claude Code · %s"`、`"Codex · %s"`。

## 测试

后端（`newFakeEnv` + 临时目录；数据库测试用真实 `/usr/bin/sqlite3`，找不到就 skip）：

- 通用扩展：`Key` 生成唯一 ID、`runOne` 按 `Key` 匹配候选、`ModTime` 变化时跳过、`Rule.Delete` 被调用、`Size`/`ModTime` 覆盖生效。
- OpenCode：在假家目录建临时 SQLite 库（WAL + 会话表 + 消息 / 片段 + 关联表 + 非 FK 表），扫描列出会话（标题、时间、大小估算、Group、Disposal、Note、ID 带 `#id`）；`time_compacting` 非空的跳过；有子会话的标 Blocked；运行 `opencode` 进程时标使用中；`lsof` 判断不了时跳过；`Run` 删除后 `session_v2` 和级联子表行消失、非 FK 关联表行消失、其他会话保留、数据库文件变小、`Freed` 等于文件大小之差；连续删两个会话都成功；扫描后 `time_updated` 变化跳过；sqlite3 缺失 / 表结构不对时不列项并在类别说明里注明；删除 SQL 失败时 Failed 且会话还在。
- 文件型 agent：每个 agent 造对应的会话文件 / 目录和干扰文件，断言能扫到、分组 / 标题 / 大小 / ModTime、`Run` 移到废纸篓且其他文件保留；symlink 跳过。
- Claude / Codex：Group 改成 agent 名、Claude 标题带项目、原有测试更新。

界面（`ai_test.go`，假 Backend）：

- 对话历史分组默认收起（进入页面看不到会话行），点「展开 Claude Code」等后可见；分组按 agent 显示。
- 快捷勾选 `15 天前` 选中 15 天前到 30 天之间的会话；15 / 30 / 60 / 90 边界。
- 分组行 `已选 x/y · <size>`、分区标题 `<sel> / <total>`（所有选中、部分选中、未选中三种情况）。
- 确认框：只有数据库对话历史时标题 / 文案；混合时 `permHist` 与 `perm` / `trash` 分行；清理后清单包含 OpenCode 项。
- 历史分区说明在包含数据库型项时切换。

## 已做的决定

- OpenCode 删除方式：直接删数据库记录 + `VACUUM`（用户选定），永久删除不可恢复，确认框单独说明。
- 其他 agent 规则尽量覆盖常见文件型 agent，不碰共享全局状态库 / 需要登出的（Cursor 等）。
- 对话历史一级按 agent 分组、组内平铺（用户选定）；默认全部收起。
- 选中大小：分组行 `已选 x/y · <size>`，分区标题 `<sel> / <total>`（用户确认）。
- 不清理数据库共享 blob 表。

## 后续追加（2026-12-16）：旧版本默认收起与 Pi / OMP / DeepSeek Harness

用户反馈两件事：旧版本分组不应自动展开；本机有 Pi、DeepSeek Harness、OMP 等 agent，为什么没扫描。

- **旧版本分组默认收起**：`aiSections()` 里 `old` 分组从 `defOpen: true` 改为 `false`（与缓存、历史分组一致；只有 Worktree 分组仍默认展开）。组头仍然显示说明、`已选 2/2 · 2.40 GB` 和右侧总大小；会话/版本条目行点「展开 旧版本」后才显示。`ai_test.go` 的 `TestAIResultsView` 改为初始断言旧版本条目不可见，点「展开 旧版本」后再断言条目。
- **新增 agent 规则**（均 `Disposal: ToTrash`、`Confirm: true`、标准 Note、`Target: Whole`，列在 copilot 之后、worktrees 之前）：
  - `ai.history.pi`（标题 `Pi 对话历史`，Group `Pi`）——见上文 Pi 小节。
  - `ai.history.omp`（标题 `OMP 对话历史`，Group `OMP`）——见上文 OMP 小节。
  - `ai.history.dsh`（标题 `DeepSeek Harness 对话历史`，Group `DeepSeek Harness`）——见上文 DeepSeek Harness 小节。
- **通用锁判断**：`codexLockHeld` 抽出为 `flockHeld(path)`（打开失败且非「不存在」算被占用，`LOCK_EX|LOCK_NB` 失败算被占用），Codex / OMP / DeepSeek Harness 共用。
- **显式 `ModTime` 优先**：`measure` 的 Extra 循环只在候选没有显式 `ModTime` 时才用 Extra 的 mtime 抬高 `item.ModTime`；OpenCode / Copilot 没有 Extra，OMP 显式设主文件 mtime。
- **i18n**：新增 `"Pi 对话历史"`、`"OMP 对话历史"`、`"DeepSeek Harness 对话历史"`（en/ko 同步）。
- **测试**：`ai_local_agents_test.go` 覆盖三个 agent 的扫描字段（Group/Title/ModTime/Size/Extra/Disposal/Default/Note/Target）、symlink 与干扰文件跳过、OMP 首行标题与回退、flock 被持有时跳过及释放后重新列出、`Run` 后主路径/配套目录/整个会话目录进废纸篓且干扰项保留。本机其他 agent（Antigravity 数据库为空、kimi/factory/gopic 无会话）没有数据，未加规则。

## 后续追加（2026-12-16）：Kiro / Qoder / Kimi Code / WorkBuddy

用户希望支持更多国内外的 agent。按「能从官方源码 / 文档或本机实际数据确认格式才加，格式不确定或共享全局状态的不加」的原则，新增四个规则（列在 dsh 之后、worktrees 之前）：

- **Kiro**（`ai.history.kiro`，Title `Kiro 对话历史`，Group `Kiro`，`ToTrash`）：
  - 扫描 `~/.kiro/sessions/<workspace>/sess_*/`：workspace 目录由 `agentProjectDirs` 列出；workspace 下 `.index/.lock` 的 flock 被持有（`flockHeld`）时跳过整个 workspace。
  - 会话目录必须是真实目录（非 symlink）且过 `validatePath`；`session.json` 必须是普通非 symlink 文件、≤1 MiB、过 `validatePath`，JSON 能解析且 `id` 等于目录名。
  - 标题用 `title`（去空白），空时用 `lastModifiedAt` / `createdAt`（RFC3339Nano）格式化 `1月2日 15:04`；`ModTime` 取 `lastModifiedAt`，没有则 `createdAt`，再没有则 `session.json` 的 mtime。整个会话目录 `Target: Whole`。
  - 删除 `kiroDelete`：校验路径相对 `~/.kiro/sessions` 恰好是 `<workspace>/<sess_id>` 且编号匹配 `^sess_[A-Za-z0-9_-]{1,128}$`；`MoveToTrash` 移走目录；然后从 `~/.kiro/session-index/<workspace>.jsonl` 里删掉 `sessionPath == "<workspace>/<sess_id>"` 的行（保留无法解析的行和其他行，用临时文件 + rename 原子替换；索引缺失、symlink 或非普通文件时不动）。索引更新失败返回 Done +「已移走，但更新会话索引失败：」。
  - `Guard: ["Kiro", "kiro-cli"]`。
- **Qoder**（`ai.history.qoder`，Title `Qoder 对话历史`，Group `Qoder`，`Permanent`）：
  - 数据库 `~/Library/Application Support/com.qoder.app.stable/main.sqlite`（普通非 symlink 文件、过 `validatePath`；不存在不列；sqlite3 缺失或查询失败返回错误不列项）。
  - 查询 `chat_sessions` 中 `deleted_at IS NULL` 的会话：`session_id`、`title`、`updated_at`（13 位 Unix 毫秒）、子会话数（`chat_sessions.owner_session_id = s.session_id AND deleted_at IS NULL`）、大小估算（`chat_session_messages.payload_json` 字节数 + 会话自身 title/cwd/extra_json/execution_target_json 字节数）。大小 ≤0 或编号不合法的不列；有子会话的列出来但 `Blocked: "还有子会话"`、`Block: BlockOther`。
  - `Key: env.pretty(dbPath) + "#" + session_id`；标题空时用 `updated_at` 格式化 `1月2日 15:04`；`ModTime: time.UnixMilli(updated_at)`；`Size` 为估算值。
  - 删除 `qoderDelete`：`keySessionID` 校验编号；`sqliteDeleteCompact` 先在一个事务里（`PRAGMA foreign_keys=ON; BEGIN IMMEDIATE;`）删 `qoder_daemon_session_store_keys`、`managed_worktree_sessions`（没有 FK 到 `chat_sessions` 的关联行），再删 `chat_sessions`（`chat_session_messages`、搜索段/FTS 触发器、附件关联等靠 FK 级联）；`COMMIT` 后另起一次 sqlite3 调用执行 `wal_checkpoint(TRUNCATE); VACUUM; wal_checkpoint(TRUNCATE);` 压缩。失败/压缩失败的处理与 OpenCode 相同。
  - `Guard: ["Qoder"]`，`PreDelete: noOpenFile`。
- **Kimi Code**（`ai.history.kimi`，Title `Kimi Code 对话历史`，Group `Kimi Code`，`ToTrash`）：
  - 依据官方 `MoonshotAI/kimi-code` 的 `data-locations.md`、`sessions.md`、`sessionLifecycleService.ts`、`sessionLockService.ts`。
  - 扫描 `~/.kimi-code/sessions/<workspace>/<session>/`：workspace 由 `agentProjectDirs` 列出；会话目录必须是真实目录（非 symlink）且过 `validatePath`，目录名匹配 `^[A-Za-z0-9_-]{1,128}$`。
  - 会话锁 `~/.kimi-code/locks/sessions/<sessionId>`：文件存在时读取 JSON 的 `pid` / `hostname`；解析不了、hostname 不是本机、或 `kill(pid, 0)` 不是 `ESRCH`（进程还在 / 无权限确认）就跳过；进程已不存在的失效锁不挡。
  - `state.json` 必须是普通非 symlink 文件、≤1 MiB、过 `validatePath`，JSON 能解析。`createdAt` / `updatedAt` 支持 RFC3339 字符串或 Unix 时间戳（秒 / 毫秒）；`ModTime` 优先 `updatedAt`，否则 `createdAt`，否则 `state.json` 的 mtime；标题用 `title`，空时用时间格式化 `1月2日 15:04`。整个会话目录 `Target: Whole`。
  - 删除 `kimiCodeDelete`：校验路径相对 `~/.kimi-code/sessions` 恰好是 `<workspace>/<sessionId>`；`MoveToTrash` 移走目录；往 `~/.kimi-code/session_index.jsonl` 追加 `{"sessionId":"<id>","deleted":true}` 墓碑（索引不存在 / symlink / 非普通文件时不动；追加失败返回 Done +「已移走，但更新会话索引失败：」）；最后删掉该会话的锁文件（只删普通非 symlink 文件，失败忽略）。派生的 `~/.kimi-code/database/session-index-v5.sqlite` 是可重建索引，不单独改。
  - `Guard: ["Kimi", "kimi-cli", "kimi-code"]`。旧版 `~/.kimi/sessions` 未从一手来源确认，不支持。
- **WorkBuddy**（`ai.history.workbuddy`，Title `WorkBuddy 对话历史`，Group `WorkBuddy`，`Permanent`）：
  - 依据本机 WorkBuddy 5.13.1 的 `workbuddy.db` schema 与 `app.asar` 行为。
  - 数据库 `~/.workbuddy/workbuddy.db`（普通非 symlink 文件、过 `validatePath`；不存在不列；sqlite3 缺失或查询失败返回错误不列项）。
  - 只列 `deleted_at IS NULL AND transport = 'local'` 的会话（跳过已软删和云端缓存）；取 `id`、`COALESCE(NULLIF(custom_title,''), NULLIF(title,''), '')`、`updated_at`（13 位 Unix 毫秒）。
  - 会话大小 = 该会话相关文件大小之和；没有任何会话文件（大小 ≤0）的不列。相关路径：`projects/*/<id>.jsonl`、`.meta.json`、`.acp-session.json`、`.file-rollback.ndjson`、`projects/*/<id>/`（tool-results / subagents 等），以及 `user-display/<id>.json`、`assistant-display/<id>.json`、`file-history/<id>/`、`tasks/<id>/`、`changes-detail/<id>/`、`changes-index/<id>.json`、`artifact-index/<id>.json`、`file-tree-manifests/<id>.json`。每个路径都跳过 symlink 和 `validatePath` 不通过的。`workspace/sessions/<id>/` 是文件修改备份（不是对话记录）且由 `workspace/sessions/gc_index.sqlite` 管理，不删；共享 `blobs/` 也不删。
  - `Key: env.pretty(dbPath) + "#" + id`；标题空时用 `updated_at` 格式化 `1月2日 15:04`；`ModTime: time.UnixMilli(updated_at)`；`Size` 为文件大小之和。
  - 删除 `workbuddyDelete`：校验编号；`sqliteDeleteCompact` 在事务里先删没有 FK 的 `session_usage`、`session_turn_interruptions`，再删 `sessions`（`session_model_switch_events` 靠 FK 级联；`buddy_snapshots` 等共享表不动）；提交后压缩数据库。然后逐个删除上面的会话文件（目录用 `removeAllWritable`，文件用 `os.Remove`，symlink 和越界路径跳过）；`Freed` = 数据库压缩释放量 + 删掉的文件大小。压缩失败返回 Done +「已删除，但压缩数据库失败：」；文件清理失败返回 Done +「已删除，但清理会话文件失败：」。
  - `Guard: ["WorkBuddy"]`，`PreDelete: noOpenFile`。
- **通用 SQLite 助手**：`opencodeDelete` 和 `qoderDelete` / `workbuddyDelete` 共用 `keySessionID`（取 Key 中最后一个 `#` 后的编号并按正则校验）、`sqliteDeleteCompact`（先测 db + `-wal` 大小，执行删除事务，再单独执行 `sqliteCompactSQL`，返回释放量 / 删除错误 / 压缩错误）、`sqliteCompactSQL`。
- **i18n**：新增 `"Kiro 对话历史"`、`"Qoder 对话历史"`、`"Kimi Code 对话历史"`、`"WorkBuddy 对话历史"`、`"已移走，但更新会话索引失败："`、`"已删除，但清理会话文件失败："`（en/ko 同步）。
- **测试**：`ai_history_more_test.go` 覆盖 Kiro（会话目录 / 索引重写 / 锁 workspace 跳过 / symlink 与坏 meta 跳过）、Qoder（临时 SQLite 库扫描、子会话 Blocked、删除级联与非 FK 关联行、VACUUM 后数据库变小、其他会话保留）、Kimi Code（state.json 字符串与数字时间、当前进程锁跳过、失效锁清理、墓碑追加、索引缺失、Run 移废纸篓）、WorkBuddy（临时 SQLite 库扫描、local/deleted/cloud 过滤、文件大小与文件删除、数据库关联表与级联、保留其他会话）。

## 后续追加（2026-12-16）：Zed / Goose / Continue

继续补充从官方源码确认格式的国外 agent（列在 workbuddy 之后、worktrees 之前）：

- **Zed**（`ai.history.zed`，Title `Zed 对话历史`，Group `Zed`，`Permanent`）：
  - 依据官方 `zed-industries/zed` 的 `agent/src/db.rs`、`thread_metadata_store.rs`、`draft_prompt_store.rs` 及本机 `threads.db` schema。
  - 数据库 `~/Library/Application Support/Zed/threads/threads.db`（普通非 symlink 文件、过 `validatePath`；不存在不列；sqlite3 缺失或查询失败返回错误不列项）。
  - 查询 `threads` 表：`id`、`summary`、`updated_at`（RFC3339 文本）、`parent_id`、`data` 字节数 + `summary` 字节数。只列根线程（`parent_id` 为空或父线程不存在的；子线程随根线程一起处理）；大小按整棵线程树（根 + 递归子线程）累加；大小 ≤0 或编号不合法的不列。
  - 标题用 `summary`，空时用 `updated_at` 格式化 `1月2日 15:04`；`ModTime` 解析 `updated_at`（解析不了回退 `threads.db` 的 mtime）。`Key: env.pretty(dbPath) + "#" + id`。
  - 删除 `zedDelete`：校验编号；先清理已存在的各 release channel AppDatabase（`db/0-stable`、`0-preview`、`0-nightly`、`0-dev`，不含 `0-global`；每个文件都要求普通非 symlink、过 `validatePath`）：在一个事务里删 `thread_archived_worktrees`（按 `sidebar_threads.session_id` 找到对应 `thread_id` 的关联）、删 `scoped_kv_store` 中 `namespace='agent_draft_prompts' AND key=<id>` 的草稿、删 `sidebar_threads WHERE session_id=<id>`；每个 channel 库用 `sqliteDeleteCompact` 压缩。然后对 `threads.db` 用 `sqliteDeleteCompact`：事务里用递归 CTE 删掉该线程及所有 `parent_id` 后代，提交后压缩。任一步删除事务失败返回 Failed；压缩失败仍继续并返回 Done +「已删除，但压缩数据库失败：」。`Freed` 为各数据库压缩释放量之和。未处理的：归档 worktree 本体（`archived_git_worktrees` 行和 `refs/archived-worktrees/*` git ref）和线程 blob 里引用的 sandbox 临时目录；只删关联，不碰 worktree/git。
  - `Guard: ["zed", "Zed"]`，`PreDelete: noOpenFile`（检查 `threads.db`）。
- **Goose**（`ai.history.goose`，Title `Goose 对话历史`，Group `Goose`，`Permanent`）：
  - 依据官方 `aaif-goose/goose` 的 `config/paths.rs`、`session/session_manager.rs`。
  - 数据库路径：当前 XDG 路径 `~/.local/share/goose/sessions/sessions.db`，以及文档/helper 脚本提到的旧路径 `~/Library/Application Support/Block/goose/data/sessions/sessions.db`；两个路径都存在时都扫描，各自作为独立库（`Path` 指向对应库）。不存在不列；sqlite3 缺失或查询失败返回错误不列项。
  - 查询 `sessions`：`id`、`COALESCE(NULLIF(name,''), NULLIF(description,''), '')` 作标题、`strftime('%s', updated_at)` 和 `MAX(messages.created_timestamp)` 取较新的时间（`created_timestamp` 大于 1e10 按毫秒处理）、大小估算（`messages.content_json` + `metadata_json` 字节数 + `session_tags` key/value 字节数 + 会话自身 name/description/extension_data 字节数）。大小 ≤0 或编号不合法的不列。
  - `Key: env.pretty(dbPath) + "#" + id`；`ModTime` 用上述时间，解析不了回退库文件 mtime；标题空时格式化 `1月2日 15:04`。
  - 删除 `gooseDelete`：校验编号；`sqliteDeleteCompact` 在一个事务里按官方顺序删 `messages`（没有级联，必须先删）、`usage_ledger`、`session_tags`，再删 `sessions`；提交后压缩。失败/压缩失败处理同 OpenCode。
  - `Guard: ["goose"]`，`PreDelete: noOpenFile`。旧版遗留的 `.jsonl` 文件官方删除也不清理，本规则同样不碰。
- **Continue**（`ai.history.continue`，Title `Continue 对话历史`，Group `Continue`，`ToTrash`）：
  - 依据官方 `continuedev/continue` 的 `core/util/paths.ts`、`core/util/history.ts`。
  - 扫描 `~/.continue/sessions/<sessionId>.json`（普通非 symlink 文件、过 `validatePath`，文件名去掉 `.json` 后匹配 `^[A-Za-z0-9_-]{1,128}$` 且不是 `sessions`；跳过 `sessions.json` 和 symlink）。
  - 标题优先取 `sessions.json` 里该会话的 `title`（索引文件要求普通非 symlink、≤16 MiB、过 `validatePath`；解析失败忽略索引）；索引里没有标题且会话文件 ≤1 MiB 时读会话 JSON 的 `title`；仍为空则用文件 mtime 格式化 `1月2日 15:04`。`ModTime` 用会话文件 mtime（索引里的 `dateCreated` 只是创建时间，不用于判断会话新旧；mtime 为零时才回退）。整个会话文件 `Target: Whole`。
  - 删除 `continueDelete`：校验路径相对 `~/.continue/sessions` 恰好是 `<id>.json` 且 id 合法；`MoveToTrash` 移走文件；然后读 `sessions.json`（JSON 数组），删掉 `sessionId` 或旧字段 `session_id` 等于该 id 的条目，保留其他条目（包括解析不了的对象原样保留），用临时文件 + rename 原子重写（保留原权限）。索引不存在、symlink 或非普通文件时不动；解析/写入失败返回 Done +「已移走，但更新会话索引失败：」。
  - `Guard: ["continue"]`。
- **i18n**：新增 `"Zed 对话历史"`、`"Goose 对话历史"`、`"Continue 对话历史"`（en/ko 同步）。
- **测试**：`ai_history_more_test.go` 覆盖 Zed（threads.db + 0-stable db.sqlite 临时库：根/子线程树大小、删除线程树、侧边栏/草稿/归档 worktree 关联清理、其他线程保留）、Goose（当前与旧路径两个临时库、标题回退、消息/标签/用量表删除、其他会话保留）、Continue（索引标题优先、文件标题回退、symlink 跳过、删除文件 + 重写索引、索引缺失）。

## 后续追加（2026-12-16）：Cline

- **Cline**（`ai.history.cline`，Title `Cline 对话历史`，Group `Cline`，`Permanent`）：
  - 依据官方 `cline/cline` 的 `sdk/packages/shared/src/db/sqlite-db.ts`、`persistence-service.ts`、`session-service.ts`、`sqlite-session-store.ts`；只支持当前 SDK 存储（Cline 4.x 本地后端）。
  - 数据库 `~/.cline/data/db/sessions.db`（普通非 symlink 文件、过 `validatePath`；不存在不列；sqlite3 缺失或查询失败返回错误不列项）。
  - 查询 `sessions`：`session_id`、`prompt`、`metadata_json`、`started_at` / `ended_at` / `updated_at`（ISO 8601）、`parent_session_id`、`is_subagent`、行大小估算（`prompt` + `metadata_json` 字节数）。会话目录 `~/.cline/data/sessions/<id>/` 的大小用 `diskUsage` 计入；只列根会话（`parent_session_id` 为空或父会话不存在的），大小按整棵会话树（根 + 递归子会话的行大小和目录大小）累加；大小 ≤0 或编号不合法的不列。
  - 标题：`metadata_json.metadata.title` → `metadata_json.title` → 同目录 `<id>.json` manifest 的同样字段（普通非 symlink、≤1 MiB、过 `validatePath`）→ `prompt` 第一行（去空白，最多 120 个字符）；仍为空用时间格式化 `1月2日 15:04`。`ModTime` 优先 `updated_at`，否则 `ended_at`、`started_at`，再否则库文件 mtime。`Key: env.pretty(dbPath) + "#" + id`。
  - 删除 `clineDelete`：校验编号；先查递归 CTE 得到目标会话和所有后代会话 id；`sqliteDeleteCompact` 在一个事务里：`UPDATE schedule_executions SET session_id=NULL`、删 `subagent_spawn_queue WHERE root_session_id IN (...)`、删 `sessions WHERE session_id IN (...)`（`parent_session_id` 没有外键级联，必须显式删），提交后压缩；然后逐个删除 `~/.cline/data/sessions/<id>/` 目录（要求真实目录、非 symlink、过 `validatePath`，用 `removeAllWritable`）。`Freed` = 数据库压缩释放量 + 删掉的目录大小。删除失败 / 压缩失败 / 文件清理失败的处理同 WorkBuddy（复用「已删除，但压缩数据库失败：」「已删除，但清理会话文件失败：」）。
  - `Guard: ["cline", "Cline"]`，`PreDelete: noOpenFile`。旧版 VS Code `globalStorage/saoudrizwan.claude-dev/tasks` 存储（以及 Roo/Kilo 的 task 目录 + VS Code Memento）没有加入：需要同时改 VS Code `state.vscdb` 或共享 Memento，先不做。
- **i18n**：新增 `"Cline 对话历史"`（en/ko 同步）。
- **测试**：`ai_history_more_test.go` 增加 `TestClineHistoryScanAndRun`：临时 SQLite 库（完整 `sessions` / `schedule_executions` / `subagent_spawn_queue` schema）、根/子会话树大小与目录大小、`metadata_json` 标题和 prompt 首行回退、删除会话树、`schedule_executions.session_id` 置空、`subagent_spawn_queue` 清理、目录删除、其他会话保留。
