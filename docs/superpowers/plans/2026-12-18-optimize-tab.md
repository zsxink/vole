# 「优化」tab（系统维护）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把隐藏的「优化」tab 加回来：用纯 Go 移植 Mole `mo optimize` 的 19 个系统维护任务（含 5 个管理员任务），检查只读、逐项勾选、确认后执行、结果写日志。

**Architecture:** `internal/core/optimize` 是不依赖 UI 的后端：`Env` 抽象命令/时间/家目录，`catalog` 固定 19 项任务，每项通过 `register(id, impl{check, run, admin})` 注册；`CheckAll` 并发只读检查，`Run` 逐项复核后执行非管理员任务，并把选中的管理员任务拼成一个 `osascript … with administrator privileges` 脚本批量执行（复用 `leftovers.RunAdminScript`）。`internal/features/optimize` 是「清理」同款阶段状态机（home → checking → results → running → done）+ 整页结果视图。

**Tech Stack:** Go 1.27.3、`github.com/egoist/mygo` v0.11.1、`golang.org/x/sys/unix`（已有依赖）、macOS 自带命令行工具（绝对路径调用）、`fsops`（CheckPath/IdentityOf/RemoveAllWritable/DiskUsage/OpLog）、`leftovers.RunAdminScript`、`i18n`、`kit`、`task.Runner`。

**Spec:** `docs/superpowers/specs/2026-12-18-optimize-tab-design.md`（下文「设计」均指该文档；任务里的每个 Note 原文、阈值、命令参数都以它为准，两者冲突时以本计划的精确值为准）。

## Global Constraints

- 每个新 `.go` 文件第一行是 `// SPDX-License-Identifier: GPL-3.0-only`。
- 不新增第三方依赖；只用标准库、`golang.org/x/sys/unix` 和仓库已有包。
- 所有界面文案和 `core/optimize` 的 `Note` 都走 `i18n.T(...)` / `i18n.Tf(...)` 字面量；每个任务结束前必须在 `internal/i18n/en.go`、`ko.go` 补齐本任务新增文案（已存在的 key 直接复用，不要重复写——map 字面量重复 key 编译失败），并跑 `go test ./internal/i18n` 通过。
- 检查阶段只读：不写文件、不改 defaults、`sqlite3` 查询必须带 `-readonly`。
- 删除类任务：目标只来自固定目录 + 命名模式；删除前逐个 `fsops.CheckPath(p, env.Home)`、比对 `fsops.IdentityOf` 的 `Identity`（dev/inode/类型）、不跟随 symlink（`Lstat` 非普通文件/目录的跳过）、`fsops.RemoveAllWritable` 删除。不复用 `clean.protectedName`。只有 `fix_broken_configs` 排除 `com.apple.*` 偏好文件。
- 外部命令一律绝对路径（清单见设计「通用规则」），`plutil` 固定 `/usr/bin/plutil`。超时：quick 2s、short 3s、medium 5s、pkg cleanup 20s、disk verify 30s；单任务检查总预算 15s（`hintScan`）。
- 管理员脚本：一次 `RunAdmin` 批量执行；片段只含闭集/数字参数和固定命令；每项恰好输出一行 `VOLE:<id>:OK`、`VOLE:<id>:SKIP:<code>` 或 `VOLE:<id>:FAIL`；脚本始终以 `exit 0` 结束；界面文字不进脚本，`<code>` 用稳定英文 token（目前只有 `mdns_signal_refused`）。
- 日志：`fsops.NewOpLog(env.LogDir, env.Now())`，动作 `optimize`；开始行状态 `开始`、原因 `N 项`；每项一行状态用 `string(o.Status)`（英文 token）、大小 `o.Freed/1024`、规则/路径列为空、原因 `o.Note`；结束行状态 `结束`、大小 `rep.Freed/1024`、原因 `释放 %d KB`。
- 不改 `third_party/`；不改 `vole-fan-helper`；不新增 LaunchDaemon；不改 `internal/features/soon`。
- 界面测试一律用假 Backend，绝不碰本机。

## Review Focus

1. **扫描后到执行前目标变化**：saved state 变新、损坏 plist 被修好、Spotlight 规则被改、删除目标被换成 symlink/别的 inode → 复核后跳过或拒绝，绝不误删。（Task 1 `TestRunRechecksAndSkipsStale`；Task 2 `TestSavedStateRunRejectsReplaced`；Task 4 `TestSpotlightRunRejectsChangedRules`、`TestRemoveVerifiedGuards`）
2. **命令输出解析边界**：命令超时/非 0/混入 stderr/plutil 批处理部分失败/管理员标记行前后有杂音 → 不崩溃、不误判 OK，不确定就保留或失败。（Task 1 `TestParseAdminOutput`、`TestRunAdminMissingMarker`；Task 3 `TestSQLiteVacuumCheckQueryFailure`；Task 4 `TestSpotlightCheckCorruptPlist`；Task 6 `TestDiskVerify`）
3. **不可读/受权限保护的文件**：偏好 plist 不可读、通知/知识库 DB 权限错误、共享文件列表目录无权限 → 保留并给 `unavailable`/`failed` 说明，不当作损坏删除。（Task 2 `TestFixBrokenConfigsSkipsUnreadable`；Task 3 `TestNotificationPermissionDenied`、`TestCoreDuetPermissionDenied`；Task 4 `TestSharedFileListPermissionDenied`）
4. **并发检查与取消语义**：19 项并发检查互不阻塞、取消检查回首屏；取消执行时当前项做完就停，剩余（含管理员）标 `canceled`、不弹密码框。（Task 1 `TestCheckAllCanceled`、`TestRunCanceled`；Task 7 `TestCheckCancel`、`TestRunCancel`）
5. **管理员授权被取消或部分失败**：osascript 弹窗取消 → 本批管理员任务全部 `skipped`、用户级已执行结果保留；缺标记 → `failed`；未知 SKIP code 退回通用文案。（Task 1 `TestRunAdminDenied`、`TestRunAdminMissingMarker`、`TestParseAdminOutput`；Task 5 `TestAdminScripts`）

---

## File Structure

- `internal/core/optimize/env.go` — `Env`、`DefaultEnv`、`runTimeout`/`sleep`/`expand`/`pretty`/`humanSize`/`capDetail`。
- `internal/core/optimize/catalog.go` — `Task`/`Group`/`Status`/`Check`/`Outcome`/`Report` 类型、19 项 catalog、`Tasks`/`TaskByID`/`Order`、`impl` 注册表。
- `internal/core/optimize/check.go` — `CheckAll`。
- `internal/core/optimize/run.go` — `Run`（复核、执行、管理员批处理、日志）。
- `internal/core/optimize/admin.go` — `adminScript`/`parseAdminOutput`/`adminSkipNote`/`shellQuote`。
- `internal/core/optimize/apps.go` — 已装 app 扫描与匹配（`installedApps`/`appMetas`/`appMatchesID`/`appNameMatches`/`bundleInstalled`/`parentID`）。
- `internal/core/optimize/tasks_files.go` — `cache_refresh`、`saved_state_cleanup`、`fix_broken_configs`。
- `internal/core/optimize/tasks_db.go` — `sqlite_vacuum`、`quarantine_cleanup`、`notification_cleanup`、`coreduet_cleanup`。
- `internal/core/optimize/tasks_prefs.go` — `prevent_network_dsstore`、`legacy_overrides_audit`、`spotlight_orphan_rules_cleanup`、`shared_file_list_repair`。
- `internal/core/optimize/tasks_admin.go` — 5 个管理员任务 + `vpnStatus`。
- `internal/core/optimize/tasks_audit.go` — `disk_verify`、`login_items_audit`、`launch_agents_cleanup`。
- `internal/core/optimize/optimize_test.go` — 假 Env `harness` + Task 1 测试；`tasks_*_test.go` 各任务测试。
- `internal/features/optimize/module.go` — `Backend`、`NewBackend`、`Module` 状态机（无渲染）。
- `internal/features/optimize/view.go` — 首屏/检查中/结果页/确认框/执行中/完成页。
- `internal/features/optimize/module_test.go`、`view_test.go` — 假 Backend 的流程与界面测试。
- `internal/app/app.go` — 注册 `optimize` 模块。
- `internal/i18n/en.go`、`ko.go` — 各任务随代码补齐译文。
- `README.md`、`README.zh-CN.md` — 功能列表加一条。

> 设计里的 `tasks_user.go` 拆成 `tasks_files.go` / `tasks_db.go` / `tasks_prefs.go` 三个聚焦文件；检查函数叫 `CheckAll`（避免和 `Check` 类型重名）。

---

### Task 1: core/optimize 骨架（Env、catalog、CheckAll/Run 编排、管理员批处理、日志）

**Files:**
- Create: `internal/core/optimize/env.go`, `catalog.go`, `check.go`, `run.go`, `admin.go`, `optimize_test.go`
- Modify: `internal/i18n/en.go`, `internal/i18n/ko.go`

**Interfaces:**
- Produces（后续任务都依赖这些精确签名）:
  - `type Env struct { Home, LogDir string; UID int; DailyLogPath string; AppRoots []string; Now func() time.Time; LookPath func(name string) (string, error); Run func(ctx context.Context, name string, args ...string) (stdout []byte, exit int, err error); RunAdmin func(ctx context.Context, script string) ([]byte, error); Sleep func(ctx context.Context, d time.Duration) }`
  - `func DefaultEnv() (*Env, error)`；`func (e *Env) expand(p string) string`；`func (e *Env) pretty(p string) string`；`func (e *Env) runTimeout(ctx context.Context, d time.Duration, name string, args ...string) ([]byte, int, error)`；`func (e *Env) sleep(ctx context.Context, d time.Duration)`；`func runCmd(ctx context.Context, name string, args ...string) ([]byte, int, error)`；`func humanSize(n int64) string`；`func capDetail(list []string, max int) []string`
  - `type Group string`，`GroupUser="user"`、`GroupAdmin="admin"`、`GroupAudit="audit"`
  - `type Task struct { ID string; Group Group; Default bool; Actionable bool }`
  - `type Status string`，`StatusReady="ready"`、`StatusApplied="applied"`、`StatusUnchanged="unchanged"`、`StatusSkipped="skipped"`、`StatusUnavailable="unavailable"`、`StatusAttention="attention"`、`StatusFailed="failed"`、`StatusCanceled="canceled"`；`func (s Status) Label() string`
  - `type fileID struct { path string; ident fsops.Identity; size int64 }`
  - `type Check struct { Task Task; Status Status; Size int64; Note string; Detail []string; snapshot string; files []fileID }`
  - `type Outcome struct { Check Check; Status Status; Freed int64; Note string }`
  - `type Report struct { Outcomes []Outcome; Freed int64; Canceled bool; LogErr error }`
  - `type CheckOptions struct { Progress func(taskID string, done bool) }`；`type RunOptions struct { Progress func(done, total int, o Outcome) }`
  - `type impl struct { check func(ctx context.Context, env *Env) Check; run func(ctx context.Context, env *Env, c Check) Outcome; admin func(env *Env, c Check) (string, error) }`
  - `func register(id string, im impl)`；`func Tasks() []Task`；`func TaskByID(id string) (Task, bool)`；`func Order(checks []Check) []Check`；`func CheckAll(ctx context.Context, env *Env, opts CheckOptions) ([]Check, error)`；`func Run(ctx context.Context, env *Env, checks []Check, opts RunOptions) *Report`
  - `func adminScript(snippets []string) string`；`type adminResult struct { status, code string }`；`func parseAdminOutput(out []byte, ids []string) map[string]adminResult`；`func adminSkipNote(code string) string`；`func shellQuote(s string) string`
  - 测试支撑（`optimize_test.go`，后续测试共用）：`type harness`，`func newHarness(t *testing.T) *harness`，`func (h *harness) on(name string, fn func(args []string) (string, int, error))`，`func (h *harness) reply(name, out string, exit int)`，`func (h *harness) write(rel, content string) string`，`func (h *harness) mkdir(rel string) string`，`func (h *harness) calls(name string) []fakeCmd`，`func (h *harness) advance(d time.Duration)`；字段 `env *Env`、`adminReply func(script string) (string, error)`、`tools map[string]string`、`admin []string`、`sleeps []time.Duration`；`type fakeCmd struct { name string; args []string }`；`func override(t *testing.T, id string, im impl)`。

- [ ] **Step 1: Write the failing test**（`internal/core/optimize/optimize_test.go`）

  harness 行为：`newHarness` 用 `t.TempDir()` 当家目录，`now = 2026-12-18 10:00`（本地时区），`LogDir = home/Library/Logs/Vole`，`UID = 501`，`DailyLogPath = home/var/log/daily.out`，`AppRoots = []string{home/Applications}`（建好目录）。`Run` 把 `filepath.Base(name)` 记进 `cmds`，按 `respond[basename]` 响应；未预设的命令返回 `nil, 127, fmt.Errorf("unexpected command: %s", name)`。`RunAdmin` 把脚本记进 `admin` 后调 `adminReply`（nil 时返回 `"", nil`）。`LookPath` 查 `tools`，没有就返回 `os.ErrNotExist`。`Sleep` 把时长记进 `sleeps`。`Now` 与 `advance` 用同一把锁读写 `now`。`write` 自动建父目录、写 `0644`、返回绝对路径；`mkdir` 返回绝对路径；`calls` 返回按 basename 过滤的副本。`override` 备份并替换 `impls[id]`，`t.Cleanup` 恢复。

