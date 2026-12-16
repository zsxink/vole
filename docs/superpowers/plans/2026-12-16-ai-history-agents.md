# AI 对话历史按 agent 分组与更多 agent 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 对话历史按 agent 分组并默认收起，新增 OpenCode（删数据库记录 + 压缩）和 Gemini CLI / Qwen Code / GitHub Copilot 文件型历史，快捷勾选加 15 天前，分组行与分区标题显示选中项大小。

**Architecture:** `internal/core/clean` 的 `Candidate` / `Item` 增加可选 `Key`、`Size`、`ModTime` 覆盖和 `Rule.Delete` 钩子；OpenCode 规则通过系统 `/usr/bin/sqlite3` 列会话、在事务里删记录并 `VACUUM`；其他 agent 为文件型会话（移到废纸篓，带 `Extra` 附带文件）。`internal/features/clean` 的 `aiSections` 按规则顺序分组、`groupAIGroups` 不再自动展开第一组、分组行与分区标题叠加选中大小，确认框单列数据库对话历史。

**Tech Stack:** Go 1.27、mygo/ui、`/usr/bin/sqlite3`（通过 `Env.LookPath("sqlite3")`，不引入 Go SQLite 驱动）、`/usr/sbin/lsof`。

**Spec:** `docs/superpowers/specs/2026-12-16-ai-history-agents-design.md`

## Global Constraints

- 不改通用清理的 10 个类目、`vole-cli clean` 和 `third_party/mole/`。
- 所有要删的路径必须在家目录下并过 `validatePath`；候选路径本身是 symlink 一律跳过；判断不了的不删。
- 测试只用 `newFakeEnv` + 临时目录（UI 用 harness / fakeBackend），不碰本机真实目录；SQLite 测试用真实 `sqlite3`，找不到就 `t.Skip`。
- 每个新增源码文案走 `i18n.T` / `i18n.Tf`，同步 `internal/i18n/en.go` 和 `ko.go`；`TestTablesCoverSource` 要求没有缺失键、也没有未用键；`TestFormatVerbs` 要求格式动词一致；不要重复添加已存在的键。
- 不引入 Go SQLite 驱动；sqlite3 命令行统一加 `-cmd ".bail on"` 和 `-cmd ".timeout 5000"`。
- 数据库规则：`PRAGMA foreign_keys=ON` 在事务外；`BEGIN IMMEDIATE` 里先删无 FK 的 session 关联表（`job`、`automation`、`artifact`、`blob_v2`、`event_sequence`），再删 `session_v2`（其余靠 `ON DELETE CASCADE`）；`COMMIT` 后 `PRAGMA wal_checkpoint(TRUNCATE); VACUUM; PRAGMA wal_checkpoint(TRUNCATE);`。会话 id 先按 `^ses_[A-Za-z0-9]+$` 校验再拼进 SQL，并做单引号转义。不删共享 blob 表（`blob`、`codemode_repl_blob`、`instruction_blob`）。表 / 列不存在或查询失败时返回错误，不列项、不删。
- 交互状态只在主线程读写。
- 只在 `publish` 分支上工作；只 `git add` 本计划涉及的文件，不要动同一分支上其他工作流的改动。

## Review Focus

1. OpenCode 删除只影响选中会话：`session_v2` 的级联子表与 `job` / `automation` / `artifact` / `blob_v2` / `event_sequence` 都被清掉，其他会话和共享 blob 表保留；SQL 失败时事务回滚、会话仍在。
2. 数据库被占用时零写入：`opencode` 进程在运行、`lsof` 查到有进程打开 db 文件、或 `lsof` 判断不了时都跳过。
3. 扫描后会话更新（`time_updated` 变化）时跳过，不删到更新后的会话。
4. 文件型 agent 只移动会话文件 / 目录及其附带文件：索引文件（如 `sessions.json`、`taskHistory.json`）、其他项目文件和 symlink 永不列出或移走；附带文件缺失时只移主路径。
5. 界面：历史分组默认全部收起；点分组、单项、快捷勾选后分组行 `已选 x/y · <大小>` 与分区标题 `<选中> / <总>` 同步更新；只有数据库历史时确认框标题仍是「清理 N 项？」并单独一行说明不可恢复。

---

### Task 1: 核心扩展 + OpenCode 对话历史规则（后端）

**Files:**
- Modify: `internal/core/clean/rule.go`
- Modify: `internal/core/clean/scan.go`
- Modify: `internal/core/clean/remove.go`
- Modify: `internal/core/clean/rules.go`
- Create: `internal/core/clean/ai_history.go`
- Modify: `internal/core/clean/ai_tools.go`
- Modify: `internal/i18n/en.go`, `internal/i18n/ko.go`
- Test: Create `internal/core/clean/ai_history_test.go`

**Interfaces:**
- Consumes: `newFakeEnv`, `fakeEnv.runFn`, `scanAITools`, `itemsByRule`, `Run`, `validatePath`, `env.LookPath`, `env.Run`, `env.Processes`.
- Produces:
  - `Candidate.Key string`、`Candidate.Size int64`、`Candidate.ModTime time.Time`；`Item.Key string`；`Rule.Delete func(ctx context.Context, env *Env, it Item) Outcome`。
  - `noOpenFile(ctx context.Context, env *Env, path string) string`（`rules.go`）。
  - `opencodeHistory(ctx context.Context, env *Env) ([]Candidate, error)`、`opencodeDelete(ctx context.Context, env *Env, it Item) Outcome`（`ai_history.go`）。
  - 规则 `ai.history.opencode`，规则顺序在 `ai.history.codex` 与 `ai.worktrees` 之间。

- [ ] **Step 1: 写失败的测试 `internal/core/clean/ai_history_test.go`**

测试辅助：
- `requireSQLite(t)`：`exec.LookPath("sqlite3")`，失败 `t.Skip("需要 sqlite3")`。
- `exitCodeErr int` 实现 `Error() string` 和 `ExitCode() int`（用来模拟 `lsof` exit 1 / exit 2）。
- `newSQLiteEnv(t)`：`newFakeEnv(t)`，设 `f.tools["sqlite3"] = sqlite`，`f.runFn` 里 `filepath.Base(name) == "lsof"` 时返回可切换的 `lsofOut`/`lsofErr`（默认 `nil, exitCodeErr(1)`），其他命令用 `runCommand(context.Background(), name, args...)`。测试里用闭包变量控制 lsof 结果。
- `createOpenCodeDB(t, f)`：在 `f.Home/.local/share/opencode/opencode.db` 用 `runCommand(ctx, sqlite, db, schemaSQL)` 建库；`schemaSQL` 先 `PRAGMA journal_mode=WAL;`，表结构用本机 v2.5.1 的真实列（被 SQL 用到的列 + 外键 `ON DELETE CASCADE`）：

