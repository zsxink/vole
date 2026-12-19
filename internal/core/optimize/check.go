// SPDX-License-Identifier: GPL-3.0-only

package optimize

import (
	"context"
	"sync"

	"vole/internal/i18n"
)

// CheckAll 并发跑全部 19 项检查，结果按 catalog 顺序返回。
func CheckAll(ctx context.Context, env *Env, opts CheckOptions) ([]Check, error) {
	tasks := Tasks()
	out := make([]Check, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func(i int, task Task) {
			defer wg.Done()
			if opts.Progress != nil {
				opts.Progress(task.ID, false)
			}
			c := Check{Task: task}
			im, ok := impls[task.ID]
			if !ok || im.check == nil {
				c.Status = StatusFailed
				c.Note = i18n.T("任务未实现")
			} else {
				c = im.check(ctx, env)
				c.Task = task
			}
			out[i] = c
			if opts.Progress != nil {
				opts.Progress(task.ID, true)
			}
		}(i, task)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, nil
}
