# Mole 清理与卸载规则跟进 V1.77.0 设计

日期：2026-12-15
状态：待确认

## 意图

Vole 的 `analyze`、`status` 二进制已经升到 Mole V1.77.0（commit `93c4541`）。`internal/core/clean`（清理）和 `internal/core/apps`（卸载）是手工从 Mole 的 shell 脚本移植的 Go 代码，仍然对应旧 commit `6d1af75`。这次把这两部分跟进到 `93c4541`，范围是方案 C：安全保护、现有规则的变化、12 条新清理规则，以及上游改掉的默认行为全部跟进（卸载默认勾选的变化只用于图形界面，见第 5 节）。

上游在两个 commit 之间只有 1 个提交（V1.77.0 发布提交）。三部分的变化量：

| 部分 | 上游行数变化 | 要改 | 新增 | 不影响行为 |
|---|---|---|---|---|
| 清理规则（`user.sh`、`app_caches.sh`、`dev.sh`） | 约 3200 | 10 项 | 13 条规则 | 76 个函数 |
| 卸载逻辑（`bin/uninstall.sh`、`lib/uninstall/*`、`lib/core/app_protection*.sh`） | 约 1950 | 7 项，另有数据表 1 处 | 6 项 | 38 个函数 |
| 安全保护（`file_ops.sh`、`base.sh`、`cmd/analyze/delete.go`） | 与上两行有重叠 | 约 10 项 | 若干 | 大部分 |

## 目标

- 上游新增的保护（名单、运行中判断、socket 检查）Vole 都有，不会误删。
- Vole 的清理范围和默认勾选与上游 V1.77.0 的用户级部分一致。
- Go 代码里的上游行号引用和 commit 标注指向 `93c4541`。

## 非目标

- 需要 sudo 或系统级路径的规则（`clean_chrome_old_versions` 等 10 个函数）。
- `lib/clean/` 下 Vole 没有移植过的文件（`apps.sh`、`project.sh`、`caches.sh` 等）。
- Mole 的用户白名单文件、清理历史、Touch ID 确认等交互功能。
- Vole 自身版本号。
- 家目录之外的清理目标，包括 `$TMPDIR` 下的 Instruments trace。清理的路径校验仍然要求路径在 home 目录下。
- 卸载命令行的默认勾选变化（见第 5 节）。

## 不能破坏的东西

Vole 自己写的 15 项保护，上游没有或比上游宽松，这次全部保留：

1. 任何一级上级目录是符号链接就拒绝（`fsops/path.go` 的 `CheckPath`）。
2. 路径必须在家目录下、已规范化、不含控制字符。
3. 不像 bundle id 的名字，按进程名和 app 显示名查主人（`running.go` 的 `Owner`）。
4. 「判断不了」三态（`Ownership.Uncertain`、`Item.Uncertain`）：列出来、默认不勾。
5. 系统进程占用单独提示。
6. 读不到进程列表时一律不删。
7. 规则匹配到的项本身是符号链接就不碰。
8. 删前复核（`remove.go` 的 `runOne`）。
9. `.ShipIt` 例外（作者已拍板）。
10. `~/Library/Logs/Vole` 加入保护名单。
11. 废纸篓移动前先过路径校验。
12. 只给属主是自己的只读目录加写权限。
13. `CurrentUID` 可替换（测试桩）。
14. 操作日志的 5MB 轮转和 `~/Library/Logs/Vole/` 位置。
15. 没有 `/usr/bin/trash` 时走 Finder。

## 已核对的事实（2026-12-15，本机）