```sql
CREATE TABLE project (id TEXT PRIMARY KEY);
CREATE TABLE session_v2 (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, parent_id TEXT, fork_session_id TEXT, fork_boundary TEXT,
  slug TEXT NOT NULL, directory TEXT NOT NULL, path TEXT, title TEXT, version TEXT NOT NULL, share_url TEXT,
  summary_diffs TEXT, metadata TEXT, revert TEXT, permission TEXT, agent TEXT, model TEXT,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, idle_outcome TEXT, time_compacting INTEGER
);
CREATE TABLE session_message (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL, seq INTEGER NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE session_part (
  message_id TEXT NOT NULL, session_id TEXT NOT NULL, ordinal INTEGER NOT NULL, type TEXT NOT NULL,
  call_id TEXT, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL,
  PRIMARY KEY (message_id, ordinal),
  FOREIGN KEY (message_id) REFERENCES session_message(id) ON DELETE CASCADE,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE session_inbox (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL, payload TEXT NOT NULL,
  delivery TEXT NOT NULL, enqueued_seq INTEGER NOT NULL, time_created INTEGER NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE instruction_entry (
  session_id TEXT NOT NULL, key TEXT NOT NULL, value TEXT, removed INTEGER DEFAULT false NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, PRIMARY KEY (session_id, key),
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE instruction_state (
  session_id TEXT PRIMARY KEY, epoch_start INTEGER NOT NULL, through_seq INTEGER NOT NULL,
  initial_values TEXT NOT NULL, current_values TEXT NOT NULL,
  FOREIGN KEY (session_id) REFERENCES session_v2(id) ON DELETE CASCADE
);
CREATE TABLE job (
  notification_id TEXT PRIMARY KEY, id TEXT NOT NULL, session_id TEXT NOT NULL, child_session_id TEXT,
  kind TEXT NOT NULL, title TEXT, status TEXT NOT NULL, output TEXT, error TEXT, recovery TEXT NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE automation (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, session_id TEXT, directory TEXT NOT NULL, name TEXT NOT NULL,
  trigger TEXT NOT NULL, tz TEXT NOT NULL, action TEXT NOT NULL, status TEXT DEFAULT 'active' NOT NULL,
  time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE artifact (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL, session_id TEXT, directory TEXT NOT NULL, provider TEXT NOT NULL,
  title TEXT NOT NULL, entry TEXT NOT NULL, url TEXT NOT NULL, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL,
  manifest TEXT DEFAULT '{}' NOT NULL, receipt TEXT
);
CREATE TABLE blob_v2 (
  id TEXT PRIMARY KEY, session_id TEXT, hash TEXT NOT NULL, mime TEXT NOT NULL, bytes INTEGER NOT NULL,
  name TEXT, metadata TEXT, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL
);
CREATE TABLE event_sequence (aggregate_id TEXT PRIMARY KEY, seq INTEGER NOT NULL, owner_id TEXT);
CREATE TABLE event (
  id TEXT PRIMARY KEY, aggregate_id TEXT NOT NULL, seq INTEGER NOT NULL, created INTEGER DEFAULT 0 NOT NULL,
  type TEXT NOT NULL, data TEXT NOT NULL,
  FOREIGN KEY (aggregate_id) REFERENCES event_sequence(aggregate_id) ON DELETE CASCADE
);
```

测试数据（插入 SQL 用 Go 字符串拼，payload 用 `strings.Repeat("a", n)`）：
- `ses_aaa111`：`title = '修复构建脚本'`，`time_updated = now-40d 毫秒`，`session_message` 1 条（data 1000 字符）、`session_part` 1 条（data 200 字符）、`instruction_entry` 1 条（key 10、value 50 字符）、`instruction_state` 1 条（initial 30、current 40 字符）、`session_inbox` 1 条（payload 60 字符）、`job`（session_id = ses_aaa111，output 70 字符，recovery `''`）、`automation`、`artifact`（title/entry/url/manifest/receipt 各若干字符）、`blob_v2`（session_id = ses_aaa111，name 5、metadata 20、bytes = 80）、`event_sequence`（aggregate_id = ses_aaa111）+ `event`（data 90 字符）。
- `ses_bbb222`：`title`、`slug`、`directory`、`version` 都是 `''`，`time_updated = now-20d 毫秒`；只有 `session_message` 1 条 data 500 字符（用于断言估算大小恰好 500）。
- `ses_ccc333`：`time_compacting = 1`，`time_updated = now-50d`。
- `ses_ddd444`：`parent_id = 'ses_aaa111'`，`time_updated = now-10d`，一条 100 字符 message。
- `bad-id`：不合法 id，`time_updated = now-60d`，一条 100 字符 message。

测试函数与关键断言：
1. `TestOpenCodeHistoryScan`：
   - `res := scanAITools(t, f)`，`items := itemsByRule(res, "ai.history.opencode")`。
   - 期望 3 项（`ses_aaa111`、`ses_bbb222`、`ses_ddd444`）；`ses_ccc333`、`bad-id` 不在结果里。
   - `ses_bbb222`：`ID == "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_bbb222"`，`Key == "~/.local/share/opencode/opencode.db#ses_bbb222"`，`Path == filepath.Join(f.Home, ".local/share/opencode/opencode.db")`，`Title` 是 `time.UnixMilli(now-20d).Local().Format("1月2日 15:04")`，`Group == "OpenCode"`，`Disposal == Permanent`，`Default == false`，`Target == Whole`，`Size == 500`，`ModTime.Equal(time.UnixMilli(now-20d))`，`Note == "从数据库删除并压缩数据库，删除后无法恢复"`。
   - `ses_aaa111`：`Title == "修复构建脚本"`，`Blocked == "还有子会话"`，`Block == BlockOther`，`Size` 大于所有插入的 data 长度之和且 `> 0`。
   - `ses_ddd444`：`Title` 是时间格式，`Blocked == ""`。
   - 把 `f.procs.Names["opencode"] = true` 再扫：3 项全部 `Block == BlockRunning`、`Blocked == "opencode 正在运行"`。
