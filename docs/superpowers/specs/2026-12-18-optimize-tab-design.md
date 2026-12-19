# 「优化」tab（系统维护）设计

日期：2026-12-18
状态：待确认
参考：tw93/Mole `mo optimize`（v1.77.0，commit `93c4541`）的 `bin/optimize.sh` 与 `lib/optimize/*`（GPL-3.0，只作行为参考，用 Go 重写）。上游源文件不在本仓库里（`third_party/mole` 只有 `analyze`/`status`）；实现时如需核对细节，按该 commit 从 GitHub raw 拉取 `bin/optimize.sh`、`lib/optimize/tasks.sh`、`lib/optimize/maintenance.sh`、`lib/optimize/catalog.sh`；本设计文档已写全所需行为，不要求把 Mole 的 shell 脚本拷进仓库。

## 意图

把 2026-11-10 隐藏的「优化」tab 加回来，移植 Mole `mo optimize` 的 19 个任务，包括 5 个需要管理员权限的任务。沿用 Vole 的安全模型：先只读检查、用户逐项勾选、确认后执行、结果写日志。不做 Mole 的前置诊断（内存压力、持续高 CPU 进程族、闲置 Docker VM、失控进程、挂载 dmg 提议推出）——状态 tab、失控进程提醒已经覆盖大部分，本次只做 19 个任务。

## 目标

- 新增 `internal/core/optimize` 后端（纯 Go，不依赖 UI），实现 19 个任务的只读检查与执行。
- 新增 `internal/features/optimize` 模块（ID `optimize`，标题「优化」，主题 `kit.Teal()`），在 `internal/app/app.go` 的模块列表里排在「软件」与「分析」之间。
- 检查阶段只读：每项给出是否适用、预计可释放大小、跳过/不可用原因（如 VPN 活跃、app 运行中、没有 sqlite3、macOS 版本没有 periodic）。
- 结果页按「用户级 / 需要管理员权限 / 只读检查」分组，逐项勾选；管理员任务和删除类不可逆项默认不勾，带「需要管理员权限」/「需确认」标签；只读检查（登录项、LaunchAgents）只展示结果，不能勾选。
- 管理员任务用一次 `osascript … with administrator privileges` 密码框批量执行（复用 `leftovers.RunAdminScript`）；用户级任务由 Go 直接执行。不新增常驻特权进程。
- 每次执行写 `~/Library/Logs/Vole/operations.log`（动作 `optimize`）；完成页列出失败/跳过/需要注意的项及原因。
- 所有新文案补齐英文、韩文翻译；README 中英文功能列表同步。

## 非目标

- 不做 Mole 的前置诊断与交互式推出挂载镜像。
- 不做白名单 / 用户自定义排除项（Vole 目前是硬编码保护名单）。
- 不扩展 `vole-fan-helper`，不新增 LaunchDaemon。
- 不改 `third_party/mole`。
- 不做 CLI `--dry-run`（检查阶段就是只读预览）。
- 不显示「上次优化」时间（可后续再加）。

## 已验证事实

- 本机（macOS 27.3，arm64）工具路径：`sqlite3`、`plutil`、`defaults`、`mdutil`、`mdfind`、`qlmanage`、`dscacheutil`、`pmset`、`osascript`、`getconf` 在 `/usr/bin`；`diskutil`、`scutil`、`arp` 在 `/usr/sbin`；`route` 在 `/sbin`；`launchctl` 在 `/bin`；`periodic` 不存在（macOS 26+ 已移除）。`sqlite3` 支持 `-readonly`。
- 本机非 root（uid 501）执行 `/usr/sbin/diskutil verifyVolume /` 成功（退出 0，输出含 `appears to be OK`），`disk_verify` 不需要管理员权限。
- Mole optimize 由 19 个 catalog 任务组成（`lib/optimize/catalog.sh:31-87`），执行前用一次 sudo session 统一提权；结果有 6 种：`applied / unchanged / skipped / unavailable / attention / failed`。
- Vole 已有管理员脚本执行器 `leftovers.RunAdminScript(ctx, script)`：把脚本写到临时文件，用 `osascript -e 'do shell script "/bin/sh " & quoted form of "<path>" with administrator privileges'` 以 root 执行，返回 stdout。`clean` 的系统级残留和 `fan` helper 安装都在用；一次授权只能跑一个脚本。
- Vole 已有可复用件：`fsops.CheckPath`（家目录内、规范路径、非关键路径、上级目录无 symlink）、`fsops.IdentityOf`（dev/inode/类型）、`fsops.RemoveAllWritable`、`fsops.DiskUsage`、`fsops.NewOpLog`；`apps.List` 可列出已安装 app（BundleID/Name/Executable/Path）；`kit.Teal()` 已存在；`kit.RunningVole`、`kit.Art` 等组件与 clean 页共用。
- `internal/app/app.go:83` 目前只有注释；`features/soon` 仅被测试使用，保留不动。
- `i18n` 的 `TestTablesCoverSource` 要求源码里每条 `i18n.T` 字面量在 `en.go`、`ko.go` 都有译文，且译文表不能有源码未用到的条目。
- Mole 常量：超时 quick=2s、short=3s、medium=5s、pkg list=10s、pkg cleanup=20s、disk verify=30s、hint scan=15s；保存状态 30 天；SQLite 上限 100MB、freelist <5% 跳过；通知 DB ≥50MB；Knowledge DB ≥100MB；Spotlight 慢阈值 3s（两次 `mdfind` 探测间隔 1s）；periodic 过期阈值 7 天。

## 方案对比

