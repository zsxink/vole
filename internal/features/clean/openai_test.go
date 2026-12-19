// SPDX-License-Identifier: GPL-3.0-only

package clean

import (
	"testing"
	"time"
)

func TestOpenAITools(t *testing.T) {
	// 首屏直接进入
	h := newHarness(t, &fakeBackend{})
	h.m.OpenAITools()
	h.drain(20 * time.Millisecond)
	if h.m.phase != phaseAIResults || h.m.aiReturn != phaseHome {
		t.Fatalf("首屏应进入 AI 结果页并记住返回首屏：phase=%v return=%v", h.m.phase, h.m.aiReturn)
	}

	// 结果页进入后返回结果页
	h2 := newHarness(t, &fakeBackend{})
	h2.m.res, h2.m.phase = fakeResult(), phaseResults
	h2.m.OpenAITools()
	h2.drain(20 * time.Millisecond)
	if h2.m.phase != phaseAIResults || h2.m.aiReturn != phaseResults {
		t.Fatalf("结果页应进入 AI 结果页并记住返回结果页：phase=%v return=%v", h2.m.phase, h2.m.aiReturn)
	}

	// 扫描中：先取消扫描再进入
	gate := make(chan struct{})
	h3 := newHarness(t, &fakeBackend{scanGate: gate})
	h3.m.startScan()
	if h3.m.phase != phaseScanning {
		t.Fatalf("应处于扫描中：%v", h3.m.phase)
	}
	h3.m.OpenAITools()
	h3.drain(20 * time.Millisecond)
	if h3.m.phase != phaseAIResults || h3.m.aiReturn != phaseHome {
		t.Fatalf("扫描中应取消扫描并进入 AI 结果页：phase=%v return=%v", h3.m.phase, h3.m.aiReturn)
	}
	close(gate)

	// AI 阶段/清理阶段无操作
	h4 := newHarness(t, &fakeBackend{})
	h4.m.phase = phaseAIScanning
	h4.m.OpenAITools()
	if h4.m.phase != phaseAIScanning {
		t.Fatalf("AI 扫描中不应重复进入：%v", h4.m.phase)
	}
	h4.m.phase = phaseAIResults
	h4.m.OpenAITools()
	if h4.m.phase != phaseAIResults {
		t.Fatalf("AI 结果页应无操作：%v", h4.m.phase)
	}
	h4.m.phase = phaseCleaning
	h4.m.OpenAITools()
	if h4.m.phase != phaseCleaning {
		t.Fatalf("清理中应无操作：%v", h4.m.phase)
	}
	h4.m.phase = phaseDone
	h4.m.OpenAITools()
	if h4.m.phase != phaseDone {
		t.Fatalf("完成页应无操作：%v", h4.m.phase)
	}
}
