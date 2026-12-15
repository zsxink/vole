# Mole 清理与卸载规则跟进 V1.77.0 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 `internal/core/clean`（清理）和 `internal/core/apps`（卸载）从 Mole commit `6d1af75` 跟进到 `93c4541`（V1.77.0），Vole 自有的 15 项保护全部保留。

**Architecture:** 按设计文档的变化清单逐项修改。安全保护机制先做，因为后面的新规则依赖它；然后是现有规则的变化、12 条新规则、卸载的修正和新增逻辑，最后统一更新注释里的行号和 commit。每一项改动先写一个失败的测试，再改代码。所有测试在临时目录里构造场景，不碰本机真实目录。

**Tech Stack:** Go 标准库；`go test ./...`；上游源码在 `/tmp/mole-upgrade`，查看新版全文的命令是 `git -C /tmp/mole-upgrade show 93c4541fecc7d2e0f1e4c590498de37b84ad42aa:<路径>`。

**Spec:** `docs/superpowers/specs/2026-12-15-mole-rules-v1.77-design.md`

## Global Constraints

- 上游目标 commit 是 `93c4541fecc7d2e0f1e4c590498de37b84ad42aa`（V1.77.0），旧标注是 `6d1af75`。
- 只做用户级：不需要 sudo。清理的路径必须在家目录下；卸载另外允许 `Env.DarwinCache` 下。需要 sudo 或系统级路径的规则不移植。
- 测试一律用 `newFakeEnv`（`internal/core/clean/clean_test.go:32`）或 `newFake`（`internal/core/apps/apps_test.go:33`），不得读写本机真实的家目录。
- 新增的用户可见文案用 `i18n.T("中文")`，并在 `internal/i18n/en.go`、`ko.go` 里补译文。`TestTablesCoverSource` 会检查漏译。
- 不得削弱设计文档「不能破坏的东西」一节列出的 15 项 Vole 自有保护。
- 每项移植动手前先读上游新版函数体，以函数体为准。发现与设计文档不一致时停下来告诉作者，不要自行取舍。
- 不修改 `third_party/mole/` 下的任何文件。
- 未经作者要求不提交、不推送。各任务末尾的提交步骤只在作者要求提交时执行。

## Review Focus

下面五条是设计文档要求、但容易在实现时漏掉的行为。对应的测试已写在各任务里，任务结束前对照检查一次：

1. `~/Library/Caches/` 下的候选目录里含 socket 时（如 `cua-driver/cua-driver.sock`），扫描结果里不应出现它（Task 3）。
2. Application Support 目录没有 `SingletonLock`、但被以 `--user-data-dir` 启动的进程使用时，它的网页缓存不应被默认勾选（Task 2）。
3. 卸载 bundle id 为 `com.foo.bar` 的 app 时，`~/Library/Application Support/com.foo.bar` 默认勾选，`~/Library/Application Support/Foo` 不默认勾选（Task 11）。
4. 卸载浏览器时，`~/Library/Application Support/<浏览器 bundle id>` 不默认勾选（Task 11）。
5. 由新规则接手的目录（`com.figma.Desktop`、`com.figma.agent`、`ms-playwright-mcp`）不应在「App 缓存」里重复列出（Task 6）。

---

### Task 1: 保护名单和白名单

**Files:**
- Modify: `internal/core/clean/protect.go`
- Create: `internal/core/clean/protect_test.go`

**Interfaces:**
- Consumes: 无
- Produces: `protectedPath(p, home string) bool` 和 `whitelisted(p string, env *Env) bool`，签名不变，行为按本任务变化。

- [ ] **Step 1: 写失败的测试**

在 `protect_test.go` 里写 `TestProtectedPathV177`：

```go
func TestProtectedPathV177(t *testing.T) {
	f := newFakeEnv(t)
	lib := filepath.Join(f.Home, "Library")
	protected := []string{
		"Caches/ms-playwright", "Caches/ms-playwright-go", "Caches/ms-playwright-mcp",
		"Caches/ms-playwright-mcp/mcp-x/Local Storage",
		"Caches/camoufox", "Caches/cypress", "Caches/puppeteer", "Caches/coursier", "Caches/cua-driver",
		"Caches/docker-secrets-engine", "Caches/org.zellij-contributors.zellij",
		"Caches/X/Local Extension Settings", "Caches/X/Service Worker/ScriptCache", "Caches/X/Service Worker/Database",
		"Caches/X/Extension State", "Caches/X/Extension Rules", "Caches/X/Extension Scripts",
		"CACHES/CUA-DRIVER",
	}
	for _, rel := range protected {
		if !protectedPath(filepath.Join(lib, rel), f.Home) {
			t.Errorf("应受保护：%s", rel)
		}
	}
	free := []string{
		"Caches/ms-playwright-mcp/mcp-x/Default/Cache", "Caches/ms-playwright-mcp/mcp-x/Default/Cache/blob",
		"Caches/ms-playwright-mcp/mcp-x/Default/Code Cache", "Caches/ms-playwright-mcp/mcp-x/Default/GPUCache",
		"Caches/ms-playwright-mcp/mcp-x/Default/DawnGraphiteCache", "Caches/ms-playwright-mcp/mcp-x/Default/DawnWebGPUCache",
		"Caches/X/Service Worker/CacheStorage", "Caches/SomeApp",
	}
	for _, rel := range free {
		if protectedPath(filepath.Join(lib, rel), f.Home) {
			t.Errorf("不应受保护：%s", rel)
		}
	}
}
```