1. **Go 移植 + osascript 管理员批处理（采用）**：与 clean 的系统级残留一致，没有新的常驻 root 进程；管理员任务只在用户勾选并确认后弹一次密码框。代价：每次跑管理员任务都要输密码（和 clean 一样）。
2. **扩展现有 `vole-fan-helper` 成通用特权助手**：装一次后免密码，但会把只写 SMC 的 root helper 扩大成能改网络 / Spotlight / 目录权限的通用 root 接口，需要新协议与版本管理；helper 还是可选组件。否决。
3. **打包并调用 Mole 的 `bin/optimize.sh`**：19 项全自动执行、自己弹 sudo，不符合逐项复核模型；依赖 bash/bc 和大量 shell 库，输出要解析。否决。

## 设计

### 模块与文件

新增：

- `internal/core/optimize/`
  - `env.go`：`Env`、`DefaultEnv`、带超时的命令执行、绝对路径常量。
  - `catalog.go`：`Task / Group / Status / Check / Outcome / Report` 类型和 19 项任务定义（顺序、标题、分组、默认勾选、检查/执行函数）。
  - `check.go`：`Check(ctx, env, progress)`，并发跑 19 项检查，按 catalog 顺序返回。
  - `run.go`：`Run(ctx, env, checks, opts)`，逐项复核后执行、管理员批处理、写操作日志。
  - `tasks_user.go`、`tasks_admin.go`、`tasks_audit.go`：各任务的检查与执行实现。
  - `admin.go`：管理员脚本生成与 `VOLE:<id>:OK|SKIP|FAIL` 标记解析。
  - `*_test.go`：假 `Env`（临时家目录 + 假 `Run`/`RunAdmin`/`LookPath`/`Now`/`Sleep`）测每项任务。
- `internal/features/optimize/`
  - `module.go`：`Backend` 接口、阶段状态机、勾选逻辑、扫描/执行/取消。
  - `view.go`：首屏 / 检查中 / 结果页 / 确认框 / 执行中 / 完成页。
  - `module_test.go`：假 Backend 测流程、默认勾选、确认框、取消、结果页。
- `docs/superpowers/specs/2026-12-18-optimize-tab-design.md`（本文件）。

修改：

- `internal/app/app.go`：注册 `optimize.New(optimize.NewBackend())`（在 `apps` 与 `analyze` 之间），删除隐藏注释。
- `internal/i18n/en.go`、`internal/i18n/ko.go`：新增全部文案。
- `README.md`、`README.zh-CN.md`：功能列表加「优化」一条。

### 数据模型（`internal/core/optimize`）

```go
type Group string

const (
    GroupUser  Group = "user"  // 用户级，无需管理员
    GroupAdmin Group = "admin" // 需要管理员权限
    GroupAudit Group = "audit" // 只读检查
)

type Task struct {
    ID         string // Mole action 名，如 "cache_refresh"
    Group      Group
    Default    bool // 推荐默认勾选（只给不删除数据的用户级任务）
    Actionable bool // false = 只读检查，只展示不勾选（login_items_audit、launch_agents_cleanup）
}

// Status 用英文 token，显示时经 Label() 走 i18n.T 字面量。
type Status string

const (
    StatusReady       Status = "ready"       // 检查通过，可执行
    StatusApplied     Status = "applied"     // 已执行
    StatusUnchanged   Status = "unchanged"   // 无需处理
    StatusSkipped     Status = "skipped"     // 按策略跳过（VPN、app 运行中、电池等）
    StatusUnavailable Status = "unavailable" // 环境不支持（没有 sqlite3、没有 periodic 等）
    StatusAttention   Status = "attention"   // 只读检查发现问题
    StatusFailed      Status = "failed"      // 检查或执行失败
    StatusCanceled    Status = "canceled"    // 用户取消
)

// Check 是一项任务的只读检查结果，也是结果页的一行。
type Check struct {
    Task   Task
    Status Status
    Size   int64    // 预计可释放字节（0 = 不适用）
    Note   string   // 已翻译的原因/说明
    Detail []string // 明细（损坏文件路径、孤立规则 ID、失效登录项名等），可展开查看

    // 扫描时记下的状态，Run 前复核用（不显示、不序列化）：
    snapshot string   // Spotlight 规则快照等
    files    []fileID // 待删文件的路径 + Identity + 大小
}

type Outcome struct {
    Check  Check
    Status Status
    Freed  int64
    Note   string
}

type Report struct {
    Outcomes []Outcome
    Freed    int64
    Canceled bool
    LogErr   error
}
```

`Task` 的标题和说明不放结构体，用 `Task.ID` 在 `features/optimize` 里经 `i18n.T` 字面量映射（保证 i18n 测试能收集到）；`core/optimize` 里的 `Note` 全部用 `i18n.T(...)` 字面量。

### 19 项任务与分组

