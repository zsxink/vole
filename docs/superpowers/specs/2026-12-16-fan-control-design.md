# 风扇控制设计

日期：2026-12-16
状态：待确认

## 意图

状态页的风扇卡片目前只读：显示转速和「由 macOS 调节」。用户希望像 Mole Mac App 一样在卡片上直接控制风扇：

- 顶部标签显示当前转速占最高转速的百分比（`转速 N%`）
- 大数字显示当前 RPM
- 三个模式按钮：`自动` / `降温` / `强冷`
- 底部一行说明当前策略：`由系统自动调节` / `N% 起步，升温时加速` / `保持全速`

三档语义照搬 Mole：

| 模式 | 行为 |
| --- | --- |
| 自动 | 交还给 macOS，SMC 模式写 0 |
| 降温 | 进入手动模式，目标转速从最低转速起步，随温度升高线性升到最高转速 |
| 强冷 | 进入手动模式，目标转速固定为最高转速 |

右上角百分比 = 当前 RPM / 最高转速，四舍五入并限制在 0–100。

## 目标

- 在状态页风扇卡片切换三档，卡片即时反映选中状态与策略文案。
- 调节风扇需要 root 写 SMC。首次使用（或助手版本过期）时弹一次管理员授权，安装常驻 LaunchDaemon helper；之后在 Vole 里切换模式不再询问密码。
- 退出 Vole、崩溃、helper 重启、连接断开或租约超时后，风扇自动恢复为 macOS 自动调节，不能把风扇留在手动状态。
- 设置页提供「风扇助手」管理：查看已安装/需要更新/未运行/未安装，安装、重新安装、移除。
- 读不到风扇或读不到最高转速时，卡片退回只读状态，不显示无效按钮。没有安装 helper 时仍显示按钮，点击降温/强冷会先确认再安装。
- 所有新增文案覆盖中文、英文、韩文。

## 非目标

- 不做 Mole 的「降温后自动结束」定时选项（用户明确暂不需要）。
- 不做 SMJobBless / Developer ID 代码签名校验：Vole 目前本地签名，没有 Developer ID。
- 不控制充电上限，不做充电相关设置。
- 不改只读转速采集逻辑（`FNum` / `F0Ac`），只在同一份 SMC 读取上补充最低/最高/目标/手动标志。
- 不新增全局快捷键、菜单栏独立风扇面板（状态页卡片即可）。

## 已验证事实

以下是在本机（Apple M5，macOS 27.3，arm64）和 Mole.app 1.25.0 上实际验证的，不是搜索摘要：

### SMC

- 通过 `AppleSMC` 的 `IOServiceOpen` + `IOConnectCallStructMethod`（selector 2）读写。读取不需要 root；写入非 root 返回 `kIOReturnNotPrivileged`（-536870207 / 0xE00002C1）。
- 本机风扇相关键：
  - `FNum` ui8 = 1（风扇数量）
  - `F0Ac` flt = 当前 RPM
  - `F0Mn` flt = 2317（最低转速）
  - `F0Mx` flt = 6550（最高转速）
  - `F0Tg` flt = 目标 RPM
  - `F0md` ui8 = 0（模式；**M5 用小写 d**，M1–M4 是 `F0Md`）
  - `F0St`、`F0CR`、`F0Dc`、`F0Dz`、`F0S0..F0S7`、`F0Rn`、`F0Rs`
- `Ftst` 在 M5 上不存在；M3/M4 上写模式前需要先写 `Ftst=1` 解锁（失败时重试一次模式写入，SMC 返回 0x82/0x92 视为需要解锁）。
- 模式值：0 = 自动（系统），1 = 手动。上游 Mole 曾把自动写成 3 导致 M1 Pro 双风扇停转（issue #2101），这里必须写 0。
- `F0Tg` 读回可能滞后，不能只靠它判断写入成功；以 `F0Ac` 和后续读回为准。
- SMC 没有死手开关（deadman timer）；休眠/合盖会交还系统。
- 多风扇机器按 `F0*`、`F1*`… 同样处理。

### Mole Mac App（只做参考，不复制代码）

