package ui

import (
	"embed"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

//go:embed octicons/*.png
var octiconAssets embed.FS

var octiconMasks = map[string]image.Image{}

type octiconKey struct {
	name string
	ink  color.NRGBA
}

var octiconCache = map[octiconKey]paint.ImageOp{}

func octicon(gtx C, name string, size unit.Dp, ink color.NRGBA) D {
	key := octiconKey{name, ink}
	art, ok := octiconCache[key]
	if !ok {
		src := octiconMasks[name]
		if src == nil {
			f, err := octiconAssets.Open("octicons/" + name + ".png")
			if err != nil {
				return D{}
			}
			src, err = png.Decode(f)
			f.Close()
			if err != nil {
				return D{}
			}
			octiconMasks[name] = src
		}
		dst := image.NewRGBA(src.Bounds())
		draw.DrawMask(dst, dst.Bounds(), image.NewUniform(ink), image.Point{}, src, src.Bounds().Min, draw.Src)
		art = paint.NewImageOp(dst)
		if len(octiconCache) >= 128 {
			octiconCache = map[octiconKey]paint.ImageOp{}
		}
		octiconCache[key] = art
	}
	px := gtx.Dp(size)
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return widget.Image{Src: art, Fit: widget.Contain}.Layout(gtx)
}