| # | ID | 中文标题 | 分组 | 默认勾选 | 说明 |
|---|---|---|---|---|---|
| 1 | `cache_refresh` | Finder 缓存刷新 | 用户级 | 是 | 重建 QuickLook 缩略图与图标缓存 |
| 2 | `saved_state_cleanup` | 应用状态清理 | 用户级 | 否（需确认） | 删除 30 天前的旧保存状态 |
| 3 | `fix_broken_configs` | 损坏配置修复 | 用户级 | 否（需确认） | 修复损坏的偏好设置文件 |
| 4 | `network_optimization` | 网络缓存刷新 | 管理员 | 否 | 刷新 DNS 缓存 |
| 5 | `sqlite_vacuum` | 数据库优化 | 用户级 | 是 | 压缩 Mail、Safari 与 Messages 的 SQLite 数据库（运行时跳过） |
| 6 | `prevent_network_dsstore` | 阻止 Finder 写入 .DS_Store | 用户级 | 是 | 在网络与 USB 卷上不再生成 .DS_Store |
| 7 | `legacy_overrides_audit` | 旧覆盖项清理 | 用户级 | 是 | 移除旧工具留下的 App Nap / 磁盘映像校验覆盖项 |
| 8 | `network_stack_optimize` | 网络栈刷新 | 管理员 | 否 | 清空路由表和 ARP 缓存 |
| 9 | `disk_permissions_repair` | 权限修复 | 管理员 | 否 | 修复用户目录权限问题 |
| 10 | `spotlight_index_optimize` | Spotlight 优化 | 管理员 | 否 | 搜索变慢时重建索引（智能检测） |
| 11 | `spotlight_orphan_rules_cleanup` | Spotlight 孤立规则 | 用户级 | 是 | 移除已卸载 app 留下的搜索规则 |
| 12 | `periodic_maintenance` | 定期维护 | 管理员 | 否 | 过期时运行 macOS 每日/每周/每月维护脚本 |
| 13 | `shared_file_list_repair` | 共享文件列表修复 | 用户级 | 否（需确认） | 修复损坏的 Finder 收藏和最近使用文档 |
| 14 | `disk_verify` | 磁盘健康 | 只读检查 | 否（需确认，可勾选） | 校验文件系统完整性（只读，可能耗时） |
| 15 | `login_items_audit` | 登录项检查 | 只读检查 | 不勾选 | 检查失效的登录项 |
| 16 | `quarantine_cleanup` | 隔离数据库清理 | 用户级 | 否（需确认） | 清空 Gatekeeper 下载记录 |
| 17 | `launch_agents_cleanup` | 启动代理检查 | 只读检查 | 不勾选 | 报告程序已不存在的 LaunchAgents |
| 18 | `notification_cleanup` | 通知清理 | 用户级 | 否（需确认） | 清理旧的已送达通知，减小数据库体积 |
| 19 | `coreduet_cleanup` | 使用数据清理 | 用户级 | 否（需确认） | 清理旧的使用跟踪数据 |

默认勾选规则：**只默认勾选不删除数据、只清理可再生缓存/数据库空间或移除无效配置的用户级任务**（1、5、6、7、11）。删除类用户级任务（2、3、13、16、18、19）默认不勾、标「需确认」；管理员任务（4、8、9、10、12）默认不勾、标「需要管理员权限」；只读检查里 `login_items_audit`、`launch_agents_cleanup` 不可勾选，`disk_verify` 可勾选但默认不勾。

### 通用规则

- **只读检查**：只用只读命令；`sqlite3` 查询加 `-readonly`；不写文件、不改 defaults。
- **执行前复核**：`Run` 对每个选中项在真正执行前再跑一次该项的 `check`；状态不是 `ready` 就记为 `skipped`（原因用新的 `Note`）。删除类任务另外比对扫描时记录的 `Identity`（dev/inode/类型）和 `CheckPath`。
- **路径安全**：删除类任务的目标都来自固定目录 + 命名模式（见各任务），删除前逐个 `fsops.CheckPath(p, env.Home)`（绝对、规范、无控制字符、家目录内、非关键路径、上级目录无 symlink），不跟随 symlink（本身是 symlink 的跳过），并拒绝 `com.apple.*` 偏好文件（偏好修复任务自己的排除规则）。不复用 `clean` 的 `protectedName`（它保护 `com.apple.*`，而 `cache_refresh` 的 `com.apple.iconservices*` 正是要删的目标）。
- **超时**：所有外部命令用 `context.WithTimeout`（quick 2s / short 3s / medium 5s / pkg list 10s / pkg cleanup 20s / disk verify 30s）；单个任务检查有 15s 总预算（`hintScan`）。
- **命令绝对路径**：`/usr/bin/plutil`、`/usr/bin/defaults`、`/usr/bin/sqlite3`（用 `LookPath` 解析后使用绝对路径）、`/usr/bin/qlmanage`、`/usr/bin/mdutil`、`/usr/bin/mdfind`、`/usr/bin/pmset`、`/usr/bin/dscacheutil`、`/usr/sbin/scutil`、`/usr/sbin/diskutil`、`/usr/sbin/arp`、`/sbin/route`、`/bin/launchctl`、`/usr/bin/osascript`、`/usr/libexec/PlistBuddy`、`/usr/bin/getconf`、`/usr/bin/pgrep`。`plutil -lint` 必须走 `/usr/bin/plutil`（不能被 PATH 里的同名程序影响）。
- **大小**：目录用 `fsops.DiskUsage`，文件用 `os.Stat().Size()`；`Size` 是预计可释放，执行后 `Freed` 用执行前后实际大小差（或删除项大小）。

### 用户级任务（11 项）

**1. `cache_refresh`**
- 检查：固定目标 `~/Library/Caches/com.apple.QuickLook.thumbnailcache`、`~/Library/Caches/com.apple.iconservices.store`、`~/Library/Caches/com.apple.iconservices`。存在、通过 `CheckPath`、不是 symlink 的计入；`DiskUsage` 合计大小。都没有 → `unchanged`「没有需要刷新的缓存」；否则 `ready`，`Note`「重建 QuickLook 缩略图与图标缓存」。
- 执行：删除这些目录（`fsops.RemoveAllWritable`）；再跑 `/usr/bin/qlmanage -r cache` 与 `/usr/bin/qlmanage -r`（各 5s）。删除或 qlmanage 失败 → `failed`（`Note` 写明），否则 `applied`；`Freed` = 删除前合计。

