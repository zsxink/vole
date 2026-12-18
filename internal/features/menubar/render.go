package menubar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	statusHeight       = 36 // 18pt @2x
	statusIconSize     = 32 // 16pt @2x
	statusValueSize    = 18 // 9pt @2x（网速）
	statusBigValueSize = 20 // 10pt @2x（CPU 占用、CPU 温度、内存占用）
	statusLabelSize    = 14 // 7pt @2x
	statusGap          = 2
	statusPad          = 2
	statusSepWidth     = 2
)

// statusBold 用极小的水平偏移再画一遍文字，模拟系统半粗体（SFNS.ttf 是可变字体，opentype 不暴露字重轴）。
var statusBold = fixed.Int26_6(44) // ≈0.69px @2x

func measureText(fc font.Face, s string) int {
	if s == "" {
		return 0
	}
	w := font.MeasureString(fc, s).Ceil()
	if statusBold > 0 {
		w += (int(statusBold) + 63) / 64
	}
	return w
}

type faces struct {
	value, big, label font.Face
}

var systemFaces = sync.OnceValues(func() (faces, error) {
	return loadFaces([]string{"/System/Library/Fonts/SFNS.ttf", "/System/Library/Fonts/SFNSMono.ttf"})
})

func loadFaces(paths []string) (faces, error) {
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		ft, err := opentype.Parse(b)
		if err != nil {
			continue
		}
		value, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: statusValueSize, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			continue
		}
		big, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: statusBigValueSize, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			continue
		}
		label, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: statusLabelSize, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			continue
		}
		return faces{value: value, big: big, label: label}, nil
	}
	return faces{}, errors.New("menubar: no usable system font")
}

// renderStatus 画菜单栏图标：Vole 图标 + 竖线 + 双行指标块。blocks 为空返回 nil（清空读数）。
func renderStatus(icon []byte, blocks []block) ([]byte, error) {
	if len(blocks) == 0 {
		return nil, nil
	}
	f, err := systemFaces()
	if err != nil {
		return nil, err
	}
	return renderStatusWith(icon, blocks, f)
}

func renderStatusWith(icon []byte, blocks []block, f faces) ([]byte, error) {
	iconImg, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		return nil, err
	}
	widths := make([]int, len(blocks))
	total := statusPad
	iconW := 0
	if iconImg != nil {
		iconW = statusIconSize
		total += iconW + statusGap + statusSepWidth + statusGap
	}
	for i, b := range blocks {
		tf := f.value
		if b.BigTop {
			tf = f.big
		}
		w := max(measureText(tf, b.Top), measureText(tf, b.StableTop))
		bf := f.label
		if b.BottomValue {
			bf = f.value
		}
		w = max(w, measureText(bf, b.Bottom), measureText(bf, b.StableBottom))
		widths[i] = w
		total += w
		if i < len(blocks)-1 {
			total += statusGap + statusSepWidth + statusGap
		}
	}
	total += statusPad
	img := image.NewRGBA(image.Rect(0, 0, total, statusHeight))
	draw.Draw(img, img.Bounds(), image.Transparent, image.Point{}, draw.Src)
	ink := color.RGBA{0, 0, 0, 255}
	sep := color.RGBA{0, 0, 0, 190}
	drawSep := func(x int) {
		for xx := x; xx < x+statusSepWidth; xx++ {
			for y := 0; y < statusHeight; y++ {
				img.SetRGBA(xx, y, sep)
			}
		}
	}
	drawText := func(s string, fc font.Face, x, baseline int) {
		dot := fixed.Point26_6{X: fixed.I(x), Y: fixed.I(baseline)}
		d := &font.Drawer{Dst: img, Src: image.NewUniform(ink), Face: fc, Dot: dot}
		d.DrawString(s)
		if statusBold > 0 {
			d.Dot = fixed.Point26_6{X: dot.X + statusBold, Y: dot.Y}
			d.DrawString(s)
		}
	}
	x := statusPad
	if iconImg != nil {
		ib := iconImg.Bounds()
		dst := image.Rect(x, (statusHeight-statusIconSize)/2, x+statusIconSize, (statusHeight-statusIconSize)/2+statusIconSize)
		draw.Draw(img, dst, iconImg, ib.Min, draw.Over)
		x += iconW + statusGap
		drawSep(x)
		x += statusSepWidth + statusGap
	}
	for i, b := range blocks {
		w := widths[i]
		tf := f.value
		if b.BigTop {
			tf = f.big
		}
		bf := f.label
		if b.BottomValue {
			bf = f.value
		}
		topW := measureText(tf, b.Top)
		botW := measureText(bf, b.Bottom)
		topX, botX := x+(w-topW)/2, x+(w-botW)/2
		if b.AlignLeft {
			topX, botX = x, x
		}
		topBase := tf.Metrics().CapHeight.Ceil()
		drawText(b.Top, tf, topX, topBase)
		botBase := statusHeight - bf.Metrics().Descent.Ceil()
		drawText(b.Bottom, bf, botX, botBase)
		x += w
		if i < len(blocks)-1 {
			x += statusGap
			drawSep(x)
			x += statusSepWidth + statusGap
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
