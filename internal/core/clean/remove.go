// SPDX-License-Identifier: GPL-3.0-only
// 删前复核的做法参考自 tw93/Mole bin/clean.sh safe_clean_guarded（:1498）和 lib/core/file_ops.sh safe_remove（:1473）
// （commit 6d1af75，GPL-3.0），用 Go 重写。

package clean

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"vole/internal/core/leftovers"
	"vole/internal/i18n"
)

// Status 是一项的处理结果。
type Status string

const (
	StatusDone     Status = "已清理"
	StatusWould    Status = "将清理" // dry-run
	StatusSkipped  Status = "跳过"
	StatusFailed   Status = "失败"
	StatusCanceled Status = "已取消"
)

// Outcome 是一项的处理结果。
type Outcome struct {
	Item   Item
	Status Status
	Reason string
	Freed  int64 // 实际释放的字节（删除前后大小之差；移到废纸篓时为 0，空间还在废纸篓里）
}

// RunOptions 控制一次删除。
type RunOptions struct {
	DryRun   bool                             // 只做全部检查，不删
	Progress func(done, total int, o Outcome) // 每处理完一项回调一次（在调用 Run 的 goroutine 上）
}

// RunReport 是一次删除的结果。
type RunReport struct {
	Outcomes []Outcome
	Freed    int64
	Canceled bool
	LogErr   error // 操作日志写失败（不影响删除）
}

// Run 按清单逐项删除。只处理传进来的项（必须来自 Scan，用户确认过）；每一项删之前：
//  1. 用同一条规则重新选一遍候选，这一项必须仍在其中（路径、删除方式、工具命令都一致）——仍符合规则；
//  2. 重新校验路径（家目录内、非关键路径、上级目录不是 symlink、不在保护名单和白名单）；
//  3. 比对 dev/inode 和文件类型，和扫描时不一致就跳过（路径被替换了）；
//  4. 重新取进程快照，相关 app 在运行或判断不了就跳过；
//  5. 项的附加路径（Extra）也会重新校验路径并比对 dev/inode，随主路径一起删除或移到废纸篓。
//
// ctx 取消后，当前这一项做完就停，剩下的标为「已取消」；已删的无法回滚。单项出错只记下原因，继续下一项。
func Run(ctx context.Context, env *Env, items []Item, opts RunOptions) *RunReport {
	rep := &RunReport{}
	log := newOpLog(env)
	action := "clean"
	if opts.DryRun {
		action = "dry-run"
	}
	log.Line(env.Now(), action, "开始", 0, "", "", fmt.Sprintf("%d 项", len(items)))
	eligible := map[string]map[string]Candidate{}
	for i, it := range items {
		if ctx.Err() != nil {
			for _, rest := range items[i:] {
				o := Outcome{Item: rest, Status: StatusCanceled, Reason: i18n.T("用户取消")}
				rep.Outcomes = append(rep.Outcomes, o)
				log.Line(env.Now(), action, string(o.Status), rest.Size/1024, rest.RuleID, rest.Path, o.Reason)
			}
			rep.Canceled = true
			break
		}
		o := runOne(ctx, env, it, opts.DryRun, eligible)
		rep.Outcomes = append(rep.Outcomes, o)
		rep.Freed += o.Freed
		log.Line(env.Now(), action, string(o.Status), it.Size/1024, it.RuleID, it.Path, o.Reason)
		if opts.Progress != nil {
			opts.Progress(i+1, len(items), o)
		}
	}
	log.Line(env.Now(), action, "结束", rep.Freed/1024, "", "", fmt.Sprintf("释放 %d KB", rep.Freed/1024))
	rep.LogErr = log.Err()
	return rep
}

