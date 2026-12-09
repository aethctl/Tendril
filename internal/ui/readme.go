package ui

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/image/draw"
	"golang.org/x/net/html"
)

type readmeImage struct{ source, alt, width, caption string }
type readmeAsset struct {
	image   paint.ImageOp
	size    image.Point
	loading bool
	err     string
}

var readmeMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(goldhtml.WithUnsafe()))

func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// HTML is parsed as data, never executed or handed to a browser.
func parseRichReadme(src string) []mdBlock {
	var rendered bytes.Buffer
	if err := readmeMarkdown.Convert([]byte(src), &rendered); err != nil {
		return parseMarkdown(src)
	}
	doc, err := html.Parse(&rendered)
	if err != nil {
		return parseMarkdown(src)
	}
	var blocks []mdBlock
	var walk func(*html.Node)
	var contents func(*html.Node, *strings.Builder, *[]readmeImage)
	contents = func(n *html.Node, t *strings.Builder, imgs *[]readmeImage) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "iframe", "object", "video", "source":
				return
			case "img":
				if u := nodeAttr(n, "src"); u != "" {
					*imgs = append(*imgs, readmeImage{source: u, alt: nodeAttr(n, "alt"), width: nodeAttr(n, "width")})
				}
				return
			case "br":
				t.WriteString("\n")
				return
			}
		}
		if n.Type == html.TextNode {
			t.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			contents(c, t, imgs)
		}
	}
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			if s := strings.TrimSpace(n.Data); s != "" {
				blocks = append(blocks, mdBlock{kind: mdPara, text: s})
			}
			return
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "iframe", "object", "head", "video", "source":
				return
			case "hr":
				blocks = append(blocks, mdBlock{kind: mdRule})
				return
			case "pre":
				var t strings.Builder
				var imgs []readmeImage
				contents(n, &t, &imgs)
				b := mdBlock{kind: mdCode, lines: strings.Split(strings.TrimSuffix(t.String(), "\n"), "\n")}
				if c := n.FirstChild; c != nil {
					b.lang = strings.TrimPrefix(nodeAttr(c, "class"), "language-")
				}
				blocks = append(blocks, b)
				return
			case "table":
				var t strings.Builder
				var imgs []readmeImage
				contents(n, &t, &imgs)
				if len(imgs) > 0 {
					var visit func(*html.Node)
					visit = func(x *html.Node) {
						if x.Type == html.ElementNode && x.Data == "tr" {
							var rowImages []readmeImage
							for c := x.FirstChild; c != nil; c = c.NextSibling {
								if c.Type != html.ElementNode || (c.Data != "td" && c.Data != "th") {
									continue
								}
								var label strings.Builder
								var cellImages []readmeImage
								contents(c, &label, &cellImages)
								for _, im := range cellImages {
									im.caption = strings.TrimSpace(label.String())
									rowImages = append(rowImages, im)
								}
							}
							if len(rowImages) > 0 {
								blocks = append(blocks, mdBlock{kind: mdImages, images: rowImages, imageCols: len(rowImages)})
							}
							return
						}
						for c := x.FirstChild; c != nil; c = c.NextSibling {
							visit(c)
						}
					}
					visit(n)
					return
				}
				var rows []string
				var visit func(*html.Node)
				visit = func(x *html.Node) {
					if x.Type == html.ElementNode && x.Data == "tr" {
						var cells []string
						for c := x.FirstChild; c != nil; c = c.NextSibling {
							if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
								var v strings.Builder
								var dummy []readmeImage
								contents(c, &v, &dummy)
								cells = append(cells, strings.TrimSpace(v.String()))
							}
						}
						if len(cells) > 0 {
							rows = append(rows, strings.Join(cells, "\x1f"))
						}
						return
					}
					for c := x.FirstChild; c != nil; c = c.NextSibling {
						visit(c)
					}
				}
				visit(n)
				if len(rows) > 0 {
					blocks = append(blocks, mdBlock{kind: mdTable, lines: rows})
				}
				return
			case "p", "h1", "h2", "h3", "h4", "h5", "h6", "li", "blockquote", "a", "img", "picture":
				var t strings.Builder
				var imgs []readmeImage
				contents(n, &t, &imgs)
				b := mdBlock{kind: mdPara, text: strings.TrimSpace(t.String())}
				switch n.Data {
				case "li":
					b.kind, b.ordinal = mdItem, "•"
				case "blockquote":
					b.kind = mdQuote
				case "h1", "h2", "h3", "h4", "h5", "h6":
					b.kind, b.level = mdHeading, int(n.Data[1]-'0')
				}
				if b.text != "" {
					blocks = append(blocks, b)
				}
				if len(imgs) > 0 {
					blocks = append(blocks, mdBlock{kind: mdImages, images: imgs})
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return blocks
}