2. `TestOpenCodeHistoryDelete`：
   - 扫出 `ses_bbb222`（500 字节会话）和 `ses_ddd444`（另建一个大 payload 会话，如 `ses_eee555` 一条 200_000 字符 message，放在 `~/.gemini`? 不，另建一个独立 env 用例）。先在单独 env 里删 `ses_eee555`：记录删除前 `db + db-wal` 大小（`os.Lstat` 普通文件），`Run` 后断言 `StatusDone`、`Freed == before-after`、`after < before`、`Freed > 0`，并查库确认 `session_v2`、`session_message`、`session_part`、`instruction_entry`、`instruction_state`、`session_inbox`、`job`、`automation`、`artifact`、`blob_v2`、`event_sequence`、`event` 里该会话的行都没了；`ses_aaa111` 及其子表行还在。
   - 在 `ses_aaa111` 上 `Run`：`StatusSkipped`、`Reason == "还有子会话"`，行还在。
   - 连续删 `ses_bbb222`、`ses_ddd444`（同一个 `Run` 传两项）：两项都 `StatusDone`（验证 VACUUM 不改 inode）。
   - 删前扫描后更新：扫描 `ses_bbb222`，用 sqlite3 改它的 `time_updated`，再 `Run`：`StatusSkipped`、`Reason == "扫描后会话有更新"`，行还在。
   - lsof 占用：扫描后把 `lsofOut = []byte("123\n")`、`lsofErr = nil` 再 `Run`：`StatusSkipped`、`Reason == "有程序正在使用这些文件"`，行还在；改成 `lsofOut = nil, lsofErr = exitCodeErr(2)` → `Reason == "无法确认是否有程序正在使用这些文件"`；恢复 `exitCodeErr(1)` 后同一项 `StatusDone`。
   - 进程守卫：`f.procs.Names["opencode"] = true` 时 `Run` → `StatusSkipped`、`Reason == "opencode 正在运行"`。
   - 删除失败回滚：用 sqlite3 建 `CREATE TRIGGER block_del BEFORE DELETE ON session_v2 BEGIN SELECT RAISE(ABORT, 'blocked'); END;`，`Run` → `StatusFailed`、`Reason` 以 `"命令失败："` 开头，会话行还在。
   - sqlite3 缺失：`newFakeEnv(t)` 里在 `~/.local/share/opencode/opencode.db` 写任意字节（普通文件），`scanAITools` 后类别 `Note` 含 `"OpenCode 对话历史：没有找到 sqlite3"`，没有 `ai.history.opencode` 项。
   - 表结构不对：同上但 `f.tools["sqlite3"] = requireSQLite(t)`、db 是空文件（非 SQLite 库），类别 `Note` 含 `"OpenCode 对话历史：无法读取对话数据库："`，没有项。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/core/clean/ -run 'TestOpenCode' -v`
Expected: FAIL（`opencodeHistory` / 新字段未定义）

- [ ] **Step 3: 扩展核心结构**

`rule.go`：
- `Rule` 在 `Custom` 字段后加：
```go
	// Delete：非 nil 时不用按路径删除 / Command，改由它在删前复核与 dry-run 之后执行（如删数据库记录）
	Delete func(ctx context.Context, env *Env, it Item) Outcome
```
- `Candidate` 末尾加：
```go
	Key     string    // 可选：规则内唯一键；空 = 用 Path
	Size    int64     // 非 0：直接用作项大小（不再统计路径和 Extra）
	ModTime time.Time // 非零：覆盖项的修改时间
```
- `Item` 在 `Path` 后加 `Key string // 规则内唯一键（如数据库会话）；空 = 用 Path`。

`scan.go` 的 `measure`：
- `Item` 字面量前算 `idPart := env.pretty(c.Path); if c.Key != "" { idPart = c.Key }`，`ID: r.ID + ":" + idPart`，`Key: c.Key`。
- 字面量之后：`if !c.ModTime.IsZero() { item.ModTime = c.ModTime }`。
- 在 `if r.Tool != nil && r.Tool.Estimate != nil ...` 之后、`size, err := diskUsage(ctx, c.Path)` 之前加：
```go
	if c.Size > 0 {
		item.Size = c.Size
		return item, true, ""
	}
```

`remove.go`：
- 加辅助函数：
```go
// candidateKey 是候选在规则内的唯一键：有 Key 用 Key，否则用 Path。
func candidateKey(c Candidate) string {
	if c.Key != "" {
		return c.Key
	}
	return c.Path
}
```
- `runOne` 里构建候选 map 改成 `cands[candidateKey(c)] = c`；查找改成：
```go
	key := it.Path
	if it.Key != "" {
		key = it.Key
	}
	c, ok := cands[key]
```
- 一致性的判断加上 `c.Key != it.Key`；紧接着加：
```go
	if !c.ModTime.IsZero() && !it.ModTime.IsZero() && !c.ModTime.Equal(it.ModTime) {
		return skip(i18n.T("扫描后会话有更新"))
	}
```
- dry-run 返回之后加：
```go
	if rule.Delete != nil {
		o := rule.Delete(workOf(ctx), env, it)
		o.Item = it
		return o
	}
```

`rules.go` 在 `noOpenFiles` 后加（`lsof +D` 只能用于目录，单文件用 `-t -- <path>`）：
```go
// noOpenFile 用 lsof 检查单个文件有没有被进程打开（+D 只能用于目录）。
func noOpenFile(ctx context.Context, env *Env, path string) string {
	qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := env.Run(qctx, "/usr/sbin/lsof", "-t", "--", path)
	if len(strings.TrimSpace(string(out))) > 0 {
		return i18n.T("有程序正在使用这些文件")
	}
	var ee interface{ ExitCode() int }
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
		return i18n.T("无法确认是否有程序正在使用这些文件")
	}
	return ""
}
```

- [ ] **Step 4: 实现 OpenCode 规则**