**2. `saved_state_cleanup`**
- 检查：读 `~/Library/Saved Application State` 下的 `*.savedState` 目录（跳过 symlink、非目录），`ModTime` 早于 `now-30d` 的计入；`Size` = `DiskUsage` 合计；`Detail` = `~/Library/Saved Application State/<name>`（最多列 50 条，超出写「…等 N 项」）。没有 → `unchanged`；有 → `ready`，`Note`「N 个 30 天前的保存状态」。
- 执行：重新扫描；每项再确认仍超过 30 天、`CheckPath` 通过、`Identity` 与扫描时一致，再 `fsops.RemoveAllWritable` 删除；有任何失败 → `failed`，否则 `applied`；`Freed` = 合计大小。

**3. `fix_broken_configs`**
- 检查：`~/Library/Preferences`（只第一层）与 `~/Library/Preferences/ByHost`（递归），普通文件 `*.plist`，排除 `com.apple.*`、`.GlobalPreferences*`、`loginwindow.plist`、不可读文件、`CheckPath` 不通过项。用 `/usr/bin/plutil -lint` 每批 512 个文件批量 lint，失败的批次二分找出具体损坏文件；总预算 15s（`hintScan`），预算用完在 `Note` 写明「只检查了部分文件」。有损坏 → `ready`，`Detail` = 路径列表，`Size` = 文件大小合计；没有 → `unchanged`。
- 执行：对 `Detail` 的每个文件重新确认可读、仍不通过 `/usr/bin/plutil -lint`、`CheckPath` 通过、身份一致，再删除；有失败 → `failed`，否则 `applied`。

**4. `sqlite_vacuum`**（见管理员表前的用户级第 5 项）
- 检查：`LookPath("sqlite3")` 失败 → `unavailable`「没有找到 sqlite3」；`/usr/bin/pgrep -x Mail|Safari|Messages` 任一运行 → `skipped`「请先退出 Mail、Safari、Messages」；候选：glob `~/Library/Mail/V*/MailData/Envelope Index*`（跳过 `-wal`、`-shm`）、`~/Library/Messages/chat.db`、`~/Library/Safari/History.db`、`~/Library/Safari/TopSites.db`；文件头前 16 字节为 `SQLite format 3\x00`；`CheckPath` 通过；文件 >100MB 跳过（记 policy skipped）；`sqlite3 -readonly db "PRAGMA page_count; PRAGMA freelist_count; PRAGMA page_size;"`（5s），`freelist*100 < page_count*5` 视为已最优；否则计入候选，`Size += freelist*page_size`。查询失败计入 failed 数。无候选：有失败 → `failed`，否则 `unchanged`（`Note` 写明已最优 / 超过 100MB 跳过 / 没有数据库）；有候选 → `ready`，`Detail` = DB 路径，`Note`「N 个数据库可压缩」。
- 执行：再查 busy apps（运行 → `skipped`）和 `sqlite3`；对每个候选重新确认 freelist 条件；`PRAGMA integrity_check;` 必须返回 `ok`（10s）；`VACUUM;`（20s）；`Freed += 执行前后文件大小差`。有失败/超时 → `failed`（`Note` 写成功与失败数），否则 `applied`。

**5. `prevent_network_dsstore`**
- 检查：`/usr/bin/defaults read com.apple.desktopservices DSDontWriteNetworkStores` 与 `DSDontWriteUSBStores`，值为 `1` 视为已开；两个都已开 → `unchanged`「已开启」；否则 `ready`，`Detail` = 要设置的 key，`Note`「在网络与 USB 卷上禁止生成 .DS_Store」。
- 执行：对未开的 key 跑 `/usr/bin/defaults write com.apple.desktopservices <key> -bool true`；都成功 → `applied`，否则 `failed`。

**6. `legacy_overrides_audit`**
- 检查：`/usr/bin/defaults read -g NSAppSleepDisabled`；`/usr/bin/defaults read com.apple.frameworks.diskimages skip-verify`、`skip-verify-locked`、`skip-verify-remote`；truthy = `1` / `true` / `yes`（忽略大小写）。没有 → `unchanged`「没有发现旧覆盖项」；有 → `ready`，`Detail` = 说明列表（如「App Nap 全局关闭（NSAppSleepDisabled）」「跳过磁盘映像校验（skip-verify）」），`Note`「发现 N 个旧覆盖项」。
- 执行：重新读取，仍 truthy 的用 `/usr/bin/defaults delete <domain> <key>` 删除；全部成功 → `applied`，有失败 → `failed`。

**7. `spotlight_orphan_rules_cleanup`**
- 检查：plist `~/Library/Preferences/com.apple.Spotlight.plist`；`/usr/bin/plutil -extract EnabledPreferenceRules json -o - <plist>`（5s）。文件或 key 不存在 → `unchanged`；解析失败 → `failed`「无法读取 Spotlight 规则」。数组逐项：`System.*`、`com.apple.*`、不是反向域名（`^[A-Za-z0-9][-A-Za-z0-9]*(\.[A-Za-z0-9][-A-Za-z0-9]*)+$`）、首段不匹配 `^[a-z0-9]+$` 的保留；其余用 `bundleHasInstalledApp` 判断：先 `/usr/bin/mdfind "kMDItemCFBundleIdentifier == '<id>'c"`（同时查去掉 `.helper/.daemon/.agent/.xpc/.service` 后缀的父 id，大小写不敏感，2s 超时）；无结果再扫 `/Applications`、`~/Applications`、`/System/Applications` 的已装 app（复用 `apps.List` 或等价扫描，比对 BundleID、app 文件名、显示名、可执行文件名）。解析探测失败/不确定的保留（不删）；确认未安装的记为 orphan。无 orphan → `unchanged`；有 → `ready`，`Detail` = orphan id 列表，`Note`「N 个已卸载 app 的 Spotlight 规则」。把这次读到的 JSON 原文存进 `Check.snapshot`。
- 执行：重新读取，与 `snapshot` 不一致 → `failed`「规则已变化，请重新检查」；重新确认 orphan；`/usr/bin/defaults write com.apple.Spotlight EnabledPreferenceRules -array <保留项...>`（保留项为空则 `/usr/bin/defaults delete com.apple.Spotlight EnabledPreferenceRules`）；成功 → `applied`，失败 → `failed`。

