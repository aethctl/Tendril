package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// renderPNG draws frames headless until the interface is idle, then saves
// the last frame. Motion is reduced, so the frame shows the settled state.
func renderPNG(path string, width, height int, scale float32, frame func(C), idle func() bool, drain func()) error {
	win, err := headless.NewWindow(width, height)
	if err != nil {
		return fmt.Errorf("headless renderer: %w", err)
	}
	defer win.Release()
	var router input.Router
	var ops op.Ops
	now := time.Now()
	for i := 0; i < 40; i++ {
		drain()
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
			Constraints: layout.Exact(image.Pt(width, height)),
			Source:      router.Source(),
		}
		frame(gtx)
		router.Frame(&ops)
		if err := win.Frame(&ops); err != nil {
			return err
		}
		now = now.Add(100 * time.Millisecond)
		if i > 3 && idle() {
			break
		}
		time.Sleep(60 * time.Millisecond)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
