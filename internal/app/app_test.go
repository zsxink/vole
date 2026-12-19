// SPDX-License-Identifier: GPL-3.0-only

package app

import (
	"context"
	"testing"
	"time"

	corestatus "vole/internal/core/status"
)

type fakeSource struct {
	frames []corestatus.Snapshot
}

func (f *fakeSource) Watch(ctx context.Context, _ time.Duration, emit func(corestatus.Snapshot)) error {
	for _, s := range f.frames {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		emit(s)
	}
	return ctx.Err()
}

func TestFirstSnapshotWaitsForFullFrame(t *testing.T) {
	src := &fakeSource{frames: []corestatus.Snapshot{
		{Host: "mac", Model: ""},
		{Host: "mac", Model: "MacBook Pro", Chip: "Apple M5", OS: "macOS 27.3"},
		{Host: "mac", Model: "third"},
	}}
	got, err := firstSnapshot(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "MacBook Pro" {
		t.Fatalf("Model = %q, want full frame", got.Model)
	}
}

// 共享源先回放上一帧完整缓存，随后来的快速帧不该覆盖它。
func TestFirstSnapshotKeepsCachedFullFrame(t *testing.T) {
	src := &fakeSource{frames: []corestatus.Snapshot{
		{Host: "mac", Model: "MacBook Pro"},
		{Host: "mac", Model: ""},
	}}
	got, err := firstSnapshot(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "MacBook Pro" {
		t.Fatalf("Model = %q, want cached full frame", got.Model)
	}
}

func TestFirstSnapshotFallsBackWithoutFullFrame(t *testing.T) {
	src := &fakeSource{frames: []corestatus.Snapshot{{Host: "a"}, {Host: "b"}, {Host: "c"}, {Host: "d"}}}
	got, err := firstSnapshot(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "c" {
		t.Fatalf("Host = %q, want third frame", got.Host)
	}
}

func TestFirstSnapshotFallsBackToSingleFrame(t *testing.T) {
	src := &fakeSource{frames: []corestatus.Snapshot{{Host: "mac", Model: ""}}}
	got, err := firstSnapshot(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "mac" {
		t.Fatalf("Host = %q", got.Host)
	}
}
