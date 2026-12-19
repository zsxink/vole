# 「优化」tab 补齐 Mole 桌面版任务与快速修复设计

日期：2026-12-19
状态：待确认
前置：`docs/superpowers/specs/2026-12-18-optimize-tab-design.md`（19 项任务的现有设计，本文件只描述增量）
参考：本机 `/Applications/Mole.app` 1.25.0（build 432，源码 revision `6ecf2dff`）的优化功能、内嵌特权 helper 脚本、zh-Hans/en 本地化字符串和 App 内置更新日志。桌面版 Swift 源码未公开，行为细节按这些可观察证据推断，推断处已在文中标明。

## 意图

在现有「优化」tab 上补齐 Mole 桌面版 1.25.0 的 4 个优化任务和「修复小毛病」4 个快速修复，向 Mole 桌面版对齐。用户已确认**只加这 8 项**：不改现有 19 个任务的标题、分组、顺序和行为，不拆 QuickLook，不把失效后台服务改成可清理，不改成 Mole 的四组布局，不加优化白名单。

## 目标

- `internal/core/optimize` 新增 4 个任务（catalog 从 19 项变为 23 项）和 4 个快速修复的后端。
- `internal/features/optimize` 的结果页和完成页新增「修复小毛病」分区：4 行分别显示状态「正常 / 已刷新 / 重启中… / 重启失败」，每行带「重启…」按钮，点击后立即执行对应的用户级重启，不需要管理员密码，也不进入「开始优化」的勾选计划。
- 结果页确认框在勾选 `eject_stale_disk_images` 时多一条提示。
- 所有新文案补齐英文、韩文；README 中英文同步（23 项任务、6 项管理员任务、4 个快速修复）。
- 补齐核心与界面测试，`go test ./...`、`go vet ./...` 通过。

## 非目标

- 不修改现有 19 个任务的行为、标题、分组、顺序、默认勾选状态。
- 不做 `broken_command_links_audit` 的自动清理（保持只读检查；不删 `/usr/local/bin` 里的悬空链接）。
- 不把 4 个快速修复自动放进优化执行计划（不做「先自动刷新再跑任务」）。
- 不强制弹出磁盘镜像（不传 `hdiutil detach -force`），不处理外接物理磁盘。
- 不扩展特权 helper，不新增 LaunchDaemon；`memory_purge` 复用现有 `leftovers.RunAdminScript` 管理员批处理。
- 不改 `third_party/mole`。

## 已验证事实（本机，macOS 27.3，arm64）

- `/usr/bin/memory_pressure` 输出末尾有 `System-wide memory free percentage: N%`；`/usr/sbin/sysctl -n kern.memorystatus_vm_pressure_level` 输出 `1`（正常，2 为警告、4 为严重）；`/usr/sbin/sysctl -n vm.swapusage` 输出形如 `total = 0.00M  used = 0.00M  free = 0.00M  (encrypted)`；`/usr/sbin/purge` 存在。
- `/usr/bin/hdiutil info -plist` 输出 XML plist，结构为 `images` 数组，每项有 `image-path`、`system-entities`（含 `dev-entry`、`mount-point`）；当前本机 `images` 为空。
- `/usr/local/bin/trae-cn -> /Applications/Trae CN.app/Contents/Resources/app/bin/trae-cn` 是本机真实存在的悬空符号链接（App 已删除）；`/usr/local/bin` 属主是 root。
- `lsregister` 路径为 `/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/LaunchServices.framework/Versions/A/Support/lsregister`；`lsregister -dump` 输出约 23.8 MB、1083 条 `path:` 行、本机约 2 秒；本机包含失效注册 `/Volumes/Mole/Mole.app` 和 `/Volumes/Mole/Mole.app/Contents/Frameworks/Sparkle.framework/Versions/B/Updater.app`。
- 4 个快速修复对应的 launchd 用户域服务：`gui/<uid>/com.apple.TextInputMenuAgent`（进程 `TextInputMenuAgent`）、`gui/<uid>/com.apple.TextInputSwitcher`（进程 `TextInputSwitcher`）、`gui/<uid>/com.apple.notificationcenterui.agent`（程序是 `NotificationCenter`）、`gui/<uid>/com.apple.coreservices.useractivityd`（进程 `useractivityd`）。`com.apple.Spotlight` 定义在 `/System/Library/LaunchAgents/com.apple.Spotlight.plist`（程序 `/System/Library/CoreServices/Spotlight.app/Contents/MacOS/Spotlight`，`RunAtLoad=false`），本机未加载，直接 `launchctl kickstart -k gui/<uid>/com.apple.Spotlight` 会失败，需要 bootstrap 或 killall 兜底。
- `Env` 现有字段见 `internal/core/optimize/env.go`；`task.Go(runner, key, work, done)` 可做界面触发的后台动作；管理员批处理沿用 `VOLE:<id>:OK|SKIP:<code>|FAIL` 标记。
- 现有测试硬编码任务数 19（`tasks_audit_test.go:100`、`optimize_test.go:183/258`），需改为 23。