func resolveReadmeImage(source, readmePath string) (string, bool, error) {
	u, err := url.Parse(strings.TrimSpace(source))
	if err != nil {
		return "", false, err
	}
	if u.IsAbs() {
		if u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return "", false, fmt.Errorf("unsupported image URL")
		}
		return u.String(), false, nil
	}
	if u.Host != "" || u.Path == "" {
		return "", false, fmt.Errorf("unsupported image path")
	}
	p := path.Clean(path.Join(path.Dir(readmePath), u.Path))
	if strings.HasPrefix(u.Path, "/") {
		p = path.Clean(strings.TrimPrefix(u.Path, "/"))
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false, fmt.Errorf("image outside repository")
	}
	return strings.TrimPrefix(p, "/"), true, nil
}

const maxReadmeAsset = 12 << 20

type boundedImageBuffer struct{ bytes.Buffer }

func (b *boundedImageBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxReadmeAsset {
		return 0, fmt.Errorf("image exceeds 12 MB")
	}
	return b.Buffer.Write(p)
}

func publicIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}

var readmeHTTP = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if publicIP(ip.IP) {
					return (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				}
			}
			return nil, fmt.Errorf("non-public image host")
		},
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.User != nil || len(via) >= 5 {
			return fmt.Errorf("unsafe image redirect")
		}
		return nil
	},
}

func loadReadmeAsset(ctx context.Context, c *gh.Client, slug, ref, readmePath, source string) (image.Image, error) {
	u, relative, err := resolveReadmeImage(source, readmePath)
	if err != nil {
		return nil, err
	}
	var data boundedImageBuffer
	if relative {
		err = c.ReadAsset(ctx, slug, u, ref, &data)
	} else {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if e != nil {
			return nil, e
		}
		resp, e := readmeHTTP.Do(req)
		if e != nil {
			return nil, e
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("image HTTP %d", resp.StatusCode)
		}
		_, err = io.Copy(&data, resp.Body)
	}
	if err != nil {
		return nil, err
	}
	raw := data.Bytes()
	if bytes.Contains(bytes.TrimSpace(raw[:min(len(raw), 512)]), []byte("<svg")) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		w, h := svgDimensions(raw)
		cmd := exec.CommandContext(ctx, "rsvg-convert", "--keep-aspect-ratio", "--width", strconv.Itoa(w), "--height", strconv.Itoa(h))
		cmd.Stdin = bytes.NewReader(raw)
		var converted boundedImageBuffer
		cmd.Stdout = &converted
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("SVG renderer unavailable or image invalid")
		}
		raw = converted.Bytes()
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return nil, fmt.Errorf("image dimensions exceed limit")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx() > 1600 || b.Dy() > 1600 {
		scale := min(1600.0/float64(b.Dx()), 1600.0/float64(b.Dy()))
		dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	return img, nil
}