```go
func TestCatalog(t *testing.T) {
	tasks := Tasks()
	if len(tasks) != 19 { t.Fatalf("任务数 = %d，要 19", len(tasks)) }
	want := []string{"cache_refresh", "saved_state_cleanup", "fix_broken_configs", "network_optimization", "sqlite_vacuum", "prevent_network_dsstore", "legacy_overrides_audit", "network_stack_optimize", "disk_permissions_repair", "spotlight_index_optimize", "spotlight_orphan_rules_cleanup", "periodic_maintenance", "shared_file_list_repair", "disk_verify", "login_items_audit", "quarantine_cleanup", "launch_agents_cleanup", "notification_cleanup", "coreduet_cleanup"}
	for i, id := range want {
		if tasks[i].ID != id { t.Fatalf("第 %d 项 = %q，要 %q", i+1, tasks[i].ID, id) }
	}
	groups := map[Group]int{}
	var defaults []string
	for _, task := range tasks {
		groups[task.Group]++
		if task.Default { defaults = append(defaults, task.ID) }
		if !task.Actionable && task.ID != "login_items_audit" && task.ID != "launch_agents_cleanup" {
			t.Errorf("%s 应该可勾选", task.ID)
		}
	}
	if groups[GroupUser] != 11 || groups[GroupAdmin] != 5 || groups[GroupAudit] != 3 { t.Fatalf("分组计数 = %v", groups) }
	if strings.Join(defaults, ",") != "cache_refresh,sqlite_vacuum,prevent_network_dsstore,legacy_overrides_audit,spotlight_orphan_rules_cleanup" { t.Fatalf("默认勾选 = %v", defaults) }
	if d, ok := TaskByID("disk_verify"); !ok || !d.Actionable || d.Default { t.Fatalf("disk_verify = %+v", d) }
	for _, s := range []Status{StatusReady, StatusApplied, StatusUnchanged, StatusSkipped, StatusUnavailable, StatusAttention, StatusFailed, StatusCanceled} {
		if s.Label() == "" || s.Label() == string(s) { t.Fatalf("%s 没有译文标签", s) }
	}
}

func TestOrder(t *testing.T) {
	task := func(id string) Task { tk, _ := TaskByID(id); return tk }
	checks := []Check{
		{Task: task("sqlite_vacuum"), Status: StatusUnchanged},
		{Task: task("network_stack_optimize"), Status: StatusReady},
		{Task: task("disk_verify"), Status: StatusReady},
		{Task: task("network_optimization"), Status: StatusReady},
		{Task: task("cache_refresh"), Status: StatusReady},
		{Task: task("login_items_audit"), Status: StatusAttention},
		{Task: task("saved_state_cleanup"), Status: StatusReady},
	}
	var ids []string
	for _, c := range Order(checks) { ids = append(ids, c.Task.ID) }
	want := "cache_refresh,saved_state_cleanup,disk_verify,network_optimization,network_stack_optimize"
	if strings.Join(ids, ",") != want { t.Fatalf("Order = %v，要 %s", ids, want) }
}

func TestCheckAll(t *testing.T) {
	h := newHarness(t)
	override(t, "cache_refresh", impl{check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady, Size: 10} }})
	override(t, "saved_state_cleanup", impl{check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusUnchanged} }})
	var mu sync.Mutex
	var events []string
	checks, err := CheckAll(context.Background(), h.env, CheckOptions{Progress: func(id string, done bool) {
		mu.Lock(); defer mu.Unlock()
		events = append(events, fmt.Sprintf("%s:%v", id, done))
	}})
	if err != nil { t.Fatal(err) }
	if len(checks) != 19 { t.Fatalf("检查数 = %d", len(checks)) }
	if checks[0].Task.ID != "cache_refresh" || checks[0].Status != StatusReady || checks[1].Task.ID != "saved_state_cleanup" || checks[1].Status != StatusUnchanged { t.Fatalf("前两项 = %+v", checks[:2]) }
	for _, id := range []string{"cache_refresh", "saved_state_cleanup"} {
		if !slices.Contains(events, id+":false") || !slices.Contains(events, id+":true") { t.Fatalf("进度事件缺 %s: %v", id, events) }
	}
}

func TestCheckAllCanceled(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background()); cancel()
	if _, err := CheckAll(ctx, h.env, CheckOptions{}); !errors.Is(err, context.Canceled) { t.Fatalf("err = %v，要 context.Canceled", err) }
}

func TestRunRechecksAndSkipsStale(t *testing.T) {
	h := newHarness(t)
	ran := false
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusUnchanged, Note: "已经不存在"} },
		run:   func(ctx context.Context, env *Env, c Check) Outcome { ran = true; return Outcome{Status: StatusApplied} },
	})
	task, _ := TaskByID("cache_refresh")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if ran { t.Fatal("复核不是 ready 时不应执行") }
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != "已经不存在" { t.Fatalf("outcomes = %+v", rep.Outcomes) }
	if rep.Freed != 0 || rep.Canceled { t.Fatalf("report = %+v", rep) }
}

func TestRunAdminBatchAndLog(t *testing.T) {
	h := newHarness(t)
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run:   func(ctx context.Context, env *Env, c Check) Outcome { return Outcome{Status: StatusApplied, Freed: 2048} },
	})
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady, snapshot: "com.apple.mDNSResponder"} },
		admin: func(env *Env, c Check) (string, error) { return "echo NET-" + c.snapshot, nil },
	})
	override(t, "network_stack_optimize", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo STACK", nil },
	})
	h.adminReply = func(script string) (string, error) { return "noise\nVOLE:network_optimization:OK\nVOLE:network_stack_optimize:SKIP:mdns_signal_refused\n", nil }
	adminOpt, _ := TaskByID("network_optimization"); stackOpt, _ := TaskByID("network_stack_optimize"); cache, _ := TaskByID("cache_refresh")
	var progress []string
	rep := Run(context.Background(), h.env, []Check{
		{Task: stackOpt, Status: StatusReady}, {Task: adminOpt, Status: StatusReady}, {Task: cache, Status: StatusReady},
	}, RunOptions{Progress: func(done, total int, o Outcome) { progress = append(progress, fmt.Sprintf("%d/%d:%s:%s", done, total, o.Check.Task.ID, o.Status)) }})
	want := "1/3:cache_refresh:applied,2/3:network_optimization:applied,3/3:network_stack_optimize:skipped"
	if strings.Join(progress, ",") != want { t.Fatalf("progress = %v", progress) }
	if len(h.admin) != 1 { t.Fatalf("RunAdmin 调用 %d 次", len(h.admin)) }
	for _, s := range []string{"#!/bin/sh", "echo NET-com.apple.mDNSResponder", "echo STACK", "exit 0"} {
		if !strings.Contains(h.admin[0], s) { t.Fatalf("脚本缺 %q：%q", s, h.admin[0]) }
	}
	if rep.Outcomes[2].Note != adminSkipNote("mdns_signal_refused") || rep.Freed != 2048 { t.Fatalf("report = %+v", rep) }
	raw, err := os.ReadFile(filepath.Join(h.env.LogDir, "operations.log"))
	if err != nil { t.Fatal(err) }
	for _, s := range []string{"optimize", "开始", "cache_refresh", "applied", "network_stack_optimize", "结束"} {
		if !strings.Contains(string(raw), s) { t.Fatalf("日志缺 %q：%s", s, raw) }
	}
	if rep.LogErr != nil { t.Fatalf("LogErr = %v", rep.LogErr) }
}

func TestRunAdminDenied(t *testing.T) {
	h := newHarness(t)
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo X", nil },
	})
	h.adminReply = func(string) (string, error) { return "", errors.New("User canceled") }
	task, _ := TaskByID("network_optimization")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != i18n.T("未获得管理员权限（已取消）") { t.Fatalf("outcome = %+v", rep.Outcomes[0]) }
}

func TestRunAdminMissingMarker(t *testing.T) {
	h := newHarness(t)
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo X", nil },
	})
	task, _ := TaskByID("network_optimization")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if rep.Outcomes[0].Status != StatusFailed || rep.Outcomes[0].Note != i18n.T("没有收到结果") { t.Fatalf("outcome = %+v", rep.Outcomes[0]) }
}

func TestRunCanceled(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run:   func(ctx context.Context, env *Env, c Check) Outcome { cancel(); return Outcome{Status: StatusApplied, Freed: 1} },
	})
	override(t, "saved_state_cleanup", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run:   func(ctx context.Context, env *Env, c Check) Outcome { t.Fatal("取消后不应再执行"); return Outcome{} },
	})
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { t.Fatal("取消后不应弹管理员框"); return "", nil },
	})
	t1, _ := TaskByID("cache_refresh"); t2, _ := TaskByID("saved_state_cleanup"); t3, _ := TaskByID("network_optimization")
	rep := Run(ctx, h.env, []Check{{Task: t1, Status: StatusReady}, {Task: t2, Status: StatusReady}, {Task: t3, Status: StatusReady}}, RunOptions{})
	if !rep.Canceled || len(rep.Outcomes) != 3 { t.Fatalf("report = %+v", rep) }
	if rep.Outcomes[0].Status != StatusApplied { t.Fatalf("第一项应完成：%+v", rep.Outcomes[0]) }
	for _, o := range rep.Outcomes[1:] {
		if o.Status != StatusCanceled || o.Note != i18n.T("用户取消") { t.Fatalf("剩余项 = %+v", o) }
	}
	if len(h.admin) != 0 { t.Fatal("不应运行管理员脚本") }
}

func TestParseAdminOutput(t *testing.T) {
	res := parseAdminOutput([]byte("noise\r\nVOLE:network_optimization:OK\nVOLE:network_stack_optimize:SKIP:mdns_signal_refused\nVOLE:periodic_maintenance:FAIL\nVOLE:other:OK\nVOLE:bad\n"), []string{"network_optimization", "network_stack_optimize", "periodic_maintenance"})
	if res["network_optimization"].status != "OK" || res["network_stack_optimize"].status != "SKIP" || res["network_stack_optimize"].code != "mdns_signal_refused" || res["periodic_maintenance"].status != "FAIL" { t.Fatalf("res = %+v", res) }
	if _, ok := res["other"]; ok { t.Fatal("未知 id 不应解析") }
	if adminSkipNote("unknown_code") != i18n.T("已跳过") { t.Fatalf("未知 code = %q", adminSkipNote("unknown_code")) }
	if adminScript([]string{"echo a", "echo b\n"}) != "#!/bin/sh\necho a\necho b\nexit 0\n" { t.Fatalf("script = %q", adminScript([]string{"echo a", "echo b\n"})) }
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize`
  Expected: 编译失败，提示 `undefined: newHarness`、`undefined: Env`、`undefined: Task` 等。

- [ ] **Step 3: Implement**（5 个文件）

  - `env.go`：按 Interfaces 定义 `Env` 等。`DefaultEnv` 用 `os.UserHomeDir()`，`LogDir = filepath.Join(home, "Library", "Logs", "Vole")`，`UID = os.Getuid()`，`DailyLogPath = "/var/log/daily.out"`，`AppRoots = []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications"}`，`Now = time.Now`，`LookPath = lookPath`（依次查 `/usr/bin`、`/bin`、`/usr/sbin`、`/sbin`、`/usr/libexec` 下的可执行普通文件，找不到返回 `fs.ErrNotExist`），`Run = runCmd`，`RunAdmin = leftovers.RunAdminScript`，`Sleep = sleepCtx`。`runCmd` 用 `exec.CommandContext` + `CombinedOutput()`；`err == nil` → `(out, 0, nil)`；`ctx.Err() != nil` → `(out, -1, ctx.Err())`；`*exec.ExitError` → `(out, ee.ExitCode(), nil)`；其他 → `(out, -1, err)`。`runTimeout` 用 `context.WithTimeout` 包一层再调 `e.Run`；`e.sleep` 为 nil 时用 `time.After` + `select ctx.Done()`。`humanSize` 同 `kit.HumanSize`（1000 进制，`<1000` 为 `"%d B"`，`>=100` 用 `%.0f`、`>=10` 用 `%.1f`、否则 `%.2f`）。`capDetail` 超过 `max` 时截到 `max` 条并追加 `i18n.Tf("…等 %d 项", len(list))`（N 为总数）。
  - `catalog.go`：按 `TestCatalog` 的顺序和分组写 `catalog` 切片（`Default: true` 只有 5 项；`login_items_audit`、`launch_agents_cleanup` 的 `Actionable` 为 false，其余 true）。`Tasks()` 返回副本；`TaskByID` 线性查找；`Status.Label()` 用 `switch` + `i18n.T` 字面量（`可执行`/`已优化`/`无需处理`/`跳过`/`不可用`/`需要注意`/`失败`/`已取消`，默认返回 `string(s)`）。`impls = map[string]impl{}`、`register` 直接赋值。`Order`：过滤 `Task.Actionable && Status == StatusReady`，按 `Group == GroupAdmin` 分成两组，组内按 `catalog` 下标稳定排序，返回非管理员在前 + 管理员在后。
  - `check.go`：`CheckAll` 为每项起一个 goroutine：`opts.Progress(id, false)` → 查 `impls[id]`（缺失或 `check == nil` 返回 `Check{Status: StatusFailed, Note: i18n.T("任务未实现")}`）→ 调 `im.check(ctx, env)` → 设 `c.Task = task` → 写回 `out[i]` → `opts.Progress(id, true)`；`wg.Wait()` 后若 `ctx.Err() != nil` 返回 `nil, ctx.Err()`，否则返回 `out`。
  - `admin.go`：`adminScript` = `"#!/bin/sh\n"` + 每个片段（不足换行补一个）+ `"exit 0\n"`；`parseAdminOutput` 逐行去 `\r`，取 `VOLE:` 前缀，`SplitN(rest, ":", 3)`，只接受 `ids` 里的 id，`OK`/`SKIP`（第三段为 code，可空）/`FAIL`，其余忽略；`adminSkipNote("mdns_signal_refused")` → `i18n.T("系统拒绝向 mDNSResponder 发送刷新信号，已跳过")`，默认 `i18n.T("已跳过")`；`shellQuote` 用单引号包裹并转义内部单引号。
  - `run.go`：`recheckTimeout = 30 * time.Second`；`recheck(ctx, env, t)` 用 `WithTimeout(ctx, recheckTimeout)` 调 `im.check` 并设 `Task`，缺失 impl → failed `i18n.T("任务未实现")`；`staleNote(c)`：`c.Note` 非空用它，否则 `i18n.T("状态已变化")`。`Run` 按下面的结构实现：

```go
plan := Order(checks)
// 按 Group == GroupAdmin 拆成 direct、admin 两个切片（都已是 catalog 顺序）
rep := &Report{}
log := fsops.NewOpLog(env.LogDir, env.Now())
log.Line(env.Now(), "optimize", "开始", 0, "", "", fmt.Sprintf("%d 项", len(plan)))
done := 0
emit := func(o Outcome) {
	rep.Outcomes = append(rep.Outcomes, o); rep.Freed += o.Freed
	log.Line(env.Now(), "optimize", string(o.Status), o.Freed/1024, o.Check.Task.ID, "", o.Note)
	done++; if opts.Progress != nil { opts.Progress(done, len(plan), o) }
}
canceled := func(c Check) Outcome { return Outcome{Check: c, Status: StatusCanceled, Note: i18n.T("用户取消")} }
// 1) direct 逐项：循环顶检查 ctx.Err()（取消则 break）；用 itemCtx := context.WithoutCancel(ctx) 做 recheck 与 im.run
//    （当前项做完就停，自己的 runTimeout 仍然生效）；recheck 非 ready → emit skipped + staleNote；im.run == nil → failed「任务未实现」；
//    否则 o := im.run(itemCtx, env, fresh); o.Check = fresh; emit(o)
// 2) 循环因取消提前结束时：direct 剩余 + 全部 admin 都 emit canceled，rep.Canceled = true
// 3) 否则处理 admin：逐项检查 ctx（取消则剩余 admin emit canceled、rep.Canceled = true、清空 ready 并 break）；
//    itemCtx 做 recheck（非 ready → skipped）；im.admin(env, fresh) 出错 → failed + err.Error()；否则收进 ready/snippets/ids
// 4) ready 非空时：ctx 已取消 → 全部 canceled；否则 out, err := env.RunAdmin(ctx, adminScript(snippets))：
//    err != nil：ctx 取消 → 全部 canceled；否则全部 skipped「未获得管理员权限（已取消）」
//    err == nil：res := parseAdminOutput(out, ids)；逐项：无标记 → failed「没有收到结果」；OK → applied；
//    SKIP → skipped + adminSkipNote(code)；其他 → failed「执行失败」
// 5) log.Line(env.Now(), "optimize", "结束", rep.Freed/1024, "", "", fmt.Sprintf("释放 %d KB", rep.Freed/1024))
//    rep.LogErr = log.Err(); return rep
```

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize`
  Expected: PASS（`TestCatalog`、`TestOrder`、`TestCheckAll`、`TestCheckAllCanceled`、`TestRunRechecksAndSkipsStale`、`TestRunAdminBatchAndLog`、`TestRunAdminDenied`、`TestRunAdminMissingMarker`、`TestRunCanceled`、`TestParseAdminOutput`）。

- [ ] **Step 5: 补 i18n 译文**

  本任务新增的 `i18n.T` 原文：`可执行`、`已优化`、`无需处理`、`跳过`、`不可用`、`需要注意`、`失败`、`已取消`、`任务未实现`、`状态已变化`、`用户取消`、`未获得管理员权限（已取消）`、`没有收到结果`、`执行失败`、`已跳过`、`系统拒绝向 mDNSResponder 发送刷新信号，已跳过`、`…等 %d 项`。先 `grep '"<原文>"' internal/i18n/en.go`，已存在的跳过（`跳过`、`失败`、`已取消` 已有），其余在 `en.go`、`ko.go` 加译文（`%d` 占位符数量/类型一致）。

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 优化后端骨架：任务目录、并发检查、执行编排与管理员批处理"
```

---

### Task 2: 用户级文件任务（cache_refresh、saved_state_cleanup、fix_broken_configs）

