// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"vole/internal/i18n"
)

type fakeCmd struct {
	name string
	args []string
}

// harness 是测试用的假环境：临时家目录 + 假命令 / 假管理员脚本 / 假时钟。
type harness struct {
	env        *Env
	t          *testing.T
	mu         sync.Mutex
	now        time.Time
	respond    map[string]func(args []string) (string, int, error)
	cmds       []fakeCmd
	adminReply func(script string) (string, error)
	tools      map[string]string
	admin      []string
	sleeps     []time.Duration
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	// 解析 t.TempDir() 里的 /var -> /private/var 等软链，否则 fsops.CheckPath 会因上级目录经过软链而拒绝。
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		t:       t,
		now:     time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local),
		respond: map[string]func(args []string) (string, int, error){},
		tools:   map[string]string{},
	}
	h.env = &Env{
		Home:            home,
		LogDir:          filepath.Join(home, "Library", "Logs", "Vole"),
		UID:             501,
		DailyLogPath:    filepath.Join(home, "var", "log", "daily.out"),
		AppRoots:        []string{filepath.Join(home, "Applications")},
		ApplicationsDir: filepath.Join(home, "Applications"),
		CommandDirs: []string{
			filepath.Join(home, "usr", "local", "bin"),
			filepath.Join(home, "usr", "local", "sbin"),
			filepath.Join(home, "opt", "homebrew", "bin"),
			filepath.Join(home, "opt", "homebrew", "sbin"),
		},
		Now:      h.nowFunc,
		LookPath: h.lookPath,
		Run:      h.run,
		RunAdmin: h.runAdmin,
		Sleep:    h.sleep,
	}
	if err := os.MkdirAll(filepath.Join(home, "Applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) nowFunc() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *harness) on(name string, fn func(args []string) (string, int, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.respond[name] = fn
}

func (h *harness) reply(name, out string, exit int) {
	h.on(name, func(args []string) (string, int, error) {
		return out, exit, nil
	})
}

func (h *harness) run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	base := filepath.Base(name)
	h.mu.Lock()
	h.cmds = append(h.cmds, fakeCmd{name: base, args: append([]string(nil), args...)})
	fn := h.respond[base]
	h.mu.Unlock()
	if fn == nil {
		return nil, 127, fmt.Errorf("unexpected command: %s", name)
	}
	out, exit, err := fn(args)
	return []byte(out), exit, err
}

func (h *harness) runAdmin(ctx context.Context, script string) ([]byte, error) {
	h.mu.Lock()
	h.admin = append(h.admin, script)
	reply := h.adminReply
	h.mu.Unlock()
	if reply == nil {
		return nil, nil
	}
	out, err := reply(script)
	return []byte(out), err
}

func (h *harness) lookPath(name string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p, ok := h.tools[name]; ok {
		return p, nil
	}
	return "", os.ErrNotExist
}

func (h *harness) sleep(ctx context.Context, d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sleeps = append(h.sleeps, d)
}