- `~/Library/Caches/cua-driver` 在本机存在。Vole 的「App 缓存」规则（`caches.apps`）会把它当普通缓存列出并默认勾选；上游已把它列入保护名单。
- `caches.appsupport` 只清 `Application Support/*` 下写死的 9 个缓存目录名（`electronLeaves`），不会碰 `Service Worker/ScriptCache`、`Local Extension Settings` 等扩展存储。上游新增的扩展存储保护对现有规则没有实际影响，作为兜底照加。
- 上游新增的 Instruments 临时 trace 清理（`$TMPDIR` 下的 `instruments*.ktrace`）不在家目录下，会被 Vole 的路径校验过滤掉。这次不做，归入非目标。
- 卸载有两个入口，默认勾选的处理不同：图形界面按每项的 `Default` 字段勾选；命令行 `vole-cli apps` 不看这个字段，写死了「只勾缓存和日志」，带 `--data` 才删个人数据。
- 通讯工具类别的规则现在全部默认不勾（`commsRules`）。
- Vole 没有规则扫 `$TMPDIR`、`/tmp`，上游在 `cmd/analyze/delete.go` 新增的会话 socket 目录保护不需要移植。

## 做法比较

**做法一：逐函数对齐。** 把上游 125 个 `clean_*` 函数逐个对照移植。结果最完整，但其中 76 个函数没有行为变化，Vole 也没有移植 `apps.sh`、`project.sh` 等文件，大部分工作量花在不会产生改动的地方。

**做法二：按变化清单移植（采用）。** 以调研得到的清单为索引，只移植有语义变化的项和新增项，其余只更新行号。每一项动手前先读上游新版函数体，以函数体为准，不以调研摘要为准。

**做法三：只同步保护逻辑。** 不新增规则，Vole 与上游的差距会继续累积。用户已选择全量对齐，不采用。

## 设计

### 1. 安全保护

改动集中在 `internal/core/clean/protect.go`、`running.go`、`scan.go`，以及 `internal/core/fsops/` 的 `oplog.go`、`path.go`。

**保护名单（`protectedPath`）**

- 比较前把路径转成小写，名单写成小写字面量，替换现在逐个枚举大小写变体的写法。白名单匹配（`whitelisted`）同时改成小写比较，两边必须一起改。
- `~/Library/Caches/` 下新增保护：`ms-playwright*`（替换现在精确匹配的 `ms-playwright`）、`camoufox*`、`cypress`、`puppeteer`、`coursier`、`cua-driver`、`org.zellij-contributors.zellij`、`docker-secrets-engine`。
- 新增凭据目录：任意位置的 `.ssh`、`.gnupg`、`.aws`。
- 新增 AI 工具数据目录：`~/.claude` 根目录及其 `projects`、`file-history`、`plans`、`tasks` 等子项，`~/.codex/archived_sessions` 等子项，`~/.grok/sessions`，`~/.gemini/antigravity`，`~/.gemini/tmp`。完整子项名单以上游 `should_protect_path` 新版为准。
- 新增 Chromium 扩展存储目录名：`Local Extension Settings`、`Sync Extension Settings`、`Managed Extension Settings`、`Extension State`、`Extension Rules`、`Extension Scripts`、`Service Worker/ScriptCache`、`Service Worker/Database`。
- 新增一条放行：`ms-playwright-mcp` 整个目录受保护，只放行 `~/Library/Caches/ms-playwright-mcp/mcp-*/Default/` 下的 `Cache`、`Code Cache`、`GPUCache`、`DawnGraphiteCache`、`DawnWebGPUCache` 及其子项，供第 3 节的 `ai.playwrightmcp` 使用。判断顺序：先看是否在放行范围内，在就不算受保护；其余在 `ms-playwright-mcp` 下的路径都算受保护。
- 上面只列了有实际影响的项。实施时逐条对照上游 `should_protect_path` 新版；Vole 已经用别的方式挡住的（如 `com.apple.*` 由 `caches.apps` 排除、Codex 目录由 `protectedName` 保护）不重复添加，在代码注释里写明。
- 展示方式：由保护名单挡住的目录在「App 缓存」里置灰显示、不可勾选、写明「受保护」，与 Vole 现在对保护名单的处理一致。

**白名单**