**Files:**
- Create: `internal/core/optimize/tasks_files.go`, `internal/core/optimize/tasks_files_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 1 的 `Env`、`Check`、`Outcome`、`fileID`、`register`、`impl`、`humanSize`、`capDetail`、`i18n`、`fsops.CheckPath/IdentityOf/RemoveAllWritable/DiskUsage`、`harness`/`override`。
- Produces:
  - `func removeVerified(ctx context.Context, env *Env, files []fileID, valid func(fileID) bool) (removed int, freed int64, failed int, firstErr error)`（Task 3/4 复用）
  - `func statFile(p string) (fileID, bool)`（`Lstat` 普通文件或目录且非 symlink 时返回 `fileID{path, ident, size}`；文件用 `info.Size()`，目录由调用方另算 `DiskUsage` 后覆盖 `size`）
  - `func checkCacheRefresh(ctx context.Context, env *Env) Check`、`func runCacheRefresh(ctx context.Context, env *Env, c Check) Outcome`
  - `func checkSavedStateCleanup(ctx context.Context, env *Env) Check`、`func runSavedStateCleanup(ctx context.Context, env *Env, c Check) Outcome`、`func listOldSavedStates(ctx context.Context, env *Env, now time.Time) []fileID`
  - `func checkFixBrokenConfigs(ctx context.Context, env *Env) Check`、`func runFixBrokenConfigs(ctx context.Context, env *Env, c Check) Outcome`、`func scanCorruptPlists(ctx context.Context, env *Env) (corrupt []fileID, partial bool)`

- [ ] **Step 1: Write the failing test**（`tasks_files_test.go`）

```go
func TestCacheRefresh(t *testing.T) {
	h := newHarness(t)
	cache := h.mkdir("Library/Caches/com.apple.QuickLook.thumbnailcache")
	h.write("Library/Caches/com.apple.QuickLook.thumbnailcache/a", strings.Repeat("x", 100))
	// 一个 symlink 目标要跳过，不跟随
	os.Symlink("/etc", filepath.Join(h.env.Home, "Library/Caches/com.apple.iconservices"))
	c := checkCacheRefresh(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != cache || c.Size <= 0 { t.Fatalf("check = %+v", c) }
	h.reply("qlmanage", "", 0)
	o := runCacheRefresh(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Freed != c.Size { t.Fatalf("outcome = %+v", o) }
	if _, err := os.Lstat(cache); !os.IsNotExist(err) { t.Fatalf("缓存目录应删除：%v", err) }
	if len(h.calls("qlmanage")) != 2 { t.Fatalf("qlmanage 调用 = %+v", h.calls("qlmanage")) }

	h2 := newHarness(t)
	if c := checkCacheRefresh(context.Background(), h2.env); c.Status != StatusUnchanged { t.Fatalf("空目录应 unchanged：%+v", c) }
}

func TestSavedStateCleanup(t *testing.T) {
	h := newHarness(t)
	old := h.mkdir("Library/Saved Application State/com.example.old.savedState")
	h.write("Library/Saved Application State/com.example.old.savedState/data", "12345")
	recent := h.mkdir("Library/Saved Application State/com.example.new.savedState")
	tOld := h.now.Add(-31 * 24 * time.Hour)
	os.Chtimes(old, tOld, tOld)
	os.Chtimes(recent, h.now.Add(-time.Hour), h.now.Add(-time.Hour))
	c := checkSavedStateCleanup(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != old || c.Size <= 0 { t.Fatalf("check = %+v", c) }
	if len(c.Detail) != 1 || !strings.HasPrefix(c.Detail[0], "~/Library/Saved Application State/") { t.Fatalf("detail = %v", c.Detail) }
	o := runSavedStateCleanup(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Freed != c.Size { t.Fatalf("outcome = %+v", o) }
	if _, err := os.Lstat(old); !os.IsNotExist(err) { t.Fatal("旧保存状态应删除") }
	if _, err := os.Lstat(recent); err != nil { t.Fatal("新的保存状态不应删除") }
}

func TestSavedStateRunRejectsReplaced(t *testing.T) {
	h := newHarness(t)
	old := h.mkdir("Library/Saved Application State/com.example.old.savedState")
	tOld := h.now.Add(-31 * 24 * time.Hour)
	os.Chtimes(old, tOld, tOld)
	c := checkSavedStateCleanup(context.Background(), h.env)
	// 扫描后被刷新成新的
	os.Chtimes(old, h.now, h.now)
	o := runSavedStateCleanup(context.Background(), h.env, c)
	if o.Status != StatusSkipped { t.Fatalf("变新的保存状态应跳过：%+v", o) }
	if _, err := os.Lstat(old); err != nil { t.Fatal("不应删除") }
}

func TestFixBrokenConfigsSkipsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 { t.Skip("root 可读任意文件") }
	h := newHarness(t)
	good := h.write("Library/Preferences/com.example.good.plist", "good")
	bad := h.write("Library/Preferences/com.example.bad.plist", "bad")
	apple := h.write("Library/Preferences/com.apple.foo.plist", "bad")
	unreadable := h.write("Library/Preferences/com.example.secret.plist", "bad")
	os.Chmod(unreadable, 0)
	h.on("plutil", func(args []string) (string, int, error) {
		// -lint <files...>：bad 和 apple 报损坏
		for _, a := range args[1:] {
			if a == bad || a == apple { return "bad plist", 1, nil }
		}
		return "OK", 0, nil
	})
	c := checkFixBrokenConfigs(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != bad { t.Fatalf("check = %+v", c) }
	if calls := h.calls("plutil"); len(calls) == 0 || calls[0].args[0] != "-lint" { t.Fatalf("plutil 调用 = %+v", calls) }
	_ = good
	o := runFixBrokenConfigs(context.Background(), h.env, c)
	if o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	if _, err := os.Lstat(bad); !os.IsNotExist(err) { t.Fatal("损坏文件应删除") }
	for _, p := range []string{good, apple, unreadable} {
		if _, err := os.Lstat(p); err != nil { t.Fatalf("%s 不应删除", p) }
	}
}

func TestRemoveVerifiedGuards(t *testing.T) {
	h := newHarness(t)
	p := h.write("Library/Preferences/com.example.bad.plist", "bad")
	f, ok := statFile(p); if !ok { t.Fatal("statFile") }
	// 身份不一致：把文件换成新 inode
	os.Remove(p); h.write("Library/Preferences/com.example.bad.plist", "bad")
	if removed, _, failed, _ := removeVerified(context.Background(), h.env, []fileID{f}, nil); removed != 0 || failed != 1 {
		t.Fatalf("身份变化应失败：removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Lstat(p); err != nil { t.Fatal("身份不一致不应删除") }
	// 家目录外的路径拒绝
	out := h.write("../outside.txt", "x")
	f2, _ := statFile(out)
	if removed, _, failed, _ := removeVerified(context.Background(), h.env, []fileID{f2}, nil); removed != 0 || failed != 1 {
		t.Fatalf("家目录外应失败：removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Lstat(out); err != nil { t.Fatal("家目录外文件不应删除") }
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize -run 'TestCacheRefresh|TestSavedState|TestFixBroken|TestRemoveVerified'`
  Expected: 编译失败，`undefined: checkCacheRefresh` 等。

- [ ] **Step 3: Implement `tasks_files.go`**

  - `init()` 注册三项：`register("cache_refresh", impl{check: checkCacheRefresh, run: runCacheRefresh})` 等。
  - `removeVerified(ctx, env, files, valid)`：遍历 `files`：`fsops.CheckPath(f.path, env.Home)` 失败 → `failed++`、记录 `firstErr`、继续；`fsops.IdentityOf(f.path)` 失败或 `ident != f.ident` → 同上；`valid != nil && !valid(f)` → 同上；`fsops.RemoveAllWritable(f.path)` 失败 → 同上；成功 → `removed++`、`freed += f.size`。循环内不检查 `ctx`（当前项做完就停由 `Run` 保证）。
  - `statFile(p)`：`fsops.IdentityOf(p)` 得 `ident, info`；`info.Mode().IsRegular() || info.IsDir()` 才返回 true；`size = info.Size()`（目录为 0，由调用方覆盖）。
  - `cache_refresh`：目标固定为 `~/Library/Caches/com.apple.QuickLook.thumbnailcache`、`~/Library/Caches/com.apple.iconservices.store`、`~/Library/Caches/com.apple.iconservices`（`env.expand`）。check：逐个 `statFile` 且 `IsDir`、非 symlink（`statFile` 已排除）、`CheckPath` 通过；目录大小 `fsops.DiskUsage(ctx, p)`（出错按 0 计）；`files` 存 `{path, ident, size}`。全无 → unchanged `i18n.T("没有需要刷新的缓存")`；否则 ready `Size = 合计`、`Note: i18n.T("重建 QuickLook 缩略图与图标缓存")`、`files`。run：`removed, freed, failed, _ := removeVerified(ctx, env, c.files, nil)`；再依次 `env.runTimeout(ctx, 5*time.Second, "/usr/bin/qlmanage", "-r", "cache")` 与 `"/usr/bin/qlmanage", "-r"`（各 5s，`err != nil || exit != 0` 记失败）。有删除失败或 qlmanage 失败 → failed `i18n.T("部分缓存删除或重建失败")`；否则 applied `Freed: freed`。
  - `saved_state_cleanup`：`listOldSavedStates(ctx, env, now)`：`os.ReadDir(env.expand("~/Library/Saved Application State"))`（目录不存在返回 nil）；对 `*.savedState` 目录（`entry.Type()&os.ModeSymlink != 0` 跳过、非目录跳过、`CheckPath` 通过）且 `info.ModTime().Before(now.Add(-30*24*time.Hour))` 的项，`fsops.IdentityOf` 取 ident、`fsops.DiskUsage(ctx, p)` 取 size，收进 `files`。check：无 → unchanged `i18n.T("没有 30 天前的保存状态")`；有 → ready `Size` 合计、`Note: i18n.Tf("%d 个 30 天前的保存状态", len(files))`、`Detail = capDetail(env.pretty 路径列表, 50)`、`files`。run：重新 `listOldSavedStates(ctx, env, env.Now())`，按 path+ident 求交集（`fresh` 里没有或 ident 不同的记为不再符合）；交集为空 → skipped `i18n.T("状态已变化")`；否则 `removeVerified(ctx, env, kept, nil)`；`failed > 0` → failed `i18n.Tf("%d 个删除失败", failed)`；`removed > 0` → applied `Freed: freed`；否则 skipped `i18n.T("状态已变化")`。
  - `fix_broken_configs`：候选目录 `env.expand("~/Library/Preferences")` 只读第一层、`env.expand("~/Library/Preferences/ByHost")` 递归（`filepath.WalkDir`，不进入子目录以外的软链）；只要普通文件、`*.plist`、名字不以 `com.apple.` 开头、不是 `.GlobalPreferences` 开头、不是 `loginwindow.plist`、`CheckPath` 通过、`os.Open` 可读（`unix.Access(p, unix.R_OK) == nil` 且 `!info.Mode().IsRegular()` 已排除；不可读的直接跳过）。`ctx` 套 `context.WithTimeout(ctx, 15*time.Second)`（`hintScan`）。每批 512 个文件调 `/usr/bin/plutil -lint <files...>`：`err != nil`（超时）→ `partial = true`、停；`exit == 0` → 全部正常；`exit != 0` → 单个文件即损坏，多个文件二分（`lintBatch(files[:mid])` / `lintBatch(files[mid:])`）；二分过程中 `ctx.Err() != nil` → `partial = true`、停。损坏文件 `statFile` 取 `{path, ident, size}`。check：无损坏且 `partial` → unchanged `i18n.T("偏好设置检查达到时间上限，只检查了部分文件")`；无损坏 → unchanged `i18n.T("偏好设置全部正常")`；有损坏 → ready，`Note = i18n.Tf("修复 %d 个损坏的偏好设置文件（只检查了部分文件）", n)`（partial）或 `i18n.Tf("%d 个损坏的偏好设置文件", n)`，`Detail = capDetail(paths, 50)`，`Size = 合计`。run：`valid := func(f fileID) bool { out, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-lint", f.path); return err == nil && exit != 0 && unix.Access(f.path, unix.R_OK) == nil }`（`out` 不用）；`removeVerified(ctx, env, c.files, valid)`；`failed > 0` → failed `i18n.Tf("%d 个删除失败", failed)`；`removed > 0` → applied `Freed: freed`；否则 skipped `i18n.T("状态已变化")`。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize -run 'TestCacheRefresh|TestSavedState|TestFixBroken|TestRemoveVerified'`
  Expected: PASS。

- [ ] **Step 5: 补 i18n 译文**（新增原文：`没有需要刷新的缓存`、`重建 QuickLook 缩略图与图标缓存`、`部分缓存删除或重建失败`、`没有 30 天前的保存状态`、`%d 个 30 天前的保存状态`、`偏好设置检查达到时间上限，只检查了部分文件`、`偏好设置全部正常`、`修复 %d 个损坏的偏好设置文件（只检查了部分文件）`、`%d 个损坏的偏好设置文件`、`%d 个删除失败`；已存在则跳过）

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/tasks_files.go internal/core/optimize/tasks_files_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 用户级文件任务：缓存刷新、保存状态清理、损坏配置修复"
```

---

### Task 3: 用户级数据库任务（sqlite_vacuum、quarantine_cleanup、notification_cleanup、coreduet_cleanup）

**Files:**
- Create: `internal/core/optimize/tasks_db.go`, `internal/core/optimize/tasks_db_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 1、Task 2 的 `Env`、`Check`、`Outcome`、`fileID`、`register`、`humanSize`、`harness`。
- Produces:
  - `func sqliteBinary(env *Env) (string, bool)`（`env.LookPath("sqlite3")`）
  - `func sqliteRead(ctx context.Context, env *Env, sqlite, db, sql string, timeout time.Duration) (string, error)`（`runTimeout(..., sqlite, "-readonly", db, sql)`；`err != nil` 或 `exit != 0` 返回 error；否则 `strings.TrimSpace(string(out))`）
  - `func sqliteWrite(ctx context.Context, env *Env, sqlite, db, sql string, timeout time.Duration) error`（`runTimeout(..., sqlite, db, sql)`）
  - `func runningApps(ctx context.Context, env *Env, names ...string) ([]string, error)`（逐个 `/usr/bin/pgrep -x <name>`，2s：`err != nil` → error；exit 0 → 运行中；exit 1 → 未运行；其他 → error）
  - `func fileSize(p string) int64`（`os.Stat` 成功返回 `Size()`，否则 0）
  - `func checkSQLiteVacuum` / `runSQLiteVacuum`、`checkQuarantineCleanup` / `runQuarantineCleanup`、`checkNotificationCleanup` / `runNotificationCleanup`、`checkCoreduetCleanup` / `runCoreduetCleanup`（签名同 `func(ctx context.Context, env *Env) Check` / `func(ctx context.Context, env *Env, c Check) Outcome`）
  - `func notificationDBPath(ctx context.Context, env *Env) (string, bool)`（先 `~/Library/Group Containers/group.com.apple.usernoted/db2/db`，不存在则 `/usr/bin/getconf DARWIN_USER_DIR`（2s）trim 后拼 `com.apple.notificationcenter/db2/db`；用 `os.Lstat` 判断存在：`err == nil` 或 `errors.Is(err, fs.ErrPermission)` 都返回该路径与 true——权限错误留给 `checkNotificationCleanup` 的 `os.Stat` 报 unavailable，不要在这里吞掉）

- [ ] **Step 1: Write the failing test**（`tasks_db_test.go`）

```go
func TestSQLiteVacuumCheckAndRun(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Mail/V10/MailData/Envelope Index", "SQLite format 3\x00"+strings.Repeat("x", 100))
	h.reply("pgrep", "", 1)
	h.on("sqlite3", func(args []string) (string, int, error) {
		sql := args[len(args)-1]
		switch {
		case strings.Contains(sql, "page_count"):
			return "1000\n100\n4096\n", 0, nil // freelist 10% > 5%
		case strings.Contains(sql, "integrity_check"):
			return "ok\n", 0, nil
		case strings.Contains(sql, "VACUUM"):
			return "", 0, nil
		}
		return "", 1, nil
	})
	c := checkSQLiteVacuum(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.Size != 100*4096 { t.Fatalf("check = %+v", c) }
	if got := h.calls("sqlite3")[0].args; got[0] != "-readonly" { t.Fatalf("检查必须 -readonly：%v", got) }
	o := runSQLiteVacuum(context.Background(), h.env, c)
	if o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	// 执行前复核 busy apps
	h2 := newHarness(t)
	h2.tools["sqlite3"] = "/usr/bin/sqlite3"
	h2.write("Library/Mail/V10/MailData/Envelope Index", "SQLite format 3\x00xxxx")
	h2.reply("pgrep", "123\n", 0)
	if c := checkSQLiteVacuum(context.Background(), h2.env); c.Status != StatusSkipped || !strings.Contains(c.Note, "Mail") { t.Fatalf("运行中 app 应跳过：%+v", c) }
}

func TestSQLiteVacuumCheckQueryFailure(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	h.write("Library/Safari/History.db", "SQLite format 3\x00xxxx")
	h.reply("pgrep", "", 1)
	h.on("sqlite3", func(args []string) (string, int, error) { return "Error: database disk image is malformed", 1, nil })
	if c := checkSQLiteVacuum(context.Background(), h.env); c.Status != StatusFailed { t.Fatalf("查询失败应 failed：%+v", c) }
}

func TestQuarantineCleanup(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2", "SQLite format 3\x00xxxx")
	h.reply("sqlite3", "3\n", 0)
	c := checkQuarantineCleanup(context.Background(), h.env)
	if c.Status != StatusReady || c.Size != int64(len("SQLite format 3\x00xxxx")) || !strings.Contains(c.Note, "3") { t.Fatalf("check = %+v", c) }
	h.on("sqlite3", func(args []string) (string, int, error) {
		if strings.Contains(args[len(args)-1], "DELETE") { os.Truncate(db, 0); return "", 0, nil }
		return "3\n", 0, nil
	})
	if o := runQuarantineCleanup(context.Background(), h.env, c); o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
}

func TestNotificationAndCoreDuetThresholds(t *testing.T) {
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Group Containers/group.com.apple.usernoted/db2/db", "SQLite format 3\x00")
	os.Truncate(db, 0)
	f, _ := os.OpenFile(db, os.O_WRONLY, 0); f.Truncate(60 << 20); f.Close() // 稀疏文件造到 60MB
	c := checkNotificationCleanup(context.Background(), h.env)
	if c.Status != StatusReady || c.Size != 60<<20 || c.snapshot != db { t.Fatalf("check = %+v", c) }
	h.on("sqlite3", func(args []string) (string, int, error) { os.Truncate(db, 0); return "", 0, nil })
	if o := runNotificationCleanup(context.Background(), h.env, c); o.Status != StatusApplied || o.Freed != 60<<20 { t.Fatalf("outcome = %+v", o) }
	if len(h.calls("launchctl")) != 1 { t.Fatalf("应尝试重启通知代理：%v", h.calls("launchctl")) }

	h2 := newHarness(t)
	h2.tools["sqlite3"] = "/usr/bin/sqlite3"
	kd := h2.write("Library/Application Support/Knowledge/knowledgeC.db", "SQLite format 3\x00")
	os.Truncate(kd, 0)
	f2, _ := os.OpenFile(kd, os.O_WRONLY, 0); f2.Truncate(120 << 20); f2.Close()
	if c := checkCoreduetCleanup(context.Background(), h2.env); c.Status != StatusReady || c.Size != 120<<20 { t.Fatalf("check = %+v", c) }
}

func TestNotificationPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 { t.Skip("root 不受权限限制") }
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Group Containers/group.com.apple.usernoted/db2/db", "SQLite format 3\x00")
	os.Chmod(filepath.Dir(db), 0)
	defer os.Chmod(filepath.Dir(db), 0o755)
	if c := checkNotificationCleanup(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") {
		t.Fatalf("权限错误应 unavailable：%+v", c)
	}
}

func TestCoreDuetPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 { t.Skip("root 不受权限限制") }
	h := newHarness(t)
	h.tools["sqlite3"] = "/usr/bin/sqlite3"
	db := h.write("Library/Application Support/Knowledge/knowledgeC.db", "SQLite format 3\x00")
	os.Chmod(db, 0)
	defer os.Chmod(db, 0o644)
	if c := checkCoreduetCleanup(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") {
		t.Fatalf("权限错误应 unavailable：%+v", c)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize -run 'TestSQLite|TestQuarantine|TestNotification|TestCoreDuet'`
  Expected: 编译失败，`undefined: checkSQLiteVacuum` 等。

- [ ] **Step 3: Implement `tasks_db.go`**

  - `sqlite_vacuum` check：无 sqlite3 → unavailable `i18n.T("没有找到 sqlite3")`；`runningApps(ctx, env, "Mail", "Safari", "Messages")` 出错 → failed `i18n.T("无法检查正在运行的 app：") + err.Error()`，非空 → skipped `i18n.Tf("请先退出 %s", strings.Join(busy, i18n.T("、")))`。候选：`filepath.Glob(env.expand("~/Library/Mail/V*/MailData/Envelope Index*"))`（跳过 basename 以 `-wal`/`-shm` 结尾）加固定 `~/Library/Messages/chat.db`、`~/Library/Safari/History.db`、`~/Library/Safari/TopSites.db`，去重后按路径排序。逐个：`statFile` 且是普通文件、`CheckPath` 通过、读前 16 字节等于 `"SQLite format 3\x00"`（读不到/不是 → 跳过）；`size > 100<<20` → `policySkipped++`、跳过；`sqliteRead(ctx, env, sqlite, p, "PRAGMA page_count; PRAGMA freelist_count; PRAGMA page_size;", 5*time.Second)`，按行解析 3 个整数，失败 → `failedN++`；`pageCount == 0 || freelist*100 < pageCount*5` → `optimal++`；否则收进 `files`（`fileID{p, ident, size}`）并 `sizeEst += freelist*pageSize`。结果：有候选 → ready `Size: sizeEst`、`Note: i18n.Tf("%d 个数据库可压缩", n)`、`Detail = capDetail(pretty 路径, 50)`；无候选且 `failedN > 0` → failed `i18n.Tf("%d 个数据库检查失败", failedN)`；`policySkipped > 0` → unchanged `i18n.Tf("%d 个数据库超过 100 MB，已跳过", policySkipped)`；`optimal > 0` → unchanged `i18n.T("数据库已是最优")`；否则 unchanged `i18n.T("没有需要压缩的数据库")`。
  - `sqlite_vacuum` run：无 sqlite3 → failed `i18n.T("没有找到 sqlite3")`；`runningApps` 出错 → failed 同上，非空 → skipped 同上。逐个 `c.files`：重新 `PRAGMA page_count; PRAGMA freelist_count; PRAGMA page_size;`（5s），失败或不再满足 `freelist*100 >= pageCount*5`（`pageCount == 0` 也算不满足）→ `failedN++` 或跳过（查询失败 `failedN++`，阈值不满足直接跳过不计失败）；`sqliteRead(..., "PRAGMA integrity_check;", 10*time.Second)` 结果必须等于 `"ok"`，否则 `failedN++`；`before := fileSize(p)`；`sqliteWrite(..., "VACUUM;", 20*time.Second)` 失败 → `failedN++`；成功 → `vacuumed++`、`freed += max(before-fileSize(p), 0)`。结果：`failedN > 0` → failed `i18n.Tf("压缩了 %d 个数据库，%d 个失败", vacuumed, failedN)` `Freed: freed`；`vacuumed > 0` → applied `Freed: freed`；否则 skipped `i18n.T("状态已变化")`。
  - `quarantine_cleanup`：DB 固定 `~/Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2`。check：无 sqlite3 → unavailable `i18n.T("没有找到 sqlite3")`；`statFile` 失败、非普通文件或 `CheckPath` 失败 → unchanged `i18n.T("没有隔离数据库")`；`sqliteRead(..., "SELECT COUNT(*) FROM LSQuarantineEvent;", 5*time.Second)` 失败或非整数 → failed `i18n.T("无法读取隔离数据库")`；0 → unchanged `i18n.T("隔离数据库已经是空的")`；>0 → ready `Size: fileSize(db)`、`Note: i18n.Tf("%d 条 Gatekeeper 下载记录", n)`、`files = []fileID{{db, ident, size}}`（run 用 `c.files[0].path`）。run：重新 count（失败 → failed 同上；0 → skipped `i18n.T("状态已变化")`）；`before := fileSize(db)`；`sqliteWrite(..., "DELETE FROM LSQuarantineEvent; VACUUM;", 20*time.Second)` 失败 → failed `i18n.T("清理隔离数据库失败")`；成功 → applied `Freed: max(before-fileSize(db), 0)`。
  - `notification_cleanup`：check：无 sqlite3 → unavailable `i18n.T("没有找到 sqlite3")`；`notificationDBPath` 找不到 → unavailable `i18n.T("找不到通知中心数据库")`；`os.Stat` 失败：`errors.Is(err, fs.ErrPermission)` → unavailable `i18n.T("无法读取通知数据库（可能需要完全磁盘访问）")`，其他 → failed `i18n.T("无法读取通知数据库")`；`size < 50<<20`（51200 KB）→ unchanged `i18n.Tf("通知数据库正常（%s）", humanSize(size))`；否则 ready `Size: size`、`Note: i18n.Tf("通知数据库较大（%s），将清理 30 天前的已送达通知", humanSize(size))`、`snapshot: db`。run：`sqlite, ok := sqliteBinary(env)` 失败 → failed `i18n.T("没有找到 sqlite3")`；`db := c.snapshot`；`before := fileSize(db)`；`sqliteWrite(..., "DELETE FROM record WHERE delivered_date < strftime('%s','now','-30 days') - strftime('%s','2001-01-01'); VACUUM;", 20*time.Second)` 失败 → failed `i18n.T("数据库忙或被锁")`；成功 → 忽略结果地跑 `/bin/launchctl kill SIGTERM gui/<uid>/com.apple.notificationcenterui.agent`（5s，`fmt.Sprintf("gui/%d/com.apple.notificationcenterui.agent", env.UID)`），返回 applied `Freed: max(before-fileSize(db), 0)`。
  - `coreduet_cleanup`：DB 固定 `~/Library/Application Support/Knowledge/knowledgeC.db`。check：无 sqlite3 → unavailable `i18n.T("没有找到 sqlite3")`；`os.Stat(db)`：`IsNotExist` → unchanged `i18n.T("没有使用记录数据库")`；`fs.ErrPermission` → unavailable `i18n.T("无法读取使用记录数据库（可能需要完全磁盘访问）")`；其他错误 → failed `i18n.T("无法读取使用记录数据库")`；`total := fileSize(db) + fileSize(db+"-wal") + fileSize(db+"-shm")`（`-wal`/`-shm` 的 `os.Stat` 权限错误同样按 unavailable 处理）；`total < 100<<20`（102400 KB）→ unchanged `i18n.Tf("使用记录数据库正常（%s）", humanSize(total))`；否则 ready `Size: total`、`Note: i18n.Tf("使用记录数据库较大（%s），将清理 90 天前的记录", humanSize(total))`、`snapshot: db`。run：无 sqlite3 → failed `i18n.T("没有找到 sqlite3")`；`db := c.snapshot`；`before := totalSize(db)`（同上三项和）；`sqliteWrite(..., "DELETE FROM ZOBJECT WHERE ZCREATIONDATE < (strftime('%s','now','-90 days') - strftime('%s','2001-01-01')); VACUUM;", 20*time.Second)` 失败 → failed `i18n.T("数据库忙或被锁")`；成功 → applied `Freed: max(before-totalSize(db), 0)`。绝不删除 `-wal`/`-shm`。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize -run 'TestSQLite|TestQuarantine|TestNotification|TestCoreDuet'`
  Expected: PASS。

- [ ] **Step 5: 补 i18n 译文**（新增原文：`没有找到 sqlite3`、`请先退出 %s`、`、`、`无法检查正在运行的 app：`、`%d 个数据库检查失败`、`%d 个数据库超过 100 MB，已跳过`、`数据库已是最优`、`没有需要压缩的数据库`、`%d 个数据库可压缩`、`压缩了 %d 个数据库，%d 个失败`、`没有隔离数据库`、`无法读取隔离数据库`、`隔离数据库已经是空的`、`%d 条 Gatekeeper 下载记录`、`清理隔离数据库失败`、`找不到通知中心数据库`、`无法读取通知数据库（可能需要完全磁盘访问）`、`无法读取通知数据库`、`通知数据库正常（%s）`、`通知数据库较大（%s），将清理 30 天前的已送达通知`、`数据库忙或被锁`、`没有使用记录数据库`、`无法读取使用记录数据库（可能需要完全磁盘访问）`、`无法读取使用记录数据库`、`使用记录数据库正常（%s）`、`使用记录数据库较大（%s），将清理 90 天前的记录`；已存在则跳过）

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/tasks_db.go internal/core/optimize/tasks_db_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 用户级数据库任务：SQLite 压缩、隔离记录、通知与使用数据清理"
```

---

### Task 4: 用户级偏好与规则任务（prevent_network_dsstore、legacy_overrides_audit、spotlight_orphan_rules_cleanup、shared_file_list_repair）+ 已装 app 扫描

**Files:**
- Create: `internal/core/optimize/apps.go`, `internal/core/optimize/tasks_prefs.go`, `internal/core/optimize/apps_test.go`, `internal/core/optimize/tasks_prefs_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 1、Task 2 的 `Env`、`Check`、`Outcome`、`fileID`、`removeVerified`、`statFile`、`register`、`capDetail`、`harness`。
- Produces（Task 6 复用 apps.go）:
  - `type appMeta struct { Path, BundleID, DisplayName, Name, Executable string }`
  - `func installedApps(env *Env) []string`（遍历 `env.AppRoots`，最多 6 层，收集 `*.app` 目录且不再深入其内部，跳过 symlink 和隐藏目录）
  - `func appMetas(ctx context.Context, env *Env, paths []string) []appMeta`（Info.plist 取 `<app>/Contents/Info.plist`，不存在则 `<app>/Info.plist`；按 key 用 `/usr/bin/plutil -extract <key> raw -o - <files...>` 每批最多 64 个文件，输出行数与文件数一致且 exit 0 才采用，否则该批逐个文件回退（2s，失败/缺 key 为空）；key 依次为 `CFBundleIdentifier`、`CFBundleDisplayName`、`CFBundleName`、`CFBundleExecutable`）
  - `func parentID(id string) string`（去掉 `.helper`/`.daemon`/`.agent`/`.xpc`/`.service` 后缀，大小写不敏感）
  - `func appMatchesID(m appMeta, id string) bool`（`BundleID` 等于 id 或 `parentID(id)`；或 `filepath.Base(m.Path)` 去 `.app`、`DisplayName`、`Name`、`Executable` 去空格小写后等于 id/parentID 的小写或最后一段）
  - `func appNameMatches(m appMeta, name string) bool`（去空格小写后等于 app 文件名去 `.app`、`DisplayName`、`Name`、`Executable` 之一）
  - `func bundleInstalled(ctx context.Context, env *Env, id string) (installed, uncertain bool)`：`q := fmt.Sprintf("kMDItemCFBundleIdentifier == '%s'c", id)`，有父 id 时 `q += fmt.Sprintf(" || kMDItemCFBundleIdentifier == '%s'c", parent)`；`env.runTimeout(ctx, 2*time.Second, "/usr/bin/mdfind", q)`：`err != nil || exit != 0` → `uncertain = true`；输出非空 → installed；输出为空 → `paths := installedApps(env)`，`appMetas` 后逐个 `appMatchesID` 命中 → installed；`env.AppRoots` 里有目录存在但 `os.ReadDir` 失败 → uncertain；否则确认未安装。
  - `func checkPreventNetworkDsstore` / `runPreventNetworkDsstore`、`checkLegacyOverridesAudit` / `runLegacyOverridesAudit`、`checkSpotlightOrphanRules` / `runSpotlightOrphanRules`、`checkSharedFileListRepair` / `runSharedFileListRepair`（签名同前）
  - `func readSpotlightRules(ctx context.Context, env *Env) (raw string, rules []string, err error)`（文件不存在或没有 `EnabledPreferenceRules` key 返回 `errNoSpotlightRules`）

- [ ] **Step 1: Write the failing test**（`tasks_prefs_test.go`，含 apps 扫描测试）

```go
func TestSpotlightOrphanRules(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "x")
	raw := `["System.iphoneApps","com.apple.Safari","com.example.orphan","Custom.relatedContents","com.example.installed","com.example.Helper.helper"]`
	app := h.mkdir("Applications/Installed.app/Contents")
	values := map[string]map[string]string{filepath.Join(app, "Info.plist"): {"CFBundleIdentifier": "com.example.installed"}}
	h.on("plutil", func(args []string) (string, int, error) {
		if args[0] == "-convert" { return `{"EnabledPreferenceRules":` + raw + `}`, 0, nil }
		// -extract KEY raw -o - <files...>
		key := args[1]
		var out []string
		for _, f := range args[5:] {
			v, ok := values[f][key]
			if !ok { return "", 1, nil }
			out = append(out, v)
		}
		return strings.Join(out, "\n") + "\n", 0, nil
	})
	h.on("mdfind", func(args []string) (string, int, error) {
		if strings.Contains(args[0], "com.example.installed") || strings.Contains(args[0], "com.example.Helper") { return "/Applications/X.app\n", 0, nil }
		return "", 0, nil
	})
	h.on("defaults", func(args []string) (string, int, error) {
		if len(args) > 1 && args[0] == "write" { h.write("written", strings.Join(args, "\x00")); return "", 0, nil }
		return "", 0, nil
	})
	c := checkSpotlightOrphanRules(context.Background(), h.env)
	if c.Status != StatusReady || c.snapshot != raw { t.Fatalf("check = %+v", c) }
	if len(c.Detail) != 1 || c.Detail[0] != "com.example.orphan" { t.Fatalf("detail = %v", c.Detail) }
	o := runSpotlightOrphanRules(context.Background(), h.env, c)
	if o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	written, _ := os.ReadFile(filepath.Join(h.env.Home, "written"))
	args := strings.Split(string(written), "\x00")
	wantArgs := []string{"write", "com.apple.Spotlight", "EnabledPreferenceRules", "-array", "System.iphoneApps", "com.apple.Safari", "Custom.relatedContents", "com.example.installed", "com.example.Helper.helper"}
	if strings.Join(args, "|") != strings.Join(wantArgs, "|") { t.Fatalf("defaults 参数 = %v，要 %v", args, wantArgs) }
}

func TestSpotlightRunRejectsChangedRules(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "x")
	current := `["com.example.orphan"]`
	h.on("plutil", func(args []string) (string, int, error) { return `{"EnabledPreferenceRules":` + current + `}`, 0, nil })
	h.on("mdfind", func(args []string) (string, int, error) { return "", 0, nil })
	c := checkSpotlightOrphanRules(context.Background(), h.env)
	if c.Status != StatusReady { t.Fatalf("check = %+v", c) }
	current = `["com.example.orphan","com.example.new"]`
	o := runSpotlightOrphanRules(context.Background(), h.env, c)
	if o.Status != StatusFailed || !strings.Contains(o.Note, "规则已变化") { t.Fatalf("outcome = %+v", o) }
	if len(h.calls("defaults")) != 0 { t.Fatal("规则变化时不应写 defaults") }
}

func TestSpotlightCheckCorruptPlist(t *testing.T) {
	h := newHarness(t)
	h.write("Library/Preferences/com.apple.Spotlight.plist", "garbage")
	h.on("plutil", func(args []string) (string, int, error) { return "Invalid object", 1, nil })
	if c := checkSpotlightOrphanRules(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取 Spotlight 规则") { t.Fatalf("check = %+v", c) }
}

func TestPreventNetworkDsstore(t *testing.T) {
	h := newHarness(t)
	h.on("defaults", func(args []string) (string, int, error) {
		switch args[2] {
		case "DSDontWriteNetworkStores": return "1\n", 0, nil
		case "DSDontWriteUSBStores": return "", 1, nil
		}
		return "", 1, nil
	})
	c := checkPreventNetworkDsstore(context.Background(), h.env)
	if c.Status != StatusReady || len(c.Detail) != 1 || c.Detail[0] != "DSDontWriteUSBStores" { t.Fatalf("check = %+v", c) }
	o := runPreventNetworkDsstore(context.Background(), h.env, c)
	if o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	w := h.calls("defaults")
	last := w[len(w)-1].args
	if strings.Join(last, " ") != "write com.apple.desktopservices DSDontWriteUSBStores -bool true" { t.Fatalf("defaults 调用 = %v", last) }
}

func TestLegacyOverridesAudit(t *testing.T) {
	h := newHarness(t)
	h.on("defaults", func(args []string) (string, int, error) {
		if args[0] == "read" && args[len(args)-1] == "NSAppSleepDisabled" { return "1\n", 0, nil }
		return "", 1, nil
	})
	c := checkLegacyOverridesAudit(context.Background(), h.env)
	if c.Status != StatusReady || len(c.Detail) != 1 { t.Fatalf("check = %+v", c) }
	o := runLegacyOverridesAudit(context.Background(), h.env, c)
	if o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	if got := strings.Join(h.calls("defaults")[len(h.calls("defaults"))-1].args, " "); got != "delete -g NSAppSleepDisabled" { t.Fatalf("delete = %s", got) }
}

func TestSharedFileListPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 { t.Skip("root 不受权限限制") }
	h := newHarness(t)
	root := h.mkdir("Library/Application Support/com.apple.sharedfilelist")
	os.Chmod(root, 0)
	defer os.Chmod(root, 0o755)
	if c := checkSharedFileListRepair(context.Background(), h.env); c.Status != StatusUnavailable || !strings.Contains(c.Note, "完全磁盘访问") { t.Fatalf("check = %+v", c) }
}

func TestSharedFileListRepair(t *testing.T) {
	h := newHarness(t)
	bad := h.write("Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.FavoriteItems.sfl3", "bad")
	good := h.write("Library/Application Support/com.apple.sharedfilelist/ApplicationRecentDocuments/x.sfl2", "bad")
	h.on("plutil", func(args []string) (string, int, error) {
		for _, a := range args[1:] { if a == bad { return "bad", 1, nil } }
		return "OK", 0, nil
	})
	c := checkSharedFileListRepair(context.Background(), h.env)
	if c.Status != StatusReady || len(c.files) != 1 || c.files[0].path != bad { t.Fatalf("check = %+v", c) }
	if o := runSharedFileListRepair(context.Background(), h.env, c); o.Status != StatusApplied { t.Fatalf("outcome = %+v", o) }
	if _, err := os.Lstat(good); err != nil { t.Fatal("ApplicationRecentDocuments 不应处理") }
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize -run 'TestSpotlight|TestPreventNetwork|TestLegacyOverrides|TestSharedFileList'`
  Expected: 编译失败，`undefined: checkSpotlightOrphanRules` 等。

- [ ] **Step 3: Implement `apps.go` 与 `tasks_prefs.go`**

  - `apps.go`：按 Interfaces 实现。`installedApps`：对每个 root `os.ReadDir` 递归（深度 ≤ 6，跳过 `entry.Type()&os.ModeSymlink != 0`、跳过名字以 `.` 开头的目录），遇到 `.app` 目录记录路径且不进入；结果按路径排序。`appMetas` 按 Interfaces 的批量 plutil 策略；`appMatchesID`/`appNameMatches`/`parentID`/`bundleInstalled` 按 Interfaces。`appMatchesID` 中名字比较用 `strings.ToLower(strings.ReplaceAll(strings.TrimSpace(n), " ", ""))`，候选为 `id`、`parentID(id)` 的小写及其最后一段。
  - `prevent_network_dsstore`：keys `DSDontWriteNetworkStores`、`DSDontWriteUSBStores`；读 `/usr/bin/defaults read com.apple.desktopservices <key>`（2s）：`err != nil` → failed `i18n.T("无法读取 Finder 偏好设置")`；`exit == 0 && strings.TrimSpace(out) == "1"` → 已开，否则未开。check：都开 → unchanged `i18n.T("已开启")`；否则 ready `Detail` = 未开 keys、`Note: i18n.T("在网络与 USB 卷上禁止生成 .DS_Store")`。run：重新读（err → failed 同上）；对仍未开的 key 跑 `defaults write com.apple.desktopservices <key> -bool true`（2s，`err != nil || exit != 0` 记失败）；没有要写的 → skipped `i18n.T("状态已变化")`；有失败 → failed `i18n.T("写入偏好设置失败")`；否则 applied。
  - `legacy_overrides_audit`：检查项固定：`{domain: "-g", key: "NSAppSleepDisabled"}` 与 `{domain: "com.apple.frameworks.diskimages", key: "skip-verify" | "skip-verify-locked" | "skip-verify-remote"}`；读 `defaults read <domain> <key>`（2s）：`err != nil` → failed `i18n.T("无法读取偏好设置")`；`exit == 0` 且值小写 trim 后为 `1`/`true`/`yes` → truthy。check：无 truthy → unchanged `i18n.T("没有发现旧覆盖项")`；有 → ready `Note: i18n.Tf("发现 %d 个旧覆盖项", n)`、`Detail`：全局项 `i18n.T("App Nap 全局关闭（NSAppSleepDisabled）")`，磁盘映像项 `i18n.Tf("跳过磁盘映像校验（%s）", key)`。run：重读 truthy；对仍 truthy 的跑 `defaults delete -g NSAppSleepDisabled` 或 `defaults delete com.apple.frameworks.diskimages <key>`（2s）；没有 truthy → skipped `i18n.T("状态已变化")`；失败数 >0 → failed `i18n.Tf("%d 个旧覆盖项删除失败", failed)`；否则 applied。
  - `spotlight_orphan_rules_cleanup`：`errNoSpotlightRules = errors.New("no spotlight rules")`；`readSpotlightRules`：`os.Lstat(env.expand("~/Library/Preferences/com.apple.Spotlight.plist"))` 不存在 → `errNoSpotlightRules`；`env.runTimeout(ctx, 5*time.Second, "/usr/bin/plutil", "-extract", "EnabledPreferenceRules", "json", "-o", "-", plist)`：`err != nil` → error；`exit != 0`：输出含 `Could not extract value` / `No value at that key path` → `errNoSpotlightRules`，否则 error；`json.Unmarshal([]byte(strings.TrimSpace(out)), &rules)`（`[]string`）失败 → error；`raw` 返回 `strings.TrimSpace(string(out))`。check：`errors.Is(err, errNoSpotlightRules)` → unchanged `i18n.T("没有 Spotlight 孤立规则")`；其他 err → failed `i18n.T("无法读取 Spotlight 规则")`。分类：`isOrphanCandidate(r)` = 不是 `System.`/`com.apple.` 前缀、匹配 `^[A-Za-z0-9][-A-Za-z0-9]*(\.[A-Za-z0-9][-A-Za-z0-9]*)+$`、首段匹配 `^[a-z0-9]+$`；候选逐个 `bundleInstalled`：确认未安装 → orphan，否则保留（uncertain 也保留）。无 orphan → unchanged `i18n.T("没有 Spotlight 孤立规则")`；有 → ready `Note: i18n.Tf("%d 个已卸载 app 的 Spotlight 规则", len(orphans))`、`Detail = capDetail(orphans, 50)`、`snapshot: raw`。run：重新 `readSpotlightRules`；`err != nil || raw != c.snapshot` → failed `i18n.T("规则已变化，请重新检查")`；重新分类（同一函数 `classifySpotlightRules`），无 orphan → skipped `i18n.T("状态已变化")`；`kept` = 非 orphan 的规则（保持原顺序）；`kept` 非空 → `defaults write com.apple.Spotlight EnabledPreferenceRules -array <kept...>`，为空 → `defaults delete com.apple.Spotlight EnabledPreferenceRules`（5s）；失败 → failed `i18n.T("写入 Spotlight 规则失败")`；成功 → applied。
  - `shared_file_list_repair`：根 `env.expand("~/Library/Application Support/com.apple.sharedfilelist")`。check：`context.WithTimeout(ctx, 5*time.Second)`；`filepath.WalkDir`：根不存在 → unchanged `i18n.T("没有损坏的共享文件列表")`；目录读取错误 `errors.Is(err, fs.ErrPermission)` → `permErr = true` 并继续（`fs.SkipDir`），其他错误 → `scanErr`；只处理普通文件（跳过 symlink）、扩展名 `.sfl2`/`.sfl3`/`.sfl4`、路径不含 `ApplicationRecentDocuments`、`CheckPath` 通过、`unix.Access(p, unix.R_OK) == nil`；`ctx.Err() != nil` 时停；逐个 `/usr/bin/plutil -lint <file>`（2s）`err == nil && exit != 0` → 损坏（`statFile` 收进 `files`）；`err != nil`（超时）→ 停。结果：有损坏 → ready `Note: i18n.Tf("%d 个损坏的共享文件列表", n)`、`Detail = capDetail(pretty, 50)`、`Size = 合计`；`scanErr != nil` → failed `i18n.T("无法扫描共享文件列表")`；`permErr` → unavailable `i18n.T("无法读取共享文件列表（可能需要完全磁盘访问）")`；否则 unchanged `i18n.T("没有损坏的共享文件列表")`。run：`valid := func(f fileID) bool { if unix.Access(f.path, unix.R_OK) != nil { return false }; _, exit, err := env.runTimeout(ctx, 2*time.Second, "/usr/bin/plutil", "-lint", f.path); return err == nil && exit != 0 }`；`removeVerified`；失败 → failed `i18n.Tf("%d 个删除失败", failed)`；删除 >0 → applied `Freed: freed`；否则 skipped `i18n.T("状态已变化")`。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize -run 'TestSpotlight|TestPreventNetwork|TestLegacyOverrides|TestSharedFileList'`
  Expected: PASS。

- [ ] **Step 5: 补 i18n 译文**（新增原文：`已开启`、`在网络与 USB 卷上禁止生成 .DS_Store`、`无法读取 Finder 偏好设置`、`写入偏好设置失败`、`没有发现旧覆盖项`、`发现 %d 个旧覆盖项`、`App Nap 全局关闭（NSAppSleepDisabled）`、`跳过磁盘映像校验（%s）`、`无法读取偏好设置`、`%d 个旧覆盖项删除失败`、`无法读取 Spotlight 规则`、`没有 Spotlight 孤立规则`、`%d 个已卸载 app 的 Spotlight 规则`、`规则已变化，请重新检查`、`写入 Spotlight 规则失败`、`没有损坏的共享文件列表`、`无法读取共享文件列表（可能需要完全磁盘访问）`、`无法扫描共享文件列表`、`%d 个损坏的共享文件列表`；已存在则跳过）

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/apps.go internal/core/optimize/tasks_prefs.go internal/core/optimize/apps_test.go internal/core/optimize/tasks_prefs_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 用户级偏好与规则任务：.DS_Store、旧覆盖项、Spotlight 孤立规则、共享文件列表"
```

---

### Task 5: 管理员任务（network_optimization、network_stack_optimize、disk_permissions_repair、spotlight_index_optimize、periodic_maintenance）

**Files:**
- Create: `internal/core/optimize/tasks_admin.go`, `internal/core/optimize/tasks_admin_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 1 的 `Env`、`Check`、`Outcome`、`register`、`adminScript`/`shellQuote`/`i18n`、`harness`。
- Produces:
  - `type vpnState int`，`vpnNone`/`vpnActive`/`vpnUnknown`；`func vpnStatus(ctx context.Context, env *Env) vpnState`
  - `func mdnsLabel(ctx context.Context, env *Env) (string, error)`
  - `func checkNetworkOptimization` / `adminNetworkOptimization`、`checkNetworkStackOptimize` / `adminNetworkStackOptimize`、`checkDiskPermissionsRepair` / `adminDiskPermissionsRepair`、`checkSpotlightIndexOptimize` / `adminSpotlightIndexOptimize`、`checkPeriodicMaintenance` / `adminPeriodicMaintenance`
  - 5 个 `impl` 都只设 `check` 和 `admin`（`admin func(env *Env, c Check) (string, error)`），`run` 为 nil。

- [ ] **Step 1: Write the failing test**（`tasks_admin_test.go`）

```go
func TestVPNDetection(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0); h.reply("route", "   interface: en0\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnNone { t.Fatal("无 VPN 应为 vpnNone") }
	h.reply("scutil", "* (Connected) VPN\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnActive { t.Fatal("scutil Connected 应 vpnActive") }
	h.reply("scutil", "", 0); h.reply("route", "   interface: utun4\n", 0)
	if vpnStatus(context.Background(), h.env) != vpnActive { t.Fatal("utun 默认路由应 vpnActive") }
	h.reply("route", "route: writing to routing socket: not in table\n", 1)
	if vpnStatus(context.Background(), h.env) != vpnNone { t.Fatal("not in table 应 vpnNone") }
	h.reply("route", "something else\n", 2)
	if vpnStatus(context.Background(), h.env) != vpnUnknown { t.Fatal("其他非 0 应 vpnUnknown") }
	h.reply("scutil", "", 1)
	if vpnStatus(context.Background(), h.env) != vpnUnknown { t.Fatal("scutil 非 0 应 vpnUnknown") }
}

func TestNetworkOptimization(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0); h.reply("route", "   interface: en0\n", 0)
	h.reply("plutil", "com.apple.mDNSResponder.reloaded\n", 0)
	c := checkNetworkOptimization(context.Background(), h.env)
	if c.Status != StatusReady || c.snapshot != "com.apple.mDNSResponder.reloaded" { t.Fatalf("check = %+v", c) }
	snip, err := adminNetworkOptimization(h.env, c)
	if err != nil { t.Fatal(err) }
	for _, s := range []string{"/usr/bin/dscacheutil -flushcache", `/bin/launchctl kill SIGHUP "system/com.apple.mDNSResponder.reloaded"`, "VOLE:network_optimization:OK", "VOLE:network_optimization:SKIP:mdns_signal_refused", "VOLE:network_optimization:FAIL", "/usr/bin/sudo -u _mdnsresponder /usr/bin/killall -u _mdnsresponder -HUP mDNSResponder"} {
		if !strings.Contains(snip, s) { t.Fatalf("片段缺 %q：%s", s, snip) }
	}
	if _, err := adminNetworkOptimization(h.env, Check{snapshot: "com.evil"}); err == nil { t.Fatal("异常 label 应报错") }
	h.reply("plutil", "com.apple.mDNSResponder\n", 0); h.reply("scutil", "* (Connected) VPN\n", 0)
	if c := checkNetworkOptimization(context.Background(), h.env); c.Status != StatusSkipped { t.Fatalf("VPN 应跳过：%+v", c) }
}

func TestNetworkStackOptimize(t *testing.T) {
	h := newHarness(t)
	h.reply("scutil", "", 0); h.reply("route", "   interface: en0\n", 0); h.reply("dscacheutil", "name: example.com\n", 0)
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusUnchanged { t.Fatalf("健康应 unchanged：%+v", c) }
	h.reply("route", "not in table\n", 1)
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusReady { t.Fatalf("路由异常应 ready：%+v", c) }
	snip, _ := adminNetworkStackOptimize(h.env, Check{})
	if !strings.Contains(snip, "/sbin/route -n flush") || !strings.Contains(snip, "/usr/sbin/arp -a -d") || !strings.Contains(snip, "VOLE:network_stack_optimize:OK") { t.Fatalf("片段 = %s", snip) }
	h.on("dscacheutil", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if c := checkNetworkStackOptimize(context.Background(), h.env); c.Status != StatusFailed { t.Fatalf("探测超时应 failed：%+v", c) }
}

func TestDiskPermissionsRepair(t *testing.T) {
	h := newHarness(t)
	h.env.UID = os.Getuid()
	if c := checkDiskPermissionsRepair(context.Background(), h.env); c.Status != StatusUnchanged { t.Fatalf("正常应 unchanged：%+v", c) }
	h.env.UID = os.Getuid() + 1
	c := checkDiskPermissionsRepair(context.Background(), h.env)
	if c.Status != StatusReady { t.Fatalf("uid 不一致应 ready：%+v", c) }
	snip, err := adminDiskPermissionsRepair(h.env, c)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(snip, "/usr/sbin/diskutil resetUserPermissions / "+strconv.Itoa(os.Getuid()+1)) { t.Fatalf("片段 = %s", snip) }
}

func TestSpotlightIndexOptimize(t *testing.T) {
	h := newHarness(t)
	h.reply("mdutil", "/:\n\tIndexing enabled.\n", 0)
	h.reply("pmset", "Now drawing from 'AC Power'\n", 0)
	h.on("mdfind", func(args []string) (string, int, error) { h.advance(4 * time.Second); return "/Applications\n", 0, nil })
	c := checkSpotlightIndexOptimize(context.Background(), h.env)
	if c.Status != StatusReady { t.Fatalf("两次慢探测应 ready：%+v", c) }
	if len(h.sleeps) != 1 || h.sleeps[0] != time.Second { t.Fatalf("两次探测应间隔 1s：%v", h.sleeps) }
	snip, _ := adminSpotlightIndexOptimize(h.env, c)
	if !strings.Contains(snip, "/usr/bin/mdutil -E /") || !strings.Contains(snip, "VOLE:spotlight_index_optimize:OK") { t.Fatalf("片段 = %s", snip) }

	h2 := newHarness(t)
	h2.reply("mdutil", "/:\n\tIndexing disabled.\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h2.env); c.Status != StatusSkipped { t.Fatalf("禁用应跳过：%+v", c) }
	h3 := newHarness(t)
	h3.reply("mdutil", "/:\n\tIndexing enabled.\n", 0); h3.reply("pmset", "Now drawing from 'Battery Power'\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h3.env); c.Status != StatusSkipped { t.Fatalf("电池应跳过：%+v", c) }
	h4 := newHarness(t)
	h4.reply("mdutil", "/:\n\tIndexing enabled.\n", 0); h4.reply("pmset", "Now drawing from 'AC Power'\n", 0); h4.reply("mdfind", "/Applications\n", 0)
	if c := checkSpotlightIndexOptimize(context.Background(), h4.env); c.Status != StatusUnchanged { t.Fatalf("快探测应 unchanged：%+v", c) }
}

func TestPeriodicMaintenance(t *testing.T) {
	h := newHarness(t)
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusUnavailable { t.Fatalf("没有 periodic 应 unavailable：%+v", c) }
	h.tools["periodic"] = "/usr/sbin/periodic"
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusReady { t.Fatalf("没有日志应 ready：%+v", c) }
	log := h.write("var/log/daily.out", "x")
	h.env.DailyLogPath = log
	os.Chtimes(log, h.now.Add(-2*24*time.Hour), h.now.Add(-2*24*time.Hour))
	if c := checkPeriodicMaintenance(context.Background(), h.env); c.Status != StatusUnchanged || !strings.Contains(c.Note, "2 天前") { t.Fatalf("2 天前应 unchanged：%+v", c) }
	os.Chtimes(log, h.now.Add(-8*24*time.Hour), h.now.Add(-8*24*time.Hour))
	c := checkPeriodicMaintenance(context.Background(), h.env)
	if c.Status != StatusReady { t.Fatalf("8 天前应 ready：%+v", c) }
	snip, err := adminPeriodicMaintenance(h.env, c)
	if err != nil || !strings.Contains(snip, "/usr/sbin/periodic") || !strings.Contains(snip, "daily weekly monthly") || !strings.Contains(snip, "VOLE:periodic_maintenance:OK") { t.Fatalf("片段 = %q, err = %v", snip, err) }
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize -run 'TestVPN|TestNetwork|TestDiskPermissions|TestSpotlightIndex|TestPeriodic'`
  Expected: 编译失败，`undefined: vpnStatus` 等。

- [ ] **Step 3: Implement `tasks_admin.go`**

  - `vpnStatus`：按设计「已验证事实」与 Mole 逻辑：`env.runTimeout(ctx, 3*time.Second, "/usr/sbin/scutil", "--nc", "list")`：`err != nil || exit != 0` → `vpnUnknown`；`(?m)^\* \(Connected\)` 命中 → `vpnActive`；`env.runTimeout(ctx, 3*time.Second, "/sbin/route", "-n", "get", "default")`：`err != nil` → `vpnUnknown`；`exit != 0`：输出含 `not in table` → `vpnNone`，否则 `vpnUnknown`；`(?m)^\s*interface:\s*(utun\d+)\s*$` 命中 → `vpnActive`；否则 `vpnNone`。
  - `mdnsLabel`：`env.runTimeout(ctx, 3*time.Second, "/usr/bin/plutil", "-extract", "Label", "raw", "-o", "-", "/System/Library/LaunchDaemons/com.apple.mDNSResponder.plist")`；失败或 label 不是 `com.apple.mDNSResponder` / `com.apple.mDNSResponder.reloaded` 返回 error。
  - `network_optimization` check：`vpnActive` → skipped `i18n.T("检测到 VPN，已跳过")`；`vpnUnknown` → failed `i18n.T("无法判断 VPN 状态")`；`mdnsLabel` 出错 → failed `i18n.T("无法读取 mDNSResponder 服务")`；ready `Note: i18n.T("刷新 DNS 缓存（需要管理员权限）")`、`snapshot: label`。admin：校验 `c.snapshot` 为两个常量之一（否则 error `i18n.T("mDNSResponder 服务标签异常")`），返回设计里的脚本片段（`fmt.Sprintf` 时把 shell 里的 `printf '%s'` 写成 `printf '%%s'`，或用字符串拼接）。
  - `network_stack_optimize` check：VPN 同上的 skipped/failed；健康探测：`/sbin/route -n get default`（3s）与 `/usr/bin/dscacheutil -q host -a name example.com`（3s）：`err != nil` → 探测失败；`exit == 0` → 正常；`exit == 1` → 异常；其他 → 探测失败。任一探测失败 → failed `i18n.T("网络健康检查失败")`；两个都正常 → unchanged `i18n.T("网络栈正常")`；否则 ready `Note: i18n.T("清空路由表和 ARP 缓存（需要管理员权限）")`。admin：`if /sbin/route -n flush >/dev/null 2>&1 && /usr/sbin/arp -a -d >/dev/null 2>&1; then echo 'VOLE:network_stack_optimize:OK'; else echo 'VOLE:network_stack_optimize:FAIL'; fi`。
  - `disk_permissions_repair` check：`needsPermissionsRepair(env)`：`os.Lstat(env.Home)` 的 `syscall.Stat_t.Uid != uint32(env.UID)` → true；对 `env.Home`、`env.Home/Library`、`env.Home/Library/Preferences` 中存在的路径，`unix.Access(p, unix.W_OK) != nil` → true；否则 false。false → unchanged `i18n.T("家目录权限正常")`；true → ready `Note: i18n.T("检测到家目录权限异常（需要管理员权限）")`。admin：`if /usr/sbin/diskutil resetUserPermissions / <env.UID> >/dev/null 2>&1; then echo 'VOLE:disk_permissions_repair:OK'; else echo 'VOLE:disk_permissions_repair:FAIL'; fi`（UID 用 `strconv.Itoa`）。
  - `spotlight_index_optimize` check：`/usr/bin/mdutil -s /`（3s）：`err != nil || exit != 0` → failed `i18n.T("无法读取 Spotlight 索引状态")`；输出小写含 `indexing and searching disabled` 或 `indexing disabled` → skipped `i18n.T("Spotlight 索引已关闭")`；含 `indexing enabled`：`/usr/bin/pmset -g batt`（3s）：`err != nil || exit != 0` → failed `i18n.T("无法读取电源状态")`；输出不含 `AC Power` → skipped `i18n.T("使用电池时不重建 Spotlight 索引")`；否则两次探测：`start := env.Now()`，`out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/mdfind", "kMDItemFSName == 'Applications'")`，`elapsed := env.Now().Sub(start)`；`err != nil`：`errors.Is(err, context.DeadlineExceeded)` → `slow++`，其他 → `probeFailed++`；`exit != 0` → `probeFailed++`；`elapsed > 3*time.Second` → `slow++`；两次之间 `env.sleep(ctx, time.Second)`（第一次后、第二次前）；`probeFailed > 0` → failed `i18n.T("Spotlight 搜索探测失败")`；`slow >= 2` → ready `Note: i18n.T("Spotlight 搜索较慢，将重建索引（可能需要 1–2 小时）")`；否则 unchanged `i18n.T("Spotlight 索引正常")`；mdutil 其他输出 → unchanged 同上。admin：`if /usr/bin/mdutil -E / >/dev/null 2>&1; then echo 'VOLE:spotlight_index_optimize:OK'; else echo 'VOLE:spotlight_index_optimize:FAIL'; fi`。
  - `periodic_maintenance` check：`env.LookPath("periodic")` 失败 → unavailable `i18n.T("当前 macOS 版本没有 periodic（macOS 26+ 已移除）")`；`info, err := os.Stat(env.DailyLogPath)`：`err != nil` → ready；`age := env.Now().Sub(info.ModTime())`，`age > 7*24*time.Hour` → ready `Note: i18n.T("运行 daily/weekly/monthly 维护脚本（需要管理员权限）")`；否则 unchanged `i18n.Tf("定期维护最近已运行（%d 天前）", int(age/(24*time.Hour)))`。admin：`p, err := env.LookPath("periodic")`（err → error）；`if <shellQuote(p)> daily weekly monthly >/dev/null 2>&1; then echo 'VOLE:periodic_maintenance:OK'; else echo 'VOLE:periodic_maintenance:FAIL'; fi`。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize -run 'TestVPN|TestNetwork|TestDiskPermissions|TestSpotlightIndex|TestPeriodic'`
  Expected: PASS。

- [ ] **Step 5: 补 i18n 译文**（新增原文：`检测到 VPN，已跳过`、`无法判断 VPN 状态`、`无法读取 mDNSResponder 服务`、`刷新 DNS 缓存（需要管理员权限）`、`mDNSResponder 服务标签异常`、`网络健康检查失败`、`网络栈正常`、`清空路由表和 ARP 缓存（需要管理员权限）`、`家目录权限正常`、`检测到家目录权限异常（需要管理员权限）`、`无法读取 Spotlight 索引状态`、`Spotlight 索引已关闭`、`使用电池时不重建 Spotlight 索引`、`无法读取电源状态`、`Spotlight 搜索探测失败`、`Spotlight 搜索较慢，将重建索引（可能需要 1–2 小时）`、`Spotlight 索引正常`、`当前 macOS 版本没有 periodic（macOS 26+ 已移除）`、`运行 daily/weekly/monthly 维护脚本（需要管理员权限）`、`定期维护最近已运行（%d 天前）`；已存在则跳过）

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/tasks_admin.go internal/core/optimize/tasks_admin_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 管理员任务：DNS/网络栈刷新、权限修复、Spotlight 重建、定期维护"
```

---

### Task 6: 只读检查任务（disk_verify、login_items_audit、launch_agents_cleanup）与注册完整性测试

**Files:**
- Create: `internal/core/optimize/tasks_audit.go`, `internal/core/optimize/tasks_audit_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 1–5 的 `Env`、`Check`、`Outcome`、`register`、`impl`、`installedApps`/`appMetas`/`appNameMatches`、`i18n`、`harness`。
- Produces:
  - `func checkDiskVerify(ctx context.Context, env *Env) Check`、`func runDiskVerify(ctx context.Context, env *Env, c Check) Outcome`
  - `const loginItemsScript string`（设计「18. login_items_audit」里的 AppleScript 原文）
  - `func checkLoginItemsAudit(ctx context.Context, env *Env) Check`、`func loginItemNameVariants(name string) []string`
  - `func checkLaunchAgentsCleanup(ctx context.Context, env *Env) Check`

- [ ] **Step 1: Write the failing test**（`tasks_audit_test.go`）

```go
func TestDiskVerify(t *testing.T) {
	h := newHarness(t)
	c := checkDiskVerify(context.Background(), h.env)
	if c.Status != StatusReady { t.Fatalf("check = %+v", c) }
	h.reply("diskutil", "Verifying volume \"/\"\nThe volume / appears to be OK.\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusUnchanged { t.Fatalf("OK 应 unchanged：%+v", o) }
	h.reply("diskutil", "error: could not verify volume\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusAttention { t.Fatalf("error 应 attention：%+v", o) }
	h.reply("diskutil", "Permission denied\n", 1)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed || !strings.Contains(o.Note, "Permission denied") { t.Fatalf("退出非 0 应 failed：%+v", o) }
	h.reply("diskutil", "something unexpected\n", 0)
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed { t.Fatalf("无法识别应 failed：%+v", o) }
	h.on("diskutil", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if o := runDiskVerify(context.Background(), h.env, c); o.Status != StatusFailed || !strings.Contains(o.Note, "超时") { t.Fatalf("超时应 failed：%+v", o) }
}

func TestLoginItemsAudit(t *testing.T) {
	h := newHarness(t)
	existing := h.mkdir("Applications/Existing.app")
	h.on("osascript", func(args []string) (string, int, error) {
		if args[0] != "-e" || args[1] != loginItemsScript { return "", 1, nil }
		return "Existing\t" + existing + "\nMissing\t/Applications/Missing.app\nByName\t\n", 0, nil
	})
	h.on("mdfind", func(args []string) (string, int, error) { return "", 0, nil })
	h.on("plutil", func(args []string) (string, int, error) { return "", 1, nil })
	c := checkLoginItemsAudit(context.Background(), h.env)
	if c.Status != StatusAttention || len(c.Detail) != 2 || c.Detail[0] != "Missing" || c.Detail[1] != "ByName" { t.Fatalf("check = %+v", c) }

	h2 := newHarness(t)
	h2.on("osascript", func(args []string) (string, int, error) { return "", -1, context.DeadlineExceeded })
	if c := checkLoginItemsAudit(context.Background(), h2.env); c.Status != StatusUnavailable { t.Fatalf("超时应 unavailable：%+v", c) }
	h3 := newHarness(t)
	h3.on("osascript", func(args []string) (string, int, error) { return "Not authorized to send Apple events", 1, nil })
	if c := checkLoginItemsAudit(context.Background(), h3.env); c.Status != StatusFailed { t.Fatalf("权限被拒应 failed：%+v", c) }
	h4 := newHarness(t)
	h4.on("osascript", func(args []string) (string, int, error) { return "", 0, nil })
	if c := checkLoginItemsAudit(context.Background(), h4.env); c.Status != StatusUnchanged { t.Fatalf("空应 unchanged：%+v", c) }
}

func TestLaunchAgentsCleanup(t *testing.T) {
	h := newHarness(t)
	h.write("Library/LaunchAgents/com.example.gone.plist", "x")
	h.write("Library/LaunchAgents/com.example.ok.plist", "x")
	h.on("PlistBuddy", func(args []string) (string, int, error) {
		file := args[len(args)-1]; cmd := args[1]
		switch {
		case strings.Contains(file, "gone") && cmd == "Print :Program": return "/Applications/Gone.app/Contents/MacOS/Gone\n", 0, nil
		case strings.Contains(file, "gone") && cmd == "Print :Label": return "com.example.gone\n", 0, nil
		case strings.Contains(file, "ok") && cmd == "Print :Program": return "/bin/ls\n", 0, nil
		case strings.Contains(file, "ok") && cmd == "Print :Label": return "com.example.ok\n", 0, nil
		}
		return "", 1, nil
	})
	c := checkLaunchAgentsCleanup(context.Background(), h.env)
	if c.Status != StatusAttention || len(c.Detail) != 1 || !strings.Contains(c.Detail[0], "com.example.gone") || !strings.Contains(c.Detail[0], "/Applications/Gone.app/Contents/MacOS/Gone") { t.Fatalf("check = %+v", c) }
}

func TestAllTasksRegistered(t *testing.T) {
	if len(impls) != 19 { t.Fatalf("注册了 %d 个任务，要 19", len(impls)) }
	for _, task := range catalog {
		im, ok := impls[task.ID]
		if !ok || im.check == nil { t.Fatalf("%s 没有 check", task.ID) }
		switch {
		case task.Group == GroupAdmin:
			if im.admin == nil || im.run != nil { t.Fatalf("%s 应只有 admin", task.ID) }
		case !task.Actionable:
			if im.run != nil { t.Fatalf("%s 是只读检查，不应有 run", task.ID) }
		default:
			if im.run == nil { t.Fatalf("%s 缺少 run", task.ID) }
		}
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/core/optimize -run 'TestDiskVerify|TestLoginItems|TestLaunchAgents|TestAllTasksRegistered'`
  Expected: 编译失败，`undefined: checkDiskVerify` 等。

- [ ] **Step 3: Implement `tasks_audit.go`**

  - `disk_verify`：check 恒为 ready `Note: i18n.T("只读校验文件系统，可能需要一些时间；默认不勾选")`。run：`out, exit, err := env.runTimeout(ctx, 30*time.Second, "/usr/sbin/diskutil", "verifyVolume", "/")`；`err != nil`：`errors.Is(err, context.DeadlineExceeded)` → failed `i18n.T("磁盘校验超时（超过 30 秒）")`，否则 failed `i18n.T("无法运行磁盘校验：") + err.Error()`；`exit != 0` → failed `i18n.T("磁盘校验失败：") + firstLine(out)`（取第一行非空 trim，空则 `i18n.Tf("退出码 %d", exit)`）；`lower := strings.ToLower(string(out))`：含 `appears to be ok` → unchanged `i18n.T("文件系统正常")`；含 `error`/`corrupt`/`invalid` 任一 → attention `i18n.T("检测到磁盘问题，建议运行 sudo diskutil repairVolume /")`；否则 failed `i18n.T("无法识别磁盘校验结果")`。
  - `login_items_audit`：`loginItemsScript` 原样复制设计里的 AppleScript。check：`out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/osascript", "-e", loginItemsScript)`；`err != nil`：`errors.Is(err, context.DeadlineExceeded)` → unavailable `i18n.T("读取登录项超时")`，否则 failed `i18n.T("无法读取登录项（可能需要允许 Vole 控制 System Events）")`；`exit != 0` → failed 同上。解析：按行 split，`name, path, _ := strings.Cut(line, "\t")`，跳过空行。空 → unchanged `i18n.T("没有登录项")`。逐项：`path != "" && os.Lstat(path) == nil` → 正常；否则按名字解析：`variants := loginItemNameVariants(name)`（原名、去空格、去掉末尾 `Client`/`Helper`/`Agent`/`Launcher`/`Service` 后缀——大小写不敏感，去重保序）；对每个 variant 跑 `env.runTimeout(ctx, 2*time.Second, "/usr/bin/mdfind", fmt.Sprintf("kMDItemFSName == '%s.app'", v))`：`err != nil || exit != 0` → 该登录项 `uncertain = true`（继续试其他 variant）；输出非空 → 命中。都没命中且未 uncertain → 扫 `installedApps(env)` + `appMetas`，`appNameMatches(meta, variant)` 任一命中 → 正常；`installedApps` 根目录读不了也置 `uncertain`（用 `os.ReadDir` 检查每个 `env.AppRoots` 存在的目录）。全部未命中且不 uncertain → 收进 `broken`（名字）。整体：`uncertainCount > 0` → failed `i18n.T("登录项检查未完成")`（Detail 保留已确认 broken 名字）；`len(broken) > 0` → attention `i18n.Tf("%d 个登录项指向不存在的 app · 可在 系统设置 › 通用 › 登录项 中移除", len(broken))`、`Detail: broken`；否则 unchanged `i18n.Tf("%d 个登录项正常", len(items))`。（可选的 `sfltool dumpbtm` 兜底本次不做。）
  - `launch_agents_cleanup`：`dir := env.expand("~/Library/LaunchAgents")`；`entries, err := os.ReadDir(dir)`：`os.IsNotExist(err)` → unchanged `i18n.T("LaunchAgents 全部正常")`；其他 err → failed `i18n.T("无法读取 LaunchAgents 目录")`。对每个 `*.plist` 普通文件（跳过 symlink）：`program := plistBuddy(ctx, env, file, "Print :Program")`，空则 `plistBuddy(ctx, env, file, "Print :ProgramArguments:0")`；`plistBuddy` 返回 `(value string, timedOut bool)`：`env.runTimeout(ctx, 2*time.Second, "/usr/libexec/PlistBuddy", "-c", cmd, file)`，`err != nil` → 若 `errors.Is(err, context.DeadlineExceeded)` 或 `errors.Is(err, context.Canceled)` 记 timedOut=true，否则视为无值；`exit != 0` → 无值；否则 trim。若 timedOut → `timedOut++`、继续。`program` 非空且 `filepath.IsAbs(program)` 且 `os.Lstat(program)` 返回 `IsNotExist`：若 `volumeMounted(program)`（不在 `/Volumes/` 下返回 true；在 `/Volumes/<disk>/…` 下时 `os.Stat("/Volumes/"+disk)` 成功才返回 true）→ broken：label 用 `plistBuddy(..., "Print :Label")`，空则 `strings.TrimSuffix(name, ".plist")`；`Detail` 追加 `i18n.Tf("%s: 程序不存在 %s", label, program)`。结果：`len(broken) > 0` → attention `i18n.Tf("%d 个 LaunchAgent 指向不存在的程序（未删除）", len(broken))`、`Detail: broken`；`timedOut > 0` → failed `i18n.Tf("%d 个 LaunchAgent 读取超时", timedOut)`；否则 unchanged `i18n.T("LaunchAgents 全部正常")`。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/core/optimize`
  Expected: PASS（全部测试，含 `TestAllTasksRegistered`）。

- [ ] **Step 5: 补 i18n 译文**（新增原文：`只读校验文件系统，可能需要一些时间；默认不勾选`、`磁盘校验超时（超过 30 秒）`、`无法运行磁盘校验：`、`磁盘校验失败：`、`退出码 %d`、`文件系统正常`、`检测到磁盘问题，建议运行 sudo diskutil repairVolume /`、`无法识别磁盘校验结果`、`读取登录项超时`、`无法读取登录项（可能需要允许 Vole 控制 System Events）`、`没有登录项`、`登录项检查未完成`、`%d 个登录项指向不存在的 app · 可在 系统设置 › 通用 › 登录项 中移除`、`%d 个登录项正常`、`无法读取 LaunchAgents 目录`、`%s: 程序不存在 %s`、`%d 个 LaunchAgent 指向不存在的程序（未删除）`、`%d 个 LaunchAgent 读取超时`、`LaunchAgents 全部正常`；已存在则跳过）

  Run: `go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/tasks_audit.go internal/core/optimize/tasks_audit_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 只读检查任务：磁盘校验、登录项检查、LaunchAgents 检查"
```

---

### Task 7: features/optimize 模块状态机

**Files:**
- Create: `internal/features/optimize/module.go`, `internal/features/optimize/module_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: `core "vole/internal/core/optimize"`、`i18n`、`kit`（`kit.Teal()`）、`module`、`task`。
- Produces（Task 8 的视图依赖这些方法与字段）:
  - `type Backend interface { Check(ctx context.Context, progress func(taskID string, done bool)) ([]core.Check, error); Run(ctx context.Context, checks []core.Check, progress func(done, total int, o core.Outcome)) *core.Report; LogDir() string }`
  - `func NewBackend() Backend`（`core.DefaultEnv()` 失败返回 `errBackend{err}`：`Check` 返回 `nil, err`，`Run` 返回 `&core.Report{}`，`LogDir` 返回 `""`；否则 `coreBackend{env}` 直接转发到 `core.CheckAll` / `core.Run`）
  - `type phase int`，`phaseHome`/`phaseChecking`/`phaseResults`/`phaseRunning`/`phaseDone`
  - `func New(be Backend) *Module`
  - `type Module struct`：字段 `be Backend`、`theme kit.Theme`、`tasks *task.Runner`、`phase phase`、`running []string`、`scanErr error`、`checks []core.Check`、`sel map[string]bool`、`expanded map[string]bool`、`confirm bool`、`plan []core.Check`、`runDone int`、`runFreed int64`、`runCancel context.CancelFunc`、`cancelling bool`、`report *core.Report`、`openPath func(path string)`
  - 方法：`ID() string`（`"optimize"`）、`Title() string`（`i18n.T("优化")`）、`Theme() kit.Theme`、`Init(h module.Host)`、`OnActivate()`（空）、`OnDeactivate()`（空）、`FullPage() bool`（`results`/`running`/`done` 为 true）、`startCheck()`、`cancelCheck()`、`closeResults()`、`recommend()`、`selectAll()`、`clearAll()`、`toggle(id string)`、`selected() []core.Check`、`startRun()`、`cancelRun()`、`finish()`；包级 `func selectable(c core.Check) bool`（`c.Task.Actionable && c.Status == core.StatusReady`，Task 8 的视图也用）
  - 测试支撑（`module_test.go`）：`type fakeBackend`（字段 `checks []core.Check`、`checkErr error`、`checkGate chan struct{}`、`runGate chan struct{}`、`runs [][]core.Check`、`runReport *core.Report`、`logDir string`，带互斥锁记录 `runs`）。行为：`Check` 先 `progress("cache_refresh", false)`，`checkGate != nil` 时 `select { case <-f.checkGate: case <-ctx.Done(): return nil, ctx.Err() }`，再 `progress("cache_refresh", true)`，返回 `f.checks, f.checkErr`；`Run` 记录 `checks` 到 `runs`，`runGate != nil` 时 `select { case <-f.runGate: case <-ctx.Done(): return &core.Report{Canceled: true} }`，`runReport != nil` 直接返回，否则构造 `Report`：每项 `Outcome{Check: c, Status: core.StatusApplied, Freed: c.Size}`，累加 `Freed` 并回调 `progress(i+1, len(checks), o)`。`newHarness(t, be) *harness`（`task.NewRunner(func(fn func()) { h.main <- fn })`，`drain(wait)`，`h.m.openPath` 记录到 `h.opened`）、`chk(id string, status core.Status, size int64, note string) core.Check`（从 `core.TaskByID` 取 Task）。

- [ ] **Step 1: Write the failing test**（`module_test.go`）

```go
func TestCheckFlowAndSelection(t *testing.T) {
	be := &fakeBackend{
		checks: []core.Check{
			chk("cache_refresh", core.StatusReady, 1024, "刷新缓存"),
			chk("saved_state_cleanup", core.StatusReady, 2048, "旧状态"),
			chk("network_optimization", core.StatusReady, 0, "DNS"),
			chk("sqlite_vacuum", core.StatusUnchanged, 0, "已最优"),
			chk("disk_verify", core.StatusReady, 0, "校验"),
			chk("login_items_audit", core.StatusAttention, 0, "1 个失效"),
		},
		checkGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(30 * time.Millisecond)
	if h.m.phase != phaseChecking || len(h.m.running) != 1 || h.m.running[0] != "cache_refresh" { t.Fatalf("phase=%v running=%v", h.m.phase, h.m.running) }
	close(be.checkGate)
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseResults { t.Fatalf("phase = %v", h.m.phase) }
	if ids := selIDs(h.m.selected()); ids != "cache_refresh" { t.Fatalf("默认勾选 = %s", ids) }
	h.m.selectAll()
	if ids := selIDs(h.m.selected()); ids != "cache_refresh,saved_state_cleanup,network_optimization,disk_verify" { t.Fatalf("全选 = %s", ids) }
	h.m.clearAll()
	if len(h.m.selected()) != 0 { t.Fatal("清空后应为 0") }
	h.m.recommend()
	if ids := selIDs(h.m.selected()); ids != "cache_refresh" { t.Fatalf("推荐 = %s", ids) }
	h.m.toggle("saved_state_cleanup")
	if ids := selIDs(h.m.selected()); ids != "cache_refresh,saved_state_cleanup" { t.Fatalf("toggle = %s", ids) }
	if !h.m.FullPage() { t.Fatal("结果页应整页") }
	h.m.closeResults()
	if h.m.phase != phaseHome || h.m.checks != nil { t.Fatalf("关闭后应回首屏：%v", h.m.phase) }
}

func TestPlanOrderAndRun(t *testing.T) {
	be := &fakeBackend{
		checks: []core.Check{
			chk("cache_refresh", core.StatusReady, 1024, ""),
			chk("network_optimization", core.StatusReady, 0, ""),
			chk("disk_verify", core.StatusReady, 0, ""),
		},
		runGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck(); h.drain(100 * time.Millisecond)
	h.m.selectAll()
	h.m.confirm = true
	h.m.startRun()
	h.drain(30 * time.Millisecond)
	if h.m.phase != phaseRunning || h.m.confirm { t.Fatalf("phase=%v confirm=%v", h.m.phase, h.m.confirm) }
	if got := planIDs(h.m.plan); got != "cache_refresh,disk_verify,network_optimization" { t.Fatalf("plan = %s", got) }
	close(be.runGate)
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseDone || h.m.report == nil || h.m.report.Freed != 1024 { t.Fatalf("phase=%v report=%+v", h.m.phase, h.m.report) }
	h.m.finish()
	if h.m.phase != phaseHome || h.m.report != nil || h.m.plan != nil { t.Fatalf("finish 后 = %+v", h.m) }
}

func TestCheckCancelAndError(t *testing.T) {
	be := &fakeBackend{checkGate: make(chan struct{})}
	h := newHarness(t, be)
	h.m.startCheck(); h.drain(30 * time.Millisecond)
	h.m.cancelCheck()
	h.drain(50 * time.Millisecond)
	if h.m.phase != phaseHome || h.m.running != nil || h.m.scanErr != nil { t.Fatalf("取消检查后 = %v %v %v", h.m.phase, h.m.running, h.m.scanErr) }
	be2 := &fakeBackend{checkErr: errors.New("boom")}
	h2 := newHarness(t, be2)
	h2.m.startCheck(); h2.drain(100 * time.Millisecond)
	if h2.m.phase != phaseHome || h2.m.scanErr == nil { t.Fatalf("检查失败后 = %v %v", h2.m.phase, h2.m.scanErr) }
}

func TestRunCancel(t *testing.T) {
	be := &fakeBackend{checks: []core.Check{chk("cache_refresh", core.StatusReady, 1024, "")}, runGate: make(chan struct{})}
	h := newHarness(t, be)
	h.m.startCheck(); h.drain(100 * time.Millisecond)
	h.m.recommend(); h.m.confirm = true; h.m.startRun(); h.drain(30 * time.Millisecond)
	h.m.cancelRun()
	if !h.m.cancelling { t.Fatal("cancelling 应为 true") }
	h.drain(100 * time.Millisecond)
	if h.m.phase != phaseDone || h.m.report == nil || !h.m.report.Canceled { t.Fatalf("phase=%v report=%+v", h.m.phase, h.m.report) }
}
```

（`selIDs`/`planIDs` 是测试里的小工具，把 `[]core.Check` 的 Task.ID 用逗号拼起来。）

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/features/optimize`
  Expected: 编译失败，`undefined: newHarness`、`undefined: Module` 等。

- [ ] **Step 3: Implement `module.go`**

  - 字段与签名按 Interfaces。`New` 设 `theme: kit.Teal()`、`sel: map[string]bool{}`、`expanded: map[string]bool{}`、`openPath: func(p string) { _ = mygo.Shell.OpenPath(p) }`。
  - `startCheck`：`phase = phaseChecking`、`running = nil`、`scanErr = nil`；`task.Stream(m.tasks, "check", func(ctx, emit) error { checks, err := be.Check(ctx, func(id string, done bool) { emit(checkEvent{id: id, done: done}) }); emit(checkEvent{checks: checks, err: err, final: true}); return nil }, m.onCheckEvent, nil)`。`onCheckEvent`：非 final 时 done → 从 `running` 删除 id，否则追加（`contains`/`remove` 同 clean）；final 时 `err != nil || checks == nil` → `phase = phaseHome`、`scanErr = err`；否则 `checks` 保存、`expanded = map[string]bool{}`、`recommend()`、`phase = phaseResults`。`cancelCheck`：`m.tasks.Cancel("check")`、`phase = phaseHome`、`running = nil`、`scanErr = nil`。
  - `closeResults`：`phase = phaseHome`、`checks = nil`、`confirm = false`、`scanErr = nil`。
  - `selectable(c core.Check) bool`：`c.Task.Actionable && c.Status == core.StatusReady`。`recommend`：清空后对 `selectable && Task.Default` 置 true。`selectAll`：所有 selectable 置 true。`clearAll`：新 map。`toggle(id)`：在 `checks` 里找到且 selectable 才翻转。`selected()`：按 `checks` 顺序返回 selectable 且 `sel[id]` 的项。
  - `startRun`：`plan := core.Order(m.selected())`；空则返回；`confirm = false`、`phase = phaseRunning`、`plan` 保存、`runDone = 0`、`runFreed = 0`、`cancelling = false`、`report = nil`；`userCtx, cancel := context.WithCancel(context.Background()); m.runCancel = cancel`；`task.Stream(m.tasks, "run", ...)` 与 clean 完全同构（`context.WithCancel(userCtx)` + `context.AfterFunc(ctx, stop)`，`rep := be.Run(rctx, plan, func(done, total int, o core.Outcome) { emit(runEvent{done: done, o: o}) })`，最后 `emit(runEvent{report: rep})`）。`onRunEvent`：`report == nil` → `runDone = e.done`、`runFreed += e.o.Freed`；否则 `report = e.report`、`phase = phaseDone`、`runCancel = nil`。`cancelRun`：`runCancel != nil && !cancelling` 时置 `cancelling = true` 并调 `runCancel()`。`finish`：`phase = phaseHome`、`checks = nil`、`report = nil`、`plan = nil`、`sel = map[string]bool{}`、`expanded = map[string]bool{}`、`confirm = false`、`cancelling = false`、`runDone = 0`、`runFreed = 0`。
  - 本任务新增 i18n 原文：`优化`（已存在则复用）。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/features/optimize`
  Expected: PASS；再跑 `go test ./internal/i18n` 确认（`优化` 若已存在无需改）。

- [ ] **Step 5: Commit**

```bash
git add internal/features/optimize/module.go internal/features/optimize/module_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 优化 tab 状态机：检查、勾选、确认、执行与取消"
```

---

### Task 8: features/optimize 界面（首屏/检查中/结果页/确认框/执行中/完成页）

**Files:**
- Create: `internal/features/optimize/view.go`, `internal/features/optimize/view_test.go`
- Modify: `internal/i18n/en.go`, `ko.go`

**Interfaces:**
- Consumes: Task 7 的 `Module` 字段/方法、`core.Check`/`core.Status`/`core.Group`、`kit`（`Theme`、`PageTop`、`PageX`、`RadiusL`、`TextBody`、`TextTitle`、`TextLargeTitle`、`TextDisplay`、`TextHeadline`、`TextSecondary`、`TextCaption`、`WeightSemibold`、`Mono`、`ButtonL`、`HumanSize`、`RunningVole`、`RunningFPS`、`Hero`、`PillButton`、`Check`、`IconButton`、`Art`、`ArtCleanHome`、`ArtCleanDone`、`ArtL`、`ArtM`、`Dot`、`CloseIcon`、`LineIcon`）、`ui`。
- Produces:
  - `func (m *Module) View(c *ui.Context)`（`view.go` 里同时加 `var _ module.Module = (*Module)(nil)`、`var _ module.FullPage = (*Module)(nil)`）
  - 包级映射 `taskTitles`、`taskDescs`（key 为 19 个 Task.ID，值为 `i18n.T` 字面量；标题/说明用设计「19 项任务与分组」表的中文原文）
  - `func taskTitle(id string) string`、`func selectable(c core.Check) bool` 已在 module.go（view 直接用）、`func checkTag(c core.Check) (string, ui.Color)`、`func tag(c *ui.Context, text string, color ui.Color) ui.Element`

- [ ] **Step 1: Write the failing test**（`view_test.go`，仿 clean 的 `module_test.go` harness：`ui.NewTester` 1194×762、`click(label)` 调 `tt.Click` 后 `tt.Frame()`、`want(...)`、`drain(wait)`）

```go
func sampleChecks() []core.Check {
	checks := []core.Check{
		chk("cache_refresh", core.StatusReady, 1024, "重建 QuickLook 缩略图与图标缓存"),
		chk("saved_state_cleanup", core.StatusReady, 2048, "3 个 30 天前的保存状态"),
		chk("network_optimization", core.StatusReady, 0, "刷新 DNS 缓存（需要管理员权限）"),
		chk("sqlite_vacuum", core.StatusUnchanged, 0, "数据库已是最优"),
		chk("login_items_audit", core.StatusAttention, 0, "1 个登录项指向不存在的 app"),
		chk("disk_verify", core.StatusReady, 0, "只读校验文件系统，可能需要一些时间；默认不勾选"),
	}
	checks[1].Detail = []string{"~/Library/Saved Application State/x.savedState"}
	return checks
}

func TestOptimizeUI(t *testing.T) {
	be := &fakeBackend{checks: sampleChecks(), checkGate: make(chan struct{}), runGate: make(chan struct{}), logDir: "/tmp/vole-logs"}
	h := newUIHarness(t, be)
	h.tt.Frame()
	h.want("给系统做一次小保养", "检查", "检查只读，不会修改系统；确认后才会执行所选项目")
	h.click("检查")
	h.drain(50 * time.Millisecond)
	h.want("正在检查", "正在检查：Finder 缓存刷新", "取消")
	close(be.checkGate)
	h.drain(100 * time.Millisecond)
	h.want("准备开始优化", "用户级", "需要管理员权限", "只读检查", "已选 1 项 · 预计释放 1.02 KB")
	h.want("无需处理", "需要注意", "需确认", "需要管理员权限")
	h.click("展开明细 应用状态清理")
	h.want("~/Library/Saved Application State/x.savedState")
	h.click("全选")
	h.want("已选 4 项")
	h.click("清空")
	h.want("已选 0 项")
	h.click("推荐")
	h.click("勾选 应用状态清理")
	h.click("勾选 网络缓存刷新")
	h.want("已选 3 项")
	h.click("开始优化")
	h.want("优化 3 项？", "将执行 3 项（其中管理员任务 1 项）", "包含需要管理员权限的任务：会弹一次管理员密码框。", "旧保存状态、损坏配置、共享文件列表、下载记录、旧通知和使用数据会直接删除，不进废纸篓，删除后无法恢复。", "刷新 DNS 或网络栈时网络可能短暂中断。")
	h.click("确认开始优化")
	h.drain(50 * time.Millisecond)
	h.want("优化中", "第 1 / 3 项 · 已释放 0 B")
	close(be.runGate)
	h.drain(100 * time.Millisecond)
	h.want("优化完成", "已释放 3.07 KB", "执行 3 项 · 无需处理 0 项 · 跳过 0 项")
	h.click("查看日志")
	if len(h.opened) != 1 || h.opened[0] != be.logDir { t.Fatalf("查看日志 = %v", h.opened) }
	h.click("完成")
	h.want("给系统做一次小保养")
}

func TestOptimizeUIEmptyAndError(t *testing.T) {
	be := &fakeBackend{checkErr: errors.New("磁盘出错")}
	h := newUIHarness(t, be)
	h.click("检查")
	h.drain(100 * time.Millisecond)
	h.want("检查失败：磁盘出错")
	h2 := newUIHarness(t, &fakeBackend{checks: []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "没有需要刷新的缓存")}})
	h2.click("检查"); h2.drain(100 * time.Millisecond)
	h2.want("已选 0 项 · 预计释放 0 B")
	h2.m.startRun()
	if h2.m.phase != phaseResults || h2.m.confirm { t.Fatalf("0 项不应开始执行：%v", h2.m.phase) }
}

func TestOptimizeUIDetailAndCancel(t *testing.T) {
	be := &fakeBackend{checks: sampleChecks()}
	h := newUIHarness(t, be)
	h.click("检查"); h.drain(100 * time.Millisecond)
	h.click("展开明细 应用状态清理")
	h.want("~/Library/Saved Application State/x.savedState")
	// 取消检查
	be2 := &fakeBackend{checkGate: make(chan struct{})}
	h2 := newUIHarness(t, be2)
	h2.click("检查"); h2.drain(30 * time.Millisecond)
	h2.click("取消"); h2.drain(50 * time.Millisecond)
	h2.want("给系统做一次小保养")
}
```

（`newUIHarness` 与 clean 的 `newHarness` 同构：`task.NewRunner(func(fn func()) { h.main <- fn })`，`m.openPath = func(p string) { h.opened = append(h.opened, p) }`，`ui.NewTester(func(c *ui.Context) { h.m.View(c) }, 1194, 762)`，`drain` 排空 `h.main` 后调 `tt.Frame()`；`h.want`/`h.click` 同 clean 测试。）

- [ ] **Step 2: Run test to verify it fails**

  Run: `go test ./internal/features/optimize -run 'TestOptimizeUI'`
  Expected: 编译失败，`undefined: newUIHarness`（或 `m.View` 缺失）。

- [ ] **Step 3: Implement `view.go`**

  颜色变量同 clean：`blue = ui.Hex("#4b9dff")`、`orange = ui.Hex("#f0a04b")`、`red = ui.Hex("#f08a7a")`、`white = ui.Hex("#ffffff")`、`ink = ui.Hex("#111111")`、`gray = ui.RGBA(245, 241, 236, 0.62)`；图标 `chevDown`/`chevRight`/`closeIcon = kit.CloseIcon`；`bottomBarH = 76`。

  - `taskTitles` / `taskDescs`：19 项按设计表的「中文标题」「说明」列（`sqlite_vacuum` 说明用 `压缩 Mail、Safari 与 Messages 的 SQLite 数据库`）。
  - `View`：按 `m.phase` 分发：`phaseChecking → checkingView`、`phaseResults → resultsView`、`phaseRunning → runningView`、`phaseDone → doneView`、默认 `homeView`。
  - `homeView`：仿 clean `homeView`：`kit.Art(c, kit.ArtCleanHome, kit.ArtL)`；标语 `i18n.T("给系统做一次小保养")`（`TextHeadline`、`t.Muted`）；白色大按钮 `c.Key("scan")`、`Label(i18n.T("检查"))`、240 宽、`kit.ButtonL` 高、圆角 `ButtonL/2`、`Background(white)`、`TextColor(ink)`、`Shadow(0, 6, 24, 0, ui.RGBA(0, 0, 0, 0.35))`、hover 背景 `#f0f2f7`、子文本 `i18n.T("检查")`、`OnClick(m.startCheck)`；小字 `i18n.T("检查只读，不会修改系统；确认后才会执行所选项目")`（`TextSecondary`、`t.Faint`、居中）；`m.scanErr != nil` 时显示 `i18n.T("检查失败：") + m.scanErr.Error()`（`TextSecondary`、`red`、`MaxWidth(480)`、居中）。
  - `checkingView`：仿 clean `scanningView`：`kit.RunningVole(c, 2*kit.Hero, kit.RunningFPS, true)`；`i18n.T("正在检查")`（`TextLargeTitle`、`WeightSemibold`）；`kit.Dot(c, blue, 6)` + 文本：`running` 为空时 `i18n.T("正在准备")`，否则 `i18n.T("正在检查：") + strings.Join(标题列表, i18n.T("、"))`；`kit.PillButton(c.Key("cancel-scan"), t, i18n.T("取消"), false).OnClick(m.cancelCheck)`。
  - `resultsView`：`ui.Box(c).Fill()` 包 `ui.Column(c).Fill()`：`resultsHeader` + `ui.Scroll(c.Key("groups")).Grow(1).FillWidth().MinHeight(0)` 内 `ui.Column` 依次画 `groupCard(c, t, core.GroupUser)`、`GroupAdmin`、`GroupAudit` + `bottomBar`；`m.confirm` 时叠 `confirmDialog`。
    - `resultsHeader`：拖动条 `ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()`；标题 `i18n.T("准备开始优化")`（`TextLargeTitle`、`WeightSemibold`）；副标题 `fmt.Sprintf(i18n.T("已选 %d 项 · 预计释放 %s"), len(sel), kit.HumanSize(selSize))`（`Mono`、`TextSecondary`、`t.Muted`）；右上 `kit.IconButton(c.Key("close"), t, i18n.T("关闭，回到首屏"), closeIcon, 28).Background(t.Surface).Absolute().Top(kit.PageTop).Right(kit.PageX).OnClick(m.closeResults)`。
    - 分组标题与说明：`GroupUser` → `i18n.T("用户级")` / `i18n.T("不需要管理员权限，只处理缓存、数据库和配置")`；`GroupAdmin` → `i18n.T("需要管理员权限")` / `i18n.T("执行时会弹一次管理员密码框")`；`GroupAudit` → `i18n.T("只读检查")` / `i18n.T("只读检查，不会修改系统")`。
    - `groupCard`：卡片 `ui.Column(c.Key("group-"+string(g))).FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip()`；头部标题 + 说明；行：遍历 `m.checks` 里 `Task.Group == g` 的项调用 `checkRow`。
    - `checkRow`：外层 `ui.Column(c.Key("row-"+c.Task.ID)).FillWidth()`；行 `ui.Row(...).FillWidth().Padding(8, 12).Gap(12).AlignItems(ui.Center)`：`kit.Check(c.Key("check"), t, i18n.T("勾选 ")+title, state, blue, !ok)`（`ok` 时 `OnClick(func() { m.toggle(id) })`）；标题 `TextBody` + 单行省略，`Note` `TextSecondary`/`t.Muted` 单行省略；`checkTag` 非空时 `tag(c, label, color)`；`c.Size > 0` 时 `kit.HumanSize(c.Size)`（`Mono`、`TextSecondary`、`t.Muted`、右对齐）；`len(c.Detail) > 0` 时 `kit.IconButton(c.Key("detail"), t, i18n.T("展开明细 ")+title, icon, 24).Background(t.Surface).OnClick(toggle expanded[id])`（展开时 `chevDown`，否则 `chevRight`）。展开时在行下面画 `ui.Column(...).Padding(0, 12, 10, 44).Gap(3)`，每行 `Detail` 用 `kit.Mono`、`TextCaption`、`t.Faint`、单行省略。
    - `checkTag(c)`：`c.Status != core.StatusReady` → `(c.Status.Label(), color)`，`Failed` → `red`、`Attention` → `orange`、其余 → `gray`；否则 `GroupAdmin` → `(i18n.T("需要管理员权限"), orange)`；`GroupUser && !Default` → `(i18n.T("需确认"), orange)`；否则 `("", ui.Color{})`。
    - `tag(c, text, color)` 同 clean 的 `tag`（`TextCaption`、`WeightSemibold`、`Padding(2, 8)`、`RadiusS`、`Background(color.Alpha(0.16))`、`TextColor(color)`、`Shrink(0)`、`SingleLine()`）。
    - `bottomBar`：同 clean：`c.Key("bottom")` 高 `bottomBarH`；`i18n.T("已选 %d 项")`；链接 `全选`/`清空`/`推荐`（`c.Key("link-"+label)`，调 `m.selectAll`/`m.clearAll`/`m.recommend`）；`ui.Spacer(c)`；按钮 `c.Key("run")`、`Label(i18n.T("开始优化"))`、高 `ButtonL`、`Padding(0, 34)`、圆角 `ButtonL/2`、白底黑字、`Disabled(len(sel) == 0)`（0 项 `Opacity(0.4)`）、子文本 `i18n.T("开始优化")`、`OnClick(func() { if len(sel) > 0 { m.confirm = true } })`。
    - `confirmDialog`：同 clean 的结构（遮罩 `c.Key("scrim")`、`Label(i18n.T("取消优化"))`、点击关确认框；对话框 `c.Key("dialog")` 宽 460、背景 `#1d2333`、圆角 18、阴影）。内容：标题 `fmt.Sprintf(i18n.T("优化 %d 项？"), len(sel))`；第二行 `fmt.Sprintf(i18n.T("将执行 %d 项（其中管理员任务 %d 项）"), len(sel), adminN)`（`Mono`、`blue`）；要点列表（`•` + 文本，`line(text, color)` 同 clean）：`hasAdmin` → `i18n.T("包含需要管理员权限的任务：会弹一次管理员密码框。")`（`orange`）；选中集合与 `{"saved_state_cleanup","fix_broken_configs","shared_file_list_repair","quarantine_cleanup","notification_cleanup","coreduet_cleanup"}` 有交集 → `i18n.T("旧保存状态、损坏配置、共享文件列表、下载记录、旧通知和使用数据会直接删除，不进废纸篓，删除后无法恢复。")`（`orange`）；选中 `spotlight_index_optimize` → `i18n.T("Spotlight 索引重建可能需要 1–2 小时。")`（`t.Muted`）；选中 `network_optimization` 或 `network_stack_optimize` → `i18n.T("刷新 DNS 或网络栈时网络可能短暂中断。")`（`t.Muted`）；选中 `disk_verify` → `i18n.T("磁盘校验只读，最多等待 30 秒；卷有问题时可能更久。")`（`t.Muted`）；固定一行 `i18n.T("执行前会重新检查；过程中可以取消，当前这一项做完就停。")`（`t.Muted`）。按钮：`kit.PillButton(c.Key("no"), t, i18n.T("取消"), false).OnClick(func() { m.confirm = false })`；`kit.PillButton(c.Key("yes"), t, i18n.T("开始优化"), true).Label(i18n.T("确认开始优化")).OnClick(m.startRun)`。
  - `runningView`：仿 clean `cleaningView`：拖动条；`kit.RunningVole(c, 1.6*kit.Hero, kit.RunningFPS, true)`；`i18n.T("优化中")`；进度条（`m.runDone/total`）；`fmt.Sprintf(i18n.T("第 %d / %d 项 · 已释放 %s"), min(m.runDone+1, total), total, kit.HumanSize(m.runFreed))`；`m.runDone < total` 时当前项标题 `taskTitle(m.plan[m.runDone].Task.ID)`（`Mono`、`TextCaption`、`t.Faint`、省略）；取消按钮 `c.Key("cancel-run")`：标签 `i18n.T("取消")`，`m.cancelling` 时 `i18n.T("正在完成当前这一项…")` 且 `Disabled(true)`，`OnClick(m.cancelRun)`。
  - `doneView`：仿 clean `doneView`：拖动条；`kit.Art(c, kit.ArtCleanDone, kit.ArtM)`；大标题：`rep.Freed > 0` 时 `i18n.T("已释放 ") + kit.HumanSize(rep.Freed)`，否则 `i18n.T("优化完成")`（`TextDisplay`、`WeightSemibold`、`Mono`）；统计行：`appliedN`、`unchangedN`、`skippedN`（`StatusSkipped` 计数）→ `fmt.Sprintf(i18n.T("执行 %d 项 · 无需处理 %d 项 · 跳过 %d 项"), appliedN, unchangedN, skippedN)`，`rep.Canceled` 时追加 `fmt.Sprintf(i18n.T("；已取消，剩下 %d 项没有处理"), canceledN)`；`problems` = 状态在 `{Failed, Skipped, Unavailable, Attention, Canceled}` 的 outcome：非空时卡片 `c.Key("problems")` 宽 640、最高 260、圆角 `RadiusL`、`t.Surface`、`Clip()`，标题 `fmt.Sprintf(i18n.T("%d 项需要留意"), len(problems))`（`TextSecondary`、`WeightSemibold`、`t.Muted`、`Padding(12, 16, 6, 16)`），`ui.Scroll(c.Key("list"))` 内逐行 `problemRow`：`tag(c, o.Status.Label(), color)`（`Failed` → `red`、`Attention` → `orange`、其余 → `t.Muted`）+ `taskTitle(o.Check.Task.ID)` + `o.Note`；底部按钮 `kit.PillButton(c.Key("log"), t, i18n.T("查看日志"), false).OnClick(func() { m.openPath(m.be.LogDir()) })`、`kit.PillButton(c.Key("ok"), t, i18n.T("完成"), true).OnClick(m.finish)`。
  - 所有新增 `i18n.T` 原文（`en.go`/`ko.go` 补齐，已存在跳过）：`给系统做一次小保养`、`检查`、`检查只读，不会修改系统；确认后才会执行所选项目`、`检查失败：`、`正在检查`、`正在准备`、`正在检查：`、`准备开始优化`、`已选 %d 项 · 预计释放 %s`、`关闭，回到首屏`、`用户级`、`需要管理员权限`、`只读检查`、`不需要管理员权限，只处理缓存、数据库和配置`、`执行时会弹一次管理员密码框`、`只读检查，不会修改系统`、`需确认`、`无需处理`、`需要注意`、`展开明细 `、`开始优化`、`取消优化`、`优化 %d 项？`、`将执行 %d 项（其中管理员任务 %d 项）`、`包含需要管理员权限的任务：会弹一次管理员密码框。`、`旧保存状态、损坏配置、共享文件列表、下载记录、旧通知和使用数据会直接删除，不进废纸篓，删除后无法恢复。`、`Spotlight 索引重建可能需要 1–2 小时。`、`刷新 DNS 或网络栈时网络可能短暂中断。`、`磁盘校验只读，最多等待 30 秒；卷有问题时可能更久。`、`执行前会重新检查；过程中可以取消，当前这一项做完就停。`、`确认开始优化`、`优化中`、`第 %d / %d 项 · 已释放 %s`、`正在完成当前这一项…`、`优化完成`、`已释放 `、`执行 %d 项 · 无需处理 %d 项 · 跳过 %d 项`、`；已取消，剩下 %d 项没有处理`、`%d 项需要留意`，以及 `taskTitles`/`taskDescs` 的 19+19 条。

- [ ] **Step 4: Run test to verify it passes**

  Run: `go test ./internal/features/optimize && go test ./internal/i18n`
  Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/features/optimize/view.go internal/features/optimize/view_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 优化 tab 界面：首屏、结果分组、确认框、执行进度与完成页"
```

---

### Task 9: 接入 app、README 与全量测试

**Files:**
- Modify: `internal/app/app.go`, `README.md`, `README.zh-CN.md`

**Interfaces:**
- Consumes: `optimize.New(optimize.NewBackend())`（`vole/internal/features/optimize`）。
- Produces: 顶部 tab 顺序 `clean → apps → optimize → analyze → status`。

- [ ] **Step 1: 注册模块**

  `internal/app/app.go` 的 `modules` 切片：删掉 `// 「优化」发版前不做，先隐藏（作者 2026-11-10 决定）` 注释，在 `apps.New(apps.NewBackend()),` 与 `analyze.New(src, env),` 之间加：

  ```go
  optimize.New(optimize.NewBackend()),
  ```

  并在 import 块按字母序加 `"vole/internal/features/optimize"`。

- [ ] **Step 2: 更新 README 功能列表**

  - `README.zh-CN.md`：在「- **软件**：…」之后、「- **状态**：…」之前加一行：
    `- **优化**：19 项系统维护任务，含 5 项需要管理员权限（刷新 DNS 与网络栈、修复权限、重建 Spotlight 索引、定期维护）。检查只读，逐项勾选并确认后才会执行；管理员任务确认后弹一次密码框批量执行，每次执行写入操作日志。`
  - `README.md`：在 `- **Apps**: …` 之后、`- **Status**: …` 之前加一行：
    `- **Optimize**: 19 system maintenance tasks, 5 of which need administrator privileges (DNS and network stack refresh, permission repair, Spotlight reindex, periodic maintenance). Checks are read-only; nothing runs until you select items and confirm. Admin tasks run in one batch behind a single password prompt, and every run is logged.`

- [ ] **Step 3: 全量验证**

  Run: `go test ./... && go vet ./...`
  Expected: 全部 PASS，无 vet 警告。

- [ ] **Step 4: Commit**

```bash
git add internal/app/app.go README.md README.zh-CN.md
git commit -m "feat(optimize): 把优化 tab 加回顶部标签栏，更新 README"
```

---

## 自检（写完后核对，已修正）

1. **Spec 覆盖**：19 项任务的检查/执行条件与 Note 原文 → Task 2–6；管理员批处理、脚本标记、SKIP code 本地化 → Task 1 + 5；执行顺序与 `Order` → Task 1；日志 → Task 1；界面六阶段、默认勾选、标签、确认框提示、完成页 → Task 7–8；i18n/README → 各任务 + Task 9；测试计划 → 每个任务的测试步骤。
2. **Step 扫描**：每个任务都有「写失败测试 → 跑（预期 FAIL）→ 实现 → 跑（预期 PASS）→ 补 i18n → 提交」；`Run` 编排给了结构伪代码（签名和测试无法唯一决定其顺序与取消语义），其余只给签名与钉死的值。
3. **类型一致性**：`CheckAll`/`Run`/`Order`/`removeVerified`/`statFile`/`bundleInstalled`/`appMetas`/`appMatchesID`/`appNameMatches`/`vpnStatus`/`mdnsLabel` 及 `Module` 字段在各任务 Interfaces 中一致；`listOldSavedStates` 统一为 `(ctx, env, now)`。
4. **Review Focus**：5 条各在 owning task 中有对应测试（见 Review Focus 列表括号里的测试名）。
5. **比例**：计划比设计文档长，大部分是各任务的测试断言代码（每个任务都要给出可运行、带精确值的失败测试）；实现步骤只给签名、钉死的值与 `Run` 的编排伪代码，没有抄写函数体。
6. **测试片段**：计划里的测试代码尚未编译；如果实现时发现某个断言明显是计划笔误（不是实现问题），就地修正测试并在任务报告里说明，不要为了迁就测试去扭曲实现。
