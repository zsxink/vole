package hw

import (
	"context"
	"time"

	"vole/internal/core/status"
)

type reader interface{ Read() Reading }

type source struct {
	src status.Source
	r   reader
}

// Wrap 返回一个在每帧上叠加 GPU 占用与风扇读数的数据源。
func Wrap(src status.Source) status.Source { return wrapWith(src, Shared()) }

func wrapWith(src status.Source, r reader) status.Source { return &source{src: src, r: r} }

func (s *source) Watch(ctx context.Context, interval time.Duration, emit func(status.Snapshot)) error {
	return s.src.Watch(ctx, interval, func(snap status.Snapshot) {
		apply(s.r.Read(), &snap)
		emit(snap)
	})
}