Create `internal/core/clean/ai_history.go`：
- `var opencodeSessionIDRe = regexp.MustCompile(`^ses_[A-Za-z0-9]+$`)`。
- `opencodeListSQL`：
```sql
SELECT
  s.id AS id,
  COALESCE(s.title, '') AS title,
  s.time_updated AS time_updated,
  (SELECT COUNT(*) FROM session_v2 c WHERE c.parent_id = s.id OR c.fork_session_id = s.id) AS children,
  (
    COALESCE((SELECT SUM(length(CAST(m.data AS BLOB))) FROM session_message m WHERE m.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(p.data AS BLOB))) FROM session_part p WHERE p.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(ie.key AS BLOB)) + COALESCE(length(CAST(ie.value AS BLOB)), 0)) FROM instruction_entry ie WHERE ie.session_id = s.id), 0) +
    COALESCE((SELECT length(CAST(st.initial_values AS BLOB)) + length(CAST(st.current_values AS BLOB)) FROM instruction_state st WHERE st.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(i.payload AS BLOB))) FROM session_inbox i WHERE i.session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(j.output AS BLOB)), 0) + COALESCE(length(CAST(j.error AS BLOB)), 0) + COALESCE(length(CAST(j.recovery AS BLOB)), 0) + COALESCE(length(CAST(j.title AS BLOB)), 0)) FROM job j WHERE j.session_id = s.id OR j.child_session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(a.title AS BLOB)), 0) + COALESCE(length(CAST(a.entry AS BLOB)), 0) + COALESCE(length(CAST(a.url AS BLOB)), 0) + COALESCE(length(CAST(a.manifest AS BLOB)), 0) + COALESCE(length(CAST(a.receipt AS BLOB)), 0)) FROM artifact a WHERE a.session_id = s.id), 0) +
    COALESCE((SELECT SUM(COALESCE(length(CAST(b.metadata AS BLOB)), 0) + COALESCE(length(CAST(b.name AS BLOB)), 0) + b.bytes) FROM blob_v2 b WHERE b.session_id = s.id), 0) +
    COALESCE((SELECT SUM(length(CAST(e.data AS BLOB))) FROM event e WHERE e.aggregate_id = s.id), 0) +
    COALESCE(length(CAST(s.title AS BLOB)), 0) + COALESCE(length(CAST(s.metadata AS BLOB)), 0) + COALESCE(length(CAST(s.summary_diffs AS BLOB)), 0) +
    COALESCE(length(CAST(s.revert AS BLOB)), 0) + COALESCE(length(CAST(s.permission AS BLOB)), 0) + COALESCE(length(CAST(s.agent AS BLOB)), 0) +
    COALESCE(length(CAST(s.model AS BLOB)), 0) + COALESCE(length(CAST(s.directory AS BLOB)), 0) + COALESCE(length(CAST(s.path AS BLOB)), 0) +
    COALESCE(length(CAST(s.share_url AS BLOB)), 0) + COALESCE(length(CAST(s.fork_boundary AS BLOB)), 0) + COALESCE(length(CAST(s.idle_outcome AS BLOB)), 0) +
    COALESCE(length(CAST(s.slug AS BLOB)), 0) + COALESCE(length(CAST(s.version AS BLOB)), 0)
  ) AS size
FROM session_v2 s
WHERE s.time_compacting IS NULL
ORDER BY s.time_updated DESC
```
- `opencodeHistory(ctx, env)`：
  - `dbPath := filepath.Clean(env.expand("~/.local/share/opencode/opencode.db"))`；`os.Lstat` 失败 / 不是普通文件 / 是 symlink / `validatePath(dbPath, env, true) != nil` → `return nil, nil`。
  - `sqlite, err := env.LookPath("sqlite3")`；失败 → `errors.New(i18n.T("没有找到 sqlite3"))`。
  - `out, err := env.Run(ctx, sqlite, "-json", "-cmd", ".timeout 5000", dbPath, opencodeListSQL)`；失败或 `json.Unmarshal` 失败 → `errors.New(i18n.T("无法读取对话数据库：") + err.Error())`；空输出返回 nil。
  - 反序列化到 `[]struct{ ID string `json:"id"`; Title string `json:"title"`; TimeUpdated int64 `json:"time_updated"`; Children int `json:"children"`; Size int64 `json:"size"` }`。
  - 每行：`Size <= 0` 跳过；`!opencodeSessionIDRe.MatchString(ID)` 跳过；`Title` 空则 `time.UnixMilli(TimeUpdated).Local().Format(i18n.T("1月2日 15:04"))`；构造：
```go
c := Candidate{
	Path: dbPath, Key: env.pretty(dbPath) + "#" + row.ID, Target: Whole, Confirm: true,
	Title: title, Group: "OpenCode",
	ModTime: time.UnixMilli(row.TimeUpdated), Size: row.Size,
}
if row.Children > 0 {
	c.Blocked, c.Block = i18n.T("还有子会话"), BlockOther
}
```
- `opencodeDelete(ctx, env, it)`：
  - `id := it.Key[strings.LastIndex(it.Key, "#")+1:]`（没有 `#` 或 `!opencodeSessionIDRe.MatchString(id)` → `Outcome{Status: StatusFailed, Reason: i18n.T("会话编号不合法")}`）。
  - `sqlite, err := env.LookPath("sqlite3")`；失败 → `Outcome{Status: StatusFailed, Reason: i18n.T("没有找到 sqlite3")}`。
  - `before := regularFileSize(it.Path) + regularFileSize(it.Path+"-wal")`；`regularFileSize` 用 `os.Lstat`，非普通文件返回 0。
  - `ctx, cancel := context.WithTimeout(ctx, 2*time.Minute); defer cancel()`；执行 `env.Run(ctx, sqlite, "-cmd", ".bail on", "-cmd", ".timeout 5000", it.Path, opencodeDeleteSQL(id))`。
  - `after := regularFileSize(it.Path) + regularFileSize(it.Path+"-wal")`；`freed := max(before-after, 0)`。
  - 失败 → `Outcome{Status: StatusFailed, Reason: i18n.T("命令失败：") + err.Error(), Freed: freed}`；成功 → `Outcome{Status: StatusDone, Freed: freed}`。
  - `opencodeDeleteSQL(id)`：`strings.ReplaceAll(id, "'", "''")` 后用 `fmt.Sprintf` 生成：