同文件再写 `TestProtectedPathHomeDotDirsV177`，断言下面家目录下的路径受保护：`.ssh`、`.ssh/id_rsa`、`.gnupg`、`.aws`、`.claude`、`.claude/projects`、`.codex/archived_sessions`、`.grok/sessions`、`.gemini/antigravity`；不受保护的有：`.codex/config.toml`、`.claude/settings.json`、`.gemini/settings.json`、`.config`。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/clean/ -run 'TestProtectedPath.*V177'`
Expected: FAIL，报出多个「应受保护」的路径。

- [ ] **Step 3: 修改 `protectedPath`**

- 路径和家目录先转小写再比较。现有保护项不变，把逐个枚举大小写变体的列表合并成一份小写的。
- `Caches/ms-playwright` 的精确匹配改成对 `caches/ms-playwright`、`caches/ms-playwright-go`、`caches/ms-playwright-mcp` 的前缀匹配。
- 先判断放行：`caches/ms-playwright-mcp/mcp-<任意>/default/` 下的 `cache`、`code cache`、`gpucache`、`dawngraphitecache`、`dawnwebgpucache` 及其子项不受保护。然后其余 `ms-playwright-mcp` 下的路径都受保护。
- 新增保护项见设计文档第 1 节「保护名单」，包括 `~/Library/Caches/` 下的 8 个目录、任意位置的 `.ssh`、`.gnupg`、`.aws`、AI 工具数据目录、Chromium 扩展存储目录名。对照上游 `should_protect_path` 新版，把其他落在 Vole 清理范围内的保护项也加上；Vole 已用别的方式挡住的（`com.apple.*`、Codex 目录）不重复加，在注释里写明。

- [ ] **Step 4: 修改白名单**

- `defaultWhitelist`：`~/Library/Caches/ms-playwright*` 改成 `~/Library/Caches/ms-playwright`；新增 `~/Library/Caches/camoufox*`、`~/Library/Caches/Cypress*`；`tlrc` 的路径按上游 `DEFAULT_WHITELIST_PATTERNS` 的实际写法。
- `safetyWhitelist`：新增 `~/Library/Caches/pdm/packages*`、`~/Library/Caches/pdm/plugins*`、`~/Library/Caches/Buzz`。
- `whitelisted` 改成对路径的小写形式匹配。白名单模式在包级用 `sync.OnceValue` 预编译成正则，不再每次调用 `MustCompile`。

在 `protect_test.go` 里加 `TestWhitelistV177`，断言：`~/Library/Caches/ms-playwright-mcp` 不在白名单里；`~/Library/Caches/camoufox-1`、`~/Library/Caches/pdm/packages`、`~/Library/Caches/Buzz` 在白名单里；`~/Library/Caches/JetBrains Toolbox` 在白名单里（原有行为不变）。

- [ ] **Step 5: 运行测试，确认通过**

Run: `go test ./internal/core/clean/ ./internal/core/fsops/`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add internal/core/clean/protect.go internal/core/clean/protect_test.go
git commit -m "fix(clean): 跟进 Mole V1.77.0 的保护名单和白名单"
```

### Task 2: Application Support 目录是否在用

**Files:**
- Modify: `internal/core/clean/running.go`
- Modify: `internal/core/clean/scan.go`（`measure`、`ownerReason`）
- Create: `internal/core/clean/inuse_test.go`

**Interfaces:**
- Consumes: 无
- Produces:
  - `ProcSnapshot` 新增两个字段：`Home string`（家目录）、`ProcsErr error`（读进程命令行失败时的错误）
  - `func dirInUse(dir string, snap *ProcSnapshot) (inUse bool, known bool)`
  - `func (s *ProcSnapshot) Owner(dir string) Ownership`，签名不变

- [ ] **Step 1: 写失败的测试**

在 `inuse_test.go` 里写下面三个测试。

`TestDirInUseSingletonLock`：

1. 目录里没有 `SingletonLock`、没有 `Code Cache` 和 `GPUCache`：`inUse` 为 false，`known` 为 true。
2. `SingletonLock` 是指向 `host-<测试进程自己的 pid>` 的符号链接：`inUse` 为 true。
3. `SingletonLock` 指向 `host-99999999`（不存在的 pid）：`inUse` 为 false。
4. `SingletonLock` 是普通文件而不是符号链接，内容任意：`inUse` 为 true。

`TestDirInUseUserDataDir`：

1. 目录里有 `Code Cache`，`snap.Procs` 里有一条命令行含 `--user-data-dir=<目录> `（后面跟空格）：`inUse` 为 true。
2. 同上，但命令行里是 `--user-data-dir=<目录>-other`（不是同一个目录）：`inUse` 为 false。
3. 目录里有 `GPUCache`，`snap.ProcsErr` 不为 nil：`known` 为 false。

`TestScanBlocksInUseAppSupport`（用 `newFakeEnv`，在假家目录的 `Library/Application Support/Compass/Cache` 下放一个文件）：

1. `Application Support/Compass` 没有 `SingletonLock`，进程命令行里有 `--user-data-dir=<该目录>`：`caches.appsupport` 的这一项 `Blocked` 非空。
2. 没有匹配的进程：这一项正常列出，`Default` 为 true。
3. `snap.ProcsErr` 不为 nil：这一项 `Uncertain` 为 true，`Default` 为 false。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/clean/ -run 'TestDirInUse|TestScanBlocksInUse'`
Expected: FAIL，`dirInUse` 未定义。

- [ ] **Step 3: 实现 `dirInUse`**

放在 `running.go`。按上游 `app_support_dir_in_use`：

- 读 `<dir>/SingletonLock`。它不是符号链接时，转到下一步。是符号链接时读指向：取最后一个 `-` 之后的部分作为 pid。pid 是大于 0 的整数且进程存活（`syscall.Kill(pid, 0)` 成功，或 `ps -p <pid>` 成功），返回 `inUse` 为 true。读不到指向、或 pid 不是数字，也返回 `inUse` 为 true。
- 目录里有 `Code Cache` 或 `GPUCache` 时，在 `snap.Procs` 的命令行里找 `--user-data-dir=<dir>` 后面紧跟空格或字符串结尾。找到返回 `inUse` 为 true。没找到且 `snap.ProcsErr` 不为 nil，返回 `known` 为 false。
- 其他情况返回 `false, true`。

- [ ] **Step 4: 接入 `caches.appsupport`**

在 `measure` 里，`r.BundleGuard` 的判断之后加一段，条件是 `r.ID == "caches.appsupport"`：对 `filepath.Dir` 取 `r.Owner` 次得到的 app 目录调用 `dirInUse`。`inUse` 为 true 时设置 `item.Blocked` 为 `i18n.T("正在使用这个目录的程序还在运行")`，`item.Block` 为 `BlockRunning`。`known` 为 false 时设置 `item.Uncertain` 为 true、`item.Default` 为 false，说明用现有的「无法确认是否有 app 正在用它，确认后再勾选。」。

- [ ] **Step 5: 接入 `caches.apps`**

在 `snapshotProcesses` 里填 `s.Home`；第二次 `ps` 失败时把错误写进 `s.ProcsErr`，不再静默忽略。

在 `Owner` 的最后、返回空 `Ownership` 之前加一段，条件是 `dir` 不含 `.`：对缓存目录 `~/Library/Caches/<dir>` 自己、它的每个子目录、子目录的每个子目录（共三层），算出 `~/Library/Application Support/` 下的镜像路径。镜像路径是目录时调用 `dirInUse`。任一层 `inUse` 为 true 就返回 `Ownership{Running: true}`。没有在用、但某一层 `known` 为 false 时返回 `Ownership{Uncertain: true}`。

- [ ] **Step 6: 运行测试，确认通过**

Run: `go test ./internal/core/clean/`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add internal/core/clean/running.go internal/core/clean/scan.go internal/core/clean/inuse_test.go
git commit -m "feat(clean): 按 SingletonLock 和 --user-data-dir 判断 app 是否在用"
```

