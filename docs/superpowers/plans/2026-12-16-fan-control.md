# 风扇控制实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在状态页风扇卡片实现自动 / 降温 / 强冷三档控制，通过一次授权安装的常驻 LaunchDaemon helper 写 SMC，并在退出、断线、租约超时后恢复自动。

**Architecture:** `internal/core/fan` 提供协议、降温曲线、Unix socket 服务端、客户端、安装管理器；`cmd/vole-fan-helper` 是 root helper 入口；`hw` 增加 SMC 读写；状态页卡片和设置页分别接客户端与管理器。helper 用固定路径、socket 对端 UID 校验和租约保护。

**Tech Stack:** Go 1.27、`CGO_ENABLED=0`、purego IOKit/AppleSMC、`golang.org/x/sys/unix`、mygo UI、osascript 管理员授权。

**Spec:** `docs/superpowers/specs/2026-12-16-fan-control-design.md`

## Global Constraints

- 不提交、不推送（用户未要求）。临时探针文件 `internal/core/status/hw/probe_tmp_test.go` 必须删除。
- SMC 模式值：自动 = 0，手动 = 1；绝不自创其他值。
- 所有新增中文文案必须同时加入 `internal/i18n/en.go` 和 `ko.go`，并删除不再使用的旧文案。
- 测试默认中文；`GOPROXY=off go test ./... -count=1` 必须通过。
- helper 只接受固定命令与枚举；非控制台 UID 连接必须拒绝。
- 应用退出、连接断开、租约 5 秒超时、helper 启动发现残留手动、SIGTERM 都必须恢复自动。

## Review Focus

- 用户取消管理员授权（osascript -128 / -1743）时状态页不能弹错误框，卡片保持原模式。
- helper 写入 SMC 失败（非 root、键缺失、`Ftst` 解锁失败）时返回错误，卡片不改选中状态。
- 多风扇或 `F0Mn/F0Mx` 缺失/非法时不能写越界目标，不能崩。
- helper 停止时 SMC 恢复失败不能无限阻塞 launchd bootout（最多约 2 秒）。
- 非控制台 UID 或非 socket 文件占位时 helper 拒绝监听/连接。

---

### Task 1: SMC 读取扩展与写入后端

**Files:**
- Modify: `internal/core/status/status.go`（`Thermal` 增加 `FanMin/FanMax/FanTarget/FanManual`）
- Modify: `internal/core/status/hw/hw.go`（`Reading` 增加同名字段、`FanInfo`、`FanBackend` 接口、`apply` 覆盖）
- Modify: `internal/core/status/hw/read_darwin_arm64.go`（读 min/max/target/模式键，写函数）
- Create: `internal/core/status/hw/fan_darwin_arm64.go`（`NewFanBackend()`）
- Create: `internal/core/status/hw/fan_other.go`（非 darwin/arm64 返回不可用实现）
- Tests: `hw_test.go`、`read_darwin_arm64_test.go`、`source_test.go` 扩展

**Interfaces:**
- Produces: `hw.FanInfo{Index int; RPM, Min, Max, Target float64; Manual bool; ModeKey string}`、`hw.FanBackend{Fans() ([]FanInfo,error); SetManual(index int, targetRPM float64) error; SetAuto(index int) error}`、`hw.NewFanBackend() FanBackend`、`status.Thermal.FanMin/FanMax/FanTarget/FanManual`。

- [ ] 写失败测试：`encodeFanValue` flt/fpe2、`decodeFanValue`、`apply` 覆盖 Fan 字段、`readFan` 字段解析（用纯函数 fake key 读取）。
- [ ] 实现：`smcWriteLocked`（GetKeyInfo → WriteKey，返回 SMC result）、模式键 `F{i}md` 回退 `F{i}Md`、`Ftst` 解锁、`F{i}Mn/Mx/Tg` 读取与编码、`SetManual/SetAuto` 夹取与错误。
- [ ] 运行 `GOPROXY=off go test ./internal/core/status/... -count=1`，应通过。