func workOf(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// candidateKey 是候选在规则内的唯一键：有 Key 用 Key，否则用 Path。
func candidateKey(c Candidate) string {
	if c.Key != "" {
		return c.Key
	}
	return c.Path
}

func runOne(ctx context.Context, env *Env, it Item, dry bool, eligible map[string]map[string]Candidate) Outcome {
	skip := func(reason string) Outcome { return Outcome{Item: it, Status: StatusSkipped, Reason: reason} }
	rule, ok := ruleByID(it.RuleID)
	if !ok {
		return skip(i18n.T("未知规则"))
	}
	if it.Blocked != "" {
		return skip(it.Blocked)
	}

	// 1. 仍符合规则
	cands, ok := eligible[rule.ID]
	// Custom 规则依赖外部状态（如已安装 app 列表），每项删前重新算，不缓存整批结果
	if !ok || rule.Custom != nil {
		list, err := candidates(ctx, env, rule)
		if err != nil {
			return skip(i18n.T("无法确认是否仍符合规则：") + err.Error())
		}
		cands = map[string]Candidate{}
		for _, c := range list {
			cands[candidateKey(c)] = c
		}
		if rule.Custom == nil {
			eligible[rule.ID] = cands
		}
	}
	key := it.Path
	if it.Key != "" {
		key = it.Key
	}
	c, ok := cands[key]
	if !ok {
		// 同包另一个 receipt 的 pkgutil --forget 会把 .bom/.plist 一起删掉：文件已经不在就算已清理，
		// 不算「不再符合规则」的跳过。
		if filepath.IsAbs(it.Path) {
			if _, err := os.Lstat(it.Path); errors.Is(err, fs.ErrNotExist) {
				return Outcome{Item: it, Status: StatusDone, Reason: i18n.T("已经不存在")}
			}
		}
		return skip(i18n.T("不再符合规则（可能已被删除或已经变化）"))
	}
	if c.Blocked != "" {
		return skip(c.Blocked)
	}
	if c.Target != it.Target || !slices.Equal(c.Command, it.Command) || c.Key != it.Key || c.Path != it.Path {
		return skip(i18n.T("清理方式和扫描时不一致"))
	}
	if !c.ModTime.IsZero() && !it.ModTime.IsZero() && !c.ModTime.Equal(it.ModTime) {
		return skip(i18n.T("扫描后会话有更新"))
	}
	if !slices.Equal(c.Extra, extraPaths(it.Extra)) {
		return skip(i18n.T("清理方式和扫描时不一致"))
	}
	if c.NeedsAdmin != it.NeedsAdmin || c.LaunchLabel != it.LaunchLabel || c.PackageID != it.PackageID {
		return skip(i18n.T("清理方式和扫描时不一致"))
	}

	// 系统级残留走管理员清理：不适用家目录校验，交给 leftovers.Clean 再校验路径。
	if it.NeedsAdmin {
		id, _, err := identityOf(it.Path)
		if err != nil {
			return skip(i18n.T("已经不存在"))
		}
		if id != it.Ident {
			return skip(i18n.T("扫描后路径被替换成了别的文件或目录"))
		}
		if dry {
			return Outcome{Item: it, Status: StatusWould, Reason: i18n.T("需要管理员权限")}
		}
		roots := leftovers.DefaultRoots()
		if env.LeftoverRoots != nil {
			roots = *env.LeftoverRoots
		}
		lenv := &leftovers.Env{Home: env.Home, Roots: roots, Now: env.Now, RunAdmin: env.RunAdmin}
		res := leftovers.Clean(workOf(ctx), lenv, []leftovers.Item{{Path: it.Path, Admin: true, LaunchLabel: it.LaunchLabel, PackageID: it.PackageID, Ident: it.Ident}})
		if len(res) != 1 || !res[0].OK {
			reason := "清理失败"
			if len(res) == 1 && res[0].Reason != "" {
				reason = res[0].Reason
			}
			return Outcome{Item: it, Status: StatusFailed, Reason: reason}
		}
		return Outcome{Item: it, Status: StatusDone, Reason: i18n.T("已移到废纸篓")}
	}

	// 2. 路径校验；「删内容、留目录」的根目录不查名字，子项逐个查
	if err := validatePath(it.Path, env, it.Target == Whole && !rule.AnyName); err != nil {
		return skip(err.Error())
	}

	// 3. 身份
	id, _, err := identityOf(it.Path)
	if err != nil {
		return skip(i18n.T("已经不存在"))
	}
	if id != it.Ident {
		return skip(i18n.T("扫描后路径被替换成了别的文件或目录"))
	}
	for _, ex := range it.Extra {
		if err := validatePath(ex.Path, env, true); err != nil {
			return skip(err.Error())
		}
		exID, _, err := identityOf(ex.Path)
		if err != nil {
			return skip(i18n.T("已经不存在"))
		}
		if exID != ex.Ident {
			return skip(i18n.T("扫描后路径被替换成了别的文件或目录"))
		}
	}

	// 4. 进程（每项都重新取快照）
	snap, snapErr := env.Processes(ctx)
	if b := guardReason(rule, c, snap, snapErr); b.reason != "" {
		return skip(b.reason)
	}
	if rule.BundleGuard {
		b, uncertain := ownerReason(ownerName(rule, it.Path), snap, snapErr)
		if b.reason != "" {
			return skip(b.reason)
		}
		// 判断不了的项：只有扫描时就标了「需确认」、用户仍然勾了才清；扫描后才变得判断不了的跳过
		if uncertain && !it.Uncertain {
			return skip(i18n.T("无法确认是否有 app 正在用它"))
		}
	}

	if rule.PreDelete != nil {
		if r := rule.PreDelete(ctx, env, it.Path); r != "" {
			return skip(r)
		}
	}

	if dry {
		reason := it.Disposal.String()
		if len(it.Command) > 0 {
			reason = i18n.T("运行 ") + strings.Join(it.Command, " ")
		} else if it.Target == Contents {
			reason += i18n.T("（目录里的全部内容，保留目录本身）")
		}
		return Outcome{Item: it, Status: StatusWould, Reason: reason}
	}

	if rule.Delete != nil {
		o := rule.Delete(workOf(ctx), env, it)
		o.Item = it
		return o
	}

	// 当前这一项一旦开始就做完，不响应取消（取消在项与项之间生效）
	work := workOf(ctx)
	switch {
	case len(it.Command) > 0:
		return runTool(work, env, rule, it)
	case it.Disposal == ToTrash:
		// 先移附加路径再移主路径：MoveToTrash 会重新校验路径，Claude 同名目录的例外要求旁边的 .jsonl 还在
		for _, ex := range it.Extra {
			if err := MoveToTrash(work, env, ex.Path); err != nil {
				return Outcome{Item: it, Status: StatusFailed, Reason: reasonOf(err)}
			}
		}
		if err := MoveToTrash(work, env, it.Path); err != nil {
			return Outcome{Item: it, Status: StatusFailed, Reason: reasonOf(err)}
		}
		return Outcome{Item: it, Status: StatusDone, Reason: i18n.T("已移到废纸篓")}
	case it.Target == Whole:
		if err := removeAllWritable(it.Path); err != nil {
			return failed(work, it, err)
		}
		for _, ex := range it.Extra {
			if err := removeAllWritable(ex.Path); err != nil {
				return failed(work, it, err)
			}
		}
		return Outcome{Item: it, Status: StatusDone, Freed: it.Size}
	default:
		return removeContents(work, env, rule, it)
	}
}

// removeContents 删除目录里的每个子项（保留目录本身）：子项逐个校验，symlink 只删链接本身，不跟进去。
func removeContents(ctx context.Context, env *Env, rule *Rule, it Item) Outcome {
	entries, err := os.ReadDir(it.Path)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return Outcome{Item: it, Status: StatusSkipped, Reason: i18n.T("需要完全磁盘访问")}
		}
		return Outcome{Item: it, Status: StatusFailed, Reason: err.Error()}
	}
	var failedN, protectedN int
	var firstErr error
	var permFailed []string
	for _, e := range entries {
		p := filepath.Join(it.Path, e.Name())
		if err := validatePath(p, env, !rule.AnyName); err != nil {
			protectedN++
			continue
		}
		info, err := os.Lstat(p)
		if err != nil {
			continue // 已经没了
		}
		if info.Mode()&os.ModeSymlink != 0 {
			err = os.Remove(p) // 只删链接本身
			if errors.Is(err, fs.ErrPermission) && makeWritable(it.Path) == nil {
				err = os.Remove(p)
			}
		} else {
			// 只读目录（如 dotslash 解压出的工具）：给属主是自己的目录加写权限再删；项本身的目录也允许改
			err = removeAllWritable(p, it.Path)
		}
		if err != nil {
			failedN++
			if firstErr == nil {
				firstErr = err
			}
			if errors.Is(err, fs.ErrPermission) {
				permFailed = append(permFailed, p)
			}
		}
	}
	// 废纸篓里可能有管理员清理移进来的 root 属主目录：普通权限删不掉，用一次管理员权限再删。
	if len(permFailed) > 0 && rule.AdminOnPermission && env.RunAdmin != nil {
		if _, err := env.RunAdmin(ctx, adminRemoveScript(permFailed)); err == nil {
			for _, p := range permFailed {
				if _, statErr := os.Lstat(p); errors.Is(statErr, fs.ErrNotExist) {
					failedN--
				}
			}
			if failedN == 0 {
				firstErr = nil
			}
		}
	}
	after, _ := diskUsage(ctx, it.Path)
	o := Outcome{Item: it, Status: StatusDone, Freed: max(it.Size-after, 0)}
	var notes []string
	if protectedN > 0 {
		notes = append(notes, fmt.Sprintf(i18n.T("%d 个受保护的子项没有删"), protectedN))
	}
	if failedN > 0 {
		o.Status = StatusFailed
		notes = append(notes, fmt.Sprintf(i18n.T("%d 个子项删除失败：%s"), failedN, reasonOf(firstErr)))
	}
	o.Reason = strings.Join(notes, i18n.T("；"))
	return o
}