---

### Task 3: socket 检查和属主检查

**Files:**
- Modify: `internal/core/clean/scan.go`（`candidates`）
- Test: `internal/core/clean/inuse_test.go`（追加）

**Interfaces:**
- Consumes: `fsops.CurrentUID`（已存在，`internal/core/fsops/force.go:15`）
- Produces:
  - `func holdsSocket(path string) bool`
  - `func notDeletableOwner(path string) bool`

- [ ] **Step 1: 写失败的测试**

在 `inuse_test.go` 里写下面三个测试。

`TestHoldsSocket`：

1. 路径本身是 socket（用 `net.Listen("unix", ...)` 在临时目录创建）：true。
2. 路径是目录，往下两层的子目录里有 socket：true。
3. 路径是目录，socket 在第三层：false。
4. 路径是目录，里面有一个指向 socket 的符号链接：false。
5. 路径是普通文件：false。

`TestNotDeletableOwner`：当前用户不是 root 时跳过本测试。

1. 文件属主是当前用户：false。
2. 文件属主是 root，上级目录带 sticky 位：true。

`TestScanSkipsSocketDir`（用 `newFakeEnv`）：在假家目录的 `Library/Caches/cua-demo/` 下创建一个 socket，再放一个有内容的文件。扫描后断言：结果里没有任何路径在 `Library/Caches/cua-demo` 下。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/clean/ -run 'TestHoldsSocket|TestNotDeletableOwner|TestScanSkipsSocketDir'`
Expected: FAIL，`holdsSocket` 未定义。

- [ ] **Step 3: 实现 `holdsSocket`**

放在 `scan.go`。用 `os.Lstat` 判断路径本身是不是 socket。路径是目录且不是符号链接时，用 `filepath.WalkDir` 往下走两层，遇到类型为 socket 的条目返回 true。`WalkDir` 不跟随符号链接。读取目录出错时返回 true（判断不了就不清）。

- [ ] **Step 4: 实现 `notDeletableOwner` 并接入 `candidates`**

放在 `scan.go`。按上游 `_mole_user_sink_refuses_on_ownership`：

- 当前是 root（`fsops.CurrentUID() == 0`）时返回 false。
- 用 `os.Lstat` 取信息；路径不存在、或是符号链接时返回 false。
- 属主是当前用户时返回 false。
- 上级目录不存在、不可写（用 `unix.Access(parent, unix.W_OK)`）、或带 sticky 位时返回 true。
- 路径是目录且自身不可写时返回 true。
- 其他情况返回 false。

在 `candidates` 里，`validatePath` 通过之后加两个条件：`holdsSocket(m)` 或 `notDeletableOwner(m)` 为 true 时 `continue`。

- [ ] **Step 5: 运行测试，确认通过**

Run: `go test ./internal/core/clean/`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add internal/core/clean/scan.go internal/core/clean/inuse_test.go
git commit -m "feat(clean): 跳过含 socket 和属主不是自己的目录"
```

---
### Task 4: 其余安全改动

**Files:**
- Modify: `internal/core/fsops/path.go`（`CriticalPath`）
- Modify: `internal/core/fsops/oplog.go`（`appendRotating`）
- Modify: `internal/core/clean/protect.go`（删除没有调用方的 `criticalPath`）
- Modify: `internal/core/clean/rules.go`（`cacheRules` 的排除名单）
- Modify: `internal/core/clean/scan.go`（`candidates` 里加 `CARGO_HOME`、`RUSTUP_HOME` 重叠检查）
- Test: `internal/core/fsops/path_test.go`、`internal/core/fsops/oplog_test.go`、`internal/core/clean/inuse_test.go`（均为追加）

**Interfaces:**
- Consumes: `Env.Getenv`（已存在）
- Produces:
  - `func CriticalPath(p, home string) bool`，签名不变，改为大小写不敏感
  - `func overlapsToolHome(p string, env *Env) bool`

- [ ] **Step 1: 写失败的测试**

`path_test.go` 里加 `TestCriticalPathCaseInsensitive`，断言下面三个路径都算关键路径：`/SYSTEM`、`/Users/<任意名字>` 改成小写 `/users/<任意名字>`、家目录路径里把 `Library` 改成 `library` 之外的写法不在此列。具体用例：`CriticalPath("/system", "")`、`CriticalPath("/USERS/x", "")`、`CriticalPath(strings.ToUpper(home), home)` 都应为 true。

`oplog_test.go` 里加 `TestAppendRotatingRefusesSymlink`：

1. 日志路径是一个指向临时目录里另一个文件的符号链接。调用 `appendRotating` 后，被指向的文件内容没有变。
2. 日志文件已存在，权限是 `0644`。调用后权限变成 `0600`。