func (h *harness) write(rel, content string) string {
	h.t.Helper()
	p := filepath.Join(h.env.Home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) mkdir(rel string) string {
	h.t.Helper()
	p := filepath.Join(h.env.Home, rel)
	if err := os.MkdirAll(p, 0o755); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) calls(name string) []fakeCmd {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []fakeCmd
	for _, c := range h.cmds {
		if c.name == name {
			out = append(out, fakeCmd{name: c.name, args: append([]string(nil), c.args...)})
		}
	}
	return out
}

// override 临时替换某个任务的实现，测试结束后恢复。
func override(t *testing.T, id string, im impl) {
	t.Helper()
	old, ok := impls[id]
	impls[id] = im
	t.Cleanup(func() {
		if ok {
			impls[id] = old
		} else {
			delete(impls, id)
		}
	})
}

func TestCatalog(t *testing.T) {
	tasks := Tasks()
	if len(tasks) != 23 {
		t.Fatalf("任务数 = %d，要 23", len(tasks))
	}
	want := []string{"cache_refresh", "saved_state_cleanup", "fix_broken_configs", "network_optimization", "sqlite_vacuum", "prevent_network_dsstore", "legacy_overrides_audit", "network_stack_optimize", "disk_permissions_repair", "spotlight_index_optimize", "spotlight_orphan_rules_cleanup", "periodic_maintenance", "shared_file_list_repair", "disk_verify", "login_items_audit", "quarantine_cleanup", "launch_agents_cleanup", "notification_cleanup", "coreduet_cleanup", "memory_purge", "eject_stale_disk_images", "broken_command_links_audit", "dead_app_registrations_cleanup"}
	for i, id := range want {
		if tasks[i].ID != id {
			t.Fatalf("第 %d 项 = %q，要 %q", i+1, tasks[i].ID, id)
		}
	}
	groups := map[Group]int{}
	var defaults []string
	for _, task := range tasks {
		groups[task.Group]++
		if task.Default {
			defaults = append(defaults, task.ID)
		}
		if !task.Actionable && task.ID != "login_items_audit" && task.ID != "launch_agents_cleanup" && task.ID != "broken_command_links_audit" {
			t.Errorf("%s 应该可勾选", task.ID)
		}
	}
	if groups[GroupUser] != 13 || groups[GroupAdmin] != 6 || groups[GroupAudit] != 4 {
		t.Fatalf("分组计数 = %v", groups)
	}
	if strings.Join(defaults, ",") != "cache_refresh,sqlite_vacuum,prevent_network_dsstore,legacy_overrides_audit,spotlight_orphan_rules_cleanup" {
		t.Fatalf("默认勾选 = %v", defaults)
	}
	if d, ok := TaskByID("disk_verify"); !ok || !d.Actionable || d.Default {
		t.Fatalf("disk_verify = %+v", d)
	}
	for _, s := range []Status{StatusReady, StatusApplied, StatusUnchanged, StatusSkipped, StatusUnavailable, StatusAttention, StatusFailed, StatusCanceled} {
		if s.Label() == "" || s.Label() == string(s) {
			t.Fatalf("%s 没有译文标签", s)
		}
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
	for _, c := range Order(checks) {
		ids = append(ids, c.Task.ID)
	}
	want := "cache_refresh,saved_state_cleanup,disk_verify,network_optimization,network_stack_optimize"
	if strings.Join(ids, ",") != want {
		t.Fatalf("Order = %v，要 %s", ids, want)
	}
}

func TestCheckAll(t *testing.T) {
	h := newHarness(t)
	override(t, "cache_refresh", impl{check: func(ctx context.Context, env *Env) Check {
		return Check{Status: StatusReady, Size: 10}
	}})
	override(t, "saved_state_cleanup", impl{check: func(ctx context.Context, env *Env) Check {
		return Check{Status: StatusUnchanged}
	}})
	var mu sync.Mutex
	var events []string
	checks, err := CheckAll(context.Background(), h.env, CheckOptions{Progress: func(id string, done bool) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprintf("%s:%v", id, done))
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 23 {
		t.Fatalf("检查数 = %d", len(checks))
	}
	if checks[0].Task.ID != "cache_refresh" || checks[0].Status != StatusReady || checks[1].Task.ID != "saved_state_cleanup" || checks[1].Status != StatusUnchanged {
		t.Fatalf("前两项 = %+v", checks[:2])
	}
	for _, id := range []string{"cache_refresh", "saved_state_cleanup"} {
		if !slices.Contains(events, id+":false") || !slices.Contains(events, id+":true") {
			t.Fatalf("进度事件缺 %s: %v", id, events)
		}
	}
}

func TestCheckAllCanceled(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CheckAll(ctx, h.env, CheckOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v，要 context.Canceled", err)
	}
}

func TestRunRechecksAndSkipsStale(t *testing.T) {
	h := newHarness(t)
	ran := false
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check {
			return Check{Status: StatusUnchanged, Note: "已经不存在"}
		},
		run: func(ctx context.Context, env *Env, c Check) Outcome {
			ran = true
			return Outcome{Status: StatusApplied}
		},
	})
	task, _ := TaskByID("cache_refresh")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if ran {
		t.Fatal("复核不是 ready 时不应执行")
	}
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != "已经不存在" {
		t.Fatalf("outcomes = %+v", rep.Outcomes)
	}
	if rep.Freed != 0 || rep.Canceled {
		t.Fatalf("report = %+v", rep)
	}
}

func TestRunAdminBatchAndLog(t *testing.T) {
	h := newHarness(t)
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run: func(ctx context.Context, env *Env, c Check) Outcome {
			return Outcome{Status: StatusApplied, Freed: 2048}
		},
	})
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check {
			return Check{Status: StatusReady, snapshot: "com.apple.mDNSResponder"}
		},
		admin: func(env *Env, c Check) (string, error) { return "echo NET-" + c.snapshot, nil },
	})
	override(t, "network_stack_optimize", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo STACK", nil },
	})
	h.adminReply = func(script string) (string, error) {
		return "noise\nVOLE:network_optimization:OK\nVOLE:network_stack_optimize:SKIP:mdns_signal_refused\n", nil
	}
	adminOpt, _ := TaskByID("network_optimization")
	stackOpt, _ := TaskByID("network_stack_optimize")
	cache, _ := TaskByID("cache_refresh")
	var progress []string
	rep := Run(context.Background(), h.env, []Check{
		{Task: stackOpt, Status: StatusReady}, {Task: adminOpt, Status: StatusReady}, {Task: cache, Status: StatusReady},
	}, RunOptions{Progress: func(done, total int, o Outcome) {
		progress = append(progress, fmt.Sprintf("%d/%d:%s:%s", done, total, o.Check.Task.ID, o.Status))
	}})
	want := "1/3:cache_refresh:applied,2/3:network_optimization:applied,3/3:network_stack_optimize:skipped"
	if strings.Join(progress, ",") != want {
		t.Fatalf("progress = %v", progress)
	}
	if len(h.admin) != 1 {
		t.Fatalf("RunAdmin 调用 %d 次", len(h.admin))
	}
	for _, s := range []string{"#!/bin/sh", "echo NET-com.apple.mDNSResponder", "echo STACK", "exit 0"} {
		if !strings.Contains(h.admin[0], s) {
			t.Fatalf("脚本缺 %q：%q", s, h.admin[0])
		}
	}
	if rep.Outcomes[2].Note != adminSkipNote("mdns_signal_refused") || rep.Freed != 2048 {
		t.Fatalf("report = %+v", rep)
	}
	raw, err := os.ReadFile(filepath.Join(h.env.LogDir, "operations.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"optimize", "开始", "cache_refresh", "applied", "network_stack_optimize", "结束"} {
		if !strings.Contains(string(raw), s) {
			t.Fatalf("日志缺 %q：%s", s, raw)
		}
	}
	if rep.LogErr != nil {
		t.Fatalf("LogErr = %v", rep.LogErr)
	}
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
	if rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != i18n.T("未获得管理员权限（已取消）") {
		t.Fatalf("outcome = %+v", rep.Outcomes[0])
	}
}