- 默认白名单：`ms-playwright*` 改成 `ms-playwright`，新增 `camoufox*`、`Cypress*`、`tlrc`。
- 安全白名单：新增 `~/Library/Caches/pdm/packages*`、`~/Library/Caches/pdm/plugins*`、`~/Library/Caches/Buzz`。

**运行中判断：Application Support 目录是否在用（上游 `app_support_dir_in_use`、`_user_cache_root_held_by_singleton`）**

新增函数 `dirInUse(dir string) (inUse bool, known bool)`，判断一个 Application Support 目录是否正被某个 app 使用：

- `<dir>/SingletonLock` 是指向 `<主机名>-<pid>` 的符号链接，pid 还活着（`kill -0` 或 `ps -p` 查到）就算在用。锁存在但读不出指向、或 pid 不是数字，也算在用。
- 没有 `SingletonLock` 时，如果目录里有 `Code Cache` 或 `GPUCache`，按 `--user-data-dir=<目录>` 在进程命令行里找（后面紧跟空格或结尾）。找到算在用；明确没找到算没用；进程命令行读不到时 `known` 为 false。

两处调用它：

- `caches.appsupport`（`measure` 里，`BundleGuard` 判断之后）：对匹配项的 app 目录（往上 `Owner` 层）调用。在用就算在运行；`known` 为 false 时标「需确认」，默认不勾。
- `caches.apps`（`Owner` 里，现有判断都返回「没在运行」之后）：只在缓存目录名不带点时做。对缓存目录自己、它的子目录、子目录的子目录（共三层），看 `~/Library/Application Support/` 下的镜像位置是否存在，存在就调用 `dirInUse`。任一层算在用就返回在运行；`known` 为 false 时返回「判断不了」。

家目录通过 `ProcSnapshot` 的新字段 `Home` 提供，`Owner` 的签名不变。进程命令行是否读得到通过新字段 `ProcsErr error` 记录（`ps -axww -o pid=,args=` 的失败，现在被静默忽略）。`ProcsErr` 只影响这两处依赖命令行的判断，不影响其他规则。

**socket 检查（`scan.go` 的 `candidates`）**

新增函数 `holdsSocket(path string) bool`：候选路径本身是 socket，或是目录且往下两层内有 socket文件（用 Lstat 判断类型，不跟随链接），返回 true。为 true 的候选跳过，不列出来。扫描和删前复核共用 `candidates`，两边自动一致。实现时一次读取目录项，不为每个条目单独 `Lstat`。

**属主检查（`scan.go` 的 `candidates`）**

按上游 `_mole_user_sink_refuses_on_ownership`：候选路径存在、不是符号链接、属主不是当前用户，并且（上级目录不存在、不可写或带 sticky 位，或者候选是目录且自身不可写）时跳过。现在的行为是预览里列出、删除时失败。

**socket 检查（`scan.go` 的 `candidates`）**

候选目录本身或往下两层内有 socket 文件（用 Lstat 判断类型，不跟随链接）就跳过，不列为候选项。扫描和删前复核共用 `candidates`，两边自动一致。

**属主检查（`scan.go` 的 `candidates`）**

候选项不是符号链接、属主不是当前用户时跳过。现在的行为是预览里列出、删除时失败。这比上游严（上游只在项本身不可写时才拒绝），是有意的。

**其余小改动**

- `fsops/path.go` 的 `CriticalPath` 比较前转小写。
- `fsops/oplog.go` 的 `appendRotating` 打开日志时加 `O_NOFOLLOW`，并把已有文件的 group、other 权限位去掉。
- `appendRotating` 轮转前的改名也先确认日志文件不是符号链接。
- `cacheRules` 的排除名单加 `Chromium`、`com.ardia.browser`、`typescript`、`TypeScript`、`mbx`。候选目录与被环境变量重定位的 `CARGO_HOME`、`RUSTUP_HOME` 重叠时跳过。

### 2. 现有清理规则的变化