`inuse_test.go` 里加 `TestScanSkipsRelocatedCargoHome`：`f.Getenv` 返回 `CARGO_HOME=<假家目录>/Library/Caches/demo`。在 `Library/Caches/demo` 下放一个有内容的文件。扫描后断言结果里没有 `caches.apps` 下的这一项。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/fsops/ ./internal/core/clean/ -run 'TestCriticalPathCaseInsensitive|TestAppendRotatingRefusesSymlink|TestScanSkipsRelocatedCargoHome'`
Expected: FAIL

- [ ] **Step 3: 实现**

- `CriticalPath`：把 `p` 和 `home` 转成小写后做现有的全部比较。
- `appendRotating`：用 `os.Lstat` 确认日志路径不是符号链接，是就返回错误。打开时加 `unix.O_NOFOLLOW`。文件已存在且权限的 group、other 位非零时用 `f.Chmod(0o600)` 去掉。轮转改名前再 `Lstat` 一次。
- 删除 `protect.go` 里没有调用方的 `criticalPath`。
- `cacheRules` 的 `exclude` 加 `Chromium`、`com.ardia.browser`、`typescript`、`TypeScript`、`mbx`。
- `overlapsToolHome`：读 `CARGO_HOME`、`RUSTUP_HOME` 环境变量，路径为空或不是绝对路径时忽略。候选路径等于其中一个、或在它下面、或它在候选路径下面，返回 true。在 `candidates` 里，规则是 `caches.apps` 时为 true 就 `continue`。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/core/fsops/ ./internal/core/clean/`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/fsops/ internal/core/clean/
git commit -m "fix: 关键路径大小写不敏感，操作日志不跟随符号链接"
```

---

### Task 5: 现有清理规则的变化

**Files:**
- Modify: `internal/core/clean/rules.go`
- Modify: `internal/core/clean/rule.go`（`Tool` 加字段）
- Modify: `internal/core/clean/scan.go`（`toolCandidate`）
- Modify: `internal/core/clean/remove.go`（`runTool`）
- Modify: `internal/i18n/en.go`、`ko.go`
- Test: `internal/core/clean/clean_test.go`（追加）

**Interfaces:**
- Consumes: Task 4 的 `cacheRules` 排除名单
- Produces:
  - `Tool` 新增字段 `NeedsPackageJSON bool`
  - 新规则 ID：`dev.typescript`、`dev.rustup`、`browser.chromium`、`browser.ardia`

- [ ] **Step 1: 写失败的测试**

在 `clean_test.go` 里写 `TestRulesV177`，用 `newFakeEnv` 造出下列文件后扫描：

| 造出的路径 | 断言 |
|---|---|
| `.cache/typescript/x` | 出现在 `dev.typescript` 下，不在 `dev.frontend` 下 |
| `Library/Caches/typescript/x` | 出现在 `dev.typescript` 下 |
| `Library/Caches/pdm/http/x` | 出现在 `dev.pdm` 下，不在 `caches.apps` 下 |
| `.rustup/downloads/x` | 出现在 `dev.rustup` 下，`Default` 为 false |
| `Library/Caches/Chromium/Default/x` | 出现在 `browser.chromium` 下 |
| `Library/Caches/Codex/Default/Partitions/mcp-sandbox/Cache/x` | 出现在 `ai.codex` 下 |

再写 `TestTypescriptGuard`：`f.procs.Names` 里有 `tsserver` 时，`dev.typescript` 的项 `Blocked` 非空。`f.procs.Names` 里有 `Zed` 时同理。

再写 `TestBunRunsInPackageDir`：`f.tools["bun"]` 设为假路径，`f.RunInDir` 记录每次调用的工作目录，`f.Run` 记录不带工作目录的调用。断言两点：对 bun 的查询和清理两次调用都走 `RunInDir`，且两次的工作目录相同；该目录里有 `package.json`。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/clean/ -run 'TestRulesV177|TestTypescriptGuard|TestBunRunsInPackageDir'`
Expected: FAIL

- [ ] **Step 3: 实现**

- `dev.frontend` 的 `Paths` 去掉 `~/.cache/typescript`。
- 新增规则 `dev.typescript`：`Paths` 是 `~/.cache/typescript` 和 `~/Library/Caches/typescript`，`Guard` 是 `Code`、`Code - Insiders`、`Cursor`、`Windsurf`、`VSCodium`、`Zed`、`Zed Preview`、`Trae`、`tsserver`、`typescript-language-server`、`vtsls`，`Default` 为 true。放在 `devRules` 里 `dev.frontend` 旁边。
- 新增规则 `dev.pdm`：`Paths` 是 `~/Library/Caches/pdm` 下的 `hashes`、`http`、`wheels`、`metadata` 四个路径，不用工具，`Default` 为 true，`Note` 写「下次安装包时会重新下载」。`cacheRules` 的 `exclude` 加 `pdm`。
- 新增规则 `dev.rustup`：`Paths` 是 `~/.rustup/downloads`，`Guard` 是 `rustup`、`rustup-init`、`cargo`、`rustc`、`rustdoc`、`rustfmt`、`cargo-clippy`、`clippy-driver`，`Default` 为 false。
- `dev.cargo` 的 `Guard` 加 `rustdoc`、`clippy-driver`、`cargo-nextest`。
- `ai.codex` 的 `Paths` 加 `~/Library/Caches/Codex/Default/Partitions/*/Cache` 和 `Code Cache`。
- 新增规则 `browser.chromium`：`Paths` 是 `~/Library/Caches/Chromium/*`，`Guard` 是 `Chromium`，`Default` 为 true。
- 新增规则 `browser.ardia`：`Paths` 是 `~/Library/Caches/com.ardia.browser`，`Guard` 按 `clean_browsers` 新版里 Ardia 的进程名，`Default` 为 true。进程名以上游函数体为准。
- `browser.firefox` 的 `Guard` 从 `firefox` 改成 `Firefox`，修正 `rules.go:496` 的注释。
- Bun 1.4：`Tool` 加 `NeedsPackageJSON bool`，`Env` 加 `RunInDir func(ctx context.Context, dir, name string, args ...string) ([]byte, error)`。为 nil 时退回 `Env.Run`；真实实现设 `cmd.Dir`。`NeedsPackageJSON` 为 true 时，`toolCandidate` 新建一个临时目录、在里面写空的 `package.json`，查询缓存目录和清理两次命令都在这个目录里执行。临时目录在清理结束后删除。
- `i18n`：新增文案「TypeScript 缓存」「rustup 下载缓存」「Chromium 缓存」「Ardia 缓存」「pdm 缓存」，在 `en.go`、`ko.go` 补译文。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/core/clean/ ./internal/i18n/`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/clean/ internal/i18n/
git commit -m "feat(clean): 跟进 Mole V1.77.0 的现有规则变化"
```