## 方案对比

1. **4 个任务加入现有 catalog + 4 个快速修复做成结果页/完成页的手动按钮（采用）**：保持 Vole 现有三组布局、逐项勾选和确认模型；快速修复不占用勾选计划，点击即执行、状态独立。代价：与 Mole 自动跑完所有任务的流程不同，用户需要多点一次按钮。
2. **连同其他 Mole 差异一起对齐**（QuickLook 拆两个任务、失效后台服务移到废纸篓、四组布局、白名单）：用户已明确排除，本次不做。
3. **`broken_command_links_audit` 做成管理员清理 + 快速修复自动加入执行计划**：超出「只加这 8 项」；Mole 桌面版该任务标题是「检查」、跳过原因是「已删除 App 留下 %d 个命令行工具」，更像只读报告；自动重启 4 个服务也不符合 Vole「只执行所选」的模型。否决。

## 设计

### 数据模型与 catalog

沿用现有 `Task / Group / Check / Outcome / Report`，不新增 `Group`。

`catalog` 末尾追加 4 项（第 20–23 项），顺序固定：

| # | ID | 中文标题 | 分组 | 默认勾选 | Actionable | 说明 |
|---|---|---|---|---|---|---|
| 20 | `memory_purge` | 释放闲置物理内存 | 管理员 | 否 | 是 | 内存压力偏高或 swap 用量大时运行 `purge` |
| 21 | `eject_stale_disk_images` | 弹出闲置磁盘镜像 | 用户级 | 否 | 是 | 弹出已挂载的磁盘镜像（正在使用的卷会跳过） |
| 22 | `broken_command_links_audit` | 检查已删除 App 留下的命令行工具 | 只读检查 | 否 | 否 | 检查命令行目录里指向已删除 App 的符号链接 |
| 23 | `dead_app_registrations_cleanup` | 清理打开方式里已删除的 App | 用户级 | 否 | 是 | 从打开方式里移除指向不存在 App 的注册 |

- `memory_purge` 是管理员任务，默认不勾、带「需要管理员权限」标签；`broken_command_links_audit` 与 `login_items_audit` / `launch_agents_cleanup` 一样只展示、不能勾选；另外两个用户级任务默认不勾、带「需确认」标签。
- 现有 19 项的顺序、分组、默认值不变。
- `catalog.go`、`check.go` 注释里的「19 项」改成「23 项」。

`Env` 新增两个便于测试的字段（`DefaultEnv` 给默认值，测试 harness 指向临时目录）：

```go
ApplicationsDir string   // 默认 "/Applications"；命令行工具残留检查判断 owner app 用
CommandDirs     []string // 默认 {"/usr/local/bin", "/usr/local/sbin", "/opt/homebrew/bin", "/opt/homebrew/sbin"}
```

### 4 个新任务

#### 20. `memory_purge`（管理员）