- 安装 `/Applications/Mole.app/Contents/Library/LaunchServices/com.tw93.MoleApp.systemhelper`，通过 SMJobBless 注册为 launchd Mach service，KeepAlive 依赖 `/private/var/run/com.tw93.MoleApp.awdl-lease`。
- App 通过 XPC 调 `applyFanWithMode:targetPercent:withReply:`、`holdFanLeaseWithReply:`、`versionWithReply:`；helper 校验 XPC 对端代码签名。
- App 持有租约并续期，退出/崩溃后 helper 恢复自动；App 在无法确认恢复时阻止退出。
- 降温模式：温度平滑后按曲线算百分比，最低转速百分比起步，升温加速；日志字段含 `coolPercent`、`curveTemp`、`smoothedTemp`。
- 设置页「硬件访问 › 风扇与充电助手」可安装/移除。
- 开源 Mole CLI（`third_party/mole`）没有风扇控制，只有只读功率/转速读取。

## 方案对比

1. **一次性 osascript 管理员脚本**：每次切换模式都弹密码，脚本自己调 `smc` 或内嵌二进制。
   - 缺点：每次切换都要授权，无法持续维持手动模式（macOS 可能接管），也没有降温曲线与退出恢复。否决。
2. **按需 root helper**：切换模式时通过 osascript 临时启动一个 root 进程写一次 SMC 后退出。
   - 缺点：同一次授权内可做，但降温需要持续调目标转速，退出/崩溃恢复无从谈起，仍需常驻。否决。
3. **常驻 LaunchDaemon helper（用户选择）**：一次管理员授权安装，之后通过 Unix socket 无密码通信；helper 负责 SMC 写入、降温曲线、租约与退出恢复；设置页可移除。
   - 缺点：要处理安装/更新/卸载与权限校验；无 Developer ID，不能用 SMJobBless 的代码签名校验。
   - 采用。Vole 本地签名下改用「固定路径 + root 属主 + socket 对端 UID 校验」作为等价的安全边界。

## 详细设计

### 组件与目录

新增：

- `internal/core/fan/`：协议、客户端、安装管理、服务端、降温曲线、SMC 后端接口。
- `cmd/vole-fan-helper/`：常驻 helper 可执行文件入口。

修改：

- `internal/core/status/hw/`：SMC 写支持；读取 `F0Mn`/`F0Mx`/`F0Tg`/`F0md|F0Md`。
- `internal/core/status/status.go`、`hw.go`：`Thermal` 增加 `FanMin`、`FanMax`、`FanTarget`、`FanManual`。
- `internal/features/status/`：卡片 UI、模式状态与切换动作。
- `internal/features/settings/`：风扇助手管理行。
- `internal/core/binloc/`：定位 `vole-fan-helper`。
- `internal/app/app.go`：注入 fan 客户端与管理器。
- `scripts/package.sh`、`scripts/dev.sh`、`mygo.json`：构建、签名、打包 helper。
- `internal/i18n/en.go`、`ko.go`：新增文案，删除不再使用的旧文案。

### SMC 读写层（`internal/core/status/hw`）

新增导出给 `internal/core/fan` 使用的窄接口（仅 darwin；其他平台返回不可用）：

```go
type FanInfo struct {
    Index  int
    RPM    float64
    Min    float64
    Max    float64
    Target float64
    Manual bool
    ModeKey string // "F0md" 或 "F0Md"
}

type FanBackend interface {
    Fans() ([]FanInfo, error)          // 读 FNum 与每个 F{i}* 键
    SetManual(index int, targetRPM float64) error // 解锁 Ftst（如存在）→ 写模式 1 → 写目标
    SetAuto(index int) error           // 写模式 0
}
```