---

### Task 6: 12 条新清理规则

**Files:**
- Modify: `internal/core/clean/rules.go`
- Modify: `internal/core/clean/scan.go`（`ai.playwrightmcp` 的 profile 占用判断）
- Modify: `internal/i18n/en.go`、`ko.go`
- Test: `internal/core/clean/clean_test.go`（追加）

**Interfaces:**
- Consumes: Task 1 的放行规则、Task 2 的 `dirInUse`
- Produces: 新规则 ID 共 12 个，见下表；新函数 `func staleAgentVersions(ctx context.Context, env *Env) ([]Candidate, error)`

- [ ] **Step 1: 写失败的测试**

在 `clean_test.go` 里写 `TestNewRulesV177`。对下表每一行，在假家目录里造出路径并放一个有内容的文件，扫描后断言它出现在给定规则 ID 下，且 `Default` 与表中一致。

| 规则 ID | 路径（相对家目录） | Default |
|---|---|---|
| `caches.notion` | `Library/Application Support/Notion/Partitions/p1/Cache/x` | true |
| `caches.figma` | `Library/Caches/com.figma.Desktop/x`、`Library/Application Support/Figma/DesktopProfile/prof/GPUCache/x` | true |
| `caches.obsidian` | `Library/Application Support/obsidian/Code Cache/x`、`Library/Application Support/obsidian/Service Worker/CacheStorage/a/b/x` | true |
| `dev.dart` | `.dartServer/.analysis-driver/x` | true |
| `dev.nuget` | `.local/share/NuGet/http-cache/x` | false |
| `dev.arduino` | `Library/Arduino15/staging/packages/x` | false |
| `dev.postman` | `Library/Application Support/Postman/Partitions/p1/Cache/x` | true |
| `ai.playwrightmcp` | `Library/Caches/ms-playwright-mcp/mcp-a/Default/Cache/x` | true |
| `comms.baidu` | `Library/Containers/com.baidu.netdisk/Data/Library/Application Support/baidunetdisk/Code Cache/js/x` | false |

同一个测试里再断言：`Library/Caches/com.figma.Desktop/x` 不出现在 `caches.apps` 下；`Library/Caches/ms-playwright-mcp/mcp-a/Local Storage/x` 不出现在任何规则下。

另写 `TestUpdatePackageLeftovers`：造 `Library/Application Support/LarkShell/update/update_downloading/a.zip`，修改时间设为 4 天前，以及修改时间是今天的 `b.zip`。断言前者出现在 `comms.updates` 下，后者不出现。