func TestRunAdminMissingMarker(t *testing.T) {
	h := newHarness(t)
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo X", nil },
	})
	task, _ := TaskByID("network_optimization")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if rep.Outcomes[0].Status != StatusFailed || rep.Outcomes[0].Note != i18n.T("没有收到结果") {
		t.Fatalf("outcome = %+v", rep.Outcomes[0])
	}
}

func TestRunCanceled(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	override(t, "cache_refresh", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run: func(ctx context.Context, env *Env, c Check) Outcome {
			cancel()
			return Outcome{Status: StatusApplied, Freed: 1}
		},
	})
	override(t, "saved_state_cleanup", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		run: func(ctx context.Context, env *Env, c Check) Outcome {
			t.Fatal("取消后不应再执行")
			return Outcome{}
		},
	})
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { t.Fatal("取消后不应弹管理员框"); return "", nil },
	})
	t1, _ := TaskByID("cache_refresh")
	t2, _ := TaskByID("saved_state_cleanup")
	t3, _ := TaskByID("network_optimization")
	rep := Run(ctx, h.env, []Check{{Task: t1, Status: StatusReady}, {Task: t2, Status: StatusReady}, {Task: t3, Status: StatusReady}}, RunOptions{})
	if !rep.Canceled || len(rep.Outcomes) != 3 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Outcomes[0].Status != StatusApplied {
		t.Fatalf("第一项应完成：%+v", rep.Outcomes[0])
	}
	for _, o := range rep.Outcomes[1:] {
		if o.Status != StatusCanceled || o.Note != i18n.T("用户取消") {
			t.Fatalf("剩余项 = %+v", o)
		}
	}
	if len(h.admin) != 0 {
		t.Fatal("不应运行管理员脚本")
	}
}