### Task 2: fan 曲线与协议

**Files:**
- Create: `internal/core/fan/mode.go`（Mode、错误、常量、HelperVersion）
- Create: `internal/core/fan/curve.go`
- Create: `internal/core/fan/protocol.go`
- Tests: `mode_test.go`、`curve_test.go`、`protocol_test.go`

**Interfaces:**
- Produces: `ModeAuto/ModeCool/ModeMax`、`ErrCanceled/ErrHelperUnavailable/ErrSMC/ErrNoFans/ErrBadRequest`、`Curve{NewCurve(min,max); Floor(); Reset(); Target(mode,temp,now)}`、`Request{cmd,mode}`、`Response{ok,version,mode,fans,error}`、`FanStatus`、错误码常量。

- [ ] 写失败测试：floor 计算（2317/6550 → 35）、50°C 以下 floor、85°C 以上 100、线性中点、温度不可用回退 floor、5%/s 降速、平滑、max 模式。
- [ ] 写失败测试：JSON 编解码、模式校验、错误码映射。
- [ ] 实现并运行 `go test ./internal/core/fan -count=1`。

### Task 3: helper 服务端与二进制

**Files:**
- Create: `internal/core/fan/server.go`
- Create: `internal/core/fan/uid_darwin.go`、`uid_other.go`
- Create: `internal/core/fan/temp.go`
- Create: `cmd/vole-fan-helper/main.go`
- Tests: `server_test.go`（fake backend、fake clock、临时 socket、fake allowed UID）

**Interfaces:**
- Consumes: Task 2 协议/曲线、Task 1 `hw.FanBackend`。
- Produces: `ServerOptions`、`NewServer(opts)`、`(*Server).Serve(ctx) error`、`DefaultServerOptions() ServerOptions`、`ConsoleUID()`、`SystemTemp()`。

- [ ] 写失败测试：set cool/max/auto、周期重写、hold 续期、租约超时恢复、连接断开恢复、启动残留手动恢复、SMC 写失败响应、无风扇响应、非 socket 文件拒绝、非允许 UID 拒绝、SIGTERM 恢复最多 2 秒。
- [ ] 实现服务端：监听/权限校验、行 JSON 请求、会话租约、tick 重写、启动恢复、关闭恢复；实现 helper main。
- [ ] 运行 `go test ./internal/core/fan -count=1` 与 `go build ./cmd/vole-fan-helper`。

### Task 4: 客户端与安装管理器

**Files:**
- Create: `internal/core/fan/client.go`
- Create: `internal/core/fan/manager.go`
- Modify: `internal/core/binloc/binloc.go`（`FanHelperName/FanHelperEnv`）
- Tests: `client_test.go`、`manager_test.go`

**Interfaces:**
- Consumes: Task 2 协议、Task 3 服务端（测试里起真实 socket server）。
- Produces: `NewClient(socket)`、`Client.SetMode/Status/Close`、`NewManager(ManagerOptions)`、`Manager.NeedsInstall() bool`、`Manager.SetMode(ctx, Mode) error`、`Manager.Status(ctx) HelperStatus`、`Manager.Install(ctx) error`、`Manager.Remove(ctx) error`、`Manager.Close()`、`State` 枚举、`HelperStatus`。

- [ ] 写失败测试：客户端持久连接、断线重连、hold 心跳、auto 无 helper 且 SMC 自动直接成功；脚本内容与 shell 转义、plist 内容、osascript 取消映射、状态四态判断、安装/移除轮询（注入 fake runAdmin/client）。
- [ ] 实现客户端与管理器；默认 `HelperSource` 用 `binloc.Locate(FanHelperName, FanHelperEnv)`，默认 `RunAdmin` 用 `leftovers.RunAdminScript`。
- [ ] 运行 `go test ./internal/core/fan ./internal/core/binloc -count=1`。

