# 「优化」tab 补齐 Mole 桌面版任务与快速修复实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有 19 项优化任务上新增 Mole 桌面版 1.25.0 的 4 个任务（catalog 23 项），并新增「修复小毛病」4 个快速修复：结果页和完成页可单独重启输入法、Spotlight、通知中心、通用剪贴板。

**Architecture:** `internal/core/optimize` 新增 `tasks_extra.go`（4 个任务：内存释放、磁盘镜像弹出、命令行残留检查、打开方式失效注册清理）和 `repair.go`（4 个用户级重启）；`Env` 增加 `ApplicationsDir`/`CommandDirs` 便于测试。`internal/features/optimize` 的 `Backend` 增加 `RestartRepair`，`Module` 用 `task.Go` 管理每个修复项的状态，视图在结果页和完成页渲染「修复小毛病」卡片。

**Tech Stack:** Go 1.27.3、`github.com/egoist/mygo` v0.11.1、`golang.org/x/sys/unix`（已有依赖）、`encoding/xml`、macOS 自带命令（`memory_pressure`/`sysctl`/`hdiutil`/`lsregister`/`launchctl`/`killall`，绝对路径调用）、`i18n`、`kit`、`task.Runner`。

**Spec:** `docs/superpowers/specs/2026-12-19-optimize-mole-app-parity-design.md`（下文「设计」均指该文档；每个 Note 原文、阈值、命令参数以它为准，两者冲突时以本计划的精确值为准）。

## Global Constraints

- 每个新 `.go` 文件第一行是 `// SPDX-License-Identifier: GPL-3.0-only`。
- 不新增第三方依赖；只用标准库、`golang.org/x/sys/unix` 和仓库已有包。
- 所有界面文案和 `core/optimize` 的 `Note` 都走 `i18n.T(...)` / `i18n.Tf(...)` 字面量；每个任务结束前必须在 `internal/i18n/en.go`、`ko.go` 补齐本任务新增文案（已存在的 key 直接复用，不要重复写——map 字面量重复 key 编译失败），并跑 `go test ./internal/i18n` 通过。
- 检查阶段只读：`memory_pressure`/`sysctl`/`hdiutil info`/读目录与 `Readlink`/`lsregister -dump` 都不写系统；`broken_command_links_audit` 永不删除链接。
- 外部命令一律绝对路径；超时：内存探测 2s/5s/2s；`hdiutil info` 5s、`hdiutil detach` 10s；`lsregister -dump` 15s、`lsregister -u` 5s；快速修复每条命令 5s。
- 管理员脚本：复用现有 `RunAdmin` 批处理；`memory_purge` 片段只输出 `VOLE:memory_purge:OK` 或 `VOLE:memory_purge:FAIL`；不新增跳过 code。
- `eject_stale_disk_images`：只弹 `hdiutil info -plist` 报告的挂载点；跳过 `/`；**绝不传 `-force`**；使用中的卷跳过。
- `dead_app_registrations_cleanup`：只处理 `lsregister -dump` 报告、排除系统/模拟器路径、且执行前 `os.Lstat` 仍为 `fs.ErrNotExist` 的 `.app` 路径；参数直接传数组，不经 shell。
- 快速修复：只支持 4 个固定 ID；只操作用户级服务（`gui/<uid>/...` 或 `killall -u <uid>`），不弹管理员密码；不进入 `Run` 的勾选计划、结果和日志。
- 现有 19 个任务的 ID、顺序、分组、默认勾选和行为不变；不新增 `Group`。
- 界面测试一律用假 Backend，绝不碰本机。
- 测试里的任务数随任务推进更新：Task 2 结束应为 21，Task 3 结束应为 23。

## Review Focus

1. **内存探测部分失败或输出不可解析**：任一探测命令超时/非 0/正则不匹配 → `failed`「无法读取内存压力」，不能误判为 `ready` 或 `unchanged`。（Task 2 `TestMemoryPurgeCheck`）
2. **`hdiutil` plist 边界**：坏 XML、缺 `images`/`system-entities`/`mount-point`、挂载点为 `/` 或空、命令失败 → 不崩溃、不误弹；busy 与其他错误区分；任何调用都不带 `-force`。（Task 2 `TestEjectDiskImagesCheck`、`TestEjectDiskImagesRun`）
3. **路径/链接边界与执行前变化**：相对符号链接、指向非 Applications 的链接、owner app 仍存在、`lsregister` 路径带 `(0x...)` 后缀、系统/模拟器路径排除；检查后到执行前路径重新出现 → 跳过，不误删/误注销。（Task 3 `TestBrokenCommandLinks`、`TestDeadAppRegistrations`）
4. **快速修复失败与状态复位**：`launchctl kickstart` 失败、Spotlight 未加载时 bootstrap 兜底、killall 无进程 → `normal`、超时 → `failed`；busy 时重复点击忽略；完成/关闭结果页/重新检查后旧回调不能污染新状态。（Task 4 `TestRestartRepairSpotlight`、Task 5 `TestRestartRepairFlow`、`TestRestartRepairReset`）
5. **界面状态与确认框**：新任务默认不勾选、`broken_command_links_audit` 不可勾选；勾选 `eject_stale_disk_images` 才出现弹出提示；修复卡片在结果页和完成页显示正确的 正常/重启中…/已刷新/重启失败。（Task 6 `TestOptimizeUIRepairCardAndDonePage`、`TestOptimizeUIEjectConfirm`）

---

## File Structure

- `internal/core/optimize/env.go` — `Env` 增加 `ApplicationsDir`、`CommandDirs`。
- `internal/core/optimize/plist.go` — 小型 XML plist 解析辅助 `parsePlistXML`。
- `internal/core/optimize/tasks_extra.go` — 4 个新任务。
- `internal/core/optimize/repair.go` — `RepairStatus`/`RepairOutcome`/`RepairIDs`/`RestartRepair`。
- `internal/core/optimize/catalog.go` — catalog 追加 4 项（23 项）。
- `internal/core/optimize/optimize_test.go` — harness 新增字段；计数断言 19 → 21 → 23。
- `internal/core/optimize/plist_test.go`、`tasks_extra_test.go`、`repair_test.go` — 新测试。
- `internal/core/optimize/tasks_audit_test.go` — `TestAllTasksRegistered` 计数 19 → 21 → 23。
- `internal/features/optimize/module.go` — `Backend.RestartRepair`、模块修复状态与 `restartRepair`。
- `internal/features/optimize/view.go` — 新任务标题/说明、修复卡片、完成页滚动布局、确认框提示。
- `internal/features/optimize/module_test.go`、`view_test.go` — 假 Backend 与新流程/界面测试。
- `internal/i18n/en.go`、`ko.go` — 各任务随代码补齐译文。
- `README.md`、`README.zh-CN.md` — 优化条目更新为 23 项 / 6 项管理员 + 快速修复。

---

### Task 1: Env 字段与 plist XML 解析辅助

**Files:**
- Modify: `internal/core/optimize/env.go`
- Create: `internal/core/optimize/plist.go`
- Create: `internal/core/optimize/plist_test.go`
- Modify: `internal/core/optimize/optimize_test.go`（harness）

**Interfaces:**
- Produces:
  - `Env.ApplicationsDir string`（默认 `"/Applications"`）
  - `Env.CommandDirs []string`（默认 `[]string{"/usr/local/bin", "/usr/local/sbin", "/opt/homebrew/bin", "/opt/homebrew/sbin"}`）
  - `func parsePlistXML(data []byte) (any, error)`：解析 XML plist 的 `<dict>`、`<array>`、标量；dict → `map[string]any`，array → `[]any`（空数组为非 nil 空切片），标量（string/integer/real/date/data/true/false）→ `string`（true/false/空元素为 `""`）；顶层 `<plist>` 返回其唯一子值；坏 XML 或缺值返回 error。

- [ ] **Step 1: Write the failing test**（`internal/core/optimize/plist_test.go`）