- 键名解析：先试 `F{i}md`（小写，M5），失败再试 `F{i}Md`；缓存实际存在的大小写，避免每次探测。
- 写数据格式：按 `GetKeyInfo` 返回的 `dataType` 编码——`flt` 用 IEEE754 float32 小端，`fpe2` 用 14.2 定点大端（保持与现有 `decodeFanRPM` 对称）；`ui8` 单字节。
- 目标转速先夹在 `[Min, Max]` 内；`Max <= 0` 或 `Min > Max` 时拒绝写入并报错。
- `SetManual` 顺序：若存在 `Ftst`，尝试写 1（失败忽略）→ 写模式 1 → 写目标。模式写入返回 0x82/0x92（或需要解锁）时，写 `Ftst=1` 后重试一次。
- `SetAuto`：写模式 0；若失败，尝试 `Ftst=1` 后重试一次。
- 读取层 `readFan()` 一次读取 `FNum`、`F0Ac`、`F0Mn`、`F0Mx`、`F0Tg`、模式键；失败字段保持 0，不影响已有 `validFan` 逻辑。
- `Reading` 增加 `FanMin`、`FanMax`、`FanTarget`、`FanManual`；`apply()` 只在 `validFan(rpm,count)` 时覆盖这些字段。
- 写入时继续使用现有 `smcMu` 串行化。

### 降温曲线（`internal/core/fan/curve.go`）

- 最低百分比 `floor = round(FanMin / FanMax * 100)`，限制 5–100（实际 M5 约 35%）。
- 温度取 CPU 与 GPU 的较大值：CPU 来自 `internal/core/status/thermal`，GPU 来自 `internal/core/status/hw`；任一不可用（≤0）则用另一个；都不可用则用 `floor` 百分比并继续尝试读取。
- 线性区间：≤50°C 为 `floor`，≥85°C 为 100%，中间线性插值；结果四舍五入到整数百分比。
- 温度平滑：指数平滑（约 5 秒时间常数），避免短时尖峰；平滑值与原始值取较大者后查曲线。
- 降速斜率：每秒最多下降 5 个百分点；升温不限速（立即上升）。
- 目标 RPM = `round(FanMax * percent / 100)`，再夹在 `[FanMin, FanMax]`。
- 强冷：百分比恒为 100%，目标 RPM = `FanMax`。
- 曲线函数、平滑、斜率都用纯函数/可注入时钟实现，便于单测。

### Helper 协议（Unix socket，行分隔 JSON）

- Socket：`/private/var/run/dev.vole.fan.sock`。
- 请求：`{"cmd":"set","mode":"auto|cool|max"}`、`{"cmd":"hold"}`、`{"cmd":"status"}`。
- 响应：`{"ok":true,"version":1,"mode":"auto|cool|max","fans":[{"index":0,"rpm":0,"min":2317,"max":6550,"target":0,"manual":false}],"error":""}`；失败时 `ok=false`、`error` 为稳定错误码（如 `not_ready`、`smc_failed`、`no_fans`、`bad_request`）。
- 一个连接对应一个客户端会话；helper 记录该连接最后一次 `hold` 时间与当前模式。
- `set auto`：恢复所有风扇为自动，清空租约，连接保持可继续使用。
- `set cool|max`：进入手动模式，记录期望模式，立即写一次 SMC，之后每秒按曲线重写（覆盖系统接管、休眠唤醒后的状态）。
- `hold`：刷新租约时间。客户端在手动模式下每 2 秒发送一次。
- 租约 TTL 5 秒：超时或连接 EOF 时，若当前为手动模式，helper 立即恢复自动；恢复失败按 200ms 起步、逐步退到 1s 的间隔重试，直到成功或收到新命令。helper 退出（SIGTERM/SIGINT）时先恢复自动，最多重试约 2 秒；仍失败则记录日志后退出，不无限阻塞 launchd 的 bootout。
- helper 启动时：先读 SMC，若发现手动模式（`FanManual=true`），先写回自动，避免上次异常残留。
- 所有 SMC 写入只在 helper 主循环/锁内串行执行；每个连接独立 goroutine 只负责解析与更新状态。
- `version` 为协议/功能版本常量，Vole 用它判断是否需要更新 helper。

### Helper 权限与安全

- 监听前检查 socket 路径：若存在且是 root 属主的 socket 则删除重建；若存在但不是 socket（符号链接、普通文件等）则拒绝启动。
- 创建后 `chmod 0666`，接受连接后用 `unix.GetsockoptXucred(fd, SOL_LOCAL, LOCAL_PEERCRED)` 取对端 UID，只允许当前控制台用户（`/dev/console` 的属主 UID；取不到时拒绝）。不匹配则记录日志并关闭连接。
- helper 不接受任意路径、任意键名或任意数值：模式只接受三个枚举，目标转速只来自曲线/常量。
- 日志写 `/var/log/vole-fan-helper.log`（launchd 标准输出/错误重定向），记录启动、模式切换、恢复自动、失败原因；不记录无关信息。

