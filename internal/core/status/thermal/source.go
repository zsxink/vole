package thermal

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

// Wrap 返回一个在每帧上叠加 HID 温度的数据源。
func Wrap(src status.Source) status.Source { return wrapWith(src, Shared()) }

func wrapWith(src status.Source, r reader) status.Source { return &source{src: src, r: r} }

func (s *source) Watch(ctx context.Context, interval time.Duration, emit func(status.Snapshot)) error {
	return s.src.Watch(ctx, interval, func(snap status.Snapshot) {
		apply(s.r.Read(), &snap.Thermal)
		emit(snap)
	})
}

func apply(r Reading, t *status.Thermal) {
	if r.CPU > 0 {
		t.CPUTemp = r.CPU
	}
	if r.Disk > 0 {
		t.DiskTemp = r.Disk
	}
	if t.BatteryTemp == 0 && r.Battery > 0 {
		t.BatteryTemp = r.Battery
	}
}