- 检查（只读）：
  1. `/usr/sbin/sysctl -n kern.memorystatus_vm_pressure_level`（2s）：解析整数，`1` 正常、`2` 警告、`4` 严重；任何非 0 退出、出错或解析失败都算探测失败。
  2. `/usr/bin/memory_pressure`（5s）：用正则 `System-wide memory free percentage:\s*(\d+)%` 取百分比；失败同上。
  3. `/usr/sbin/sysctl -n vm.swapusage`（2s）：用正则 `used\s*=\s*([0-9]+(?:\.[0-9]+)?)([KMGT]?)` 取已用 swap 并换算成字节（1024 进制，K/M/G/T）；失败同上。
- 判定：
  - 任一项探测失败 → `failed`，`Note`「无法读取内存压力」。
  - `level >= 2 || freePct < 20 || swapUsed >= 1<<30`（1 GiB）→ `ready`，`Note`「内存压力偏高，将释放闲置物理内存（需要管理员权限）」。
  - 否则 → `unchanged`，`Note`「内存压力正常」。
- 管理员脚本片段：
  ```sh
  if /usr/sbin/purge >/dev/null 2>&1; then echo 'VOLE:memory_purge:OK'; else echo 'VOLE:memory_purge:FAIL'; fi
  ```
- 默认不勾；执行前 `Run` 会重新检查，内存压力恢复正常就跳过（`Note` 用新的「内存压力正常」）。
- 阈值是 Vole 的保守取值：Mole 桌面版只暴露了 `memoryPressureNeedsPurge` / `swapUsedBytes` 两个快照字段，具体阈值不可见。

#### 21. `eject_stale_disk_images`（用户级）

- 检查（只读）：
  - 运行 `/usr/bin/hdiutil info -plist`（5s）。新增一个不依赖第三方库的小型 plist XML 解析辅助（见「实现辅助」）。
  - 从 `images` 数组收集所有 `system-entities` 里非空的 `mount-point`；跳过空串和 `/`（安全兜底）；去重保序。每个挂载点可附带 `image-path` 用于明细。
  - 命令失败/超时/解析失败 → `failed`，`Note`「无法读取磁盘镜像列表」。
  - 没有已挂载的磁盘镜像 → `unchanged`，`Note`「没有挂载的磁盘镜像」。
  - 有 → `ready`，`Note` 用 `i18n.Tf("%d 个已挂载的磁盘镜像", n)`；`Detail` = 挂载点列表（`capDetail(..., 50)`）；`Check.snapshot` = 所有挂载点按换行拼接。
- 执行：
  - 从 `c.snapshot` 取挂载点；对每个挂载点运行 `/usr/bin/hdiutil detach <mountPoint>`（10s 超时，**绝不传 `-force`**）。
  - 退出 0 → 计入已弹出；退出非 0 且输出（忽略大小写）含 `resource busy` 或 `busy` → 计入使用中；输出含 `not mounted` 或 `no such file` → 视为已弹出（检查后到执行前已被卸载）；其他错误或超时 → 计入失败。
  - 结果：
    - 有失败：`failed`，`Note` 用 `i18n.Tf("已弹出 %d 个，%d 个失败", ejected, failed)`（ejected 为 0 时用 `i18n.Tf("%d 个磁盘镜像弹出失败", failed)`）。
    - 无失败且只有使用中：`skipped`，`Note`「磁盘镜像正在使用中，已跳过」。
    - 无失败且既有已弹出又有使用中：`applied`，`Note` 用 `i18n.Tf("已弹出 %d 个，%d 个正在使用中未弹出", ejected, busy)`。
    - 全部已弹出：`applied`，`Note` 用 `i18n.Tf("已弹出 %d 个磁盘镜像", ejected)`。
  - `Freed = 0`。
- 安全：挂载点只来自 `hdiutil info -plist` 的系统输出，作为单个参数传给 `hdiutil`（不经 shell）；不弹物理磁盘；不强制卸载。