### Task 5: 状态页卡片与切换动作

**Files:**
- Modify: `internal/features/statusui/text.go`（`FanPercent`、`FanFloor`、`FanSpeedTag`）
- Modify: `internal/features/status/module.go`（`fan` 接口、`WithFan`、`fanMode/fanPending/fanBusy`、`onFrame` 校正）
- Modify: `internal/features/status/view.go`（新卡片、按钮、底部策略）
- Create: `internal/features/status/fan.go`（`setFanMode`、错误文案）
- Tests: `module_test.go` 更新与新增、`internal/features/statusui/text_test.go`（若存在则追加）

**Interfaces:**
- Consumes: Task 2 `fan.Mode`、错误；Task 4 管理器方法。
- Produces: `(*Module).WithFan(f fanController) *Module`；`fanController{NeedsInstall() bool; SetMode(context.Context, fan.Mode) error}`。

- [ ] 写失败测试：`转速 0%` 标签、`0 RPM`、三按钮、自动/降温/强冷底部文案、点击调用 fake SetMode、确认框出现与取消、错误弹框并恢复、读不到风扇回退、无最高转速隐藏按钮/标签。
- [ ] 实现卡片与动作；确认/错误沿用 `m.act.confirm/alert/spawn`；`task.Go` 异步执行。
- [ ] 运行 `go test ./internal/features/status ./internal/features/statusui -count=1`。

### Task 6: 设置页风扇助手管理

**Files:**
- Modify: `internal/features/settings/settings.go`（`FanHelper` 回调、状态字段、行 UI）
- Tests: `internal/features/settings/settings_test.go` 新增

**Interfaces:**
- Consumes: Task 4 `HelperStatus/State`（通过 settings 自己的窄回调类型，避免直接依赖具体实现）。
- Produces: `settings.FanHelper{Status func() ..., Install func(ctx) error, Remove func(ctx) error, Run func(func())}`。

- [ ] 写失败测试：未安装/已安装/需要更新/未运行四态显示与按钮、安装/移除回调、忙碌状态、错误文案、`Run` 同步执行后刷新。
- [ ] 实现：新增行、异步操作 + `c.Services().Invalidate()`、互斥保护字段。
- [ ] 运行 `go test ./internal/features/settings -count=1`。

### Task 7: 装配、打包、i18n 与收尾

**Files:**
- Modify: `internal/app/app.go`（创建 Manager、注入 `WithFan`、设置页回调、退出 `Close`）
- Modify: `internal/features/settings/settings.go`（`FanHelper` 类型定义）
- Modify: `scripts/package.sh`、`scripts/dev.sh`、`mygo.json`
- Modify: `internal/i18n/en.go`、`internal/i18n/ko.go`
- Delete: `internal/core/status/hw/probe_tmp_test.go`
- Tests: 全量

**Interfaces:**
- Consumes: Task 4/5/6。

- [ ] 文案：新增/删除键并同步 en/ko；运行 `go test ./internal/i18n -count=1`。
- [ ] app 装配：`fanMgr := fan.NewManager(fan.DefaultManagerOptions())`；`status.New(...).WithFan(fanMgr)`；设置页 `FanHelper` 回调；`mygo.App.OnBeforeQuit` 中 `fanMgr.Close()`（或通过现有 shell 关闭路径）。
- [ ] 脚本与资源：`cmd/vole-fan-helper` 构建/签名到 `build/stage/vole-fan-helper`、`mygo.json` 资源、校验列表；`dev.sh` 构建并导出 `VOLE_FAN_HELPER_BIN`。
- [ ] 删除探针文件；运行 `gofmt -w`、`go vet ./...`、`GOPROXY=off go test ./... -count=1`、`scripts/package.sh`（若环境允许）。
- [ ] 真机验证：安装/切换/退出恢复/移除（需管理员授权）。