**8. `shared_file_list_repair`**
- 检查：`~/Library/Application Support/com.apple.sharedfilelist` 下递归找 `*.sfl2` / `*.sfl3` / `*.sfl4` 普通文件，排除路径含 `ApplicationRecentDocuments` 的；不可读的跳过（不当作损坏）；`/usr/bin/plutil -lint` 判断，非 0 为损坏；扫描预算 5s，读目录权限错误且没有其他错误 → `unavailable`（提示完全磁盘访问/目录权限），其他扫描错误 → `failed`。无损坏 → `unchanged`；有 → `ready`，`Detail` = 路径，`Size` = 文件大小合计。
- 执行：对 `Detail` 每项重新确认可读、仍 lint 失败、`CheckPath` 通过、身份一致，再删除；有失败 → `failed`，否则 `applied`。

**9. `quarantine_cleanup`**
- 检查：`LookPath("sqlite3")` 失败 → `unavailable`；DB `~/Library/Preferences/com.apple.LaunchServices.QuarantineEventsV2` 不存在或 `CheckPath` 不通过 → `unchanged`；`sqlite3 -readonly db "SELECT COUNT(*) FROM LSQuarantineEvent;"`（5s）失败 → `failed`；0 行 → `unchanged`；>0 → `ready`，`Size` = DB 文件大小，`Note`「N 条 Gatekeeper 下载记录」。
- 执行：重新 count；`DELETE FROM LSQuarantineEvent; VACUUM;`（20s）；成功 → `applied`（`Freed` = 前后文件大小差），失败 → `failed`。

**10. `notification_cleanup`**
- 检查：`LookPath("sqlite3")` 失败 → `unavailable`「没有找到 sqlite3」；DB 路径优先 `~/Library/Group Containers/group.com.apple.usernoted/db2/db`，否则 `/usr/bin/getconf DARWIN_USER_DIR` 结果拼 `/com.apple.notificationcenter/db2/db`；都不存在 → `unavailable`「找不到通知中心数据库」；`os.Stat` 因权限失败 → `unavailable`「无法读取通知数据库（可能需要完全磁盘访问）」；大小 < 50MB（51200 KB）→ `unchanged`「通知数据库正常（X）」；否则 `ready`，`Size` = 文件大小，`Note`「通知数据库较大（X），将清理 30 天前的已送达通知」。
- 执行：再查大小与 `sqlite3`（找不到 → `failed`「没有找到 sqlite3」）；`DELETE FROM record WHERE delivered_date < strftime('%s','now','-30 days') - strftime('%s','2001-01-01'); VACUUM;`（20s）；成功后跑 `/bin/launchctl kill SIGTERM gui/<uid>/com.apple.notificationcenterui.agent`（5s，失败忽略）；成功 → `applied`（`Freed` = 前后大小差），SQL 失败 → `failed`「数据库忙或被锁」。

**11. `coreduet_cleanup`**
- 检查：`LookPath("sqlite3")` 失败 → `unavailable`「没有找到 sqlite3」；`~/Library/Application Support/Knowledge/knowledgeC.db` 不存在 → `unchanged`；`os.Stat` 因权限失败 → `unavailable`「无法读取使用记录数据库（可能需要完全磁盘访问）」；合计大小 = `knowledgeC.db`、`-wal`、`-shm` 的 `os.Stat` 大小和；< 100MB（102400 KB）→ `unchanged`「使用记录数据库正常（X）」；否则 `ready`，`Size` = 合计，`Note`「使用记录数据库较大（X），将清理 90 天前的记录」。
- 执行：再查大小与 `sqlite3`（找不到 → `failed`「没有找到 sqlite3」）；`DELETE FROM ZOBJECT WHERE ZCREATIONDATE < (strftime('%s','now','-90 days') - strftime('%s','2001-01-01')); VACUUM;`（20s）；成功 → `applied`（`Freed` = 前后大小差），失败 → `failed`。绝不直接删除 `-wal` / `-shm`。

### 管理员任务（5 项）

检查阶段只读探测；执行时合进一个管理员脚本，见「管理员批处理」。

**12. `network_optimization`（DNS 刷新）**
- 检查：VPN 探测 `vpnStatus`：`/usr/sbin/scutil --nc list`（3s；非 0 → 未知；有 `^\* \(Connected\)` 行 → 活跃）；`/sbin/route -n get default`（3s；非 0 且输出含 `not in table` → 无默认路由 = 无 VPN，其他非 0 → 未知；`interface:` 为 `utun\d+` → 活跃，否则无 VPN）。活跃 → `skipped`「检测到 VPN，已跳过」；未知 → `failed`「无法判断 VPN 状态」。读取服务 label：`/usr/bin/plutil -extract Label raw -o - /System/Library/LaunchDaemons/com.apple.mDNSResponder.plist`（3s），只接受 `com.apple.mDNSResponder` 或 `com.apple.mDNSResponder.reloaded`，否则 `failed`。通过 → `ready`，`Note`「刷新 DNS 缓存（需要管理员权限）」。`Check.snapshot` 记 label。
- 执行：再查 VPN 与 label；脚本片段：
  ```sh
  if /usr/bin/dscacheutil -flushcache >/dev/null 2>&1; then
    err=$(/bin/launchctl kill SIGHUP "system/<label>" 2>&1)
    if [ $? -eq 0 ]; then echo 'VOLE:network_optimization:OK'
    elif printf '%s' "$err" | grep -q 'Not privileged to signal service'; then
      if /usr/bin/sudo -u _mdnsresponder /usr/bin/killall -u _mdnsresponder -HUP mDNSResponder >/dev/null 2>&1; then
        echo 'VOLE:network_optimization:OK'
      else
        echo 'VOLE:network_optimization:SKIP:mdns_signal_refused'
      fi
    else echo 'VOLE:network_optimization:FAIL'; fi
  else echo 'VOLE:network_optimization:FAIL'; fi
  ```

