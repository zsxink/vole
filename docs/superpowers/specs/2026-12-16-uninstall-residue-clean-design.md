# 清理：新增「卸载残留」类目设计

日期：2026-12-16
状态：待确认

## 意图

清理页现在有 9 个类目，只能处理仍在使用中的 app 的缓存和日志；已经卸载的 app 留下的 `~/Library/Caches/<bundle id>`、Preferences、Containers、Application Support 等数据没有任何入口能看到和清理。

新增第 10 个类目「卸载残留」：扫描用户目录里名字像 bundle id、但对应 app 不在已安装列表中的数据，列出来由用户确认后移到废纸篓。

用户已选定口径：**按 bundle id 形状推测**（方案 2），不依赖 Vole 自己的卸载记录，因此用 Finder、厂商卸载器删掉的 app 留下的数据也能扫到。代价是可能有误判，用「默认不勾、移到废纸篓」兜底。

## 目标

- 清理页出现新的「卸载残留」类目，复用现有扫描 / 勾选 / 确认 / 移到废纸篓流程。
- 只列用户目录下、名字是 bundle id 形状、且不属于任何已安装 / 正在运行的 app 的数据。
- 所有项默认不勾（界面显示「需确认」），清理方式一律是移到废纸篓。
- 删前复核与扫描用同一套判断：如果扫描后重装了对应 app，这一项不再符合规则，跳过。

## 非目标

- 不按 app 名（非 bundle id）猜测残留，如 `Application Support/Foo Studio`。
- 不扫描 `/Library`、`/Applications` 等家目录之外的系统级残留。
- 不处理 `~/Library/Application Support/<厂商目录>`、`Caches/<厂商目录>` 这类没有 bundle id 形状的目录。
- 不改命令行 `vole-cli clean` 的参数；类目自动出现在 `scan` 里，`--category residue` 只选默认勾选项（本类目全都不默认勾，因此不选任何项，与「不提供全部清理」一致）。
- 不改卸载页（`internal/core/apps`）。

## 做法比较

- **只认卸载记录**：读 `operations.log` 找 Vole 卸载过的 app 的遗留文件。准确，但只覆盖 Vole 自己卸过的 app。未采用。
- **按 bundle id 形状推测（采用）**：扫描用户目录里 bundle id 形状的名字，排除已安装 / 运行中 app、系统项、保护项。覆盖广，靠默认不勾 + 废纸篓控制风险。
- **对照厂商 / app 名称表推断归属**：维护一份常见 bundle id 前缀表，范围最广但维护成本高且仍会误判。未采用。

## 设计

### 1. 类目和规则

新增常量 `CatResidue = "residue"`，`Categories()` 末尾（「废纸篓」之后）追加：

- ID：`residue`，标题：`卸载残留`。
- 规则 ID：`residue.bundles`，标题：`卸载残留`，`Target: Whole`，`Disposal: ToTrash`，`Default: false`。
- 规则用 `Custom` 实现（现有规则的数据字段表达不了「排除已安装 app」），扫描和删前复核都调用同一个 `Custom` 函数。
- 每个候选路径一项，`Group` 设为从路径还原出的 bundle id（同一 app 的多处残留归在一组），`Title` 用规则标题。
- 规则说明：`已卸载 app 留下的数据，默认不勾，确认后再清理。` 项说明：`对应 app 已不在安装列表里，也可能是命令行工具或系统组件的数据；确认不再需要再清理，会移到废纸篓。`
- 保护名单 / 白名单 / Apple 系统项 / 校验不过的路径**不列出**（不像 `ShowProtected` 那样置灰展示）——它们不像是某个已卸载 app 的残留，列出来只会增加噪音。判断不了的一律跳过。
- 分类卡片说明（`catNotes`）：`已卸载 app 留下的数据，默认不勾，确认后再清理`；新增一个同风格的图标。
- 类目顺序放在最后，不打乱现有 9 个类目的位置。

### 2. 扫描哪些位置、怎么还原 bundle id

只扫用户目录，都是直接读根目录的顶层条目，不递归：

| 根目录（`~/` 下） | 名字 → bundle id |
|---|---|
| `Library/Application Support`、`Library/Containers`、`Library/HTTPStorages`、`Library/WebKit`、`Library/Application Scripts`、`.config`、`.cache`、`.local/share` | 目录 / 文件名本身 |
| `Library/Preferences` | 去掉 `.plist` 后缀（只认文件） |
| `Library/Preferences/ByHost` | 去掉 `.plist`，再去掉末尾像 UUID / 主机 ID 的一段（只认文件） |
| `Library/Group Containers` | 去掉可选 `group.` 前缀、去掉可选 10 位团队 ID 前缀（`TEAMID.`） |
| `Library/Saved Application State` | 去掉 `.savedState` 后缀 |
| `Library/Cookies` | 去掉 `.binarycookies` 后缀（只认文件） |
| `Library/LaunchAgents` | 去掉 `.plist` 后缀（只认普通文件，不跟随符号链接） |

**不扫 `~/Library/Caches` 和 `~/Library/Logs`**：现有「App 缓存」「日志」类目已经列出这些根目录下的所有条目（包括已卸载 app 的 bundle id 目录）并默认勾选；卸载残留类目再列一遍会同一条路径出现在两个类目、默认勾选还不一致。`Application Support/<bundle id>` 如果顶层含 `electronLeaves` 里的缓存目录（`Cache`、`Code Cache` 等），整个目录也不在卸载残留里列出，避免和「App 缓存」类目的网页缓存项父子重叠。