### 客户端（`internal/core/fan/client.go`）

- `Client` 持有持久 Unix socket 连接；首次操作时连接，断线后下次操作自动重连。
- 手动模式下后台 goroutine 每 2 秒发 `hold`；发送失败则关闭连接并尝试重连，重连成功后重新 `set` 当前模式（如果用户仍选了手动）。
- 接口（状态模块依赖的窄接口为 `NeedsInstall() bool` 与 `SetMode(ctx, mode) error`）：
  - `NeedsInstall()`：helper 未运行、版本与 `HelperVersion` 不一致、或 helper 二进制不可用时为 true。
  - `SetMode(ctx, mode) error`：先确保 helper 可用（运行中且版本匹配则直接用；否则内部调用 `Manager.Install`，可能弹管理员授权；`auto` 且 helper 不可用但 SMC 已是自动时直接返回 nil）。确认 helper 可用后发送 `set`，并启动/停止心跳。安装/授权取消返回 `ErrCanceled`。
  - `Status(ctx) (HelperStatus, error)`：版本、当前模式、风扇信息。
  - `Close()`：关闭连接（触发 helper 恢复自动），退出时调用。
- 错误分类：`ErrCanceled`（用户取消授权）、`ErrHelperUnavailable`、`ErrSMC` 等，供 UI 显示不同文案。
- 状态模块渲染卡片时不需要查询 helper 状态；只在点击时调用 `NeedsInstall()`。

### 安装、更新与移除（`internal/core/fan/manager.go`）

固定路径：

- helper：`/Library/PrivilegedHelperTools/dev.vole.fan-helper`
- plist：`/Library/LaunchDaemons/dev.vole.fan-helper.plist`
- label：`dev.vole.fan-helper`
- 日志：`/var/log/vole-fan-helper.log`

- 安装源通过 `binloc.Locate("vole-fan-helper", "VOLE_FAN_HELPER_BIN")` 获取（打包后在 `Contents/Resources/vole-fan-helper`，开发时 `build/dev-bin/vole-fan-helper`）。
- `Manager.Status(ctx)` 返回状态枚举：
  1. `Running`：`Client.Status` 成功且版本等于 `HelperVersion` → 已安装、运行中、最新。
  2. `Outdated`：`Client.Status` 成功但版本不同 → 已安装、需要更新。
  3. `Stopped`：socket 不可用，但 helper 或 plist 文件存在 → 已安装但未运行（需要重新安装/启动）。
  4. `NotInstalled`：文件不存在 → 未安装。
- `Manager.Install(ctx)`：生成固定 shell 脚本交给 `leftovers.RunAdminScript`（osascript `do shell script ... with administrator privileges`）：
  - `mkdir -p /Library/PrivilegedHelperTools`
  - `launchctl bootout system/dev.vole.fan-helper 2>/dev/null || true`
  - 复制 helper 到临时路径 `.new`，`chown root:wheel`，`chmod 0755`，再 `mv -f` 原子替换固定路径（避免覆盖正在运行的旧二进制时 `Text file busy`）
  - 写固定 plist（`root:wheel` 0644，`RunAtLoad` + `KeepAlive`）
  - `launchctl enable system/dev.vole.fan-helper || true`
  - `launchctl bootstrap system /Library/LaunchDaemons/dev.vole.fan-helper.plist`
  - `launchctl kickstart -k system/dev.vole.fan-helper || true`
  - 输出 `VOLE_FAN_HELPER_OK`
  - 源路径由 `shellQuote` 转义；脚本本身放在临时文件由 `RunAdminScript` 执行。
  - 返回后轮询 `Status` 最多 3 秒，确认运行且版本正确。
- `Manager.Remove(ctx)`：先尝试 `SetMode(auto)`；脚本 `bootout`、删除 plist、helper、日志；输出 `VOLE_FAN_HELPER_OK`；轮询确认 socket 不再可用。
- osascript 错误 -1743 / -128（用户取消）映射为 `ErrCanceled`，UI 不弹错误框。
- 安装脚本生成、plist 内容、错误映射均为纯函数，单测不真正执行 osascript；`runAdmin` 可注入。