**13. `network_stack_optimize`（网络栈刷新）**
- 检查：VPN 活跃 → `skipped`，未知 → `failed`。健康探测：`/sbin/route -n get default`（3s）退出码 0 = 正常、1 = 异常、>1/超时/启动失败 = 探测失败；`/usr/bin/dscacheutil -q host -a name example.com`（3s）同样。两项都正常 → `unchanged`「网络栈正常」；任一异常 → `ready`，`Note`「清空路由表和 ARP 缓存（需要管理员权限）」；探测失败/超时 → `failed`「网络健康检查失败」。
- 执行：再查 VPN；脚本：`/sbin/route -n flush` 与 `/usr/sbin/arp -a -d`，两个都成功 → `OK`，任一失败 → `FAIL`。

**14. `disk_permissions_repair`（权限修复）**
- 检查：`needsPermissionsRepair`：家目录属主（`os.Lstat` + `syscall.Stat_t.Uid`）≠ 当前 uid，或 `$HOME`、`$HOME/Library`、`$HOME/Library/Preferences` 存在但 `unix.Access(path, W_OK)` 失败。都不成立 → `unchanged`「家目录权限正常」；否则 `ready`，`Note`「检测到家目录权限异常（需要管理员权限）」。
- 执行：再检查；脚本：`/usr/sbin/diskutil resetUserPermissions / <uid>` → `OK` / `FAIL`。

**15. `spotlight_index_optimize`（Spotlight 索引重建）**
- 检查：`/usr/bin/mdutil -s /`（3s）；退出非 0 → `failed`；输出含 `Indexing and searching disabled` 或 `Indexing disabled`（忽略大小写）→ `skipped`「Spotlight 索引已关闭」；含 `Indexing enabled`：`/usr/bin/pmset -g batt`（3s）不含 `AC Power` → `skipped`「使用电池时不重建 Spotlight 索引」；否则两次 `/usr/bin/mdfind "kMDItemFSName == 'Applications'"`（各 5s 超时，间隔 1s，用 `Env.Sleep`）：超时或耗时 >3s 记 slow，非 0 退出且非超时记 probe failed。probe failed >0 → `failed`；slow ≥2 → `ready`，`Note`「Spotlight 搜索较慢，将重建索引（可能需要 1–2 小时）」；否则 `unchanged`「Spotlight 索引正常」；其他 mdutil 输出 → `unchanged`。
- 执行：重新检查（mdutil、电源、两次探测）；脚本：`/usr/bin/mdutil -E /` → `OK` / `FAIL`。

**16. `periodic_maintenance`（定期维护）**
- 检查：`LookPath("periodic")` 失败 → `unavailable`「当前 macOS 版本没有 periodic（macOS 26+ 已移除）」；`Env.DailyLogPath`（默认 `/var/log/daily.out`）不存在或 mtime 早于 `now-7d` → `ready`，`Note`「运行 daily/weekly/monthly 维护脚本（需要管理员权限）」；否则 `unchanged`「定期维护最近已运行（N 天前）」。
- 执行：再检查；脚本：`<periodic 绝对路径> daily weekly monthly` → `OK` / `FAIL`。

### 只读检查（3 项）

**17. `disk_verify`（磁盘健康，可勾选、默认不勾）**
- 检查：不跑命令；固定 `ready`，`Note`「只读校验文件系统，可能需要一些时间；默认不勾选」。
- 执行：`/usr/sbin/diskutil verifyVolume /`（30s 超时）；本机已实测非 root 可运行（见「已验证事实」），其他机器若因权限被拒 → `failed` 并在 `Note` 写原因；超时或退出非 0 → `failed`；输出含 `appears to be OK`（忽略大小写）→ `unchanged`「文件系统正常」；含 `error` / `corrupt` / `invalid` → `attention`「检测到磁盘问题，建议运行 sudo diskutil repairVolume /」；无法识别 → `failed`。

**18. `login_items_audit`（登录项检查，只展示）**
- 检查：`/usr/bin/osascript -e <AppleScript>`（5s）。AppleScript 同 Mole `_login_items_snapshot`（`lib/optimize/tasks.sh:1711`），读 System Events 的 `login items`，每行 `name<TAB>path`：
  ```applescript
  set oldDelimiters to AppleScript's text item delimiters
  set tabChar to ASCII character 9
  set linefeedChar to ASCII character 10
  set outputLines to {}
  tell application "System Events"
      repeat with loginItem in login items
          set itemName to ""
          set itemPath to ""
          try
              set itemName to name of loginItem as text
          end try
          try
              set itemPath to POSIX path of (path of loginItem as alias)
          on error
              try
                  set itemPath to path of loginItem as text
              end try
          end try
          set end of outputLines to itemName & tabChar & itemPath
      end repeat
  end tell
  set AppleScript's text item delimiters to linefeedChar
  set outputText to outputLines as text
  set AppleScript's text item delimiters to oldDelimiters
  return outputText
  ```
  超时 → `unavailable`；失败（包括 Automation 权限被拒）→ `failed`，`Note`「无法读取登录项（可能需要允许 Vole 控制 System Events）」；空 → `unchanged`「没有登录项」。逐项：路径非空且存在或是 symlink → 正常；否则按名字解析：`/usr/bin/mdfind "kMDItemFSName == '<name>.app'"`（名字变体：原名、去空格、去掉 `Client/Helper/Agent/Launcher/Service` 后缀，2s 超时）；再无结果则扫已装 app（`/Applications`、`~/Applications`，复用 `apps.List` 或等价扫描，比对 app 文件名去 `.app`、显示名、bundle 名、可执行文件名，忽略大小写和空格）；`sudo -n true` 成功时可再查 `sudo -n sfltool dumpbtm`（失败不弹框）。全部未命中且探测都完成 → broken；有探测不确定 → `failed`「登录项检查未完成」。有 broken → `attention`，`Detail` = 名字，`Note`「N 个登录项指向不存在的 app · 可在 系统设置 › 通用 › 登录项 中移除」；否则 `unchanged`「N 个登录项正常」。