名字必须满足已有的 `bundleLike` 正则（至少三段、点分隔，`scan.go` 里已用于归属判断），且不以 `.` 开头。以 `.` 开头的隐藏项、符号链接、不是普通文件或目录的项跳过；`Containers` 里只剩系统元数据的空壳（复用 `apps` 包同款 `containerStub` 判断）跳过。

### 3. 已安装 / 运行中判定

- 收集已安装 app 的 bundle id：新增 `clean.Env.AppRoots []string`（`DefaultEnv` 填 `/Applications`、`~/Applications`、`/System/Applications`、`/System/Library/CoreServices`、`/Library/Input Methods`、`~/Library/Input Methods`；测试里指向临时目录）。每个根目录下找 `.app`（目录本身或下一层里的 `.app`，找到 `.app` 就不再往里钻），读 `Contents/Info.plist` 的 `CFBundleIdentifier`（用 `/usr/bin/plutil -convert json`，与 `apps` 包相同做法）。**`.app` 本身或沿途目录是符号链接时要跟随并照常识别**（Homebrew Cask 把 `/Applications/Foo.app` 软链到 Caskroom，不能因此把它当成没装）；只有候选残留路径不跟随符号链接。
- 运行中的 app：扫描时从 `env.Processes(ctx)` 的 `ProcSnapshot.BundleIDs` 取 bundle id 加入已安装集合；读不到进程列表时整个类目报错、不列任何项（宁可不删）。`ProcSnapshot.Uncertain`（运行中的 `.app` 读不出 bundle id）按现有 `Owner` 的办法，用 app 文件名去掉空格 / 首词（长度 ≥ 3）去匹配候选 id，命中的候选跳过。
- 失败策略（fail closed）：`AppRoots` 里不存在的目录当空目录；存在但读不了（权限等）时整个类目报错、不列项；所有根目录合计一个 `.app` 都没扫到时也报错、不列项；单个 `.app` 的 Info.plist 读不了只跳过它自己。
- 匹配规则（统一小写比较）：候选 id 等于某个已安装 id，或两者有父子关系（候选是已安装 id 的子 id，反之亦然）都算已安装。这样 `com.foo.app.helper` 这类辅助 bundle id 不会被误判成残留。`Group Containers` 另外按厂商族放宽：候选 id 与某个已安装 id 的前两段相同（如 `com.vendor.shared` 与已装的 `com.vendor.otherapp`）也算已安装，因为共享容器经常不叫任何 app 自己的 bundle id。
- 保护：候选 id / 路径过现有的 `protectedName`、`protectedPath`、`whitelisted`、`validatePath` 任一不过就跳过（`protectedName` 已覆盖 `com.apple.*`、`com.microsoft.*`、JetBrains、浏览器输入法等；`fsops.SystemCriticalBundles` 也涵盖在内）。

### 4. 安全与删前复核

- 所有候选路径过 `validatePath(p, env, true)`：在家目录下、不含关键路径、保护名单 / 白名单、上级目录不是符号链接；不合格不列出。
- 规则 `Default: false`，不设 `BundleGuard`；运行中 app 的 bundle id 已在已安装集合里，因此不会列出。
- 删除沿用 `Run` 的复核流程：重新调用 `Custom`（重新扫已安装 app 和进程列表）、比对 dev/inode、校验路径；扫描后重装了 app 或路径被替换的项会因「不再符合规则」/「路径被替换」被跳过。
- 一律 `ToTrash`，不永久删除；确认框沿用现有逻辑。

### 5. 界面、文案、文档

- `internal/features/clean/results.go`：`catIcons` 和 `catNotes` 补 `CatResidue`；其余界面不改。
- 新增文案全部走 `internal/i18n.T`，并补 `en.go`、`ko.go`（i18n 测试会检查所有字面量 key 都有翻译）。
- `README.md` / `README.zh-CN.md` 的清理类目数（9 类 → 10 类）和列表补上「卸载残留」。

### 6. 测试

用临时目录搭假家目录、假 app 根目录、假进程快照（沿用 `clean_test.go` 的 `fakeEnv` 思路），不碰本机真实目录：

- 各根目录和后缀还原：缓存、Application Support、Containers、Preferences(.plist)、ByHost、Group Containers（含 `group.` / 团队 ID 前缀）、Saved Application State、Cookies、HTTPStorages、WebKit、LaunchAgents、`.config` / `.cache` 都能列出。
- 排除：已安装 app 的 id（及父子 id；符号链接的 Cask app 也算已装）、运行中 app 的 id、读不出 bundle id 的运行中 app 名称命中的候选、`Group Containers` 的厂商族、`com.apple.*` 和其它保护 / 白名单项、符号链接、非 bundle id 形状的名字、空 Container 壳、根目录本身。
- 不重叠：`~/Library/Caches`、`~/Library/Logs` 下即使有未安装 app 的 bundle id 目录也不归本类目；`Application Support/<bundle id>` 顶层有 Electron 缓存目录时不由本类目列出。
- 失败策略：`AppRoots` 中存在的目录读不了、或一个 `.app` 都没扫到时整个类目不列项。
- 项属性：`Category == residue`、`Default == false`、`Disposal == ToTrash`、`Target == Whole`、`Group` 是还原出的 bundle id。
- 清理：移到废纸篓而不是直接删；扫描后「重新安装」对应 app 再执行清理，该项被跳过、文件仍在。
- 进程列表读取失败时不列任何项。
- 界面：`Categories()` 含第 10 个类目；`catIcons` / `catNotes` 覆盖新类目；README 更新不影响测试。