#### 22. `broken_command_links_audit`（只读检查，不可勾选）

- 检查（只读）：
  - 扫描 `env.CommandDirs`（默认 `/usr/local/bin`、`/usr/local/sbin`、`/opt/homebrew/bin`、`/opt/homebrew/sbin`）的直接子项。
  - 目录不存在（`fs.ErrNotExist`）跳过；其他读取错误 → `failed`，`Note`「无法读取命令行目录」。
  - 只处理符号链接（`entry.Type()&os.ModeSymlink != 0`）：`os.Readlink`；相对目标按所在目录解析，`filepath.Clean` 后必须位于 `env.ApplicationsDir + "/"` 之下；取相对路径的第一段，必须以 `.app` 结尾，owner = `filepath.Join(env.ApplicationsDir, 第一段)`。
  - 只有当 owner（`os.Lstat(owner)`）和目标本身都返回 `fs.ErrNotExist` 时，才算「已删除 App 留下的命令行工具」；owner 存在或检查出错（非 ENOENT）都跳过，不报结论。
  - 找到的项按路径排序；`Detail` = `"<link> → <target>"`（`capDetail(..., 50)`）。
  - 有发现 → `attention`，`Note` 用 `i18n.Tf("已删除 App 留下 %d 个命令行工具", n)`；否则 `unchanged`，`Note`「没有发现残留的命令行工具」。
- 不执行、不可勾选（同 `login_items_audit`）。

#### 23. `dead_app_registrations_cleanup`（用户级）

- 检查（只读）：
  - 运行 `lsregister -dump`（固定绝对路径，15s 超时）。失败/超时/非 0 → `failed`，`Note`「无法读取打开方式注册」。
  - 按 `lsregister -dump` 记录解析 `path:` 与 `identifier:`：`path:` 取冒号后的内容去空白；去掉尾部 ` (0x[0-9a-fA-F]+)`（正则 `\s+\(0x[0-9a-fA-F]+\)$`）；去掉尾部 `/` 后必须以 `.app` 结尾（不区分大小写）。同一路径去重保序。
  - 排除前缀 `/System/`、`/private/var/db/`、`/Library/Daemon Containers/`，以及路径中包含 `/Developer/CoreSimulator/` 的项。
  - 跳过嵌套在其它 App 包内的辅助 `.app`（路径包含 `/Contents/`、`.framework/`、`.appex/`，或末尾 `.app` 之前还有 `.app/`），例如 Helper、Updater、临时安装目录里的副本。
  - 收集磁盘上仍存在的注册的 `identifier:`；路径缺失但同一 `identifier` 在磁盘上仍有副本（已安装、废纸篓、其它卷）时跳过，避免把正在使用的软件列为已删除 App。
  - 对剩余路径 `os.Lstat`：`fs.ErrNotExist` 记为失效；存在则跳过；其他错误跳过（不下结论）。
  - 有失效 → `ready`，`Note` 用 `i18n.Tf("%d 个已删除 App 的打开方式注册", n)`；`Detail` = 失效路径（`capDetail(..., 50)`）；`Check.snapshot` = 所有失效路径按换行拼接。没有 → `unchanged`，`Note`「打开方式注册正常」。
- 执行：
  - 从 `c.snapshot` 取失效路径；每个路径执行前再 `os.Lstat`，不再是 `fs.ErrNotExist` 就跳过（计入已不存在，不算失败）。
  - 对仍缺失的路径运行 `lsregister -u <path>`（5s 超时，单个参数，不经 shell）。退出 0 计入已清理，其他/超时计入失败。
  - 结果：有失败 → `failed`，`Note` 用 `i18n.Tf("已清理 %d 个，%d 个失败", cleaned, failed)`（cleaned 为 0 时用 `i18n.Tf("有 %d 个注册无法清理", failed)`）；无失败且有清理 → `applied`，`Note` 用 `i18n.Tf("已清理 %d 个失效注册", cleaned)`；无清理无失败 → `unchanged`，`Note`「注册已不存在」。
  - `Freed = 0`。