改动在 `internal/core/clean/rules.go`。

| 规则 | 变化 |
|---|---|
| `caches.apps` | 排除名单新增 `Chromium`、`com.ardia.browser`、`typescript`、`TypeScript`、`mbx` |
| `browser.*` | 新增 `browser.chromium`（`~/Library/Caches/Chromium/*`，`Chromium` 在运行时跳过）和 Ardia 浏览器缓存（带运行中保护） |
| `dev.frontend` | 把 `~/.cache/typescript` 拆出去，另加 `~/Library/Caches/typescript` |
| 新规则 `dev.typescript` | 上面两个 TypeScript 缓存路径；`Code`、`Code - Insiders`、`Cursor`、`Windsurf`、`VSCodium`、`Zed`、`Zed Preview`、`Trae`、`tsserver`、`typescript-language-server`、`vtsls` 任一在运行就跳过 |
| `dev.pip` | 新增 `~/Library/Caches/pdm` 下的 `hashes`、`http`、`wheels`、`metadata` |
| 新规则 `dev.rustup` | `$RUSTUP_HOME/downloads`；`rustup`、`rustup-init`、`cargo`、`rustc`、`rustdoc`、`rustfmt`、`cargo-clippy`、`clippy-driver` 任一在运行就跳过 |
| `dev.cargo` | 运行中保护补上 `rustdoc`、`clippy-driver`、`cargo-nextest` |
| `ai.codex` | 路径改成枚举 `~/Library/Caches/Codex/Default/Partitions/*` 下的全部分区 |
| `browser.firefox` | 守卫进程名从小写改回 `Firefox`。小写是当初移植时的错误，上游新旧两版都是 `Firefox` |
| `dev.bun` | 查询缓存目录和清理两条命令都在一个新建的临时目录里执行，目录里放一个空的 `package.json`，适配 Bun 1.4 |

`dev.bun` 的改动需要给 `Tool` 加一个 `NeedsPackageJSON bool` 字段，`toolCandidate` 和 `runTool` 执行命令时都按它设置工作目录。

### 3. 新增的 12 条清理规则

| 新规则 ID | 路径 | 运行中保护 | 类别 |
|---|---|---|---|
| `caches.notion` | `~/Library/Application Support/Notion/Partitions/*/{Cache,Code Cache}` | Notion | App 缓存 |
| `caches.figma` | `~/Library/Caches/com.figma.Desktop/*`、`~/Library/Caches/com.figma.agent/*`、`~/Library/Application Support/Figma/DesktopProfile/*` 下的 5 个缓存目录 | Figma | App 缓存 |
| `caches.obsidian` | `~/Library/Application Support/obsidian/{Cache,Code Cache}`、`Service Worker/CacheStorage/*/*` | Obsidian | App 缓存 |
| `comms.updates` | `~/Library/Application Support/{LarkShell,LarkInternational}/update/update_downloading` 下 3 天以上的 `zip`、`dmg`、`pkg`；`Citro Labs/EgoUpdater/crx_cache`、`Tabbit/TabbitUpdater/crx_cache` 下 3 天以上的文件 | 无 | 通讯工具 |
| `dev.micromamba` | 用 `micromamba clean --yes --index-cache --tarballs` 清理 | `micromamba`、`mamba` | 开发者缓存 |
| `ai.cursor.agent` | Cursor Agent 和 Claude Code 的旧版本目录（`cursor-agent/versions`、`~/.local/share/claude/versions`）：保留当前在用的版本（符号链接指向的那个），只列出其余版本 | 无 | AI 工具 |
| `dev.dart` | `~/.dartServer/.analysis-driver/*` | `dart` 分析进程 | 开发者缓存 |
| `dev.nuget` | `~/.local/share/NuGet` 下 4 个缓存目录 | `dotnet`、`msbuild`、`mono` | 开发者缓存 |
| `dev.arduino` | `~/Library/Arduino15/staging/{packages,libraries}` | Arduino | 开发者缓存 |
| `dev.postman` | `~/Library/Application Support/Postman/Partitions/*/{Cache,Code Cache}` | Postman | 开发者缓存 |
| `ai.playwrightmcp` | `~/Library/Caches/ms-playwright-mcp/mcp-*/Default/` 下 5 个缓存目录 | 按 profile 判断 | AI 工具 |
| `comms.baidu` | 百度网盘容器里的 `Code Cache/{js,wasm}` | 百度网盘 | 通讯工具 |

