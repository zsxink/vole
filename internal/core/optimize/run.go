// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"fmt"
	"time"

	"vole/internal/core/fsops"
	"vole/internal/i18n"
)

// recheckTimeout 是执行前复核一项任务的预算。
const recheckTimeout = 30 * time.Second

// recheck 在真正执行前重新检查一项任务。
func recheck(ctx context.Context, env *Env, task Task) Check {
	ctx, cancel := context.WithTimeout(ctx, recheckTimeout)
	defer cancel()
	im, ok := impls[task.ID]
	if !ok || im.check == nil {
		return Check{Task: task, Status: StatusFailed, Note: i18n.T("任务未实现")}
	}
	c := im.check(ctx, env)
	c.Task = task
	return c
}

// staleNote 是复核后状态不是 ready 时的跳过原因。
func staleNote(c Check) string {
	if c.Note != "" {
		return c.Note
	}
	return i18n.T("状态已变化")
}

// Run 执行选中的任务：逐项复核、管理器批量执行、写操作日志。
func Run(ctx context.Context, env *Env, checks []Check, opts RunOptions) *Report {
	plan := Order(checks)
	var direct, admin []Check
	for _, c := range plan {
		if c.Task.Group == GroupAdmin {
			admin = append(admin, c)
		} else {
			direct = append(direct, c)
		}
	}
	rep := &Report{}
	log := fsops.NewOpLog(env.LogDir, env.Now())
	log.Line(env.Now(), "optimize", "开始", 0, "", "", fmt.Sprintf("%d 项", len(plan)))
	done := 0
	emit := func(o Outcome) {
		rep.Outcomes = append(rep.Outcomes, o)
		rep.Freed += o.Freed
		log.Line(env.Now(), "optimize", string(o.Status), o.Freed/1024, o.Check.Task.ID, "", o.Note)
		done++
		if opts.Progress != nil {
			opts.Progress(done, len(plan), o)
		}
	}
	canceled := func(c Check) Outcome {
		return Outcome{Check: c, Status: StatusCanceled, Note: i18n.T("用户取消")}
	}

	// 1) 非管理员项逐项复核并执行；当前项做完才响应取消。
	canceledDirect := false
	next := 0
	for ; next < len(direct); next++ {
		c := direct[next]
		if ctx.Err() != nil {
			canceledDirect = true
			break
		}
		itemCtx := context.WithoutCancel(ctx)
		fresh := recheck(itemCtx, env, c.Task)
		if fresh.Status != StatusReady {
			emit(Outcome{Check: fresh, Status: StatusSkipped, Note: staleNote(fresh)})
			continue
		}
		im, ok := impls[c.Task.ID]
		if !ok || im.run == nil {
			emit(Outcome{Check: fresh, Status: StatusFailed, Note: i18n.T("任务未实现")})
			continue
		}
		o := im.run(itemCtx, env, fresh)
		o.Check = fresh
		emit(o)
	}
	if canceledDirect {
		for _, c := range direct[next:] {
			emit(canceled(c))
		}
		for _, c := range admin {
			emit(canceled(c))
		}
		rep.Canceled = true
	} else {
		// 2) 管理员项：先逐项复核并收集脚本片段。
		var ready []Check
		var snippets, ids []string
		canceledAdmin := false
		for i, c := range admin {
			if ctx.Err() != nil {
				for _, r := range ready {
					emit(canceled(r))
				}
				ready, snippets, ids = nil, nil, nil
				for _, rest := range admin[i:] {
					emit(canceled(rest))
				}
				rep.Canceled = true
				canceledAdmin = true
				break
			}
			itemCtx := context.WithoutCancel(ctx)
			fresh := recheck(itemCtx, env, c.Task)
			if fresh.Status != StatusReady {
				emit(Outcome{Check: fresh, Status: StatusSkipped, Note: staleNote(fresh)})
				continue
			}
			im, ok := impls[c.Task.ID]
			if !ok || im.admin == nil {
				emit(Outcome{Check: fresh, Status: StatusFailed, Note: i18n.T("任务未实现")})
				continue
			}
			snippet, err := im.admin(env, fresh)
			if err != nil {
				emit(Outcome{Check: fresh, Status: StatusFailed, Note: err.Error()})
				continue
			}
			ready = append(ready, fresh)
			snippets = append(snippets, snippet)
			ids = append(ids, fresh.Task.ID)
		}
		// 3) 一次管理员授权执行整批。
		if !canceledAdmin && len(ready) > 0 {
			if ctx.Err() != nil {
				for _, c := range ready {
					emit(canceled(c))
				}
				rep.Canceled = true
			} else if out, err := env.RunAdmin(ctx, adminScript(snippets)); err != nil {
				if ctx.Err() != nil {
					for _, c := range ready {
						emit(canceled(c))
					}
					rep.Canceled = true
				} else {
					for _, c := range ready {
						emit(Outcome{Check: c, Status: StatusSkipped, Note: i18n.T("未获得管理员权限（已取消）")})
					}
				}
			} else {
				res := parseAdminOutput(out, ids)
				for _, c := range ready {
					r, ok := res[c.Task.ID]
					if !ok {
						emit(Outcome{Check: c, Status: StatusFailed, Note: i18n.T("没有收到结果")})
						continue
					}
					switch r.status {
					case "OK":
						emit(Outcome{Check: c, Status: StatusApplied})
					case "SKIP":
						emit(Outcome{Check: c, Status: StatusSkipped, Note: adminSkipNote(r.code)})
					default: // FAIL
						emit(Outcome{Check: c, Status: StatusFailed, Note: i18n.T("执行失败")})
					}
				}
			}
		}
	}
	log.Line(env.Now(), "optimize", "结束", rep.Freed/1024, "", "", fmt.Sprintf("释放 %d KB", rep.Freed/1024))
	rep.LogErr = log.Err()
	return rep
}