- 执行：无（不勾选）。

**19. `launch_agents_cleanup`（启动代理检查，只展示）**
- 检查：`~/Library/LaunchAgents/*.plist`；`/usr/libexec/PlistBuddy -c "Print :Program"`，为空再 `Print :ProgramArguments:0`（各 2s）；超时计 timed_out；得到绝对路径且 `os.Lstat` 不存在，且路径在 `/Volumes/<disk>` 时 `<disk>` 仍挂载（`/Volumes/<disk>` 存在）→ broken；label 用 `Print :Label`，空则文件名去 `.plist`。broken >0 → `attention`，`Detail` = 「<label>: 程序不存在 <path>」，`Note`「N 个 LaunchAgent 指向不存在的程序（未删除）」；timed_out >0 → `failed`；否则 `unchanged`「LaunchAgents 全部正常」。
- 执行：无（不勾选）。

### 管理员批处理

- 只把**选中且复核后仍为 `ready`** 的管理员任务合进一个脚本；没有选中就没有密码框。
- 脚本以 `#!/bin/sh` 开头，每个任务的片段恰好打印一行标记：`VOLE:<id>:OK`、`VOLE:<id>:SKIP:<code>`、`VOLE:<id>:FAIL`；脚本始终 `exit 0`（避免 osascript 把单项失败当成整体错误）。所有外部命令用绝对路径（`do shell script` 的 PATH 很短）。
- `<code>` 是稳定英文 token（目前只有 `mdns_signal_refused`），由 Go 映射到 `i18n.T` 字面量，**不要把界面文字写进脚本**；未知 code 退回通用的「已跳过」。
- `RunAdmin(ctx, script)` 返回 stdout 和 error。先解析 stdout 里的标记；没有标记的任务记为 `failed`「没有收到结果」。`RunAdmin` 返回 error（用户取消密码框 / 授权失败）时，本批管理员任务全部记 `skipped`「未获得管理员权限（已取消）」。
- 插进脚本的值只能是闭集或数字：mDNSResponder label（两个常量之一）、uid（数字）、periodic 绝对路径（`LookPath` 结果）；原因只用上面的 code。脚本内容不拼接任何用户输入。
- 执行顺序：先按 catalog 顺序跑选中的非管理员可执行任务（`GroupUser` 的项 + 可勾选的 `disk_verify`，`disk_verify` 就在它 catalog 位置 14 上），再跑管理员批处理（按 catalog 顺序写结果）；`progress(done, total, outcome)` 每产生一个 outcome 回调一次。UI 的 `plan` 也按这个顺序排列（非管理员在前、管理员在后，各自保持 catalog 顺序），进度页的「当前项」才对得上。

### 执行流程与日志

- `Check(ctx, env, progress)`：19 项并发检查（同 clean 的 `scanCategory` 做法，每项独立 goroutine，进度回调 `(taskID, done)` 可并发调用），结果放回 catalog 顺序；`ctx` 取消时返回 `ctx.Err()`。
- `Run(ctx, env, checks, opts)`：
  - 只处理传入的、可勾选且 `StatusReady` 的项；其余直接忽略。
  - 每个非管理员任务（含 `disk_verify`）执行前重跑 `check`；不是 `ready` → `skipped`（原因用新 `Note`）。
  - `ctx` 取消：当前这一项做完就停，剩余（含未跑的管理员任务）标 `canceled`「用户取消」，`Report.Canceled = true`。
  - 日志用 `fsops.NewOpLog(env.LogDir, env.Now())`：动作 `optimize`；开始行 `开始`、`N 项`；每项一行（状态 token、大小 KB、任务 ID、`Note`）；结束行 `结束`、释放 KB。`Report.LogErr` 带上日志写失败。
  - 单项失败不影响后续项。

### 界面（`internal/features/optimize`）

阶段与 clean 一致：`home → checking → results → running → done`。`FullPage()` 在 `results / running / done` 返回 true（隐藏顶部 tab 条，自己铺 `kit.PageTop` 拖动区和右上角关闭按钮，同 clean）。

