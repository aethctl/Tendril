package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

// imageCache loads remote images (avatars) once, scales them to the size
// they are shown at, keeps them on disk for offline use and a bounded set in
// memory. Image hosts never receive the GitHub token.
type imageCache struct {
	a       *App
	dir     string
	entries map[string]*imageEntry
	tick    int
	client  *http.Client
}

type imageEntry struct {
	op      paint.ImageOp
	size    image.Point
	ok      bool
	failed  bool
	pending bool
	used    int
}

const imageMemory = 192

func newImageCache(a *App) *imageCache {
	return &imageCache{a: a, dir: filepath.Join(xdg.CacheDir(), "images"), entries: map[string]*imageEntry{}, client: &http.Client{Timeout: 20 * time.Second}}
}

// get returns the image at px pixels square, starting a load when needed.
func (c *imageCache) get(raw string, px int) (paint.ImageOp, image.Point, bool) {
	if raw == "" {
		return paint.ImageOp{}, image.Point{}, false
	}
	px = max(16, min(px, 256))
	// avatars are served at the requested size
	u := raw
	if strings.Contains(raw, "avatars.githubusercontent.com") {
		if parsed, err := url.Parse(raw); err == nil {
			q := parsed.Query()
			q.Set("s", fmt.Sprint(px))
			parsed.RawQuery = q.Encode()
			u = parsed.String()
		}
	}
	c.tick++
	e, ok := c.entries[u]
	if ok {
		e.used = c.tick
		return e.op, e.size, e.ok
	}
	e = &imageEntry{pending: true, used: c.tick}
	c.entries[u] = e
	c.evict()
	c.a.task("img:"+u, func(ctx context.Context) (func(), error) {
		img, err := c.load(ctx, u, px)
		return func() {
			e.pending = false
			if err != nil {
				e.failed = true
				return
			}
			e.op, e.size, e.ok = paint.NewImageOp(img), img.Bounds().Size(), true
		}, nil
	})
	return paint.ImageOp{}, image.Point{}, false
}

func (c *imageCache) evict() {
	for len(c.entries) > imageMemory {
		oldest, at := "", c.tick+1
		for k, e := range c.entries {
			if !e.pending && e.used < at {
				oldest, at = k, e.used
			}
		}
		if oldest == "" {
			return
		}
		delete(c.entries, oldest)
	}
}

func (c *imageCache) load(ctx context.Context, u string, px int) (image.Image, error) {
	sum := sha256.Sum256([]byte(u))
	path := filepath.Join(c.dir, hex.EncodeToString(sum[:12]))
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("image %d", resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(c.dir, 0o700); err == nil {
			_ = os.WriteFile(path, data, 0o600)
		}
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	if b.Dx() <= px && b.Dy() <= px {
		dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
		return dst, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, px, px*b.Dy()/max(1, b.Dx())))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst, nil
}

// avatar draws a user's picture in a cut square of size dp, registered by
// its hairline; while it loads, the square shows the login's initial.
func (a *App) avatar(gtx C, urlStr, login string, size int) D {
	px := gtx.Dp(unitDp(size))
	r := image.Rect(0, 0, px, px)
	cut := max(2, px/6)
	img, isz, ok := a.images.get(urlStr, px)
	if ok && isz.X > 0 {
		shape := kit.CutPath(gtx.Ops, r, cut, cut, cut, cut)
		st := clip.Outline{Path: shape}.Op().Push(gtx.Ops)
		scale := float32(px) / float32(isz.X)
		t := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(scale, scale))).Push(gtx.Ops)
		img.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		t.Pop()
		st.Pop()
	} else {
		kit.FillCut(gtx.Ops, r, cut, a.th.R.Field)
		initial := "?"
		if login != "" {
			initial = strings.ToUpper(login[:1])
		}
		gtx.Constraints = layoutExact(r.Size())
		centered(gtx, func(gtx C) D { return txt(gtx, a.th, a.th.T.Label, a.th.R.Fg2, initial) })
	}
	return D{Size: r.Size()}
}

var _ = draw.Src