```sql
PRAGMA foreign_keys=ON;
BEGIN IMMEDIATE;
DELETE FROM job WHERE session_id='%[1]s' OR child_session_id='%[1]s';
DELETE FROM automation WHERE session_id='%[1]s';
DELETE FROM artifact WHERE session_id='%[1]s';
DELETE FROM blob_v2 WHERE session_id='%[1]s';
DELETE FROM event_sequence WHERE aggregate_id='%[1]s';
DELETE FROM session_v2 WHERE id='%[1]s';
COMMIT;
PRAGMA wal_checkpoint(TRUNCATE);
VACUUM;
PRAGMA wal_checkpoint(TRUNCATE);
```
- `ai_tools.go` 在 `ai.history.codex` 规则后、`ai.worktrees` 前加：
```go
Rule{
	ID: "ai.history.opencode", Title: i18n.T("OpenCode 对话历史"), Disposal: Permanent, Custom: opencodeHistory,
	Guard: []string{"opencode", "opencode2", "OpenCode"}, PreDelete: noOpenFile, Delete: opencodeDelete,
	Note: i18n.T("从数据库删除并压缩数据库，删除后无法恢复"),
},
```
- i18n（`en.go` / `ko.go` 各加一行，`ko` 用对应译文）：
  - `"OpenCode 对话历史"`: `"OpenCode conversation history"` / `"OpenCode 대화 기록"`
  - `"从数据库删除并压缩数据库，删除后无法恢复"`: `"Deleted from the database and compacted; can't be recovered"` / `"데이터베이스에서 삭제하고 압축해요. 되돌릴 수 없어요"`
  - `"还有子会话"`: `"Has child sessions"` / `"하위 세션이 있음"`
  - `"扫描后会话有更新"`: `"Session changed after scan"` / `"스캔 후 세션이 업데이트됨"`
  - `"没有找到 sqlite3"`: `"sqlite3 not found"` / `"sqlite3를 찾을 수 없어요"`
  - `"无法读取对话数据库："`: `"Can't read conversation database: "` / `"대화 데이터베이스를 읽을 수 없어요: "`
  - `"会话编号不合法"`: `"Invalid session ID"` / `"세션 ID가 올바르지 않아요"`

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/core/clean/ ./internal/i18n/ -run 'TestOpenCode|TestTablesCoverSource|TestFormatVerbs' -v`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add internal/core/clean/rule.go internal/core/clean/scan.go internal/core/clean/remove.go internal/core/clean/rules.go internal/core/clean/ai_history.go internal/core/clean/ai_tools.go internal/core/clean/ai_history_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(clean): 新增 OpenCode 对话历史清理（删库记录并压缩）"
```

---

### Task 2: 其他 agent 历史规则 + Claude/Codex 分组调整（后端）

**Files:**
- Create: `internal/core/clean/ai_agents.go`
- Modify: `internal/core/clean/ai_tools.go`
- Modify: `internal/core/clean/ai_tools_test.go`
- Modify: `internal/i18n/en.go`, `internal/i18n/ko.go`
- Test: Create `internal/core/clean/ai_agents_test.go`

**Interfaces:**
- Consumes: Task 1 的 `Candidate` / `Item` / `Rule.Delete` / `measure` 行为、`newFakeEnv`、`scanAITools`、`itemsByRule`、`Run`。
- Produces:
  - `geminiHistory(ctx context.Context, env *Env) ([]Candidate, error)`
  - `qwenHistory(ctx context.Context, env *Env) ([]Candidate, error)`
  - `copilotHistory(ctx context.Context, env *Env) ([]Candidate, error)`
  - 规则 `ai.history.gemini`、`ai.history.qwen`、`ai.history.copilot`，顺序在 `ai.history.opencode` 之后、`ai.worktrees` 之前。
  - Claude 历史：`Group: "Claude Code"`，`Title: "<mtime 1月2日 15:04> · <project>"`；Codex 历史：`Group: "Codex"`。

- [ ] **Step 1: 写失败的测试 `internal/core/clean/ai_agents_test.go`**

用 `newFakeEnv(t)`、`f.file(t, rel, size)`、`os.WriteFile`、`os.Chtimes` 造数据；文件内容用普通文本。测试函数：

1. `TestGeminiHistoryScanAndRun`：
   - 主文件 `~/.gemini/tmp/proj-1/chats/session-2026-11-01T10-00-abcd.jsonl`，内容第一行 `{"sessionId":"sess-abc_123","projectHash":"x"}\n` 加填充，mtime 固定 `2026-11-01 10:00`。
   - 附带：`~/.gemini/tmp/proj-1/logs/session-sess-abc_123.jsonl`、`~/.gemini/tmp/proj-1/tool-outputs/session-sess-abc_123/out.bin`、`~/.gemini/tmp/proj-1/chats/sess-abc_123/agent.jsonl`（都是普通文件 / 目录，mtime 早于主文件）。
   - 干扰：`chats/notes.txt`、`chats/session-foo.txt`、指向主文件的 symlink `chats/session-link.jsonl`、`~/.gemini/tmp/proj-2` 是普通文件；另建 `~/.gemini/tmp/proj-3/chats/session-legacy.json` 内容 `{"sessionId":"chats","projectHash":"x"}`（保留名，不应带 Extra，但仍列出主文件）。
   - 断言：`ai.history.gemini` 2 项；主文件项 `Group == "Gemini CLI"`、`Title == mtime.Format("1月2日 15:04")`、`Disposal == ToTrash`、`Confirm` 导致 `Default == false`、`Target == Whole`、`Note == "移到废纸篓后可以从废纸篓找回"`、`Extra` 恰好 3 个路径且 `Size == diskUsage(main)+sum(diskUsage(extra))`、`ModTime.Equal(mtime)`；legacy 项 `Extra` 为空；symlink 和干扰文件不在结果里。
   - `f.Env.Finder = false`；`Run` 主文件项 → `StatusDone`；主文件和 3 个附带都移到 `~/.Trash`；干扰文件还在。
2. `TestQwenHistoryScanAndRun`：
   - `~/.qwen/projects/-Users-x-Project-a/chats/11111111-2222-3333-4444-555555555555.jsonl`（mtime 固定）+ 同 stem 的 7 个 sidecar：`.title.json` 内容 `{"version":1,"displayName":"重构清理规则","source":"manual","updatedAt":"2026-11-01T10:00:00.000Z"}`、`.recency.json`、`.prompt-time.json`、`.artifacts.json`、`.attribution.json`、`.branch.json`、`.goal.json`。
   - legacy：`~/.qwen/tmp/projhash/chats/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.jsonl`（无 sidecar，标题用 mtime）。
   - 干扰：`~/.qwen/projects/-Users-x-Project-a/chats/sessions.json`、`notes.jsonl`、`abc.jsonl`、指向主文件的 symlink `.title.json`（另建一个会话 stem 的 symlink sidecar 验证不跟）。
   - 断言：`ai.history.qwen` 2 项；第一项 `Group == "Qwen Code"`、`Title == "重构清理规则"`、`Extra` 为 7 个 sidecar、`Size` 含主文件 + 7 个 sidecar；legacy 项 `Title == mtime.Format("1月2日 15:04")`、`Extra` 为空。
   - 另写一个 `.title.json` 为 `{"version":2,"displayName":"x"}` 的会话，断言标题回退到 mtime。
   - `Run` 第一项 → `StatusDone`，主文件和 7 个 sidecar 进废纸篓，`sessions.json` 等干扰还在。
