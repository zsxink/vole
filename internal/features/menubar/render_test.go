package menubar

import (
	"bytes"
	"image/png"
	"testing"
)

func TestRenderStatus(t *testing.T) {
	if _, err := systemFaces(); err != nil {
		t.Skip("no system font")
	}
	if statusLabelSize >= statusValueSize {
		t.Fatalf("label font should be smaller: %d vs %d", statusLabelSize, statusValueSize)
	}
	blocks := blocksFor([]string{"net-both", "cpu-usage", "cpu-temp", "mem"}, readoutReading{
		NetDown: 300e3, NetUp: 1.2e6, NetOK: true, CPUPercent: 12, CPUTemp: 37, MemPercent: 63,
	})
	pngBytes, err := renderStatus(TrayIcon, blocks)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dy() != statusHeight {
		t.Fatalf("height=%d, want %d", img.Bounds().Dy(), statusHeight)
	}
	if img.Bounds().Dx() <= statusIconSize {
		t.Fatalf("width=%d too small", img.Bounds().Dx())
	}
	// 竖线贯穿整高、2px 宽；数量 = 块数（图标后 1 条 + 块间 n-1 条）。
	sepCols := 0
	for x := 0; x < img.Bounds().Dx(); x++ {
		ok := true
		for y := 0; y < statusHeight; y++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a == 0 {
				ok = false
				break
			}
		}
		if ok {
			sepCols++
		}
	}
	if sepCols != 2*len(blocks) {
		t.Fatalf("separator columns=%d, want %d", sepCols, 2*len(blocks))
	}
	// 至少存在文字像素（alpha 非零）
	ink := 0
	for y := 0; y < statusHeight; y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a > 0 {
				ink++
			}
		}
	}
	if ink == 0 {
		t.Fatal("image has no ink")
	}
	// 块更多，宽度应增加
	more := append(blocks, block{Top: "100%", Bottom: "CPU", StableTop: "100%", StableBottom: "CPU"})
	png2, err := renderStatus(TrayIcon, more)
	if err != nil {
		t.Fatal(err)
	}
	img2, _ := png.Decode(bytes.NewReader(png2))
	if img2.Bounds().Dx() <= img.Bounds().Dx() {
		t.Fatalf("more blocks should be wider: %d vs %d", img2.Bounds().Dx(), img.Bounds().Dx())
	}
}

func TestRenderEmptyAndErrors(t *testing.T) {
	if pngBytes, err := renderStatus(TrayIcon, nil); err != nil || pngBytes != nil {
		t.Fatalf("empty blocks: %v %v", pngBytes, err)
	}
	if _, err := loadFaces([]string{"/nonexistent/font.ttf"}); err == nil {
		t.Fatal("missing font should error")
	}
	if _, err := renderStatusWith([]byte("not a png"), []block{{Top: "1", StableTop: "1"}}, faces{}); err == nil {
		t.Fatal("bad icon should error")
	}
}

func TestRenderStatusLineGap(t *testing.T) {
	if _, err := systemFaces(); err != nil {
		t.Skip("no system font")
	}
	blocks := blocksFor([]string{"net-both"}, readoutReading{NetDown: 43500, NetUp: 9200, NetOK: true})
	pngBytes, err := renderStatus(TrayIcon, blocks)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	w := img.Bounds().Dx()
	// 第一条竖线后的列属于网络块。
	blockStart := 0
	for x := 0; x < w; x++ {
		ok := true
		for y := 0; y < statusHeight; y++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a == 0 {
				ok = false
				break
			}
		}
		if ok {
			blockStart = x + 1
			for blockStart < w {
				_, _, _, a := img.At(blockStart, 0).RGBA()
				if a == 0 {
					break
				}
				blockStart++
			}
			blockStart += statusGap
			break
		}
	}
	if blockStart <= 0 || blockStart >= w {
		t.Fatalf("bad block start: %d (width %d)", blockStart, w)
	}
	var runs [][2]int
	start := -1
	for y := 0; y < statusHeight; y++ {
		ink := false
		for x := blockStart; x < w; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a > 0 {
				ink = true
				break
			}
		}
		if ink && start < 0 {
			start = y
		}
		if !ink && start >= 0 {
			runs = append(runs, [2]int{start, y - 1})
			start = -1
		}
	}
	if start >= 0 {
		runs = append(runs, [2]int{start, statusHeight - 1})
	}
	if len(runs) != 2 {
		t.Fatalf("network block rows should be two separate lines, runs=%v", runs)
	}
	if gap := runs[1][0] - runs[0][1] - 1; gap < 2 {
		t.Fatalf("line gap=%d, want >= 2 (runs %v)", gap, runs)
	}
}

func TestRenderStatusBigTop(t *testing.T) {
	if _, err := systemFaces(); err != nil {
		t.Skip("no system font")
	}
	render := func(b block) int {
		pngBytes, err := renderStatus(TrayIcon, []block{b})
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatal(err)
		}
		return img.Bounds().Dx()
	}
	small := render(block{Top: "12%", Bottom: "CPU", StableTop: "100%", StableBottom: "CPU"})
	big := render(block{Top: "12%", Bottom: "CPU", BigTop: true, StableTop: "100%", StableBottom: "CPU"})
	if big <= small {
		t.Fatalf("BigTop should use a larger face: small=%d big=%d", small, big)
	}
}