### 「修复小毛病」4 个快速修复

新增 `internal/core/optimize/repair.go`：

```go
type RepairStatus string

const (
    RepairNormal    RepairStatus = "normal"
    RepairRefreshed RepairStatus = "refreshed"
    RepairFailed    RepairStatus = "failed"
)

type RepairOutcome struct {
    Status RepairStatus
    Note   string
}

// RepairIDs 按界面固定顺序返回：input_method、spotlight、notifications、universal_clipboard。
func RepairIDs() []string

// RestartRepair 重启一项对应的用户级服务；不弹管理员密码，不改系统文件。
func RestartRepair(ctx context.Context, env *Env, id string) RepairOutcome
```

- `input_method`：依次运行 `/bin/launchctl kickstart -k gui/<uid>/com.apple.TextInputMenuAgent` 和 `gui/<uid>/com.apple.TextInputSwitcher`（各 5s）。两个都退出 0 → `refreshed`；否则 `failed`，`Note`「重启输入法失败」。
- `notifications`：`/bin/launchctl kickstart -k gui/<uid>/com.apple.notificationcenterui.agent`（5s）；退出 0 → `refreshed`，否则 `failed`，`Note`「重启通知中心失败」。
- `universal_clipboard`：`/bin/launchctl kickstart -k gui/<uid>/com.apple.coreservices.useractivityd`（5s）；退出 0 → `refreshed`，否则 `failed`，`Note`「重启通用剪贴板失败」。
- `spotlight`：
  1. `/bin/launchctl kickstart -k gui/<uid>/com.apple.Spotlight`（5s）；退出 0 → `refreshed`。
  2. 否则 `/bin/launchctl bootstrap gui/<uid> /System/Library/LaunchAgents/com.apple.Spotlight.plist`（5s），再跑一次 kickstart；kickstart 退出 0 → `refreshed`。
  3. 否则 `/usr/bin/killall -u <uid> Spotlight`（5s）：退出 0 → `refreshed`；退出非 0 且输出含 `No matching processes`（忽略大小写）→ `normal`，`Note`「Spotlight 未在运行」；其他 → `failed`，`Note`「重启 Spotlight 失败」。
- 未知 id → `failed`，`Note`「未知的修复项」。
- 全部用 `strconv.Itoa(env.UID)` 拼 `gui/<uid>/...`，命令走 `env.runTimeout`，不经过 shell；不需要管理员权限。

### 界面（`internal/features/optimize`）

- `Backend` 接口新增：
  ```go
  RestartRepair(ctx context.Context, id string) core.RepairOutcome
  ```
  `coreBackend` 调 `core.RestartRepair`；`errBackend` 返回 `RepairFailed`。
- `Module` 新增状态：`repairs map[string]core.RepairOutcome`（点击后的结果）和 `repairBusy map[string]bool`。在 `New` 初始化；在 `onCheckEvent` 最终结果、`closeResults`、`finish` 时清空。
- `restartRepair(id)`：正在重启则忽略；置 `repairBusy[id]=true`；用 `task.Go(m.tasks, "repair-"+id, ...)` 调 `m.be.RestartRepair`，完成后在主线程清 busy 并写入 `repairs[id]`；失败/错误时写入 `RepairFailed`。
- 「修复小毛病」卡片（结果页与完成页共用）：
  - 标题「修复小毛病」；说明「输入法、Spotlight、通知中心或通用剪贴板异常时，可以单独重启对应服务」。
  - 4 行，顺序同 `RepairIDs()`：
    | ID | 行标题 | 按钮 |
    |---|---|---|
    | `input_method` | 输入法切换 | 重启输入法 |
    | `spotlight` | Spotlight | 重启 Spotlight |
    | `notifications` | 通知中心 | 重启通知中心 |
    | `universal_clipboard` | 通用剪贴板 | 重启通用剪贴板 |
  - 每行右侧状态：没有结果或 `normal` →「正常」；`refreshed` →「已刷新」；`failed` →「重启失败」；`repairBusy[id]` →「重启中…」。按钮在 busy 时禁用；点击调 `restartRepair(id)`。
  - 颜色沿用现有：正常/重启中… 用 muted，已刷新用 blue，重启失败用 red。
  - 位置：结果页滚动区三张分组卡片之后，全宽；完成页统计与问题卡片之后，宽 640。