### 状态页卡片（`internal/features/status`）

有风扇（`FanCount > 0`）且读到最高转速时：

```
┌──────────────────────────────┐
│ [风扇图标] 风扇      (转速 0%) │  ← 标签圆角底
│ 0 RPM                        │
│ [ 自动 ] [ 降温 ] [ 强冷 ]     │  ← 三个等宽胶囊按钮
│ 由系统自动调节                │
└──────────────────────────────┘
```

- 按钮：只要 `FanCount > 0` 且 `FanMax > 0` 就显示三个按钮，与 helper 是否安装无关（首次点击手动模式时再走安装确认）。
- 右上角标签：`转速 {round(FanRPM / FanMax * 100)}%`；`FanMax <= 0` 时不显示标签。
- 大数字：`round(FanRPM)` 加单位 `RPM`。
- 按钮：`自动`、`降温`、`强冷`；选中态用暖色高亮底（参考截图 `rgba(255,255,255,.16)` 左右叠加在卡片底色上），未选中为低对比底；按钮高度适配 168pt 卡片，标题行 + 数字 + 按钮 + 底注不溢出。
- 底部文案：
  - 自动：`由系统自动调节`
  - 降温：`{floor}% 起步，升温时加速`
  - 强冷：`保持全速`
- 选中状态：
  - `m.fanMode` 记录用户选择（auto/cool/max），切换中显示待切换模式并禁用重复点击。
  - 每帧按 `s.Thermal.FanManual` 校正：读到非手动时回到自动（除非正在切到手动）；读到手动且本地还是自动/未知时，按目标转速是否达到最高转速的 99% 推断 cool/max；本地已选 cool 或 max 时保持，避免降温满速时被误判成强冷。
- 点击流程：
  1. 若目标为 cool/max，或目标为 auto 且当前帧 `FanManual` 为真，并且 `m.fan.NeedsInstall()` 为真，先弹确认框（`安装风扇助手？` / 说明一次管理员授权 + 可在设置移除 / `安装`）；取消则回到原模式，不报错。
  2. 异步执行 `m.fan.SetMode(ctx, mode)`（内部负责确保 helper 已安装/更新并发送命令）；成功更新 `m.fanMode`；失败弹 `无法切换风扇模式` 错误框并恢复原选择。
  3. 用户取消授权（`ErrCanceled`）静默恢复。
- 没有 helper、未授权、写入失败时，卡片保持原有选中状态，不出现半选状态。
- 读不到风扇（`FanCount == 0`）：保持只读占位——大数字 `—`，说明 `采集中…` 或 `没有读到风扇转速`，底部 `由系统自动调节`，不显示按钮/标签。
- 无风扇控制能力（`FanMax <= 0`）但有 `FanCount > 0`：仍显示 RPM，不显示按钮/标签，底部 `由系统自动调节`。

### 设置页管理（`internal/features/settings`）

在设置面板增加一行「风扇助手」：

- 说明：`调节风扇转速需要管理员授权安装后台助手，安装一次后切换模式不再询问。`
- 右侧状态：
  - 未安装：标记 `未安装` + 按钮 `安装`
  - 已安装且最新：标记 `已安装` + 按钮 `移除`
  - 需要更新：标记 `需要更新` + 按钮 `重新安装` 和 `移除`
  - 未运行：标记 `未运行` + 按钮 `重新安装` 和 `移除`
  - 操作中：`正在安装…` / `正在移除…`，按钮禁用
- 操作异步执行，完成后 `c.Services().Invalidate()` 刷新；失败在行下方显示错误文案。
- 状态查询与操作通过注入的 `FanHelper` 回调，测试可同步执行。

### 打包与运行

- `scripts/package.sh`：构建 `./cmd/vole-fan-helper` 到 `build/stage/vole-fan-helper`，按 `SIGN_ID` 签名（ad-hoc 时 `-`），`mygo.json` 资源列表加入 `build/stage/vole-fan-helper`，打包后校验资源存在且 `codesign --verify --strict` 通过。
- `scripts/dev.sh`：构建 `build/dev-bin/vole-fan-helper` 并导出 `VOLE_FAN_HELPER_BIN`。
- `internal/core/binloc`：新增 `FanHelperName = "vole-fan-helper"`、`FanHelperEnv = "VOLE_FAN_HELPER_BIN"`。
- `internal/app/app.go` 创建 `fan.NewManager(...)` 与共享 `fan.Client`，注入状态模块、设置面板；应用退出前调用 `Client.Close()`。