3. `TestCopilotHistoryScanAndRun`：
   - `~/.copilot/session-state/11111111-2222-3333-4444-555555555555/events.jsonl`（mtime 固定 `2026-11-02 09:30`）、同目录 `workspace.yaml`、`plan.md`；目录本身 mtime 改成更早的时间（`os.Chtimes(dir, old, old)`）。
   - 干扰：`~/.copilot/session-state/22222222-2222-3333-4444-555555555555/workspace.yaml`（没有 `events.jsonl`）、`~/.copilot/session-state/notes.txt`、symlink 目录。
   - 断言：`ai.history.copilot` 1 项；`Path` 是会话目录、`Group == "GitHub Copilot"`、`Title == mtime.Format("1月2日 15:04")`、`ModTime.Equal(events.jsonl mtime)`、`Target == Whole`、`Disposal == ToTrash`；`Run` 后整个目录进废纸篓，干扰还在。
4. 更新 `ai_tools_test.go` 现有断言：`TestClaudeHistoryScan` 里 `Group` 改为 `"Claude Code"`，`Title` 改为 `time.Format("1月2日 15:04") + " · " + project`（1111/6666 项目 `/Users/x/Project/a`，8888 项目 `-Users-x-Project-b`）；`TestCodexHistoryScan` / `TestCodexHistoryRun` 里 `Group` 改为 `"Codex"`。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/core/clean/ -run 'TestGeminiHistory|TestQwenHistory|TestCopilotHistory|TestClaudeHistoryScan|TestCodexHistory' -v`
Expected: FAIL

- [ ] **Step 3: 调整 Claude / Codex 分组**

`ai_tools.go`：
- `claudeHistory` 里 `t := s.info.ModTime().Local().Format(i18n.T("1月2日 15:04"))`；`Title: i18n.Tf("%s · %s", t, project)`，`Group: "Claude Code"`。
- `codexHistory` 里 `Group: "Codex"`。

- [ ] **Step 4: 实现文件型 agent 规则 `internal/core/clean/ai_agents.go`**

公共约束：所有目录项先 `os.Lstat` 确认非 symlink；文件项 `info.Mode().IsRegular()`；目录项 `info.IsDir()`；每个主路径 / Extra 都过 `validatePath(p, env, true)`；`os.ReadDir` 出错（除根目录不存在返回空）向上返回 error；主文件 / 目录的 mtime 用于标题（`Format(i18n.T("1月2日 15:04"))`）。

- `geminiHistory`：
  - 根 `~/.gemini/tmp`，遍历一级项目目录（真实目录），读 `<project>/chats`。
  - 文件名匹配 `session-*.jsonl` 或 `session-*.json`，普通文件。
  - `geminiSessionID(p)`：`os.Open` + `io.LimitReader(f, 4<<10)`，正则 `"sessionId"\s*:\s*"([A-Za-z0-9_-]{1,128})"`；值转小写等于 `chats`/`logs`/`tool-outputs` 时返回空。
  - 有 id 时 Extra 候选：`<project>/logs/session-<id>.jsonl`、`<project>/tool-outputs/session-<id>`、`<project>/chats/<id>`；存在的、非 symlink、`validatePath` 通过的加入 `Extra`。
  - Candidate：`Target: Whole, Confirm: true, Group: "Gemini CLI", Title: mtime 格式化, Note: i18n.T("移到废纸篓后可以从废纸篓找回")`。
- `qwenHistory`：
  - 根：`~/.qwen/projects` 与 `~/.qwen/tmp`；遍历一级目录，读 `<dir>/chats`。
  - 文件名匹配 `^[0-9a-fA-F-]{32,36}\.jsonl$`，普通文件；`stem := strings.TrimSuffix(name, ".jsonl")`。
  - 标题：读 `<chats>/<stem>.title.json`（`Lstat` 普通文件、大小 ≤ 64 KiB、非 symlink），解析 `struct{ Version int `json:"version"`; DisplayName string `json:"displayName"` }`；`Version == 1` 且 `strings.TrimSpace(DisplayName) != ""` 且 rune 数 ≤ 256 时用 `DisplayName`，否则 mtime 格式化。
  - Extra：suffix 列表 `{".title.json", ".recency.json", ".prompt-time.json", ".artifacts.json", ".attribution.json", ".branch.json", ".goal.json"}`，存在的普通文件、非 symlink、`validatePath` 通过才加入。
  - Candidate：`Target: Whole, Confirm: true, Group: "Qwen Code", Note: i18n.T("移到废纸篓后可以从废纸篓找回")`。
- `copilotHistory`：
  - 根 `~/.copilot/session-state`；遍历一级目录（真实目录、非 symlink）；要求 `<dir>/events.jsonl` 是普通文件（非 symlink）。
  - 时间取 `events.jsonl` 的 mtime；Candidate：`Path: dir, Target: Whole, Confirm: true, Group: "GitHub Copilot", Title: mt 格式化, ModTime: mt, Note: i18n.T("移到废纸篓后可以从废纸篓找回")`（目录本身的大小由 `measure` 的 `diskUsage` 统计）。
- `ai_tools.go` 在 `ai.history.opencode` 之后加三条规则：
```go
Rule{ID: "ai.history.gemini", Title: i18n.T("Gemini CLI 对话历史"), Disposal: ToTrash, Custom: geminiHistory,
	Note: i18n.T("移到废纸篓后可以从废纸篓找回")},
Rule{ID: "ai.history.qwen", Title: i18n.T("Qwen Code 对话历史"), Disposal: ToTrash, Custom: qwenHistory,
	Note: i18n.T("移到废纸篓后可以从废纸篓找回")},