- 结果页确认框：勾选 `eject_stale_disk_images` 时多一行提示「弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。」（muted）；其他新任务不加提示（`memory_purge` 已有管理员提示）。
- 任务标题与说明映射（`view.go` 的 `taskTitles` / `taskDescs`）新增 4 项：
  - `memory_purge`：标题「释放闲置物理内存」，说明「内存压力偏高或 swap 用量大时释放闲置内存」
  - `eject_stale_disk_images`：标题「弹出闲置磁盘镜像」，说明「弹出已挂载的磁盘镜像（正在使用的卷会跳过）」
  - `broken_command_links_audit`：标题「检查已删除 App 留下的命令行工具」，说明「检查命令行目录里指向已删除 App 的符号链接」
  - `dead_app_registrations_cleanup`：标题「清理打开方式里已删除的 App」，说明「从打开方式里移除指向不存在 App 的注册」
- 完成页统计/问题列表逻辑不变：新任务按既有状态映射展示（`failed`、`skipped`、`attention` 等进「需要留意」）；快速修复不进入 `Report.Outcomes`。

### 实现辅助

- 新增 `internal/core/optimize/plist.go`：小型 plist XML 解析辅助，用标准库 `encoding/xml` 的 token 解码支持 `<dict>`、`<array>`、`<string>`（其他标量按字符串/忽略处理），返回 `any`（`map[string]any` / `[]any` / `string`）。只用于 `hdiutil info -plist`；单独写测试。若实现者更愿意写专用结构体解析也可以，但不得引入新依赖。
- 新任务放 `internal/core/optimize/tasks_extra.go`（或按职责拆文件）；修复放 `repair.go`。
- 管理员批处理无需改 `admin.go`：`memory_purge` 只输出 `OK` / `FAIL` 标记，不新增跳过 code。
- `Env` 新增 `ApplicationsDir`、`CommandDirs`；`DefaultEnv` 设置默认值；测试 harness 把它们指向临时目录。

### i18n 与 README

- 所有新增文案用 `i18n.T` / `i18n.Tf` 字面量；`internal/i18n/en.go`、`ko.go` 补齐译文（`TestTablesCoverSource` 会检查覆盖、占位符和无多余条目）。
- 新增文案包括：上表 4 个任务的标题/说明；核心里的全部 `Note`（见各任务小节与修复小节）；界面上的「修复小毛病」、说明、4 个行标题、4 个按钮、状态「正常」「已刷新」「重启中…」「重启失败」、确认框的弹出提示。
- README.md / README.zh-CN.md 的「优化」条目更新为 23 项任务、6 项需要管理员权限（补充「释放闲置物理内存」），并提到结果页可单独重启输入法、Spotlight、通知中心、通用剪贴板。

### 安全

- 检查阶段仍然只读：`memory_pressure` / `sysctl` / `hdiutil info` / 读目录与 `Readlink` / `lsregister -dump`。
- `memory_purge` 只在管理员批处理里执行固定的 `/usr/sbin/purge`；压力正常时复核跳过。
- `eject_stale_disk_images` 只弹 `hdiutil info` 报告的磁盘镜像挂载点，永不 `-force`，使用中的卷跳过。
- `dead_app_registrations_cleanup` 只对 `lsregister -dump` 里报告、排除系统/模拟器路径、且执行前仍不存在的 `.app` 路径运行 `lsregister -u`，参数直接传数组不经 shell。
- `broken_command_links_audit` 只读，不删除任何链接。
- 快速修复只向当前用户（`gui/<uid>` / `killall -u <uid>`）的 4 个已知服务发重启，不弹密码、不写文件。
- 不收集、不上传数据。