每条新规则的处理方式：

- 默认勾选沿用所在类别的现有约定。通讯工具类别全部默认不勾，`comms.updates`、`comms.baidu` 也默认不勾。开发者缓存里需要重新下载的默认不勾：`dev.rustup`、`dev.arduino`、`dev.nuget`。`dev.micromamba` 清的是可再生的索引和包文件缓存，和 `dev.pip`、`dev.npm` 一样默认勾选。其余新规则默认勾选。
- 每条规则的进程保护表从上游对应的 `*_process_state` 函数抄到 `Guard` 或 `GuardArgs`。
- 每条规则在 `internal/i18n/en.go`、`ko.go` 里补英文和韩文文案。
- `caches.apps` 的排除名单加上由新规则接手的目录：`com.figma.Desktop`、`com.figma.agent`、`ms-playwright-mcp`，避免重复列出。受保护的目录不加进排除名单，让它们置灰显示。

### 4. 卸载：现有逻辑的修正

改动在 `internal/core/apps/files.go`、`inventory.go`、`protect.go`。

| 项 | 变化 |
|---|---|
| 独立命令行工具 | `independentCLI` 的名单加 `kiro` |
| 同家族判断 | `familyInstalled` 改用带数字后缀的正则，`Alfred 4` 和 `Alfred 5` 算同一家族 |
| 名字推导 | `names()` 保留原来的渠道后缀正则。新增一条：文件名以空格加数字结尾、`Info.plist` 的 `CFBundleName` 等于去掉数字后的名字、且该名字不是常见词时，才用短名 |
| 内嵌 bundle | `embedded()` 的匹配范围加 `Contents/Preferences/*.app` |
| 应用符号链接 | `discover()` 不再列出指向 `/Applications`、`~/Applications` 下直接放着的 app 的符号链接 |
| Buzz | `~/Library/Caches/Buzz` 归个人数据 |
| Bitdefender | `officialUninstaller` 的 bundle id 加 `com.bitdefender.vpn` |

现在 `channelSuffix` 一个正则同时负责去后缀和判断同家族，这次拆成两个。

### 5. 卸载：新增逻辑

| 项 | 变化 |
|---|---|
| 默认勾选 | 见下文 |
| 保护目录 | `protectedForUninstall` 加 `.ssh`、`.gnupg`、`.aws`，以及 `/var/folders/*/C/` 下 `com.native-instruments*`、`com.avid.mediacomposer*`、`com.paceap.eden.iloklicensemanager*` 的授权缓存 |
| Antigravity | `products.go` 加 `~/.antigravity`，只对 `com.google.antigravity` 生效 |
| 容器含系统保护项 | 容器或 Group Container 里有 SIP 保护的项（restricted 标志、`com.apple.rootless` 属性、stat 被拒）时，这一项不随卸载移走，标成新种类 `KindLocked`（见下文） |
| Finder 别名 | `/Applications`、`~/Applications` 下指向被卸载 app 内部的 Finder 别名文件，随 app 一起移走。只认 1 到 65536 字节、属主是当前用户、以 `.app` 结尾的别名文件 |
| 系统扩展残留提示 | 不做。Vole 没有这个提示，它是只读展示 |

**默认勾选的变化（只用于图形界面）。** 图形界面按每项的 `Default` 字段勾选，改成上游的规则：