Rule{ID: "ai.history.copilot", Title: i18n.T("GitHub Copilot 对话历史"), Disposal: ToTrash, Custom: copilotHistory,
	Note: i18n.T("移到废纸篓后可以从废纸篓找回")},
```
- i18n 增删（`en.go` / `ko.go` 同步）：
  - 新增 `"%s · %s"`: `"%s · %s"` / `"%s · %s"`
  - 新增 `"Gemini CLI 对话历史"`: `"Gemini CLI conversation history"` / `"Gemini CLI 대화 기록"`
  - 新增 `"Qwen Code 对话历史"`: `"Qwen Code conversation history"` / `"Qwen Code 대화 기록"`
  - 新增 `"GitHub Copilot 对话历史"`: `"GitHub Copilot conversation history"` / `"GitHub Copilot 대화 기록"`
  - 删除不再使用的 `"Claude Code · %s"`、`"Codex · %s"` 两行。

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/core/clean/ ./internal/i18n/ -v`
Expected: PASS（含 i18n 的 `TestTablesCoverSource`、`TestFormatVerbs`）

- [ ] **Step 6: 提交**

```bash
git add internal/core/clean/ai_agents.go internal/core/clean/ai_agents_test.go internal/core/clean/ai_tools.go internal/core/clean/ai_tools_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(clean): 对话历史按 agent 分组并支持 Gemini/Qwen/Copilot"
```

---

### Task 3: 界面（默认收起、选中大小、15 天前、确认框）+ 文档

**Files:**
- Modify: `internal/features/clean/ai.go`
- Modify: `internal/features/clean/ai_test.go`
- Modify: `internal/i18n/en.go`, `internal/i18n/ko.go`
- Modify: `README.md`, `README.zh-CN.md`

**Interfaces:**
- Consumes: `core.AIToolRules()`、`core.Item{Disposal, RuleID, Group, Size, ModTime}`、Task 1/2 的规则顺序与 `Disposal`（OpenCode 为 `Permanent`）。
- Produces: `func (m *Module) aiSectionSelectedSize(s aiSection) int64`（`ai.go` 内部辅助）。

- [ ] **Step 1: 更新测试数据与测试 `internal/features/clean/ai_test.go`**

`aiResult()` 改成 15 项：
- 原有 5 个默认勾选缓存 / 旧版本项不变。
- Claude 3 项：`Group` 都是 `"Claude Code"`；`Title` 分别 `"11月6日 10:00 · /Users/test/Project/a"`（10MB，-40 天）、`"12月6日 10:00 · /Users/test/Project/a"`（5MB，-10 天）、`"9月7日 10:00 · /Users/test/Project/b"`（30MB，-100 天）。
- Codex 1 项：`Group` `"Codex"`，`Title` `"重构清理规则"`（20MB，-70 天）。
- 新增 OpenCode 2 项：
  - ID `ai.history.opencode:~/.local/share/opencode/opencode.db#ses_d`，`Title` `"排查构建脚本"`，`Size` 2_000_000，`ModTime` -20 天，`Disposal` 保持 `core.Permanent`，`Group` `"OpenCode"`，`Path` 改回 `"/Users/test/.local/share/opencode/opencode.db"`，`Note` `"从数据库删除并压缩数据库，删除后无法恢复"`。
  - ID `ai.history.opencode:~/.local/share/opencode/opencode.db#ses_e`，`Title` `"12月12日 10:00"`，`Size` 1_000_000，`ModTime` -5 天，其余同上。
- Worktree 2 项不变。历史分区总大小 68.0 MB（45 + 20 + 3），全选可选 12 项（15 项 - 3 个被挡住）。
- 定义常量 `aiHistD = "ai.history.opencode:~/.local/share/opencode/opencode.db#ses_d"`、`aiHistE = "...#ses_e"`。

更新现有测试：
- `TestAIResultsView`：
  - 初始：`"68.0 MB"`、`"旧会话：文件型的移到废纸篓，数据库里的直接删除"`、`"15 天前"`、`"30 天前"`、`"60 天前"`、`"90 天前"`、`"Claude Code"`、`"Codex"`、`"OpenCode"`、`"已选 0/3"`、`"已选 0/1"`、`"已选 0/2"`、`"已选 2/2 · 2.40 GB"`、`"已选 3/5 · 13.5 MB"`；初始不应出现 `"11月6日 10:00 · /Users/test/Project/a"`、`"重构清理规则"`、`"排查构建脚本"`（全部收起）。
  - 点 `"展开 Claude Code"` 后出现 `"11月6日 10:00 · /Users/test/Project/a"` 等；点 `"展开 Codex"` 出现 `"重构清理规则"`；点 `"展开 OpenCode"` 出现 `"排查构建脚本"`、`"12月12日 10:00"`、`"~/.local/share/opencode/opencode.db#ses_d"`。
- `TestAIQuickSelectChips`：
  - `15 天前`：选中 `aiHistA`、`aiHistC`、`aiHistX`、`aiHistD`（4 项 62.0 MB，含永久删除项 → 按钮 `"清理 · 62.0 MB"`）；不选 `aiHistB`、`aiHistE`；分区标题 `"62.0 MB / 68.0 MB"`；分组行 `"已选 2/3 · 40.0 MB"`、`"已选 1/1 · 20.0 MB"`、`"已选 1/2 · 2.00 MB"`；再点 `15 天前` 取消 → 0 项，分区标题回到 `"68.0 MB"`。
  - `30 天前`：3 项（A、C、X）60.0 MB，全部 ToTrash → `"移到废纸篓 · 60.0 MB"`，分区标题 `"60.0 MB / 68.0 MB"`，OpenCode 分组 `"已选 0/2"`。
  - `60 天前`：2 项 50.0 MB；`90 天前`：1 项 30.0 MB；再点取消行为不变。
  - 手动取消：先点 `"展开 Claude Code"`，再点 `"勾选 11月6日 10:00 · /Users/test/Project/a"`，清掉 chip 且只剩 C、X、D；推荐 + 30 天前 = 8 项不变。