另写 `TestStaleAgentVersions`：造 `~/.local/share/cursor-agent/versions/1.0.0`、`1.1.0` 两个目录，并把 `~/.local/bin/cursor-agent` 做成指向 `1.1.0` 里可执行文件的符号链接。断言 `ai.cursor.agent` 下只有 `1.0.0`。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/clean/ -run 'TestNewRulesV177|TestUpdatePackageLeftovers|TestStaleAgentVersions'`
Expected: FAIL

- [ ] **Step 3: 实现固定路径的规则**

按下表加规则。`Guard` 的进程名从上游对应的 `*_process_state` 函数里抄，以上游函数体为准。

| 规则 ID | 类别 | 路径 | 上游函数 |
|---|---|---|---|
| `caches.notion` | App 缓存 | `~/Library/Application Support/Notion/Partitions/*/{Cache,Code Cache}` | `clean_notion_partition_disk_caches` |
| `caches.figma` | App 缓存 | `~/Library/Caches/com.figma.Desktop/*`、`~/Library/Caches/com.figma.agent/*`、`~/Library/Application Support/Figma/DesktopProfile/*` 下 5 个缓存目录 | `clean_figma_desktop_caches` |
| `caches.obsidian` | App 缓存 | `~/Library/Application Support/obsidian/{Cache,Code Cache}`、`Service Worker/CacheStorage/*/*` | `clean_obsidian_service_worker_caches`、`clean_obsidian_electron_caches` |
| `comms.updates` | 通讯工具 | 见设计文档第 3 节，`MinAge` 为 72 小时 | `clean_update_package_leftovers` |
| `dev.dart` | 开发者缓存 | `~/.dartServer/.analysis-driver/*` | `clean_dart_analysis_cache` |
| `dev.nuget` | 开发者缓存 | `~/.local/share/NuGet/{http-cache,v3-cache,plugin-cache,plugins-cache}` | `clean_nuget_http_cache` |
| `dev.arduino` | 开发者缓存 | `~/Library/Arduino15/staging/{packages,libraries}` | `clean_arduino_staging_cache` |
| `dev.postman` | 开发者缓存 | `~/Library/Application Support/Postman/Partitions/*/{Cache,Code Cache}` | `clean_postman_partition_caches` |
| `ai.playwrightmcp` | AI 工具 | `~/Library/Caches/ms-playwright-mcp/mcp-*/Default/{Cache,Code Cache,GPUCache,DawnGraphiteCache,DawnWebGPUCache}` | `clean_playwright_mcp_caches` |
| `comms.baidu` | 通讯工具 | 见上表测试 | `clean_cloud_storage` 里百度网盘那一段 |

- [ ] **Step 4: 实现工具规则 `dev.micromamba`**

`Bin` 是 `micromamba`，`Args` 是 `clean --yes --index-cache --tarballs`，`Guard` 是 `micromamba`、`mamba`，`Default` 为 true。缓存根目录用 `micromamba info --json` 查询，取 `package_cache` 字段。`Tool.RootArgs` 需要解析 JSON，现有逻辑只取输出的第一行当路径，所以给 `Tool` 加 `RootFromJSON string` 字段，值为 `package_cache`。`toolCandidate` 在这个字段非空时解析 JSON。

- [ ] **Step 5: 实现 `ai.cursor.agent`**

`staleAgentVersions` 检查两个位置：`~/.local/share/cursor-agent/versions/*` 和 `~/.local/share/claude/versions/*`。当前在用的版本是这样确定的：`~/.local/bin/cursor-agent`、`~/.local/bin/claude` 是符号链接时，读出指向，落在哪个版本目录下，那个版本就是在用的。在用的版本不列出，其余版本各作为一个候选，`Target` 为 `Whole`。

- [ ] **Step 6: `ai.playwrightmcp` 的 profile 占用判断**

这条规则加 `PreDelete` 函数，实现在 `scan.go`：对匹配路径往上找到 `mcp-<名字>` 这一层，对 `~/Library/Caches/ms-playwright-mcp/mcp-<名字>/Default` 调用 Task 2 的 `dirInUse`，同时看进程命令行里有没有含 `mcp-<名字>` 的。在用或判断不了时返回原因字符串，删除时跳过。扫描阶段的拦截用同一个判断，通过给规则加 `BundleGuard` 以外的新字段实现，见 Step 7。

- [ ] **Step 7: `Rule` 加 `InUseGuard bool`**

`rule.go` 的 `Rule` 加字段 `InUseGuard int`，含义是「匹配项往上第几层是 Application Support 或 profile 根目录，对它调用 `dirInUse`」。`measure` 里 `BundleGuard` 判断之后处理它：`inUse` 为 true 时 `Blocked` 非空；`known` 为 false 时 `Uncertain` 为 true、`Default` 为 false。`ai.playwrightmcp` 设 `InUseGuard: 2`，`caches.notion`、`dev.postman` 的 `InUseGuard` 设为 2。`caches.obsidian`、`caches.figma` 的 Application Support 部分设为 1。

- [ ] **Step 8: 排除名单和文案**

- `cacheRules` 的 `exclude` 加 `com.figma.Desktop`、`com.figma.agent`、`ms-playwright-mcp`。
- `i18n`：每条新规则的标题补英文和韩文译文。

- [ ] **Step 9: 运行测试，确认通过**

Run: `go test ./internal/core/clean/ ./internal/i18n/`
Expected: PASS

- [ ] **Step 10: 提交**

```bash
git add internal/core/clean/ internal/i18n/
git commit -m "feat(clean): 新增 12 条清理规则（Mole V1.77.0）"
```

---
### Task 7: 卸载的现有逻辑修正

**Files:**
- Modify: `internal/core/apps/files.go`（`independentCLI`、`embedded`、`classify`、`names`、`familyInstalled`）
- Modify: `internal/core/apps/inventory.go`（`discover`）
- Modify: `internal/core/apps/protect.go`（`officialUninstaller`）
- Test: `internal/core/apps/apps_test.go`（追加）

**Interfaces:**
- Consumes: 无
- Produces:
  - `var familySuffix = regexp.MustCompile(...)`，用于判断同家族
  - `var channelSuffix`，保留现状，用于去后缀
  - `func versionedShortName(appPath, name string) (string, bool)`

- [ ] **Step 1: 写失败的测试**

在 `apps_test.go` 里写下面五个测试。

`TestIndependentCLIKiro`：家目录下造 `.kiro`、`.config/kiro`、`.cache/kiro`，再装一个名字叫 `kiro`、bundle id 为 `com.kiro.desktop` 的 app。`Files` 的结果里不含这三个路径。

`TestEmbeddedPreferencesApps`：在假 app 的 `Contents/Preferences/Helper.app` 里放一个 `Info.plist`，bundle id 为 `com.foo.helper`。家目录下造 `Library/Application Support/com.foo.helper`。`Files` 的结果里含这个路径。

`TestBuzzIsData`：家目录下造 `Library/Caches/Buzz/x`。对任意一个 app 调 `Files` 后，`Library/Caches/Buzz` 这一项的 `Kind` 是 `KindData`。

`TestSymlinkToListedAppNotListed`：在扫描根目录下造 `Real.app`，再造 `Link.app` 指向它。`List` 的结果里只有 `Real.app`。

`TestAlfredFamilyNames`：装两个 app，文件名是 `Alfred 4.app` 和 `Alfred 5.app`，bundle id 分别是 `com.runningwithcrayons.Alfred` 和 `com.runningwithcrayons.Alfred-5`。断言两点：`familyInstalled` 对其中任意一个返回 true；`Alfred 4.app` 的 `Info.plist` 里 `CFBundleName` 是 `Alfred` 时，家目录下的 `Library/Application Support/Alfred` 出现在 `Files` 的结果里。另造一个 `Music 2.app`，`CFBundleName` 是 `Music`，断言家目录下的 `Library/Application Support/Music` 不出现在结果里（`Music` 是常见词）。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/apps/ -run 'TestIndependentCLIKiro|TestEmbeddedPreferencesApps|TestBuzzIsData|TestSymlinkToListedAppNotListed|TestAlfredFamilyNames'`
Expected: FAIL

- [ ] **Step 3: 实现**

- `independentCLI` 的名单加 `kiro`。
- `embedded` 的 glob 列表加 `Preferences/*.app`。
- `classify` 的 `keep` 列表加 `Buzz`。
- `officialUninstaller` 里 Bitdefender 的 bundle id 加 `com.bitdefender.vpn`。
- `familyInstalled` 改用新的 `familySuffix` 正则，它在现有渠道后缀之外多认 `[0-9]+`。`names()` 里的 `channelSuffix` 不变。
- 新增 `versionedShortName(appPath, name string) (string, bool)`：文件名以「空格加数字」结尾时，读 `Info.plist` 的 `CFBundleName`。它等于去掉数字后的名字、且去掉数字后的名字不是 `commonName` 时，返回短名和 true。
- `discover` 遇到 `.app` 符号链接时，除了现有的 `symlinkToSystem`，再加一个判断：链接的目标的直接上级目录是某个扫描根目录时，也不列入。目标本身就是列表里的 app。
- `discover` 的变化会被 `copiesOf` 用到。实现后检查 `TestRunRechecksAndAdmin` 和 `TestListRules` 仍然通过。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/core/apps/`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/apps/
git commit -m "fix(apps): 跟进 Mole V1.77.0 的卸载逻辑修正"
```

---

### Task 8: 卸载的保护目录和 Antigravity

**Files:**
- Modify: `internal/core/apps/files.go`（`protectedForUninstall`）
- Modify: `internal/core/apps/products.go`
- Test: `internal/core/apps/apps_test.go`（追加）

**Interfaces:**
- Consumes: 无
- Produces: 无新接口

- [ ] **Step 1: 写失败的测试**

`TestProtectedForUninstallV177`：断言下面路径受保护：家目录下的 `.ssh`、`.gnupg`、`.aws`，以及 `DarwinCache/com.native-instruments.nicontent`、`DarwinCache/com.avid.mediacomposer.x`、`DarwinCache/com.paceap.eden.iloklicensemanager`。断言 `DarwinCache/com.other.app` 不受保护。

`TestAntigravityHome`：装一个 bundle id 为 `com.google.antigravity` 的 app，家目录下造 `.antigravity`。`Files` 的结果里含 `.antigravity`。换一个别的 bundle id 的 app，结果里不含。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/apps/ -run 'TestProtectedForUninstallV177|TestAntigravityHome'`
Expected: FAIL

- [ ] **Step 3: 实现**

- `protectedForUninstall` 加三组判断：家目录下的 `.ssh`、`.gnupg`、`.aws` 及其子路径；`DarwinCache` 下以 `com.native-instruments`、`com.avid.mediacomposer`、`com.paceap.eden.iloklicensemanager` 开头的路径（大小写不敏感）。`DarwinCache` 从 `Env.DarwinCache` 取，这个函数现在只有 `p, home` 两个参数，所以签名改成 `protectedForUninstall(p string, env *Env) bool`，调用方 `add` 同步修改。
- `products.go` 的列表里加一项：bundle id 等于 `com.google.antigravity` 时，加 `~/.antigravity`。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/core/apps/`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/apps/
git commit -m "fix(apps): 卸载时保护凭据目录、授权缓存和 Antigravity 数据"
```

---

### Task 9: 容器含系统保护项和 Finder 别名

**Files:**
- Modify: `internal/core/apps/files.go`（`Kind` 常量、`String()`、`add`）
- Modify: `internal/features/apps/view.go`、`module.go`
- Modify: `cmd/vole-cli/apps.go`
- Modify: `internal/i18n/en.go`、`ko.go`
- Test: `internal/core/apps/apps_test.go`（追加）

**Interfaces:**
- Consumes: 无
- Produces:
  - `KindLocked Kind`，新常量，放在 `KindSystem` 之后
  - `func treeHoldsSystemProtected(path string) bool`
  - `func finderAliases(ctx context.Context, env *Env, app App) []string`

- [ ] **Step 1: 写失败的测试**

`TestKindLockedString`：`KindLocked.String()` 返回「含系统保护项（不移走）」。

`TestTreeHoldsSystemProtected`：在临时目录里造一个带 `UF_HIDDEN` 之外标志的文件无法在测试里设置 restricted 标志，所以用属性判断来测：对一个目录里的文件设置扩展属性 `com.apple.rootless` 失败时跳过。能测的部分是：普通目录返回 false；目录里有一项 `Lstat` 返回权限错误时返回 true。后者用一个属主是 root、权限为 `000` 的目录模拟，当前用户不是 root 时才测。

`TestFinderAliases`：在扫描根目录下造 `Alias.app`，是 1 到 65536 字节的普通文件，内容不是合法的别名格式。断言它不被列入关联文件。这个测试只覆盖「格式不对就不认」的情况。指向 app 内部的真实别名文件无法在测试里生成，实施时在本机用 Finder 手工造一个做一次人工验证，结果写在提交说明里。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/apps/ -run 'TestKindLockedString|TestTreeHoldsSystemProtected|TestFinderAliases'`
Expected: FAIL

- [ ] **Step 3: 实现**

- `Kind` 加 `KindLocked`，`String()` 返回 `i18n.T("含系统保护项（不移走）")`。
- `treeHoldsSystemProtected(path string) bool`：只对直接位于 `~/Library/Containers` 和 `~/Library/Group Containers` 下的项调用。遍历整棵树，遇到下面的情况返回 true：条目的 `Lstat` 失败且错误是权限错误；条目有 `UF_RESTRICTED` 标志（`info.Sys().(*syscall.Stat_t).Flags&syscall.UF_RESTRICTED != 0`）；条目的扩展属性里有 `com.apple.rootless`。遍历有 2 秒的超时。
- `add` 里，路径是容器或 Group Container 的直接子项、且 `treeHoldsSystemProtected` 为 true 时，`Kind` 设成 `KindLocked`。
- `finish` 对 `KindLocked` 的处理与 `KindSystem` 相同：不算身份和大小。
- `uninstall.go` 的 `runOne` 里，`KindLocked` 与 `KindSystem` 一样跳过。
- 图形界面：`fileRow` 里 `system` 的判断改成 `f.Kind == core.KindSystem || f.Kind == core.KindLocked`。`module.go` 里两处 `f.Kind != core.KindSystem` 同样改。
- 命令行：`vole-cli apps.go` 里两处 `KindSystem` 的判断同样加上 `KindLocked`。
- `finderAliases`：在 `env.Roots` 的每个根目录下找以 `.app` 结尾、大小在 1 到 65536 字节之间、属主是当前用户的普通文件。读文件内容判断是不是 Finder 别名，是的话解析出指向的路径。指向的路径在被卸载 app 的 `Path` 下面时，这个文件算关联文件。别名的二进制格式实施时对照上游 `_mole_find_app_finder_aliases` 和 Apple 的 AliasRecord 布局；Go 解析不了时退回用 `osascript` 调 JXA，JXA 脚本照抄上游。
- `i18n`：补「含系统保护项（不移走）」的英文和韩文译文。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/core/apps/ ./internal/features/apps/ ./internal/i18n/ ./cmd/...`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/core/apps/ internal/features/apps/ cmd/vole-cli/ internal/i18n/
git commit -m "feat(apps): 含系统保护项的容器不移走；Finder 别名随 app 移走"
```

---

### Task 10: 卸载默认勾选的变化（只用于图形界面）

**Files:**
- Modify: `internal/core/apps/files.go`（`add` 里设置 `Default` 的部分）
- Test: `internal/core/apps/apps_test.go`（追加）

**Interfaces:**
- Consumes: Task 9 的 `KindLocked`
- Produces:
  - `func ownIdentifierData(path string, env *Env, id string, embedded []string) bool`
  - `func preselectHoldback(path string, env *Env) bool`

- [ ] **Step 1: 写失败的测试**

`TestOwnIdentifierData`：app 的 bundle id 是 `com.foo.bar`。断言下面路径默认勾选：`Library/Preferences/com.foo.bar.plist`、`Library/Saved Application State/com.foo.bar.savedState`、`Library/HTTPStorages/com.foo.bar`、`Library/Cookies/com.foo.bar.binarycookies`、`Library/Application Support/com.foo.bar`、`Library/WebKit/com.foo.bar`、`Library/Containers/com.foo.bar`、`Library/Application Scripts/com.foo.bar`、`DarwinCache/com.foo.bar`。

断言下面路径不默认勾选：`Library/Application Support/Foo`（按名字匹配）、`Library/Application Support/com.other.app`（不是这个 app 的 id）、`Library/Preferences/com.foo.barhelper.plist`（只是前缀相同，不是以 `<id>.` 开头）。

`TestPreselectHoldback`：断言下面路径即使按 bundle id 命名也不默认勾选：`Library/Group Containers/group.com.foo.bar`、`Library/Containers/com.utmapp.utm`、`.cache/lm-studio`。再装一个 bundle id 为 `company.thebrowser.browser` 的 app，断言 `Library/Application Support/company.thebrowser.browser` 不默认勾选。

`TestCLIUnchangedByDefault`：`cmd/vole-cli` 里卸载的挑选逻辑不改。在这个包的测试里确认：一个 `KindData` 且 `Default` 为 true 的 `File`，不带 `--data` 时不被挑选。如果 `cmd/vole-cli` 没有测试，这个断言用读取代码的方式代替：确认 `apps.go:229` 的判断仍是 `f.Kind == apps.KindCache || (*data && f.Kind == apps.KindData)`，没有引用 `f.Default`。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/core/apps/ -run 'TestOwnIdentifierData|TestPreselectHoldback'`
Expected: FAIL

- [ ] **Step 3: 实现 `ownIdentifierData`**

按上游 `_uninstall_own_identifier_data`：

- id 必须是合法的 bundle id（`reverseDNS` 匹配），否则返回 false。
- 按路径的上级目录分情况，不在下列范围内的返回 false：
  - `~/Library/Preferences`：文件名必须是 `<名字>.plist`，取 `<名字>`。
  - `~/Library/Saved Application State`：文件名必须是 `<名字>.savedState`，取 `<名字>`。
  - `~/Library/HTTPStorages`、`~/Library/Cookies`：去掉结尾的 `.binarycookies`。
  - `~/Library/Application Support`、`~/Library/WebKit`、`~/Library/Containers`、`~/Library/Application Scripts`：取文件名。
  - `DarwinCache` 和用户临时目录（`/var/folders/*/{C,T}`）：取文件名。
- 名字和 id 都转小写后，名字等于 id，或者等于 `embedded` 里某个以 `<id>.` 开头的 id，返回 true。

`embedded` 用现有的 `embeddedIDs()`。

- [ ] **Step 4: 实现 `preselectHoldback`**

按上游 `_uninstall_data_preselect_holdback`，路径转小写后判断。名单见设计文档第 5 节，共四组：`~/Library/Group Containers` 下全部；UTM、Whisky 的容器和 `~/.cache/lm-studio`；按 bundle id 匹配的 7 个浏览器在 5 个位置的根目录；`~/Library/Application Support` 下按名字匹配的目录。

- [ ] **Step 5: 接入 `add`**

`add` 里现在是 `file.Default = file.Kind == KindCache`。改成：`Kind` 是 `KindCache` 时为 true；`Kind` 是 `KindData`、`ownIdentifierData` 为 true 且 `preselectHoldback` 为 false 时也为 true；其余为 false。`KindSystem`、`KindLocked` 保持 false。

命令行 `vole-cli apps` 不改。

- [ ] **Step 6: 运行测试，确认通过**

Run: `go test ./internal/core/apps/ ./cmd/... ./internal/features/apps/`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add internal/core/apps/
git commit -m "feat(apps): 卸载时默认勾选按 bundle id 命名的数据"
```