```go
// SPDX-License-Identifier: GPL-3.0-only

package optimize

import "testing"

func TestParsePlistXML(t *testing.T) {
	data := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>images</key>
  <array>
    <dict>
      <key>image-path</key><string>/tmp/test.dmg</string>
      <key>system-entities</key>
      <array>
        <dict><key>dev-entry</key><string>/dev/disk4</string><key>mount-point</key><string>/Volumes/Test</string></dict>
      </array>
    </dict>
  </array>
  <key>count</key><integer>1</integer>
</dict>
</plist>`
	v, err := parsePlistXML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	root, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("root = %T", v)
	}
	images, ok := root["images"].([]any)
	if !ok || len(images) != 1 {
		t.Fatalf("images = %#v", root["images"])
	}
	img := images[0].(map[string]any)
	if img["image-path"] != "/tmp/test.dmg" {
		t.Fatalf("image-path = %#v", img["image-path"])
	}
	ents := img["system-entities"].([]any)
	ent := ents[0].(map[string]any)
	if ent["mount-point"] != "/Volumes/Test" {
		t.Fatalf("mount-point = %#v", ent["mount-point"])
	}
	if root["count"] != "1" {
		t.Fatalf("count = %#v", root["count"])
	}
	empty, err := parsePlistXML([]byte(`<plist version="1.0"><dict><key>images</key><array/></dict></plist>`))
	if err != nil {
		t.Fatal(err)
	}
	if arr, ok := empty.(map[string]any)["images"].([]any); !ok || arr == nil || len(arr) != 0 {
		t.Fatalf("空数组 = %#v", empty)
	}
	if _, err := parsePlistXML([]byte("<plist><dict><key>a</key>")); err == nil {
		t.Fatal("坏 XML 应报错")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/optimize -run TestParsePlistXML`
Expected: FAIL，`undefined: parsePlistXML`。

- [ ] **Step 3: Implement Env fields and `parsePlistXML`**

`env.go`：
- `Env` 增加字段 `ApplicationsDir string`、`CommandDirs []string`。
- `DefaultEnv` 设置 `ApplicationsDir: "/Applications"`，`CommandDirs: []string{"/usr/local/bin", "/usr/local/sbin", "/opt/homebrew/bin", "/opt/homebrew/sbin"}`。

`optimize_test.go` 的 `newHarness` 中 `Env` 字面量增加：
```go
ApplicationsDir: filepath.Join(home, "Applications"),
CommandDirs: []string{
	filepath.Join(home, "usr", "local", "bin"),
	filepath.Join(home, "usr", "local", "sbin"),
	filepath.Join(home, "opt", "homebrew", "bin"),
	filepath.Join(home, "opt", "homebrew", "sbin"),
},
```

`plist.go`：用 `encoding/xml` 的 `Decoder.Token()` 递归解析。`<plist>` 跳过其子元素外壳；`<dict>` 交替读 `<key>` 文本与值；`<array>` 循环读子值直到结束标签；其他元素读 `CharData` 拼成 `string`。遇到非法 token 或缺值返回 error。不引入新依赖。

- [ ] **Step 4: Run tests**

Run: `go test ./internal/core/optimize -run TestParsePlistXML` → PASS；再跑 `go test ./internal/core/optimize` → PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/core/optimize/env.go internal/core/optimize/plist.go internal/core/optimize/plist_test.go internal/core/optimize/optimize_test.go
git commit -m "feat(optimize): 增加 Env 目录字段与 plist XML 解析辅助"
```

---

### Task 2: 核心任务 `memory_purge` 与 `eject_stale_disk_images`

**Files:**
- Modify: `internal/core/optimize/catalog.go`
- Create: `internal/core/optimize/tasks_extra.go`
- Create: `internal/core/optimize/tasks_extra_test.go`
- Modify: `internal/core/optimize/optimize_test.go`（计数 19 → 21）
- Modify: `internal/core/optimize/tasks_audit_test.go`（计数 19 → 21）
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `parsePlistXML`。
- Produces:
  - catalog 末尾追加 `memory_purge`（`GroupAdmin`，`Actionable: true`，`Default: false`）、`eject_stale_disk_images`（`GroupUser`，`Actionable: true`，`Default: false`）。
  - `func checkMemoryPurge(ctx context.Context, env *Env) Check`
  - `func adminMemoryPurge(env *Env, c Check) (string, error)`
  - `func checkEjectDiskImages(ctx context.Context, env *Env) Check`
  - `func runEjectDiskImages(ctx context.Context, env *Env, c Check) Outcome`
  - 辅助：`func probeMemory(ctx context.Context, env *Env) (level, freePct int, swapUsed int64, ok bool)`；`func hdiutilMounts(data []byte) ([]string, error)`。

- [ ] **Step 1: Write the failing tests**

`tasks_extra_test.go` 新增（按需补 `context`、`fmt`、`strings`、`testing`、`vole/internal/i18n` import）：

```go
func setMemoryProbes(h *harness, level string, freePct int, swapUsed string) {
	h.on("sysctl", func(args []string) (string, int, error) {
		switch args[len(args)-1] {
		case "kern.memorystatus_vm_pressure_level":
			return level + "\n", 0, nil
		case "vm.swapusage":
			return "total = 4.00G  used = " + swapUsed + "  free = 1.00G  (encrypted)\n", 0, nil
		}
		return "", 1, nil
	})
	h.reply("memory_pressure", fmt.Sprintf("The system has 16384 MB physical memory.\nSystem-wide memory free percentage: %d%%\n", freePct), 0)
}

func TestMemoryPurgeCheck(t *testing.T) {
	h := newHarness(t)
	setMemoryProbes(h, "1", 82, "0.00M")
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusUnchanged || c.Note != i18n.T("内存压力正常") {
		t.Fatalf("正常 = %+v", c)
	}
	for _, tc := range []struct {
		name           string
		level          string
		free           int
		swap           string
	}{
		{"等级2", "2", 82, "0.00M"},
		{"可用低", "1", 10, "0.00M"},
		{"swap高", "1", 82, "1.50G"},
	} {
		setMemoryProbes(h, tc.level, tc.free, tc.swap)
		if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusReady || !strings.Contains(c.Note, "内存压力偏高") {
			t.Fatalf("%s 应 ready：%+v", tc.name, c)
		}
	}
	setMemoryProbes(h, "1", 82, "500.00M")
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusUnchanged {
		t.Fatalf("swap 500M 应正常：%+v", c)
	}
	h.reply("memory_pressure", "unexpected output\n", 0)
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取内存压力") {
		t.Fatalf("不可解析应 failed：%+v", c)
	}
	setMemoryProbes(h, "1", 82, "0.00M")
	h.reply("memory_pressure", "", 1)
	if c := checkMemoryPurge(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("命令失败应 failed：%+v", c)
	}
}

func TestMemoryPurgeAdmin(t *testing.T) {
	h := newHarness(t)
	task, _ := TaskByID("memory_purge")
	s, err := adminMemoryPurge(h.env, Check{Task: task})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/usr/sbin/purge", "VOLE:memory_purge:OK", "VOLE:memory_purge:FAIL"} {
		if !strings.Contains(s, want) {
			t.Fatalf("片段缺 %q：%s", want, s)
		}
	}
}

func TestMemoryPurgeRunRecheck(t *testing.T) {
	h := newHarness(t)
	setMemoryProbes(h, "1", 82, "0.00M")
	task, _ := TaskByID("memory_purge")
	rep := Run(context.Background(), h.env, []Check{{Task: task, Status: StatusReady}}, RunOptions{})
	if len(rep.Outcomes) != 1 || rep.Outcomes[0].Status != StatusSkipped || rep.Outcomes[0].Note != i18n.T("内存压力正常") {
		t.Fatalf("outcomes = %+v", rep.Outcomes)
	}
	if len(h.admin) != 0 {
		t.Fatalf("复核正常时不应运行管理员脚本：%v", h.admin)
	}
}

const hdiutilTwoMounts = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>images</key><array>
<dict><key>image-path</key><string>/tmp/install.dmg</string><key>system-entities</key><array>
  <dict><key>dev-entry</key><string>/dev/disk4</string><key>mount-point</key><string>/Volumes/Install</string></dict>
  <dict><key>dev-entry</key><string>/dev/disk5</string><key>mount-point</key><string>/</string></dict>
  <dict><key>dev-entry</key><string>/dev/disk6</string><key>mount-point</key><string></string></dict>
</array></dict>
</array></dict></plist>`

func TestEjectDiskImagesCheck(t *testing.T) {
	h := newHarness(t)
	h.reply("hdiutil", hdiutilTwoMounts, 0)
	c := checkEjectDiskImages(context.Background(), h.env)
	if c.Status != StatusReady || c.Note != i18n.Tf("%d 个已挂载的磁盘镜像", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != "/Volumes/Install" || c.snapshot != "/Volumes/Install" {
		t.Fatalf("check = %+v", c)
	}
	h.reply("hdiutil", `<plist version="1.0"><dict><key>images</key><array/></dict></plist>`, 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusUnchanged || c.Note != i18n.T("没有挂载的磁盘镜像") {
		t.Fatalf("无挂载 = %+v", c)
	}
	h.reply("hdiutil", "<plist><dict>", 0)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取磁盘镜像列表") {
		t.Fatalf("坏 XML = %+v", c)
	}
	h.reply("hdiutil", "", 1)
	if c := checkEjectDiskImages(context.Background(), h.env); c.Status != StatusFailed {
		t.Fatalf("命令失败 = %+v", c)
	}
}

func TestEjectDiskImagesRun(t *testing.T) {
	h := newHarness(t)
	var calls [][]string
	h.on("hdiutil", func(args []string) (string, int, error) {
		calls = append(calls, append([]string(nil), args...))
		if len(args) == 2 && args[0] == "detach" {
			switch args[1] {
			case "/Volumes/OK":
				return "disk4 ejected", 0, nil
			case "/Volumes/Busy":
				return "Resource busy", 1, nil
			case "/Volumes/Bad":
				return "failed", 1, nil
			}
		}
		return "", 1, nil
	})
	o := runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK"})
	if o.Status != StatusApplied || o.Note != i18n.Tf("已弹出 %d 个磁盘镜像", 1) {
		t.Fatalf("成功 = %+v", o)
	}
	if len(calls) != 1 || len(calls[0]) != 2 || calls[0][0] != "detach" || calls[0][1] != "/Volumes/OK" {
		t.Fatalf("detach 参数 = %v（不能带 -force）", calls)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Busy"})
	if o.Status != StatusSkipped || o.Note != i18n.T("磁盘镜像正在使用中，已跳过") {
		t.Fatalf("busy = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK\n/Volumes/Busy"})
	if o.Status != StatusApplied || o.Note != i18n.Tf("已弹出 %d 个，%d 个正在使用中未弹出", 1, 1) {
		t.Fatalf("混合 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/OK\n/Volumes/Bad"})
	if o.Status != StatusFailed || o.Note != i18n.Tf("已弹出 %d 个，%d 个失败", 1, 1) {
		t.Fatalf("部分失败 = %+v", o)
	}
	o = runEjectDiskImages(context.Background(), h.env, Check{snapshot: "/Volumes/Bad"})
	if o.Status != StatusFailed || o.Note != i18n.Tf("%d 个磁盘镜像弹出失败", 1) {
		t.Fatalf("全失败 = %+v", o)
	}
}
```

同时更新现有计数断言：
- `optimize_test.go`：`TestCatalog` 任务数 19 → 21，`want` 末尾追加 `"memory_purge", "eject_stale_disk_images"`，分组计数改为 `GroupUser != 12 || GroupAdmin != 6 || GroupAudit != 3`；`TestCheckAll` 检查数 19 → 21。
- `tasks_audit_test.go`：`TestAllTasksRegistered` 19 → 21。

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/core/optimize -run 'TestCatalog|TestCheckAll|TestAllTasksRegistered|TestMemoryPurge|TestEjectDiskImages'`
Expected: FAIL（catalog 仍 19，函数未定义）。

- [ ] **Step 3: Implement catalog entries and `tasks_extra.go`**

`catalog.go`：
- 注释改为 `// catalog 是任务的固定顺序；测试和界面都依赖这个顺序。`
- `catalog` 末尾追加：
```go
{ID: "memory_purge", Group: GroupAdmin, Actionable: true},
{ID: "eject_stale_disk_images", Group: GroupUser, Actionable: true},
```

`tasks_extra.go`：`init()` 注册：
```go
register("memory_purge", impl{check: checkMemoryPurge, admin: adminMemoryPurge})
register("eject_stale_disk_images", impl{check: checkEjectDiskImages, run: runEjectDiskImages})
```

`memory_purge`：
- 正则：`memFreeRe = regexp.MustCompile(`System-wide memory free percentage:\s*(\d+)%`)`、`swapUsedRe = regexp.MustCompile(`used\s*=\s*([0-9]+(?:\.[0-9]+)?)([KMGT]?)`)`。
- `probeMemory`：
  1. `env.runTimeout(ctx, 2*time.Second, "/usr/sbin/sysctl", "-n", "kern.memorystatus_vm_pressure_level")`，trim 后 `strconv.Atoi`，要求 `level >= 1`。
  2. `env.runTimeout(ctx, 5*time.Second, "/usr/bin/memory_pressure")`，正则取百分比 `strconv.Atoi`。
  3. `env.runTimeout(ctx, 2*time.Second, "/usr/sbin/sysctl", "-n", "vm.swapusage")`，正则取数值与单位，`strconv.ParseFloat`，乘数 `K=1024`、`M=1024²`、`G=1024³`、`T=1024⁴`、空=1，四舍五入为 `int64`。
  - 任一 `err != nil || exit != 0` 或解析失败返回 `ok=false`。
- `checkMemoryPurge`：
  - `!ok` → `StatusFailed`，Note `i18n.T("无法读取内存压力")`。
  - `level >= 2 || freePct < 20 || swapUsed >= 1<<30` → `StatusReady`，Note `i18n.T("内存压力偏高，将释放闲置物理内存（需要管理员权限）")`。
  - 否则 → `StatusUnchanged`，Note `i18n.T("内存压力正常")`。
- `adminMemoryPurge` 返回：
  ```go
  "if /usr/sbin/purge >/dev/null 2>&1; then echo 'VOLE:memory_purge:OK'; else echo 'VOLE:memory_purge:FAIL'; fi", nil
  ```

`eject_stale_disk_images`：
- `hdiutilMounts(data)`：`parsePlistXML`；根必须是 `map[string]any`（否则 error）；`images` 缺失视为空，存在但不是 `[]any` 则 error；遍历每个 image dict 的 `system-entities` 数组，取每个 entity dict 的 `mount-point` 字符串，`strings.TrimSpace`；跳过 `""` 和 `"/"`；按出现顺序去重。
- `checkEjectDiskImages`：`env.runTimeout(ctx, 5*time.Second, "/usr/bin/hdiutil", "info", "-plist")`；`err != nil || exit != 0` 或 `hdiutilMounts` 失败 → `StatusFailed`「无法读取磁盘镜像列表」；无挂载点 → `StatusUnchanged`「没有挂载的磁盘镜像」；有 → `StatusReady`，Note `i18n.Tf("%d 个已挂载的磁盘镜像", len(mounts))`，`Detail: capDetail(mounts, 50)`，`snapshot: strings.Join(mounts, "\n")`。
- `runEjectDiskImages`：
  - `mounts := strings.Split(c.snapshot, "\n")` 去空行；空则返回 `StatusUnchanged`「没有挂载的磁盘镜像」。
  - 每个挂载点 `env.runTimeout(ctx, 10*time.Second, "/usr/bin/hdiutil", "detach", mount)`，参数只有两个，绝不传 `-force`。
  - `err == nil && exit == 0` → `ejected++`；`err == nil && exit != 0`：输出小写含 `resource busy` 或 `busy` → `busy++`；含 `not mounted` 或 `no such file` → `ejected++`；其他 → `failed++`；`err != nil` → `failed++`。
  - 结果分支（按顺序）：
    1. `failed > 0 && ejected > 0` → `StatusFailed`，`i18n.Tf("已弹出 %d 个，%d 个失败", ejected, failed)`
    2. `failed > 0` → `StatusFailed`，`i18n.Tf("%d 个磁盘镜像弹出失败", failed)`
    3. `ejected == 0 && busy > 0` → `StatusSkipped`，「磁盘镜像正在使用中，已跳过」
    4. `busy > 0` → `StatusApplied`，`i18n.Tf("已弹出 %d 个，%d 个正在使用中未弹出", ejected, busy)`
    5. 否则 → `StatusApplied`，`i18n.Tf("已弹出 %d 个磁盘镜像", ejected)`

- [ ] **Step 4: Add i18n entries**（`en.go`、`ko.go` 各加一份，键一字不差；先确认没有重复 key）

| 中文 key | en | ko |
|---|---|---|
| 无法读取内存压力 | Unable to read memory pressure | 메모리 압력을 읽을 수 없음 |
| 内存压力偏高，将释放闲置物理内存（需要管理员权限） | Memory pressure is high; idle memory will be freed (requires administrator privileges) | 메모리 압력이 높아 유휴 물리 메모리를 확보합니다(관리자 권한 필요) |
| 内存压力正常 | Memory pressure is normal | 메모리 압력 정상 |
| 无法读取磁盘镜像列表 | Unable to read disk image list | 디스크 이미지 목록을 읽을 수 없음 |
| 没有挂载的磁盘镜像 | No mounted disk images | 마운트된 디스크 이미지 없음 |
| %d 个已挂载的磁盘镜像 | %d mounted disk image(s) | 마운트된 디스크 이미지 %d개 |
| 磁盘镜像正在使用中，已跳过 | Disk images are in use; skipped | 디스크 이미지가 사용 중이라 건너뜀 |
| 已弹出 %d 个，%d 个正在使用中未弹出 | Ejected %d; %d in use and not ejected | %d개 꺼냄, %d개는 사용 중이라 꺼내지 못함 |
| 已弹出 %d 个磁盘镜像 | Ejected %d disk image(s) | 디스크 이미지 %d개 꺼냄 |
| 已弹出 %d 个，%d 个失败 | Ejected %d; %d failed | %d개 꺼냄, %d개 실패 |
| %d 个磁盘镜像弹出失败 | %d disk image(s) failed to eject | 디스크 이미지 %d개 꺼내기 실패 |

- [ ] **Step 5: Run tests**

Run: `go test ./internal/core/optimize ./internal/i18n`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/catalog.go internal/core/optimize/tasks_extra.go internal/core/optimize/tasks_extra_test.go internal/core/optimize/optimize_test.go internal/core/optimize/tasks_audit_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 新增内存释放与磁盘镜像弹出任务"
```

---

### Task 3: 核心任务 `broken_command_links_audit` 与 `dead_app_registrations_cleanup`

**Files:**
- Modify: `internal/core/optimize/catalog.go`
- Modify: `internal/core/optimize/tasks_extra.go`
- Modify: `internal/core/optimize/tasks_extra_test.go`
- Modify: `internal/core/optimize/optimize_test.go`（计数 21 → 23）
- Modify: `internal/core/optimize/tasks_audit_test.go`（计数 21 → 23）
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Consumes: Task 1 的 `Env.ApplicationsDir`、`Env.CommandDirs`。
- Produces:
  - catalog 末尾追加 `broken_command_links_audit`（`GroupAudit`，`Actionable: false`，`Default: false`）、`dead_app_registrations_cleanup`（`GroupUser`，`Actionable: true`，`Default: false`）。
  - `const lsregisterPath = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister"`
  - `func checkBrokenCommandLinks(ctx context.Context, env *Env) Check`
  - `func checkDeadAppRegistrations(ctx context.Context, env *Env) Check`
  - `func runDeadAppRegistrations(ctx context.Context, env *Env, c Check) Outcome`
  - 辅助：`func parseLSRegisterDump(out []byte) []string`；`func excludedRegistration(p string) bool`。

- [ ] **Step 1: Write the failing tests**（追加到 `tasks_extra_test.go`）

```go
func TestBrokenCommandLinks(t *testing.T) {
	h := newHarness(t)
	apps := h.env.ApplicationsDir
	bin := h.mkdir("usr/local/bin")
	staleTarget := filepath.Join(apps, "Gone.app", "Contents", "Resources", "bin", "tool")
	staleLink := filepath.Join(bin, "gone-tool")
	if err := os.Symlink(staleTarget, staleLink); err != nil {
		t.Fatal(err)
	}
	relTarget := filepath.Join("..", "..", "..", "Applications", "Gone2.app", "bin", "rel")
	relLink := filepath.Join(bin, "rel-tool")
	if err := os.Symlink(relTarget, relLink); err != nil {
		t.Fatal(err)
	}
	liveFile := h.write("Applications/Live.app/Contents/Resources/bin/tool", "x")
	if err := os.Symlink(liveFile, filepath.Join(bin, "live-tool")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/somewhere/tool", filepath.Join(bin, "other-tool")); err != nil {
		t.Fatal(err)
	}
	c := checkBrokenCommandLinks(context.Background(), h.env)
	if c.Status != StatusAttention || c.Note != i18n.Tf("已删除 App 留下 %d 个命令行工具", 2) || len(c.Detail) != 2 {
		t.Fatalf("check = %+v", c)
	}
	wantRel := filepath.Join(apps, "Gone2.app", "bin", "rel")
	if c.Detail[0] != staleLink+" → "+staleTarget || c.Detail[1] != relLink+" → "+wantRel {
		t.Fatalf("detail = %q", c.Detail)
	}

	h2 := newHarness(t)
	if c := checkBrokenCommandLinks(context.Background(), h2.env); c.Status != StatusUnchanged || c.Note != i18n.T("没有发现残留的命令行工具") {
		t.Fatalf("空目录 = %+v", c)
	}
	h3 := newHarness(t)
	h3.write("usr/local/bin", "not a dir")
	if c := checkBrokenCommandLinks(context.Background(), h3.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取命令行目录") {
		t.Fatalf("读目录失败 = %+v", c)
	}
}

func TestDeadAppRegistrations(t *testing.T) {
	h := newHarness(t)
	live := h.mkdir("Applications/Live.app")
	dead := filepath.Join(h.env.Home, "Applications", "Gone.app")
	dump := fmt.Sprintf(`path:                       %s (0x16a4)
path:                       %s (0x16a5)
path:                       /System/Applications/Safari.app (0x1)
path:                       /private/var/db/foo/Bar.app (0x2)
path:                       /Library/Daemon Containers/x/Baz.app (0x3)
path:                       /Library/Developer/CoreSimulator/Volumes/x/Sim.app (0x4)
`, dead, live)
	h.reply("lsregister", dump, 0)
	c := checkDeadAppRegistrations(context.Background(), h.env)
	if c.Status != StatusReady || c.Note != i18n.Tf("%d 个已删除 App 的打开方式注册", 1) ||
		len(c.Detail) != 1 || c.Detail[0] != dead || c.snapshot != dead {
		t.Fatalf("check = %+v", c)
	}

	var got [][]string
	h.on("lsregister", func(args []string) (string, int, error) {
		got = append(got, append([]string(nil), args...))
		if args[0] == "-u" {
			return "", 0, nil
		}
		return dump, 0, nil
	})
	o := runDeadAppRegistrations(context.Background(), h.env, c)
	if o.Status != StatusApplied || o.Note != i18n.Tf("已清理 %d 个失效注册", 1) {
		t.Fatalf("run = %+v", o)
	}
	if len(got) != 1 || strings.Join(got[0], "|") != "-u|"+dead {
		t.Fatalf("lsregister 调用 = %v", got)
	}

	h.reply("lsregister", "nope", 1)
	if o := runDeadAppRegistrations(context.Background(), h.env, c); o.Status != StatusFailed || o.Note != i18n.Tf("有 %d 个注册无法清理", 1) {
		t.Fatalf("run 失败 = %+v", o)
	}

	// 执行前路径重新出现：跳过，不调用 lsregister -u
	h2 := newHarness(t)
	dead2 := filepath.Join(h2.env.Home, "Applications", "Back.app")
	os.MkdirAll(dead2, 0o755)
	called := false
	h2.on("lsregister", func(args []string) (string, int, error) {
		if args[0] == "-u" {
			called = true
		}
		return "", 0, nil
	})
	if o := runDeadAppRegistrations(context.Background(), h2.env, Check{snapshot: dead2}); o.Status != StatusUnchanged || o.Note != i18n.T("注册已不存在") || called {
		t.Fatalf("路径恢复 = %+v called=%v", o, called)
	}

	h3 := newHarness(t)
	h3.reply("lsregister", "path: "+live+" (0x1)\n", 0)
	if c := checkDeadAppRegistrations(context.Background(), h3.env); c.Status != StatusUnchanged || c.Note != i18n.T("打开方式注册正常") {
		t.Fatalf("无失效 = %+v", c)
	}
	h4 := newHarness(t)
	h4.reply("lsregister", "", 1)
	if c := checkDeadAppRegistrations(context.Background(), h4.env); c.Status != StatusFailed || c.Note != i18n.T("无法读取打开方式注册") {
		t.Fatalf("dump 失败 = %+v", c)
	}
}
```

同时更新现有断言：
- `optimize_test.go`：`TestCatalog` 任务数 21 → 23，`want` 末尾追加 `"broken_command_links_audit", "dead_app_registrations_cleanup"`；分组计数 `GroupUser != 13 || GroupAdmin != 6 || GroupAudit != 4`；不可勾选例外加入 `task.ID != "broken_command_links_audit"`；`TestCheckAll` 21 → 23。
- `tasks_audit_test.go`：`TestAllTasksRegistered` 21 → 23。

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/core/optimize -run 'TestCatalog|TestCheckAll|TestAllTasksRegistered|TestBrokenCommandLinks|TestDeadAppRegistrations'`
Expected: FAIL（catalog 仍 21，函数未定义）。

- [ ] **Step 3: Implement catalog entries and tasks**

`catalog.go` 末尾追加：
```go
{ID: "broken_command_links_audit", Group: GroupAudit, Actionable: false},
{ID: "dead_app_registrations_cleanup", Group: GroupUser, Actionable: true},
```

`tasks_extra.go`：`init()` 追加：
```go
register("broken_command_links_audit", impl{check: checkBrokenCommandLinks})
register("dead_app_registrations_cleanup", impl{check: checkDeadAppRegistrations, run: runDeadAppRegistrations})
```

`broken_command_links_audit`：
- `appsDir := filepath.Clean(env.ApplicationsDir)`，`prefix := appsDir + string(filepath.Separator)`。
- 遍历 `env.CommandDirs`：`os.ReadDir(dir)`；`errors.Is(err, fs.ErrNotExist)` 跳过；其他错误 → 返回 `StatusFailed`「无法读取命令行目录」。
- 只处理 `entry.Type()&os.ModeSymlink != 0`：`link := filepath.Join(dir, entry.Name())`；`target, err := os.Readlink(link)`，失败跳过；相对目标 `filepath.Join(dir, target)`；`target = filepath.Clean(target)`；`rel, ok := strings.CutPrefix(target, prefix)` 不成立跳过；`first, _, _ := strings.Cut(rel, string(filepath.Separator))`，要求 `first != "" && strings.HasSuffix(first, ".app")`；`owner := filepath.Join(appsDir, first)`。
- 只有 `os.Lstat(owner)` 和 `os.Lstat(target)` 都 `errors.Is(err, fs.ErrNotExist)` 才算残留；其他情况（存在或非 ENOENT 错误）跳过。
- `Detail` 项为 `link + " → " + target`；全部收集后 `sort.Strings`；`capDetail(details, 50)`。
- 无残留 → `StatusUnchanged`「没有发现残留的命令行工具」；有 → `StatusAttention`，Note `i18n.Tf("已删除 App 留下 %d 个命令行工具", len(details))`。

`dead_app_registrations_cleanup`：
- `lsregisterPath` 常量取设计里的绝对路径。
- 正则 `lsregisterSuffixRe = regexp.MustCompile(`\s+\(0x[0-9a-fA-F]+\)$`)`。
- `parseLSRegisterDump(out []byte) []string`：逐行 `strings.TrimSpace`；`strings.CutPrefix(line, "path:")`；`strings.TrimSpace` 后去尾部 ` (0x...)`；`strings.TrimRight(p, "/")`；要求 `filepath.IsAbs(p) && strings.HasSuffix(p, ".app")`；`excludedRegistration(p)` 跳过；去重保序。
- `excludedRegistration(p)`：前缀 `/System/`、`/private/var/db/`、`/Library/Daemon Containers/`，或包含 `/Developer/CoreSimulator/` → true。
- `checkDeadAppRegistrations`：`env.runTimeout(ctx, 15*time.Second, lsregisterPath, "-dump")`；`err != nil || exit != 0` → `StatusFailed`「无法读取打开方式注册」；解析后逐个 `os.Lstat`，`errors.Is(err, fs.ErrNotExist)` 记入 dead（存在或其他错误跳过）；有 → `StatusReady`，Note `i18n.Tf("%d 个已删除 App 的打开方式注册", len(dead))`，`Detail: capDetail(dead, 50)`，`snapshot: strings.Join(dead, "\n")`；无 → `StatusUnchanged`「打开方式注册正常」。
- `runDeadAppRegistrations`：`strings.Split(c.snapshot, "\n")` 去空行；对每个路径先 `os.Lstat`，不是 `fs.ErrNotExist` 就跳过；否则 `env.runTimeout(ctx, 5*time.Second, lsregisterPath, "-u", p)`，`err == nil && exit == 0` → `cleaned++`，否则 `failed++`。结果：
  1. `failed > 0 && cleaned > 0` → `StatusFailed`，`i18n.Tf("已清理 %d 个，%d 个失败", cleaned, failed)`
  2. `failed > 0` → `StatusFailed`，`i18n.Tf("有 %d 个注册无法清理", failed)`
  3. `cleaned > 0` → `StatusApplied`，`i18n.Tf("已清理 %d 个失效注册", cleaned)`
  4. 否则 → `StatusUnchanged`「注册已不存在」

- [ ] **Step 4: Add i18n entries**

| 中文 key | en | ko |
|---|---|---|
| 无法读取命令行目录 | Unable to read command-line folders | 명령줄 폴더를 읽을 수 없음 |
| 已删除 App 留下 %d 个命令行工具 | %d command-line tool(s) left by deleted apps | 삭제된 앱이 남긴 명령줄 도구 %d개 |
| 没有发现残留的命令行工具 | No leftover command-line tools found | 남은 명령줄 도구 없음 |
| 无法读取打开方式注册 | Unable to read Open With registrations | 연결 프로그램 등록을 읽을 수 없음 |
| %d 个已删除 App 的打开方式注册 | %d Open With registration(s) for deleted apps | 삭제된 앱의 연결 프로그램 등록 %d개 |
| 打开方式注册正常 | Open With registrations are healthy | 연결 프로그램 등록 정상 |
| 已清理 %d 个失效注册 | Cleaned %d stale registration(s) | 만료된 등록 %d개 정리함 |
| 已清理 %d 个，%d 个失败 | Cleaned %d; %d failed | %d개 정리함, %d개 실패 |
| 有 %d 个注册无法清理 | %d registration(s) could not be cleaned | 등록 %d개를 정리하지 못함 |
| 注册已不存在 | Registrations no longer exist | 등록이 더 이상 존재하지 않음 |

- [ ] **Step 5: Run tests**

Run: `go test ./internal/core/optimize ./internal/i18n`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/catalog.go internal/core/optimize/tasks_extra.go internal/core/optimize/tasks_extra_test.go internal/core/optimize/optimize_test.go internal/core/optimize/tasks_audit_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 新增命令行残留检查与失效打开方式清理任务"
```

---

### Task 4: 核心快速修复 `repair.go`

**Files:**
- Create: `internal/core/optimize/repair.go`
- Create: `internal/core/optimize/repair_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`

**Interfaces:**
- Produces:
  - `type RepairStatus string`；常量 `RepairNormal RepairStatus = "normal"`、`RepairRefreshed RepairStatus = "refreshed"`、`RepairFailed RepairStatus = "failed"`。
  - `type RepairOutcome struct { Status RepairStatus; Note string }`
  - `func RepairIDs() []string`：每次返回新切片 `[]string{"input_method", "spotlight", "notifications", "universal_clipboard"}`。
  - `func RestartRepair(ctx context.Context, env *Env, id string) RepairOutcome`。

- [ ] **Step 1: Write the failing tests**（`internal/core/optimize/repair_test.go`）

```go
// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"errors"
	"strings"
	"testing"

	"vole/internal/i18n"
)

func TestRepairIDs(t *testing.T) {
	ids := RepairIDs()
	if strings.Join(ids, ",") != "input_method,spotlight,notifications,universal_clipboard" {
		t.Fatalf("RepairIDs = %v", ids)
	}
	ids[0] = "changed"
	if RepairIDs()[0] != "input_method" {
		t.Fatal("RepairIDs 应返回副本")
	}
}

func TestRestartRepairLaunchd(t *testing.T) {
	h := newHarness(t)
	var calls [][]string
	h.on("launchctl", func(args []string) (string, int, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h.env, "input_method"); o.Status != RepairRefreshed {
		t.Fatalf("input_method = %+v", o)
	}
	want := []string{
		"kickstart|-k|gui/501/com.apple.TextInputMenuAgent",
		"kickstart|-k|gui/501/com.apple.TextInputSwitcher",
	}
	if len(calls) != 2 || strings.Join(calls[0], "|") != want[0] || strings.Join(calls[1], "|") != want[1] {
		t.Fatalf("input_method calls = %v", calls)
	}

	h.reply("launchctl", "failed", 1)
	if o := RestartRepair(context.Background(), h.env, "input_method"); o.Status != RepairFailed || o.Note != i18n.T("重启输入法失败") {
		t.Fatalf("input_method 失败 = %+v", o)
	}
	if o := RestartRepair(context.Background(), h.env, "notifications"); o.Status != RepairFailed || o.Note != i18n.T("重启通知中心失败") {
		t.Fatalf("notifications 失败 = %+v", o)
	}
	if o := RestartRepair(context.Background(), h.env, "universal_clipboard"); o.Status != RepairFailed || o.Note != i18n.T("重启通用剪贴板失败") {
		t.Fatalf("clipboard 失败 = %+v", o)
	}

	h2 := newHarness(t)
	var got [][]string
	h2.on("launchctl", func(args []string) (string, int, error) {
		got = append(got, append([]string(nil), args...))
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h2.env, "notifications"); o.Status != RepairRefreshed {
		t.Fatalf("notifications = %+v", o)
	}
	if o := RestartRepair(context.Background(), h2.env, "universal_clipboard"); o.Status != RepairRefreshed {
		t.Fatalf("clipboard = %+v", o)
	}
	if strings.Join(got[0], "|") != "kickstart|-k|gui/501/com.apple.notificationcenterui.agent" ||
		strings.Join(got[1], "|") != "kickstart|-k|gui/501/com.apple.coreservices.useractivityd" {
		t.Fatalf("calls = %v", got)
	}
	if o := RestartRepair(context.Background(), h2.env, "unknown"); o.Status != RepairFailed || o.Note != i18n.T("未知的修复项") {
		t.Fatalf("unknown = %+v", o)
	}

	h3 := newHarness(t)
	h3.on("launchctl", func(args []string) (string, int, error) { return "", -1, errors.New("timeout") })
	if o := RestartRepair(context.Background(), h3.env, "notifications"); o.Status != RepairFailed || o.Note != i18n.T("重启通知中心失败") {
		t.Fatalf("超时 = %+v", o)
	}
}

func TestRestartRepairSpotlight(t *testing.T) {
	// 1) kickstart 直接成功
	h := newHarness(t)
	h.reply("launchctl", "", 0)
	if o := RestartRepair(context.Background(), h.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("kickstart 成功 = %+v", o)
	}
	if n := len(h.calls("launchctl")); n != 1 {
		t.Fatalf("只应调一次 kickstart，实际 %d", n)
	}

	// 2) kickstart 失败 → bootstrap → kickstart 成功
	h2 := newHarness(t)
	step := 0
	var seq [][]string
	h2.on("launchctl", func(args []string) (string, int, error) {
		seq = append(seq, append([]string(nil), args...))
		step++
		if args[0] == "kickstart" && step == 1 {
			return "Could not find service", 1, nil
		}
		return "", 0, nil
	})
	if o := RestartRepair(context.Background(), h2.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("bootstrap 兜底 = %+v", o)
	}
	wantSeq := []string{
		"kickstart|-k|gui/501/com.apple.Spotlight",
		"bootstrap|gui/501|/System/Library/LaunchAgents/com.apple.Spotlight.plist",
		"kickstart|-k|gui/501/com.apple.Spotlight",
	}
	if len(seq) != 3 {
		t.Fatalf("seq = %v", seq)
	}
	for i := range wantSeq {
		if strings.Join(seq[i], "|") != wantSeq[i] {
			t.Fatalf("seq[%d] = %v，要 %s", i, seq[i], wantSeq[i])
		}
	}

	// 3) kickstart/bootstrap 都失败 → killall 无进程 → normal
	h3 := newHarness(t)
	h3.reply("launchctl", "nope", 1)
	h3.reply("killall", "No matching processes belonging to you were found\n", 1)
	if o := RestartRepair(context.Background(), h3.env, "spotlight"); o.Status != RepairNormal || o.Note != i18n.T("Spotlight 未在运行") {
		t.Fatalf("killall 无进程 = %+v", o)
	}

	// 4) killall 成功 → refreshed
	h4 := newHarness(t)
	h4.reply("launchctl", "nope", 1)
	h4.reply("killall", "", 0)
	if o := RestartRepair(context.Background(), h4.env, "spotlight"); o.Status != RepairRefreshed {
		t.Fatalf("killall 成功 = %+v", o)
	}
	if c := h4.calls("killall"); len(c) != 1 || strings.Join(c[0].args, "|") != "-u|501|Spotlight" {
		t.Fatalf("killall 参数 = %+v", c)
	}

	// 5) killall 失败/超时 → failed
	h5 := newHarness(t)
	h5.reply("launchctl", "nope", 1)
	h5.reply("killall", "Operation not permitted", 1)
	if o := RestartRepair(context.Background(), h5.env, "spotlight"); o.Status != RepairFailed || o.Note != i18n.T("重启 Spotlight 失败") {
		t.Fatalf("killall 失败 = %+v", o)
	}
	h6 := newHarness(t)
	h6.reply("launchctl", "nope", 1)
	h6.on("killall", func(args []string) (string, int, error) { return "", -1, errors.New("timeout") })
	if o := RestartRepair(context.Background(), h6.env, "spotlight"); o.Status != RepairFailed {
		t.Fatalf("killall 错误 = %+v", o)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/core/optimize -run 'TestRepairIDs|TestRestartRepair'`
Expected: FAIL，`undefined: RepairIDs` / `RestartRepair`。

- [ ] **Step 3: Implement `repair.go`**

- 辅助 `func kickstart(ctx context.Context, env *Env, label string) bool`：`env.runTimeout(ctx, 5*time.Second, "/bin/launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", env.UID, label))`，返回 `err == nil && exit == 0`。
- `RestartRepair` 按 `id` 分支：
  - `input_method`：分别调用 `kickstart(env, "com.apple.TextInputMenuAgent")` 和 `kickstart(env, "com.apple.TextInputSwitcher")`（两次都执行，不要短路）；都成功 → `RepairRefreshed`；否则 `RepairFailed`，Note「重启输入法失败」。
  - `notifications`：`kickstart(env, "com.apple.notificationcenterui.agent")`；成功 → `RepairRefreshed`；否则 `RepairFailed`，Note「重启通知中心失败」。
  - `universal_clipboard`：`kickstart(env, "com.apple.coreservices.useractivityd")`；成功 → `RepairRefreshed`；否则 `RepairFailed`，Note「重启通用剪贴板失败」。
  - `spotlight`：
    1. `kickstart(env, "com.apple.Spotlight")` 成功 → `RepairRefreshed`。
    2. `env.runTimeout(ctx, 5*time.Second, "/bin/launchctl", "bootstrap", fmt.Sprintf("gui/%d", env.UID), "/System/Library/LaunchAgents/com.apple.Spotlight.plist")`，忽略结果；再 `kickstart(env, "com.apple.Spotlight")` 成功 → `RepairRefreshed`。
    3. `out, exit, err := env.runTimeout(ctx, 5*time.Second, "/usr/bin/killall", "-u", strconv.Itoa(env.UID), "Spotlight")`：`err == nil && exit == 0` → `RepairRefreshed`；`err == nil && strings.Contains(strings.ToLower(string(out)), "no matching processes")` → `RepairNormal`，Note「Spotlight 未在运行」；其他 → `RepairFailed`，Note「重启 Spotlight 失败」。
  - 其他 id → `RepairFailed`，Note「未知的修复项」。

- [ ] **Step 4: Add i18n entries**

| 中文 key | en | ko |
|---|---|---|
| 重启输入法失败 | Failed to restart input method | 입력기 재시작 실패 |
| 重启通知中心失败 | Failed to restart Notification Center | 알림 센터 재시작 실패 |
| 重启通用剪贴板失败 | Failed to restart Universal Clipboard | 유니버설 클립보드 재시작 실패 |
| 重启 Spotlight 失败 | Failed to restart Spotlight | Spotlight 재시작 실패 |
| Spotlight 未在运行 | Spotlight is not running | Spotlight가 실행 중이 아님 |
| 未知的修复项 | Unknown repair item | 알 수 없는 복구 항목 |

- [ ] **Step 5: Run tests**

Run: `go test ./internal/core/optimize ./internal/i18n`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/core/optimize/repair.go internal/core/optimize/repair_test.go internal/i18n/en.go internal/i18n/ko.go
git commit -m "feat(optimize): 新增快速修复后端（输入法/Spotlight/通知中心/通用剪贴板）"
```

---

### Task 5: 界面模块 Backend 与修复状态管理

**Files:**
- Modify: `internal/features/optimize/module.go`
- Modify: `internal/features/optimize/module_test.go`

**Interfaces:**
- Consumes: Task 4 的 `core.RepairOutcome`、`core.RepairFailed`、`core.RepairRefreshed`、`core.RestartRepair`、`core.RepairIDs`。
- Produces:
  - `Backend` 接口增加 `RestartRepair(ctx context.Context, id string) core.RepairOutcome`；`coreBackend` 调 `core.RestartRepair`；`errBackend` 返回 `core.RepairOutcome{Status: core.RepairFailed}`。
  - `Module` 增加字段 `repairs map[string]core.RepairOutcome`、`repairBusy map[string]bool`；方法 `restartRepair(id string)`、`resetRepairs()`。
  - 测试 `fakeBackend` 增加字段 `repairGate chan struct{}`、`repairResult map[string]core.RepairOutcome`、`repairCalls []string`（带 `repairCallIDs() []string` 方法）。

- [ ] **Step 1: Write the failing tests**（`module_test.go` 追加）

先给 `fakeBackend` 增加：
```go
repairGate   chan struct{}
repairResult map[string]core.RepairOutcome
repairCalls  []string

func (f *fakeBackend) RestartRepair(ctx context.Context, id string) core.RepairOutcome {
	f.mu.Lock()
	f.repairCalls = append(f.repairCalls, id)
	f.mu.Unlock()
	if f.repairGate != nil {
		select {
		case <-f.repairGate:
		case <-ctx.Done():
			return core.RepairOutcome{Status: core.RepairFailed}
		}
	}
	if o, ok := f.repairResult[id]; ok {
		return o
	}
	return core.RepairOutcome{Status: core.RepairRefreshed}
}

func (f *fakeBackend) repairCallIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.repairCalls...)
}
```

测试：
```go
func TestRestartRepairFlow(t *testing.T) {
	be := &fakeBackend{
		checks:       []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate:   make(chan struct{}),
		repairResult: map[string]core.RepairOutcome{"spotlight": {Status: core.RepairFailed}},
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.restartRepair("input_method")
	h.drain(30 * time.Millisecond)
	if !h.m.repairBusy["input_method"] {
		t.Fatal("重启中应 busy")
	}
	h.m.restartRepair("input_method")
	if ids := be.repairCallIDs(); len(ids) != 1 || ids[0] != "input_method" {
		t.Fatalf("busy 时重复点击应忽略：%v", ids)
	}
	close(be.repairGate)
	h.drain(100 * time.Millisecond)
	if h.m.repairBusy["input_method"] || h.m.repairs["input_method"].Status != core.RepairRefreshed {
		t.Fatalf("完成后状态 = busy:%v repairs:%+v", h.m.repairBusy, h.m.repairs)
	}
	h.m.restartRepair("spotlight")
	h.drain(100 * time.Millisecond)
	if h.m.repairs["spotlight"].Status != core.RepairFailed {
		t.Fatalf("spotlight 失败 = %+v", h.m.repairs)
	}
}

func TestRestartRepairReset(t *testing.T) {
	// finish 取消在途任务并清空
	be := &fakeBackend{
		checks:     []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate: make(chan struct{}),
	}
	h := newHarness(t, be)
	h.m.startCheck()
	h.drain(100 * time.Millisecond)
	h.m.restartRepair("input_method")
	h.drain(30 * time.Millisecond)
	h.m.finish()
	close(be.repairGate)
	h.drain(100 * time.Millisecond)
	if len(h.m.repairs) != 0 || len(h.m.repairBusy) != 0 {
		t.Fatalf("finish 后未清空：%+v %+v", h.m.repairs, h.m.repairBusy)
	}

	// closeResults 清空
	be2 := &fakeBackend{
		checks:     []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")},
		repairGate: make(chan struct{}),
	}
	h2 := newHarness(t, be2)
	h2.m.startCheck()
	h2.drain(100 * time.Millisecond)
	h2.m.restartRepair("notifications")
	h2.drain(30 * time.Millisecond)
	h2.m.closeResults()
	close(be2.repairGate)
	h2.drain(100 * time.Millisecond)
	if len(h2.m.repairs) != 0 || len(h2.m.repairBusy) != 0 {
		t.Fatalf("closeResults 后未清空：%+v %+v", h2.m.repairs, h2.m.repairBusy)
	}

	// 重新检查完成时清空
	be3 := &fakeBackend{checks: []core.Check{chk("cache_refresh", core.StatusUnchanged, 0, "")}}
	h3 := newHarness(t, be3)
	h3.m.startCheck()
	h3.drain(100 * time.Millisecond)
	h3.m.restartRepair("universal_clipboard")
	h3.drain(100 * time.Millisecond)
	if h3.m.repairs["universal_clipboard"].Status != core.RepairRefreshed {
		t.Fatalf("应先成功：%+v", h3.m.repairs)
	}
	h3.m.startCheck()
	h3.drain(100 * time.Millisecond)
	if len(h3.m.repairs) != 0 || len(h3.m.repairBusy) != 0 {
		t.Fatalf("重新检查后未清空：%+v %+v", h3.m.repairs, h3.m.repairBusy)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/features/optimize -run 'TestRestartRepair'`
Expected: FAIL（`fakeBackend` 缺 `RestartRepair`，`Module` 缺字段/方法）。

- [ ] **Step 3: Implement Backend and Module changes**

`module.go`：
- `Backend` 增加 `RestartRepair(ctx context.Context, id string) core.RepairOutcome`。
- `coreBackend`：
  ```go
  func (b coreBackend) RestartRepair(ctx context.Context, id string) core.RepairOutcome {
      return core.RestartRepair(ctx, b.env, id)
  }
  ```
- `errBackend`：
  ```go
  func (b errBackend) RestartRepair(context.Context, string) core.RepairOutcome {
      return core.RepairOutcome{Status: core.RepairFailed}
  }
  ```
- `Module` 字段增加 `repairs map[string]core.RepairOutcome`、`repairBusy map[string]bool`；`New` 初始化为空 map。
- `resetRepairs()`：
  ```go
  func (m *Module) resetRepairs() {
      if m.tasks != nil {
          for _, id := range core.RepairIDs() {
              m.tasks.Cancel("repair-" + id)
          }
      }
      m.repairs = map[string]core.RepairOutcome{}
      m.repairBusy = map[string]bool{}
  }
  ```
  在 `onCheckEvent` 最终成功分支（`m.checks = e.checks` 前）、`closeResults`、`finish` 中调用。
- `restartRepair(id string)`：
  - `if m.repairBusy[id] { return }`；置 `m.repairBusy[id] = true`。
  - `be := m.be`；`task.Go(m.tasks, "repair-"+id, func(ctx context.Context) (core.RepairOutcome, error) { return be.RestartRepair(ctx, id), nil }, func(o core.RepairOutcome, err error) { delete(m.repairBusy, id); if err != nil { m.repairs[id] = core.RepairOutcome{Status: core.RepairFailed}; return }; m.repairs[id] = o })`。
  - 若 `m.repairs` / `m.repairBusy` 为 nil 先初始化（防止测试或未来调用路径绕过 `New`）。

- [ ] **Step 4: Run tests**

Run: `go test ./internal/features/optimize`
Expected: PASS（现有测试 + 新测试）。

- [ ] **Step 5: Commit**

```bash
git add internal/features/optimize/module.go internal/features/optimize/module_test.go
git commit -m "feat(optimize): 界面模块支持快速修复状态与重启动作"
```

---

### Task 6: 界面（任务映射、修复卡片、完成页布局、确认提示）、i18n 与 README

**Files:**
- Modify: `internal/features/optimize/view.go`
- Modify: `internal/features/optimize/view_test.go`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Modify: `README.md`、`README.zh-CN.md`

**Interfaces:**
- Consumes: Task 4/5 的 `core.RepairRefreshed`、`core.RepairFailed`、`Module.repairs`、`Module.repairBusy`、`Module.restartRepair`。
- Produces:
  - `view.go` 的 `taskTitles` / `taskDescs` 新增 4 项。
  - 内部类型 `repairItem struct { id, title, button string }` 与 `repairItems` 固定顺序；`repairStatus(id) (string, ui.Color)`；`repairCard(c, t)`；`repairRow(c, t, item)`。
  - 结果页滚动区在 `groupCard(GroupAudit)` 之后调用 `m.repairCard(c, t)`。
  - 完成页改为「滚动主体 + 固定底部按钮」，主体中问题卡片之后放宽度 640 的 `repairCard`。
  - 确认框在勾选 `eject_stale_disk_images` 时增加弹出提示。

- [ ] **Step 1: Write the failing tests**（`view_test.go` 追加）

```go
func newTaskChecks() []core.Check {
	return []core.Check{
		chk("cache_refresh", core.StatusReady, 0, "刷新缓存"),
		chk("memory_purge", core.StatusReady, 0, "内存压力偏高"),
		chk("eject_stale_disk_images", core.StatusReady, 0, "1 个已挂载的磁盘镜像"),
		chk("broken_command_links_audit", core.StatusAttention, 0, "已删除 App 留下 1 个命令行工具"),
		chk("dead_app_registrations_cleanup", core.StatusReady, 0, "1 个已删除 App 的打开方式注册"),
	}
}

func TestOptimizeUIRepairCardAndDonePage(t *testing.T) {
	be := &fakeBackend{
		checks:       newTaskChecks(),
		repairGate:   make(chan struct{}),
		repairResult: map[string]core.RepairOutcome{"spotlight": {Status: core.RepairFailed}},
	}
	h := newUIHarness(t, be)
	h.tt.SetSize(1194, 1400) // 让结果页滚动区里的修复卡片完整落在窗口内，便于点击
	h.click("检查")
	h.drain(100 * time.Millisecond)
	h.want(
		"释放闲置物理内存", "弹出闲置磁盘镜像", "检查已删除 App 留下的命令行工具", "清理打开方式里已删除的 App",
		"修复小毛病", "输入法切换", "重启输入法", "重启 Spotlight", "重启通知中心", "重启通用剪贴板", "正常",
	)
	if h.m.sel["memory_purge"] || h.m.sel["eject_stale_disk_images"] || h.m.sel["dead_app_registrations_cleanup"] {
		t.Fatal("新任务不应默认勾选")
	}
	if selectable(h.m.checks[3]) {
		t.Fatal("broken_command_links_audit 不应可勾选")
	}
	h.click("重启输入法")
	h.want("重启中…")
	close(be.repairGate)
	h.drain(100 * time.Millisecond)
	h.want("已刷新")
	h.click("重启 Spotlight")
	h.drain(100 * time.Millisecond)
	h.want("重启失败")

	// 完成页仍显示修复卡片和之前的状态
	h.click("开始优化")
	h.want("优化 1 项？")
	h.click("确认开始优化")
	h.drain(100 * time.Millisecond)
	h.want("优化完成", "修复小毛病", "重启输入法", "已刷新", "重启失败")
	h.click("完成")
	h.want("给系统做一次小保养")

	// 重新检查后修复状态复位为正常
	h.click("检查")
	h.drain(100 * time.Millisecond)
	h.want("正常")
	if h.tt.HasText("已刷新") {
		t.Fatalf("重新检查后应复位：%q", h.tt.Texts())
	}
}

func TestOptimizeUIEjectConfirm(t *testing.T) {
	be := &fakeBackend{checks: []core.Check{
		chk("eject_stale_disk_images", core.StatusReady, 0, "1 个已挂载的磁盘镜像"),
		chk("memory_purge", core.StatusReady, 0, "内存压力偏高"),
	}}
	h := newUIHarness(t, be)
	h.click("检查")
	h.drain(100 * time.Millisecond)
	h.click("勾选 弹出闲置磁盘镜像")
	h.click("勾选 释放闲置物理内存")
	h.click("开始优化")
	h.want(
		"优化 2 项？",
		"将执行 2 项（其中管理员任务 1 项）",
		"包含需要管理员权限的任务：会弹一次管理员密码框。",
		"弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。",
	)
	h.click("取消")
	h.click("勾选 弹出闲置磁盘镜像")
	h.click("开始优化")
	if h.tt.HasText("弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。") {
		t.Fatal("未勾选 eject_stale_disk_images 时不应出现弹出提示")
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/features/optimize -run 'TestOptimizeUIRepairCardAndDonePage|TestOptimizeUIEjectConfirm'`
Expected: FAIL（界面缺文案/卡片/提示）。

- [ ] **Step 3: Implement `view.go` changes**

1. `taskTitles` / `taskDescs` 注释改为「23 项任务」，并新增：
```go
"memory_purge":                   i18n.T("释放闲置物理内存"),
"eject_stale_disk_images":        i18n.T("弹出闲置磁盘镜像"),
"broken_command_links_audit":     i18n.T("检查已删除 App 留下的命令行工具"),
"dead_app_registrations_cleanup": i18n.T("清理打开方式里已删除的 App"),
```
```go
"memory_purge":                   i18n.T("内存压力偏高或 swap 用量大时释放闲置内存"),
"eject_stale_disk_images":        i18n.T("弹出已挂载的磁盘镜像（正在使用的卷会跳过）"),
"broken_command_links_audit":     i18n.T("检查命令行目录里指向已删除 App 的符号链接"),
"dead_app_registrations_cleanup": i18n.T("从打开方式里移除指向不存在 App 的注册"),
```

2. 修复项与卡片：
```go
type repairItem struct {
	id, title, button string
}

var repairItems = []repairItem{
	{"input_method", i18n.T("输入法切换"), i18n.T("重启输入法")},
	{"spotlight", i18n.T("Spotlight"), i18n.T("重启 Spotlight")},
	{"notifications", i18n.T("通知中心"), i18n.T("重启通知中心")},
	{"universal_clipboard", i18n.T("通用剪贴板"), i18n.T("重启通用剪贴板")},
}

func (m *Module) repairStatus(id string) (string, ui.Color) {
	if m.repairBusy[id] {
		return i18n.T("重启中…"), gray
	}
	o, ok := m.repairs[id]
	if !ok {
		return i18n.T("正常"), gray
	}
	switch o.Status {
	case core.RepairRefreshed:
		return i18n.T("已刷新"), blue
	case core.RepairFailed:
		return i18n.T("重启失败"), red
	default:
		return i18n.T("正常"), gray
	}
}
```
- `repairCard(c, t)`：样式同 `groupCard` 外框（`FillWidth().Radius(kit.RadiusL).Background(t.Surface).Border(1, ui.RGBA(255, 255, 255, 0.06)).Clip()`），头部标题「修复小毛病」+ 说明「输入法、Spotlight、通知中心或通用剪贴板异常时，可以单独重启对应服务」，下面按 `repairItems` 顺序调用 `repairRow`。
- `repairRow(c, t, item)`：`ui.Row(c.Key("repair-"+item.id)).FillWidth().Padding(8, 12).Gap(12).AlignItems(ui.Center)`；左侧标题 `Grow(1).SingleLine()`；状态用 `tag(c, label, color)`；右侧 `kit.PillButton(c.Key("repair-btn-"+item.id), t, item.button, false).Disabled(busy)`，`!busy` 时 `OnClick(func() { m.restartRepair(item.id) })`。
- 结果页：`resultsView` 的滚动列在 `m.groupCard(c, t, core.GroupAudit)` 之后加 `m.repairCard(c, t)`。

3. 完成页布局（滚动主体 + 固定底部按钮）：
```go
ui.Column(c).Fill().Children(func() {
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(kit.PageTop).DragWindow()
	ui.Scroll(c.Key("done-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(12).Padding(kit.PageTop, kit.PageX, 12, kit.PageX).Children(func() {
			kit.Art(c, kit.ArtCleanDone, kit.ArtM)
			// 原 title、sub、problems 卡片保持原样
			ui.Column(c).Width(640).Children(func() { m.repairCard(c, t) })
		})
	})
	ui.Row(c).FillWidth().Shrink(0).Justify(ui.Center).Gap(10).Padding(0, kit.PageX, 24, kit.PageX).Children(func() {
		kit.PillButton(c.Key("log"), t, i18n.T("查看日志"), false).OnClick(func() { m.openPath(m.be.LogDir()) })
		kit.PillButton(c.Key("ok"), t, i18n.T("完成"), true).OnClick(m.finish)
	})
})
```
（原 `title` 计算、`problems` 卡片代码不变，只改外层布局和追加修复卡片。）

4. 确认框：在 `picked["disk_verify"]` 提示之后加：
```go
if picked["eject_stale_disk_images"] {
	line(i18n.T("弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。"), t.Muted)
}
```

- [ ] **Step 4: Add i18n entries**

| 中文 key | en | ko |
|---|---|---|
| 释放闲置物理内存 | Free idle memory | 유휴 물리 메모리 확보 |
| 内存压力偏高或 swap 用量大时释放闲置内存 | Free idle memory when memory pressure is high or swap usage is large | 메모리 압력이 높거나 스왑 사용량이 많을 때 유휴 메모리 확보 |
| 弹出闲置磁盘镜像 | Eject idle disk images | 유휴 디스크 이미지 꺼내기 |
| 弹出已挂载的磁盘镜像（正在使用的卷会跳过） | Eject mounted disk images (volumes in use are skipped) | 마운트된 디스크 이미지 꺼내기(사용 중인 볼륨은 건너뜀) |
| 检查已删除 App 留下的命令行工具 | Check command-line tools left by deleted apps | 삭제된 앱이 남긴 명령줄 도구 확인 |
| 检查命令行目录里指向已删除 App 的符号链接 | Check command-line folders for symlinks to deleted apps | 명령줄 폴더에서 삭제된 앱을 가리키는 심볼릭 링크 확인 |
| 清理打开方式里已删除的 App | Clean up deleted apps in Open With | 연결 프로그램에서 삭제된 앱 정리 |
| 从打开方式里移除指向不存在 App 的注册 | Remove Open With registrations that point to missing apps | 존재하지 않는 앱을 가리키는 연결 프로그램 등록 제거 |
| 修复小毛病 | Quick fixes | 작은 문제 해결 |
| 输入法、Spotlight、通知中心或通用剪贴板异常时，可以单独重启对应服务 | If the input method, Spotlight, Notification Center, or Universal Clipboard misbehaves, restart that service on its own | 입력기, Spotlight, 알림 센터 또는 유니버설 클립보드에 문제가 있으면 해당 서비스를 따로 재시작할 수 있습니다 |
| 输入法切换 | Input method switching | 입력기 전환 |
| Spotlight | Spotlight | Spotlight |
| 通知中心 | Notification Center | 알림 센터 |
| 通用剪贴板 | Universal Clipboard | 유니버설 클립보드 |
| 重启输入法 | Restart input method | 입력기 재시작 |
| 重启 Spotlight | Restart Spotlight | Spotlight 재시작 |
| 重启通知中心 | Restart Notification Center | 알림 센터 재시작 |
| 重启通用剪贴板 | Restart Universal Clipboard | 유니버설 클립보드 재시작 |
| 正常 | Normal | 정상 |
| 已刷新 | Refreshed | 새로 고침됨 |
| 重启中… | Restarting… | 재시작 중… |
| 重启失败 | Restart failed | 재시작 실패 |
| 弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。 | Ejecting disk images unmounts their volumes; volumes in use are skipped, never force-ejected. | 디스크 이미지를 꺼내면 해당 볼륨이 마운트 해제됩니다. 사용 중인 볼륨은 건너뛰며 강제로 꺼내지 않습니다. |

- [ ] **Step 5: Update README**

`README.zh-CN.md` 第 28 行改为：
```markdown
- **优化**：23 项系统维护任务，含 6 项需要管理员权限（刷新 DNS 与网络栈、修复权限、重建 Spotlight 索引、定期维护、释放闲置物理内存）。检查只读，逐项勾选并确认后才会执行；管理员任务确认后弹一次密码框批量执行，每次执行写入操作日志。结果页和完成页可以单独重启输入法、Spotlight、通知中心、通用剪贴板。
```

`README.md` 第 28 行改为：
```markdown
- **Optimize**: 23 system maintenance tasks, 6 of which need administrator privileges (DNS and network stack refresh, permission repair, Spotlight reindex, periodic maintenance, freeing idle memory). Checks are read-only; nothing runs until you select items and confirm. Admin tasks run in one batch behind a single password prompt, and every run is logged. The results and done pages also let you restart the input method, Spotlight, Notification Center, or Universal Clipboard individually.
```

- [ ] **Step 6: Run all tests**

Run: `go test ./...` 和 `go vet ./...`
Expected: 全部 PASS，vet 无输出。

- [ ] **Step 7: Commit**

```bash
git add internal/features/optimize/view.go internal/features/optimize/view_test.go internal/i18n/en.go internal/i18n/ko.go README.md README.zh-CN.md
git commit -m "feat(optimize): 结果页与完成页增加修复小毛病卡片和新任务文案"
```

---

## Self-Review 记录

- **Spec 覆盖**：4 个新任务（Task 2/3）、4 个快速修复后端（Task 4）、模块状态与 Backend（Task 5）、结果页/完成页卡片、确认框提示、新任务标题说明、i18n、README（Task 6）、Env 测试字段与 plist 解析（Task 1）均有对应任务。
- **类型一致**：`RepairStatus`/`RepairOutcome`/`RepairIDs`/`RestartRepair` 在 Task 4 定义，Task 5/6 按相同签名使用；`Backend.RestartRepair` 在 Task 5 定义并在 `coreBackend`/`errBackend`/`fakeBackend` 三处实现；`parsePlistXML` 在 Task 1 定义、Task 2 使用；`Env.ApplicationsDir`/`CommandDirs` 在 Task 1 定义、Task 3 使用。
- **Review Focus 对应测试**：每条都能在 Task 2/3/4/5/6 的测试列表中找到；已逐条写入任务步骤。
- **比例**：计划只写决定（精确文案、阈值、命令参数、测试断言），实现体由实现者按测试补齐。