- `TestAIConfirmDialogAndDone`：
  - 默认确认框不变（5 项 2.41 GB）。
  - 全移到废纸篓：清空 → `60 天前` → `"已选 3 项"`、`"移到废纸篓 · 60.0 MB"` → 对话框标题 `"移到废纸篓 3 项？"`、`"移到废纸篓 3 项（60.0 MB）：对话历史，需要时可以从废纸篓找回。"`。
  - 混合：推荐 + `15 天前` + 勾选 fix-login → 10 项，按钮 `"清理 · 2.48 GB"`；对话框 `"清理 10 项？"`、`"将释放约 2.48 GB"`、`"永久删除 3 项（13.5 MB）：都是可以重新生成的缓存，不进废纸篓，删除后无法恢复。"`、`"永久删除 1 项（2.00 MB）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。"`、`"移到废纸篓 5 项（2.46 GB）：旧版本和对话历史，需要时可以从废纸篓找回。"`、`"移除 1 个 Worktree（8.00 MB）：..."`。
- `TestHistoryOlderThan`：循环加 `15`（`[]int{15, 30, 60, 90}`）。
- `TestAISelectionControls`：全选后 12 项；后续计数相应更新。
- `TestAIMixedCacheRowSelection`：选中 2 项时分组行显示 `"已选 2/4 · 7.00 KB"`，清空后 `"已选 0/4"`。

新增测试：
- `TestAIHistoryCollapsedByDefault`：只用 Claude 历史项的 fixture 验证 `"旧会话移到废纸篓，需要时可以找回"`；点 `"展开 Claude Code"` 才出现会话行。
- `TestAIOpenCodeOnlyConfirm`：fixture 只含 OpenCode 项（一个永久删除项 2MB、一个 ToTrash 文件型历史项 10MB，Group 都 `"OpenCode"`）：点 `"展开 OpenCode"` 后勾选永久项 → 对话框 `"清理 1 项？"` 且只有 permHist 行、没有「移到废纸篓」行；再勾选文件型项 → `"清理 2 项？"`，permHist 和 trash 两行都在；确认后清理清单包含 OpenCode 项 ID。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/features/clean/ -run 'TestAI|TestHistoryOlderThan' -v`
Expected: FAIL

- [ ] **Step 3: 改 `internal/features/clean/ai.go`**

- `groupAIGroups`：注释改为「按 Item.Group 首次出现顺序分组；allOpen 为 false 时全部默认收起」，`defOpen: allOpen`（去掉 `|| len(out) == 0`）。
- `aiSections` 历史分区：
```go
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
```
  分区说明：
```go
histNote := i18n.T("旧会话移到废纸篓，需要时可以找回")
for _, it := range histItems {
	if it.Disposal != core.ToTrash {
		histNote = i18n.T("旧会话：文件型的移到废纸篓，数据库里的直接删除")
		break
	}
}
```
- 新增：
```go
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
```
- `aiSectionView`：
  - 头部右侧大小：`sizeText := kit.HumanSize(s.total)`；`if picked := m.aiSectionSelectedSize(s); picked > 0 { if selText := kit.HumanSize(picked); selText != sizeText { sizeText = i18n.Tf("%s / %s", selText, sizeText) } }`；显示 `sizeText`。
  - chips 改为 `[]int{15, 30, 60, 90}`。
- `aiGroupRow`：算 `picked` 时同时累加 `pickedSize`（只累加 `items` 里选中的）；文案：
```go
label := i18n.Tf("已选 %d/%d", picked, len(all))
if picked > 0 {
	label = i18n.Tf("已选 %d/%d · %s", picked, len(all), kit.HumanSize(pickedSize))
}
```
- `aiConfirmDialog`：
  - 分类增加 `permHist []core.Item`：`case strings.HasPrefix(it.RuleID, "ai.history."): permHist = append(permHist, it)`（放在 `ToTrash` 之后、`default` 之前；`Command` 分支仍在最前）。
  - 标题条件改为 `if len(perm) == 0 && len(cmds) == 0 && len(permHist) == 0`。
  - 在 `perm` 行后加：
```go
if len(permHist) > 0 {
	line(i18n.Tf("永久删除 %d 项（%s）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。", len(permHist), kit.HumanSize(sizeOf(permHist))), t.Text)
}
```
- i18n（`en.go` / `ko.go` 同步新增）：
  - `"%s / %s"`: `"%s / %s"` / `"%s / %s"`
  - `"已选 %d/%d · %s"`: `"%d/%d selected · %s"` / `"%d/%d 선택 · %s"`
  - `"旧会话：文件型的移到废纸篓，数据库里的直接删除"`: `"Old sessions: file-based ones go to the Trash; database ones are deleted directly"` / `"오래된 세션: 파일 형식은 휴지통으로, 데이터베이스는 바로 삭제해요"`
  - `"永久删除 %d 项（%s）：对话历史在数据库里，会直接删除并压缩数据库，不进废纸篓，删除后无法恢复。"`: `"Permanently deletes %d items (%s): conversation history in the database is deleted and the database is compacted; it skips the Trash and can't be recovered."` / `"%d개 항목(%s)을 영구 삭제해요. 데이터베이스의 대화 기록을 삭제하고 데이터베이스를 압축해요. 휴지통을 거치지 않고, 지우면 되돌릴 수 없어요."`

- [ ] **Step 4: 更新 README**

- `README.md` 第 26 行：把「conversation history (with 30 / 60 / 90 day quick picks) for Claude Code and Codex」改成「conversation history (with 15 / 30 / 60 / 90 day quick picks) for Claude Code, Codex, OpenCode, Gemini CLI, Qwen Code, and GitHub Copilot」。
- `README.zh-CN.md` 第 26 行：改成「可以清理 Claude Code 和 Codex 的旧版本，以及 Claude Code、Codex、OpenCode、Gemini CLI、Qwen Code 和 GitHub Copilot 的对话历史（15 / 30 / 60 / 90 天快捷选择；OpenCode 直接删数据库记录并压缩），Claude Code、Codex 和 Magpie 的缓存与临时文件，以及 AI 工具创建的 Worktree。」

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/features/clean/ ./internal/i18n/ ./internal/core/clean/ -v`
Expected: PASS

- [ ] **Step 6: 全量检查并提交**

Run: `gofmt -l internal cmd; go vet ./...; go build ./...; go test ./...`
Expected: 无输出 / 全部 PASS（若仓库里其他工作流的测试失败，先确认与本次改动无关并在报告里写明）

```bash
git add internal/features/clean/ai.go internal/features/clean/ai_test.go internal/i18n/en.go internal/i18n/ko.go README.md README.zh-CN.md
git commit -m "feat(clean): 对话历史默认收起、按 agent 分组并显示选中大小"
```
