// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"sort"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

// Group 是优化任务的分组：用户级、需要管理员权限、只读检查。
type Group string

const (
	GroupUser  Group = "user"  // 用户级，不需要管理员
	GroupAdmin Group = "admin" // 需要管理员权限
	GroupAudit Group = "audit" // 只读检查，只展示
)

// Task 是 catalog 里的一项优化任务。
type Task struct {
	ID         string // Mole action 名，如 "cache_refresh"
	Group      Group
	Default    bool // 推荐默认勾选（只给不删除数据的用户级任务）
	Actionable bool // false = 只读检查，只展示不勾选
}

// Status 用英文 token 存日志，显示时经 Label() 走 i18n。
type Status string

const (
	StatusReady       Status = "ready"       // 检查通过，可执行
	StatusApplied     Status = "applied"     // 已执行
	StatusUnchanged   Status = "unchanged"   // 无需处理
	StatusSkipped     Status = "skipped"     // 按策略跳过
	StatusUnavailable Status = "unavailable" // 环境不支持
	StatusAttention   Status = "attention"   // 只读检查发现问题
	StatusFailed      Status = "failed"      // 检查或执行失败
	StatusCanceled    Status = "canceled"    // 用户取消
)

// Label 是状态在界面上的文字。
func (s Status) Label() string {
	switch s {
	case StatusReady:
		return i18n.T("可执行")
	case StatusApplied:
		return i18n.T("已优化")
	case StatusUnchanged:
		return i18n.T("无需处理")
	case StatusSkipped:
		return i18n.T("跳过")
	case StatusUnavailable:
		return i18n.T("不可用")
	case StatusAttention:
		return i18n.T("需要注意")
	case StatusFailed:
		return i18n.T("失败")
	case StatusCanceled:
		return i18n.T("已取消")
	}
	return string(s)
}

// fileID 是扫描时记下的待删文件：路径 + 身份 + 大小，执行前复核用。
type fileID struct {
	path  string
	ident fsops.Identity
	size  int64
}

// Check 是一项任务的只读检查结果，也是结果页的一行。
type Check struct {
	Task   Task
	Status Status
	Size   int64    // 预计可释放字节（0 = 不适用）
	Note   string   // 已翻译的原因/说明
	Detail []string // 明细（损坏文件路径、孤立规则 ID、失效登录项名等）

	// 扫描时记下的状态，Run 前复核用（不显示、不序列化）：
	snapshot string   // Spotlight 规则快照等
	files    []fileID // 待删文件的路径 + Identity + 大小
}

// Outcome 是一项任务的执行结果。
type Outcome struct {
	Check  Check
	Status Status
	Freed  int64
	Note   string
}

// Report 是一次执行的总结果。
type Report struct {
	Outcomes []Outcome
	Freed    int64
	Canceled bool
	LogErr   error
}

// CheckOptions 是检查阶段的选项。
type CheckOptions struct {
	Progress func(taskID string, done bool)
}

// RunOptions 是执行阶段的选项。
type RunOptions struct {
	Progress func(done, total int, o Outcome)
}

// impl 是一项任务的检查/执行实现；后续任务通过 register 注册。
type impl struct {
	check func(ctx context.Context, env *Env) Check
	run   func(ctx context.Context, env *Env, c Check) Outcome
	admin func(env *Env, c Check) (string, error)
}

var impls = map[string]impl{}

// register 注册一项任务的实现。
func register(id string, im impl) {
	impls[id] = im
}

// catalog 是任务的固定顺序；测试和界面都依赖这个顺序。
var catalog = []Task{
	{ID: "cache_refresh", Group: GroupUser, Default: true, Actionable: true},
	{ID: "saved_state_cleanup", Group: GroupUser, Actionable: true},
	{ID: "fix_broken_configs", Group: GroupUser, Actionable: true},
	{ID: "network_optimization", Group: GroupAdmin, Actionable: true},
	{ID: "sqlite_vacuum", Group: GroupUser, Default: true, Actionable: true},
	{ID: "prevent_network_dsstore", Group: GroupUser, Default: true, Actionable: true},
	{ID: "legacy_overrides_audit", Group: GroupUser, Default: true, Actionable: true},
	{ID: "network_stack_optimize", Group: GroupAdmin, Actionable: true},
	{ID: "disk_permissions_repair", Group: GroupAdmin, Actionable: true},
	{ID: "spotlight_index_optimize", Group: GroupAdmin, Actionable: true},
	{ID: "spotlight_orphan_rules_cleanup", Group: GroupUser, Default: true, Actionable: true},
	{ID: "periodic_maintenance", Group: GroupAdmin, Actionable: true},
	{ID: "shared_file_list_repair", Group: GroupUser, Actionable: true},
	{ID: "disk_verify", Group: GroupAudit, Actionable: true},
	{ID: "login_items_audit", Group: GroupAudit, Actionable: false},
	{ID: "quarantine_cleanup", Group: GroupUser, Actionable: true},
	{ID: "launch_agents_cleanup", Group: GroupAudit, Actionable: false},
	{ID: "notification_cleanup", Group: GroupUser, Actionable: true},
	{ID: "coreduet_cleanup", Group: GroupUser, Actionable: true},
	{ID: "memory_purge", Group: GroupAdmin, Actionable: true},
	{ID: "eject_stale_disk_images", Group: GroupUser, Actionable: true},
	{ID: "broken_command_links_audit", Group: GroupAudit, Actionable: false},
	{ID: "dead_app_registrations_cleanup", Group: GroupUser, Actionable: true},
}

// Tasks 返回 catalog 的副本。
func Tasks() []Task {
	return append([]Task(nil), catalog...)
}

// TaskByID 按 ID 找任务。
func TaskByID(id string) (Task, bool) {
	for _, task := range catalog {
		if task.ID == id {
			return task, true
		}
	}
	return Task{}, false
}

// Order 过滤出可执行且 ready 的项，非管理员在前、管理员在后，组内保持 catalog 顺序。
func Order(checks []Check) []Check {
	index := make(map[string]int, len(catalog))
	for i, task := range catalog {
		index[task.ID] = i
	}
	var direct, admin []Check
	for _, c := range checks {
		if !c.Task.Actionable || c.Status != StatusReady {
			continue
		}
		if c.Task.Group == GroupAdmin {
			admin = append(admin, c)
		} else {
			direct = append(direct, c)
		}
	}
	byCatalog := func(list []Check) {
		sort.SliceStable(list, func(i, j int) bool {
			a, aok := index[list[i].Task.ID]
			b, bok := index[list[j].Task.ID]
			if !aok || !bok {
				return false
			}
			return a < b
		})
	}
	byCatalog(direct)
	byCatalog(admin)
	return append(direct, admin...)
}