- 默认勾选（上游 `_uninstall_own_identifier_data`）：路径名等于 app 的 bundle id，或以 `<bundle id.` 开头的内嵌 id。范围是 `~/Library/Preferences` 下的 `.plist`、`Saved Application State` 下的 `.savedState`、`HTTPStorages`、`Cookies` 下的 `.binarycookies`、`Application Support`、`WebKit`、`Containers`、`Application Scripts`，以及 `/var/folders/*/{C,T}` 下的对应项。
- 即使按 bundle id 命名也不默认勾选（上游 `_uninstall_data_preselect_holdback`）：
  - `~/Library/Group Containers` 下的全部路径。
  - `~/Library/Containers/com.utmapp.utm`、`~/Library/Containers/com.isaacmarovitz.whisky`，以及 `~/.cache/lm-studio`。
  - 按 bundle id 匹配的浏览器在 Application Support、Containers、WebKit、HTTPStorages、Cookies 五处的根目录：Helium、Arc、DuckDuckGo、Ardia、SigmaOS、Safari Technology Preview、Kagi。
  - `~/Library/Application Support` 下按名字匹配的目录：Google/Chrome、BraveSoftware、Microsoft Edge、Opera、Chromium、Vivaldi、Arc、Dia、Firefox、Zen、Orion、CrossOver、VirtualBuddy，以及各游戏模拟器（OpenEmu、Dolphin、PCSX2、RetroArch、PrismLauncher、Minecraft、Citra、Cemu、Ryujinx、PPSSPP、RPCS3、MultiMC、ATLauncher）。
- 默认不勾：按名字匹配到的目录，以及所有个人数据。
- 保护名单里的路径照旧不列或置灰。
- 命令行 `vole-cli apps` 不变：仍然只移走 app 本体和缓存、日志，`--data` 才连个人数据。两个入口的默认行为因此不一致，这是有意的，命令行老用户的行为不变。

**新种类 `KindLocked`。** 表示「里面有系统保护的项，不能移走」。需要新增常量、`String()` 的文案、图形界面的显示，以及英文和韩文翻译。

Finder 别名的判断需要读别名文件里的 bookmark。实现时用 Go 读，如果读不出来，退回调用 `osascript`。

### 6. 注释里的 commit 和行号

- 19 个文件头的 commit 从 `6d1af75` 改成 `93c4541`。
- 约 150 处行号引用按上游新版位置更新，用 `grep -n '^函数名()'` 取新行号。
- 被引用的函数在新版改名时，写明对应关系（如 `clean_dev_frontend` 里的 TypeScript 部分改为 `clean_dev_typescript`）。
- `THIRD_PARTY_NOTICES.md` 里「移植的源码」一节的 commit 改成 `93c4541`，文件对应表按本次改动更新。

## 验证

- 每一项改动先写一个失败的测试，再改代码。测试用临时目录构造场景（假的 `SingletonLock`、假的 socket、假的属主），不在真实家目录上操作。
- `go test ./...` 全部通过。
- 在本机只读扫描一次，确认 `~/Library/Caches/cua-driver` 被列为受保护而不是可清理。
- 用临时目录搭一个假的 app 和它的关联文件，跑一遍卸载，核对默认勾选与第 5 节一致。
- `scripts/package.sh` 打包通过。

## 实施顺序

分 6 步提交，每一步都能单独测试和回退：

1. 安全保护（第 1 节）。
2. 现有规则的变化，含 Bun 修复（第 2 节）。
3. 12 条新规则和文案（第 3 节）。
4. 卸载的修正（第 4 节）。
5. 卸载的新增逻辑和默认勾选变化（第 5 节）。
6. 行号、commit 标注和 `THIRD_PARTY_NOTICES.md`（第 6 节）。

## 留给实施时决定

- 单元测试的具体写法和测试数据的目录结构。
- `ai.playwrightmcp` 按 profile 判断占用时，「判断不了」的提示文案。
- i18n 的英文和韩文译文用词。