### 文案（i18n）

新增中文键（英文/韩文同步，测试要求精确覆盖）：

- 自动 / 降温 / 强冷
- `转速 %d%%`
- `由系统自动调节`、`%d%% 起步，升温时加速`、`保持全速`
- `无法切换风扇模式`
- `安装风扇助手？`、说明、`安装`、`重新安装`、`移除`、`已安装`、`需要更新`、`未运行`、`未安装`、`正在安装…`、`正在移除…`
- `风扇助手` 及设置说明、`已取消（没有输入管理员密码）`（若现有键可复用则复用）
- 删除不再使用的 `由 macOS 调节`、`风扇停转`（确认无其他引用后）。

## 安全与故障处理

- 非 root 永远写不了 SMC；只有 root helper 写，且 helper 只接受固定命令。
- 连接断开、租约超时、helper 退出、helper 启动发现残留手动模式 → 恢复自动。
- 写入失败时向客户端返回错误，卡片不变更模式并提示；helper 继续按租约重试（若是暂时失败），租约到期仍恢复自动。
- 升级 helper 版本：`Status` 发现版本不一致时设置页提示需要更新，状态页切换手动模式前触发安装确认；重新安装脚本先 bootout 再覆盖，旧 helper 退出时恢复自动。
- 卸载：先恢复自动再 bootout 删除；若删除时无法连接，脚本仍会 bootout，helper 收到 SIGTERM 恢复自动。
- 单风扇/多风扇：所有风扇同步应用同一模式与按各自 min/max 换算的目标；任一风扇写失败即报告错误。
- 不做代码签名校验的原因与补偿：Vole 本地签名无 Developer ID；固定 root 属主路径 + launchd 仅从该路径启动 + socket 仅允许控制台 UID，避免普通用户劫持。

## 测试计划

- `internal/core/fan`：
  - 曲线：floor 计算、线性插值、夹取、温度不可用回退、平滑、降速斜率。
  - 服务端（fake SMC + fake 温度 + fake 时钟 + 临时 socket）：set auto/cool/max、周期重写、租约续期与超时、连接断开恢复、启动残留手动恢复、SMC 写失败错误、多风扇。
  - 协议/客户端：JSON 编解码、持久连接、断线重连、hold 心跳、auto 无 helper 且 SMC 自动时直接成功。
  - 管理器：脚本内容、shell 转义、plist 内容、osascript 取消映射、状态判断（运行/过期/文件存在）。
- `internal/core/status/hw`：flt/fpe2 编码、模式键大小写选择、fan 读取与 `apply` 覆盖。
- `internal/features/status`：卡片标签/百分比、三档按钮选中与底注、点击调用 fake fan、确认框取消、错误弹框、无风扇回退；更新现有卡片测试。
- `internal/features/settings`：助手行三种状态、安装/移除回调、忙碌与错误显示。
- `internal/i18n`：覆盖与格式化动词测试。
- 真机验证（需要一次管理员授权）：安装 helper、切换三档观察 `F0Ac`/`F0Tg`/`F0md`、退出/强杀 Vole 后确认自动恢复、移除 helper。

## 待实现时决定的小项（我的取舍）

- 降温曲线阈值 50°C–85°C、降速斜率 5%/s、租约 TTL 5s / 心跳 2s：按 Mole 行为与手感取值，实现后可在真机微调。
- 温度平滑时间常数约 5s；优先 CPU/GPU 最大值，避免 GPU 高负载时风扇不升。
- 设置页入口只做管理（安装/移除），不做「降温后自动结束」开关。
- 状态页模式确认框只在未安装/需更新时出现；已安装后切换直接生效。
- 应用退出时主动关闭连接；不做 Mole 的「阻止退出直到确认恢复」（helper 在连接 EOF 时立即恢复，且退出阻塞体验差）。
