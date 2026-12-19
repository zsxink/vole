// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	core "vole/internal/core/optimize"
	"vole/internal/task"
)

type uiHarness struct {
	t      *testing.T
	m      *Module
	main   chan func()
	opened []string
	tt     *ui.Tester
}

func newUIHarness(t *testing.T, be Backend) *uiHarness {
	t.Helper()
	h := &uiHarness{t: t, main: make(chan func(), 256)}
	h.m = New(be)
	h.m.openPath = func(p string) { h.opened = append(h.opened, p) }
	r := task.NewRunner(func(fn func()) { h.main <- fn })
	t.Cleanup(r.Close)
	h.m.Init(host{r})
	h.m.OnActivate()
	h.tt = ui.NewTester(func(c *ui.Context) { h.m.View(c) }, 1194, 762)
	return h
}

// drain 排空主线程队列，直到 wait 时间内没有新回调。
func (h *uiHarness) drain(wait time.Duration) {
	for {
		select {
		case fn := <-h.main:
			fn()
		case <-time.After(wait):
			h.tt.Frame()
			return
		}
	}
}

func (h *uiHarness) click(label string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatalf("点击 %q：%v；当前文字：%q", label, err, h.tt.Texts())
	}
	h.tt.Frame()
}

func (h *uiHarness) want(texts ...string) {
	h.t.Helper()
	for _, s := range texts {
		if !h.tt.HasText(s) {
			h.t.Fatalf("界面上应有 %q；当前文字：%q", s, h.tt.Texts())
		}
	}
}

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
	h.want("已释放 3.07 KB", "执行 3 项 · 无需处理 0 项 · 跳过 0 项")
	h.click("查看日志")
	if len(h.opened) != 1 || h.opened[0] != be.logDir {
		t.Fatalf("查看日志 = %v", h.opened)
	}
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
	h2.click("检查")
	h2.drain(100 * time.Millisecond)
	h2.want("已选 0 项 · 预计释放 0 B")
	h2.m.startRun()
	if h2.m.phase != phaseResults || h2.m.confirm {
		t.Fatalf("0 项不应开始执行：%v", h2.m.phase)
	}
	// 没有释放空间时，完成页大标题显示「优化完成」。
	h2.m.report, h2.m.phase = &core.Report{Outcomes: []core.Outcome{{Check: h2.m.checks[0], Status: core.StatusUnchanged}}}, phaseDone
	h2.tt.Frame()
	h2.want("优化完成", "执行 0 项 · 无需处理 1 项 · 跳过 0 项")
}

func TestOptimizeUIDetailAndCancel(t *testing.T) {
	be := &fakeBackend{checks: sampleChecks()}
	h := newUIHarness(t, be)
	h.click("检查")
	h.drain(100 * time.Millisecond)
	h.click("展开明细 应用状态清理")
	h.want("~/Library/Saved Application State/x.savedState")
	// 取消检查
	be2 := &fakeBackend{checkGate: make(chan struct{})}
	h2 := newUIHarness(t, be2)
	h2.click("检查")
	h2.drain(30 * time.Millisecond)
	h2.click("取消")
	h2.drain(50 * time.Millisecond)
	h2.want("给系统做一次小保养")
}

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
	h.want("优化 1 项？")
	if h.tt.HasText("弹出磁盘镜像会卸载对应卷；正在使用的卷会跳过，不会被强制弹出。") {
		t.Fatal("未勾选 eject_stale_disk_images 时不应出现弹出提示")
	}
}