---

### Task 11: 行号、commit 标注和第三方声明

**Files:**
- Modify: `internal/core/clean/`、`internal/core/apps/`、`internal/core/fsops/` 下所有含 `6d1af75` 的非测试文件（19 个）
- Modify: `THIRD_PARTY_NOTICES.md`

**Interfaces:**
- Consumes: 无
- Produces: 无

- [ ] **Step 1: 替换 commit 标注**

把 19 个文件头注释里的 `6d1af75` 全部改成 `93c4541`。用下面的命令确认没有遗漏：

Run: `grep -rln '6d1af75' internal/ | grep -v _test.go`
Expected: 没有输出。

- [ ] **Step 2: 更新行号引用**

对每个注释里形如 `文件名:行号` 或 `:行号` 的引用，在上游新版里用 `git -C /tmp/mole-upgrade show 93c4541fecc7d2e0f1e4c590498de37b84ad42aa:<文件> | grep -n '^函数名()'` 找到函数的新行号并替换。被引用的函数在新版改名时，写明对应关系。约 150 处，分文件进行，每改完一个文件跑一次该包的测试，确认只动了注释。

- [ ] **Step 3: 更新 `THIRD_PARTY_NOTICES.md`**

- 「Mole（移植的源码）」一节：commit 改成 `93c4541fecc7d2e0f1e4c590498de37b84ad42aa`。「同一 commit」这句改成「对应 commit」。
- 文件对应表按本次改动更新：加上新建的文件和它们对应的上游函数，例如 `InUseGuard` 对应 `app_support_dir_in_use`、`staleAgentVersions` 对应 `clean_dev_ai_agents`。
- 「以下是 Vole 自己写的」一段保持不变，本次没有新增自写模块。

- [ ] **Step 4: 验证**

Run: `go build ./... && go test ./...`
Expected: PASS

Run: `scripts/package.sh`
Expected: 输出 `完成：build/darwin-arm64/Vole.app`，来源校验通过。

- [ ] **Step 5: 提交**

```bash
git add internal/ THIRD_PARTY_NOTICES.md
git commit -m "docs: 移植代码的来源标注更新到 Mole 93c4541"
```

---