func svgDimensions(raw []byte) (int, int) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "svg" {
			continue
		}
		w, h := 0.0, 0.0
		for _, a := range el.Attr {
			v, _ := strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
			switch a.Name.Local {
			case "width":
				w = v
			case "height":
				h = v
			}
		}
		if w <= 0 || h <= 0 {
			for _, a := range el.Attr {
				if a.Name.Local == "viewBox" {
					fields := strings.Fields(strings.ReplaceAll(a.Value, ",", " "))
					if len(fields) == 4 {
						w, _ = strconv.ParseFloat(fields[2], 64)
						h, _ = strconv.ParseFloat(fields[3], 64)
					}
				}
			}
		}
		if w > 0 && h > 0 {
			scale := min(1.0, 1600/w, 1600/h)
			return max(1, int(w*scale)), max(1, int(h*scale))
		}
		break
	}
	return 1600, 1600
}

func (m *markdownView) setReadme(src, slug, ref, file string) {
	m.src, m.slug, m.ref, m.file = src, slug, ref, file
	m.blocks = parseRichReadme(src)
	m.assets = map[string]*readmeAsset{}
}

func (m *markdownView) imageBlock(gtx C, a *App, imgs []readmeImage, columns int) D {
	th := a.th
	if m.assets == nil {
		m.assets = map[string]*readmeAsset{}
	}
	for _, item := range imgs {
		if m.assets[item.source] != nil {
			continue
		}
		e := &readmeAsset{loading: true}
		m.assets[item.source] = e
		slug, ref, file, source := m.slug, m.ref, m.file, item.source
		client := a.gh
		a.task("readme-image:"+slug+":"+ref+":"+source, func(ctx context.Context) (func(), error) {
			ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			img, err := loadReadmeAsset(ctx, client, slug, ref, file, source)
			return func() {
				e.loading = false
				if err != nil {
					e.err = err.Error()
					return
				}
				e.size = img.Bounds().Size()
				e.image = paint.NewImageOp(img)
			}, nil
		})
	}
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(8)
	x, y, rowH := 0, 0, 0
	for _, item := range imgs {
		e := m.assets[item.source]
		w, h := gtx.Dp(140), gtx.Dp(24)
		if !e.loading && e.err == "" && e.size.X > 0 {
			w = min(width, e.size.X)
			if n, err := strconv.Atoi(item.width); err == nil && n > 0 {
				w = min(width, gtx.Dp(unitDp(n)))
			}
			if strings.HasSuffix(item.width, "%") {
				if pct, err := strconv.Atoi(strings.TrimSuffix(item.width, "%")); err == nil && pct > 0 {
					w = min(width, width*min(pct, 100)/100)
				}
			}
			if columns > 0 {
				w = max(1, (width-(columns-1)*gap)/columns)
			}
			h = max(1, w*e.size.Y/max(1, e.size.X))
		} else if columns > 0 {
			w = max(1, (width-(columns-1)*gap)/columns)
			h = max(1, w*9/16)
		}
		if x > 0 && x+w > width {
			x = 0
			y += rowH + gap
			rowH = 0
		}
		g := gtx
		g.Constraints = layout.Exact(image.Pt(max(1, w), max(1, h)))
		st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		if e.loading || e.err != "" {
			fillCut(g, th, image.Rect(0, 0, w, h), th.Cut.Small, th.R.Field)
			msg := "Loading image…"
			if e.err != "" {
				msg = "Image unavailable"
				if item.alt != "" {
					msg = item.alt
				}
			}
			layout.Center.Layout(g, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, msg) })
		} else {
			widget.Image{Src: e.image, Fit: widget.Contain}.Layout(g)
		}
		st.Pop()
		if item.caption != "" {
			cg := gtx
			cg.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Dp(40))}
			d, c := lift(cg, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, item.caption) })
			place(gtx, image.Pt(x, y+h+gtx.Dp(3)), c)
			h += d.Size.Y + gtx.Dp(3)
		}
		rowH = max(rowH, h)
		x += w + gap
	}
	return D{Size: image.Pt(width, y+rowH+gap)}
}
