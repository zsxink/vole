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
- **不支持的**：Cursor / Windsurf（共享 `state.vscdb`、专有格式，删除风险高）、Zed `threads.db`（本机 schema 可见，但 `updated_at` 格式没有样本数据可验证）、Crush（macOS 路径未确认）、Cline / Roo / Kilo（移动 task 目录会留下 `taskHistory.json` / `state.vscdb` 里的残留索引）、Continue（删除会话文件需要改共享 `sessions.json`）、Aider（没有按会话的文件）、Amp / Goose / Kimi / Factory / OpenClaw / Hermes / Devin（路径或格式未从一手来源确认）。以后确认了格式再按同样方式加规则。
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