// adminRemoveScript 生成用管理员权限删除这些路径的脚本（调用方已通过路径校验）。
func adminRemoveScript(paths []string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	for _, p := range paths {
		b.WriteString("/bin/rm -rf " + shellQuote(p) + " >/dev/null 2>&1 || true\n")
	}
	b.WriteString("exit 0\n")
	return b.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// runTool 调工具自带的清理命令；释放量 = 扫描时大小 - 清理后大小。
func runTool(ctx context.Context, env *Env, rule *Rule, it Item) Outcome {
	timeout := 2 * time.Minute
	if rule.Tool != nil && rule.Tool.Timeout > 0 {
		timeout = rule.Tool.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := env.Run(ctx, it.Command[0], it.Command[1:]...)
	// 释放量 = 前后之差；能估算的工具（uv）前后都用估算值，口径一致
	after, _ := diskUsage(context.WithoutCancel(ctx), it.Path)
	if rule.Tool != nil && rule.Tool.Estimate != nil {
		if n, ok := rule.Tool.Estimate(context.WithoutCancel(ctx), it.Path); ok {
			after = n
		}
	}
	freed := max(it.Size-after, 0)
	if err != nil && rule.Tool != nil {
		for _, e := range rule.Tool.Empty {
			if strings.Contains(err.Error(), e) {
				return Outcome{Item: it, Status: StatusDone, Reason: i18n.T("没有可清理的内容"), Freed: freed}
			}
		}
	}
	if err != nil && rule.Tool != nil && rule.GuardReason != "" {
		for _, b := range rule.Tool.Busy {
			if strings.Contains(err.Error(), b) {
				return Outcome{Item: it, Status: StatusSkipped, Reason: rule.GuardReason, Freed: freed}
			}
		}
	}
	if err != nil {
		return Outcome{Item: it, Status: StatusFailed, Reason: i18n.T("命令失败：") + err.Error(), Freed: freed}
	}
	return Outcome{Item: it, Status: StatusDone, Freed: freed}
}

func extraPaths(extra []ExtraPath) []string {
	var out []string
	for _, ex := range extra {
		out = append(out, ex.Path)
	}
	return out
}

func failed(ctx context.Context, it Item, err error) Outcome {
	var after int64
	for _, p := range append([]string{it.Path}, extraPaths(it.Extra)...) {
		n, _ := diskUsage(ctx, p)
		after += n
	}
	return Outcome{Item: it, Status: StatusFailed, Reason: reasonOf(err), Freed: max(it.Size-after, 0)}
}

func reasonOf(err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return i18n.T("没有权限")
	case errors.Is(err, fs.ErrNotExist):
		return i18n.T("已经不存在")
	}
	return err.Error()
}