- **首屏**：插画（复用 `kit.ArtCleanHome` 或新插画，先用现有）+ 标语 + 白色大按钮「检查」+ 小字「检查只读，不会修改系统；确认后才会执行所选项目」。
- **检查中**：`kit.RunningVole` + 「正在检查」+ 当前检查项标题（`正在检查：…`）+ 「取消」。
- **结果页**（整页）：
  - 页头：「准备开始优化」+ 副标题（如「已选 N 项 · 预计释放 X」）+ 右上角 ✕ 回首屏。
  - 三张分组卡片：「用户级」「需要管理员权限」「只读检查」，每组标题下一行说明（「不需要管理员权限，只处理缓存、数据库和配置」/「执行时会弹一次管理员密码框」/「只读检查，不会修改系统」）。
  - 每行：勾选框（不可勾选的置灰/不显示）+ 标题 + 状态/标签 + 说明（`Note`）+ 大小（`Size > 0` 时）+ 有 `Detail` 时点击展开明细（等宽小字，路径/名称列表）。
  - 标签：管理员任务 → 橙色「需要管理员权限」；默认不勾的用户级任务 → 橙色「需确认」；`unchanged` → 灰「无需处理」；`skipped` → 灰「跳过」；`unavailable` → 灰「不可用」；`attention` → 橙色「需要注意」；`failed` → 红「失败」。非 `ready` 的项显示对应标签和 `Note`，不能勾选。
  - 底部固定栏：「已选 N 项」+ 全选 / 清空 / 推荐 + 右侧白色胶囊按钮「开始优化」（0 项禁用）。
  - 默认勾选：`Task.Default` 且 `ready` 且可勾选；「推荐」恢复这套；「全选」只选可勾选且 `ready` 的项。
- **确认框**（叠在结果页上，同 clean 的 `confirmDialog`）：标题「优化 N 项？」；列出将执行 N 项（其中管理员 M 项）；有管理员任务时提示「包含需要管理员权限的任务：会弹一次管理员密码框。」；选中删除类任务时提示「旧保存状态、损坏配置、共享文件列表、下载记录、旧通知和使用数据会直接删除，不进废纸篓，删除后无法恢复。」；选中 Spotlight 重建时提示「Spotlight 索引重建可能需要 1–2 小时。」；选中网络类时提示「刷新 DNS 或网络栈时网络可能短暂中断。」；选中磁盘校验时提示「磁盘校验只读，最多等待 30 秒；卷有问题时可能更久。」；按钮「取消」/「开始优化」。
- **执行中**：`kit.RunningVole` + 「优化中」+ 进度条（已处理/总数）+ 「第 %d / %d 项 · 已释放 %s」+ 当前项标题 + 「取消」（当前项做完就停）。
- **完成页**：标题「优化完成」+ 释放大小（`Freed > 0` 时）+ 统计行（「执行 N 项 · 无需处理 M 项 · 跳过 K 项…」）+ 有非成功项时列出状态与原因（滚动卡片，同 clean `doneView`）+ 「查看日志」（打开 `LogDir`）+ 「完成」（回首屏并清空状态）。

### i18n 与 README

- 所有新文案走 `i18n.T` 字面量；`en.go`、`ko.go` 补齐译文（`go test ./internal/i18n` 会强制检查覆盖与占位符）。
- README 中英文功能列表加一条「优化」：19 项系统维护任务（含 5 项需要管理员权限），检查只读、逐项勾选确认后执行。

### 安全

- 检查阶段只读；不修改系统，不删除文件（`sqlite3 -readonly`）。
- 只有用户勾选并在确认框确认后的项才会执行；执行前逐项复核，状态变了就跳过。
- 删除类任务：固定目标目录 + `CheckPath` + 身份比对 + 不跟随 symlink；不碰 `com.apple.*` 偏好文件（偏好修复任务自己的排除）。
- 管理员脚本只含闭集/数字参数和固定命令，全部绝对路径；一次授权一个脚本；用户取消授权时管理员任务全部跳过，用户级任务照常执行。
- 每次执行写 `~/Library/Logs/Vole/operations.log`，不收集、不上传数据。

### 测试

- `internal/core/optimize`：假 `Env`（临时家目录、假 `Run` 记录命令并返回预设 stdout/退出码、假 `RunAdmin` 记录脚本并返回标记、假 `Now`/`Sleep`/`LookPath`）。
  - 每个任务：ready / unchanged / skipped / unavailable / failed 的检查条件；执行成功与失败；守卫（VPN 活跃、app 运行中、电池、大小阈值、freelist 阈值、unreadable 文件保留、symlink 路径拒绝、身份变化跳过、规则快照变化拒绝写）。
  - 管理员脚本：生成内容只含允许的命令与标记；标记解析（OK/SKIP/FAIL、缺标记 → failed、osascript 取消 → 全部 skipped）。
  - 日志写入与取消语义。
- `internal/features/optimize`：假 Backend 测首屏 → 检查 → 结果页默认勾选（管理员/删除类不勾）→ 确认框（管理员提示）→ 执行中 → 完成页；取消扫描；检查失败；「推荐/全选/清空」；`Detail` 展开；`FullPage` 阶段。
- `go test ./...` 全过；`internal/i18n` 测试覆盖新译文。

### 与 Mole 的差异（有意）

- 逐项检查与勾选，不自动全跑；默认不勾删除类和管理员任务。
- 管理员任务只在选中时弹一次密码框，不预先要求 sudo。
- 不做前置诊断和交互式推出 dmg。
- `disk_verify` 不靠环境变量开关，而是默认不勾的可选项。
- 不做白名单（Vole 目前没有用户白名单）。
- 失败/跳过原因在完成页按项列出，而不是 Mole 的命令行摘要。

## 留给实现者

- 新插画可选（先用 `kit.ArtCleanHome`）；文案措辞可按现有风格微调，但要中英韩齐全。
- 检查项并发度与每项超时细节可按实现调整，但要保持「检查只读、单任务失败不影响其他项」。
- `fix_broken_configs` 的批量 lint 二分、`login_items_audit` 的名字匹配变体可按 Mole 逻辑简化，但必须保留「不可读/不确定不删、不发布结论」的边界。
- 若实现时发现某个系统命令的输出格式在 macOS 27 上有变化（如 `mdutil -s /`、`pmset -g batt`），以本机实测为准并补测试。