### 测试

- `internal/core/optimize`：
  - `memory_purge`：压力等级 2、可用 <20%、swap ≥1GiB 分别触发 `ready`；正常三项 → `unchanged`「内存压力正常」；任一探测失败/输出不可解析 → `failed`；管理员脚本含 `/usr/sbin/purge` 与标记；复核后压力正常 → `skipped`。
  - `eject_stale_disk_images`：plist 解析（有挂载/无挂载/坏 XML/命令失败）；`ready` 的 `Detail`/`snapshot`；执行成功、busy → `skipped`、busy+成功 → `applied` 带数量、失败 → `failed`；断言参数里没有 `-force`；挂载点 `/` 被忽略。
  - `broken_command_links_audit`：临时 `ApplicationsDir` + `CommandDirs` 下造悬空链接（owner 不存在 → `attention`，owner 存在 → 忽略，目标不在 Applications 下 → 忽略，目录不存在 → `unchanged`，读目录失败 → `failed`），`Detail` 为 `link → target`。
  - `dead_app_registrations_cleanup`：假 `lsregister -dump` 输出包含失效路径、存在路径、`/System/`、`/Developer/CoreSimulator/` 路径；`ready` 只含失效项；空/全存在 → `unchanged`；命令失败 → `failed`；执行只对仍缺失的路径调 `lsregister -u`；执行前恢复存在的路径跳过；失败计数。
  - `repair.go`：4 个 id 的命令与参数（`launchctl kickstart -k gui/501/...`、`killall -u 501 Spotlight`）、成功/失败/超时；Spotlight 的 kickstart → bootstrap+kickstart → killall 三级兜底与「No matching processes」→ `normal`；未知 id；`RepairIDs()` 顺序。
  - 更新现有计数断言：catalog 23 项、impls 23 个、`CheckAll` 返回 23 项；确认 19 项旧任务 ID 和顺序不变。
- `internal/features/optimize`：
  - `fakeBackend` 实现 `RestartRepair`（记录调用、可配置结果/阻塞 gate）。
  - 结果页显示「修复小毛病」4 行与按钮；点击后 busy → 完成后「已刷新」；失败 → 「重启失败」；busy 时重复点击被忽略；完成页也显示 4 行状态；`finish` / `closeResults` 后重置为「正常」。
  - 确认框勾选 `eject_stale_disk_images` 出现弹出提示；不勾选不出现。
  - 现有默认勾选/管理员/只读检查流程不受影响（新任务默认不勾、`broken_command_links_audit` 不可勾选）。
- `go test ./...` 全过；`go vet ./...` 干净；`internal/i18n` 覆盖检查通过。

### 与 Mole 桌面版的差异（有意）

- 4 个快速修复是手动按钮，不随「开始优化」自动执行；状态初始显示「正常」。
- `broken_command_links_audit` 只读报告，不移动/删除悬空链接。
- 新任务默认不勾，延续 Vole 的逐项确认模型；`memory_purge` 阈值是 Vole 的保守取值。
- 不引入 Mole 的白名单、四组布局或其他现有任务改动。

## 留给实现者

- 「修复小毛病」卡片的具体视觉样式（间距、按钮样式、标签颜色）按现有 `view.go` 风格处理，行为与文案以上文为准。
- plist XML 解析辅助的具体实现方式（通用 token 解析或专用结构体）可自选，但要覆盖测试且不加依赖。
- 英文、韩文译文的措辞可按现有 i18n 风格微调，但必须保留占位符并覆盖所有新字面量。
- 新任务各 `Note` 的措辞可在不改变语义的前提下与现有风格统一；测试断言以最终文案为准。
- 若 `lsregister -dump` 或 `hdiutil info -plist` 在 macOS 27 上的实际输出与「已验证事实」有出入，以本机实测为准并补测试。