func TestParseAdminOutput(t *testing.T) {
	res := parseAdminOutput([]byte("noise\r\nVOLE:network_optimization:OK\nVOLE:network_stack_optimize:SKIP:mdns_signal_refused\nVOLE:periodic_maintenance:FAIL\nVOLE:other:OK\nVOLE:bad\n"), []string{"network_optimization", "network_stack_optimize", "periodic_maintenance"})
	if res["network_optimization"].status != "OK" || res["network_stack_optimize"].status != "SKIP" || res["network_stack_optimize"].code != "mdns_signal_refused" || res["periodic_maintenance"].status != "FAIL" {
		t.Fatalf("res = %+v", res)
	}
	if _, ok := res["other"]; ok {
		t.Fatal("未知 id 不应解析")
	}
	if adminSkipNote("unknown_code") != i18n.T("已跳过") {
		t.Fatalf("未知 code = %q", adminSkipNote("unknown_code"))
	}
	if adminScript([]string{"echo a", "echo b\n"}) != "#!/bin/sh\necho a\necho b\nexit 0\n" {
		t.Fatalf("script = %q", adminScript([]string{"echo a", "echo b\n"}))
	}
}

func TestRunAdminStaleOrder(t *testing.T) {
	h := newHarness(t)
	override(t, "network_optimization", impl{
		check: func(ctx context.Context, env *Env) Check { return Check{Status: StatusReady} },
		admin: func(env *Env, c Check) (string, error) { return "echo NET", nil },
	})
	override(t, "network_stack_optimize", impl{
		check: func(ctx context.Context, env *Env) Check {
			return Check{Status: StatusUnchanged, Note: "网络栈正常"}
		},
	})
	h.adminReply = func(script string) (string, error) { return "VOLE:network_optimization:OK\n", nil }
	netOpt, _ := TaskByID("network_optimization")
	stackOpt, _ := TaskByID("network_stack_optimize")
	var progress []string
	rep := Run(context.Background(), h.env, []Check{
		{Task: netOpt, Status: StatusReady},
		{Task: stackOpt, Status: StatusReady},
	}, RunOptions{Progress: func(done, total int, o Outcome) {
		progress = append(progress, fmt.Sprintf("%d/%d:%s:%s", done, total, o.Check.Task.ID, o.Status))
	}})
	want := "1/2:network_optimization:applied,2/2:network_stack_optimize:skipped"
	if strings.Join(progress, ",") != want {
		t.Fatalf("progress = %v，要 %s", progress, want)
	}
	if len(rep.Outcomes) != 2 || rep.Outcomes[0].Check.Task.ID != "network_optimization" || rep.Outcomes[0].Status != StatusApplied ||
		rep.Outcomes[1].Check.Task.ID != "network_stack_optimize" || rep.Outcomes[1].Status != StatusSkipped || rep.Outcomes[1].Note != "网络栈正常" {
		t.Fatalf("outcomes = %+v", rep.Outcomes)
	}
}
