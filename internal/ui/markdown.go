package ui

import (
	"fmt"
	"image"
	"regexp"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/highlight"
)

// mdKind is a Markdown block.
type mdKind uint8

const (
	mdPara mdKind = iota
	mdHeading
	mdItem
	mdCode
	mdQuote
	mdRule
	mdTable
	mdImages
)

type mdBlock struct {
	kind      mdKind
	level     int // heading level, or list depth
	ordinal   string
	text      string
	lang      string
	lines     []string
	spans     [][]highlight.Span
	images    []readmeImage
	imageCols int
}

var (
	mdLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdRefLink = regexp.MustCompile(`\[([^\]]+)\]\[[^\]]*\]`)
	mdTag     = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	mdEmph    = regexp.MustCompile(`(\*\*|__|~~)(.+?)(\*\*|__|~~)`)
	mdStar    = regexp.MustCompile(`(^|[\s(])[*_]([^*_\s][^*_]*?)[*_]`)
	mdTick    = regexp.MustCompile("`([^`]+)`")
	mdOrdered = regexp.MustCompile(`^(\d+)[.)]\s+`)
	mdComment = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// inline flattens inline markup into readable text: link text stays, the
// markers go.
func inline(s string) string {
	s = mdLink.ReplaceAllStringFunc(s, func(m string) string {
		sub := mdLink.FindStringSubmatch(m)
		if strings.HasPrefix(m, "!") {
			if sub[1] == "" {
				return ""
			}
			return "[" + sub[1] + "]"
		}
		return sub[1]
	})
	s = mdRefLink.ReplaceAllString(s, "$1")
	s = mdTag.ReplaceAllString(s, "")
	s = mdEmph.ReplaceAllString(s, "$2")
	s = mdStar.ReplaceAllString(s, "$1$2")
	s = mdTick.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, `\_`, "_", `\*`, "*").Replace(s)
	return strings.TrimSpace(s)
}

// parseMarkdown splits text into blocks.
func parseMarkdown(src string) []mdBlock {
	src = mdComment.ReplaceAllString(strings.ReplaceAll(src, "\r\n", "\n"), "")
	lines := strings.Split(src, "\n")
	var out []mdBlock
	var para []string
	flush := func() {
		if len(para) > 0 {
			if t := inline(strings.Join(para, " ")); t != "" {
				out = append(out, mdBlock{kind: mdPara, text: t})
			}
			para = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		line := strings.TrimRight(raw, " \t")
		trim := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		switch {
		case trim == "":
			flush()
		case strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~"):
			flush()
			fence := trim[:3]
			b := mdBlock{kind: mdCode, lang: strings.TrimSpace(trim[3:])}
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				b.lines = append(b.lines, strings.TrimRight(lines[i], "\r"))
			}
			if b.lang != "" {
				b.spans = highlight.Lines("x."+langExt(b.lang), b.lines)
			}
			out = append(out, b)
		case strings.HasPrefix(trim, "#"):
			flush()
			level := len(trim) - len(strings.TrimLeft(trim, "#"))
			if level <= 6 {
				out = append(out, mdBlock{kind: mdHeading, level: level, text: inline(strings.Trim(trim[level:], " #"))})
			}
		case trim == "---" || trim == "***" || trim == "___":
			flush()
			out = append(out, mdBlock{kind: mdRule})
		case strings.HasPrefix(trim, ">"):
			flush()
			out = append(out, mdBlock{kind: mdQuote, text: inline(strings.TrimLeft(trim, "> "))})
		case strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") || strings.HasPrefix(trim, "+ "):
			flush()
			text := trim[2:]
			mark := "·"
			if strings.HasPrefix(text, "[ ] ") {
				mark, text = "☐", text[4:]
			} else if strings.HasPrefix(text, "[x] ") || strings.HasPrefix(text, "[X] ") {
				mark, text = "☑", text[4:]
			}
			out = append(out, mdBlock{kind: mdItem, level: indent / 2, ordinal: mark, text: inline(text)})
		case mdOrdered.MatchString(trim):
			flush()
			m := mdOrdered.FindStringSubmatch(trim)
			out = append(out, mdBlock{kind: mdItem, level: indent / 2, ordinal: m[1] + ".", text: inline(trim[len(m[0]):])})
		case strings.HasPrefix(trim, "|"):
			flush()
			b := mdBlock{kind: mdTable}
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				row := strings.Trim(strings.TrimSpace(lines[i]), "|")
				if strings.Trim(row, "-:| ") == "" {
					continue
				}
				cells := strings.Split(row, "|")
				for j := range cells {
					cells[j] = inline(cells[j])
				}
				b.lines = append(b.lines, strings.Join(cells, "\x1f"))
			}
			i--
			out = append(out, b)
		case indent >= 4 && len(para) == 0:
			b := mdBlock{kind: mdCode}
			for ; i < len(lines) && (strings.TrimSpace(lines[i]) == "" || strings.HasPrefix(lines[i], "    ") || strings.HasPrefix(lines[i], "\t")); i++ {
				b.lines = append(b.lines, strings.TrimPrefix(strings.TrimPrefix(lines[i], "    "), "\t"))
			}
			i--
			out = append(out, b)
		default:
			// setext headings
			if i+1 < len(lines) && len(para) == 0 {
				next := strings.TrimSpace(lines[i+1])
				if next != "" && strings.Trim(next, "=") == "" {
					out = append(out, mdBlock{kind: mdHeading, level: 1, text: inline(trim)})
					i++
					continue
				}
				if len(next) > 2 && strings.Trim(next, "-") == "" {
					out = append(out, mdBlock{kind: mdHeading, level: 2, text: inline(trim)})
					i++
					continue
				}
			}
			para = append(para, trim)
		}
	}
	flush()
	return out
}

func langExt(lang string) string {
	switch strings.ToLower(lang) {
	case "golang":
		return "go"
	case "shell", "bash", "sh", "console", "zsh":
		return "sh"
	case "javascript", "js":
		return "js"
	case "typescript", "ts":
		return "ts"
	case "python", "py":
		return "py"
	case "rust", "rs":
		return "rs"
	case "nix":
		return "nix"
	case "yaml", "yml":
		return "yaml"
	}
	return strings.ToLower(lang)
}

// markdownView draws parsed Markdown as flex children of a column.
type markdownView struct {
	src             string
	blocks          []mdBlock
	slug, ref, file string
	assets          map[string]*readmeAsset
	code            diffView // borrowed for its code drawing
}

func (m *markdownView) set(src string) {
	if src != m.src || m.blocks == nil {
		m.src = src
		m.blocks = parseMarkdown(src)
	}
}

// children returns one flex child per block, so a long document can be
// placed in a scrolling list one block at a time.
func (m *markdownView) count() int { return len(m.blocks) }

func (m *markdownView) block(gtx C, a *App, i int) D {
	th := a.th
	b := m.blocks[i]
	gtx.Constraints.Min.X = 0
	switch b.kind {
	case mdImages:
		return m.imageBlock(gtx, a, b.images, b.imageCols)
	case mdHeading:
		style := th.T.Section
		top := 21
		switch b.level {
		case 1:
			style = sized(th.T.Sentence, 26, 34)
		case 2:
			style = th.T.Section
		default:
			style, top = semibold(th.T.Row), 13
		}
		return layout.Inset{Top: unitDp(top), Bottom: 8}.Layout(gtx, func(gtx C) D {
			d := para(gtx, th, style, th.R.Fg, 0, b.text)
			if b.level <= 2 {
				hairline(gtx, 0, gtx.Constraints.Max.X, d.Size.Y+gtx.Dp(4), th.R.Line())
				d.Size.Y += gtx.Dp(5)
			}
			return d
		})
	case mdItem:
		return layout.Inset{Left: unitDp(8 + 18*b.level), Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(22), func(gtx C) D { return txt(gtx, th, th.T.Body, th.R.Fg3, b.ordinal) })
				}),
				flexed(func(gtx C) D { return para(gtx, th, th.T.Body, th.R.Fg, 0, b.text) }),
			)
		})
	case mdQuote:
		return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
			d := layout.Inset{Left: 13}.Layout(gtx, func(gtx C) D { return para(gtx, th, th.T.Body, th.R.Fg2, 0, b.text) })
			fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), d.Size.Y), th.R.Edge)
			return d
		})
	case mdRule:
		w := gtx.Constraints.Max.X
		hairline(gtx, 0, w, gtx.Dp(10), th.R.Vein)
		return D{Size: image.Pt(w, gtx.Dp(21))}
	case mdCode:
		return layout.Inset{Top: 4, Bottom: 13}.Layout(gtx, func(gtx C) D {
			met := m.code.metrics(gtx, a)
			h := met.rowH*len(b.lines) + gtx.Dp(16)
			w := gtx.Constraints.Max.X
			r := image.Rect(0, 0, w, h)
			fillCut(gtx, th, r, th.Cut.Small, th.R.Field)
			cs := clipRect(gtx, r)
			for n, line := range b.lines {
				var spans []highlight.Span
				if n < len(b.spans) {
					spans = b.spans[n]
				}
				st := opOffset(gtx, image.Pt(0, gtx.Dp(8)+n*met.rowH))
				g := gtx
				g.Constraints.Max.X = w
				m.code.code(g, a, gtx.Dp(13), met.rowH, met, line, spans, th.R.Fg)
				st.Pop()
			}
			cs.Pop()
			return D{Size: r.Size()}
		})
	case mdTable:
		return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D { return mdTableView(gtx, a, b.lines) })
	}
	return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D { return para(gtx, th, th.T.Body, th.R.Fg, 0, b.text) })
}

// mdTableView lays out a table in even columns, the first row as head.
func mdTableView(gtx C, a *App, rows []string) D {
	th := a.th
	if len(rows) == 0 {
		return D{}
	}
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(strings.Split(r, "\x1f")))
	}
	w := gtx.Constraints.Max.X
	colW := w / max(1, cols)
	y := 0
	for i, r := range rows {
		cells := strings.Split(r, "\x1f")
		rowH := 0
		var calls []func()
		for j, cell := range cells {
			style, ink := th.T.Detail, th.R.Fg
			if i == 0 {
				style, ink = semibold(th.T.Detail), th.R.Fg2
			}
			g := gtx
			g.Constraints.Max.X = colW - gtx.Dp(13)
			d, c := lift(g, func(gtx C) D { return para(gtx, th, style, ink, 3, cell) })
			rowH = max(rowH, d.Size.Y)
			x := j * colW
			yy := y
			calls = append(calls, func() { place(gtx, image.Pt(x, yy+gtx.Dp(4)), c) })
		}
		for _, f := range calls {
			f()
		}
		y += rowH + gtx.Dp(8)
		hairline(gtx, 0, w, y, th.R.Line())
	}
	return D{Size: image.Pt(w, y+gtx.Dp(1))}
}

// codeView shows a whole file with line numbers and highlighting.
type codeView struct {
	path  string
	lines []string
	spans [][]highlight.Span
	list  scroller
	draw  diffView
}

func (v *codeView) set(path, text string) {
	v.path = path
	v.lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	v.spans = highlight.Lines(path, v.lines)
	v.list.Position = layout.Position{}
}

func (v *codeView) layout(gtx C, a *App) D {
	th := a.th
	met := v.draw.metrics(gtx, a)
	numW := met.advance*len(fmt.Sprint(len(v.lines)))/100 + gtx.Dp(21)
	return v.list.layout(gtx, th, len(v.lines), func(gtx C, i int) D {
		w := gtx.Constraints.Max.X
		n := fmt.Sprint(i + 1)
		d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), th.R.Fg3, n) })
		place(gtx, image.Pt(numW-gtx.Dp(10)-d.Size.X, (met.rowH-d.Size.Y)/2), c)
		vline(gtx, numW, 0, met.rowH, th.R.Line())
		var spans []highlight.Span
		if i < len(v.spans) {
			spans = v.spans[i]
		}
		cs := clipRect(gtx, image.Rect(numW+1, 0, w, met.rowH))
		v.draw.code(gtx, a, numW+gtx.Dp(10), met.rowH, met, v.lines[i], spans, th.R.Fg)
		cs.Pop()
		return D{Size: image.Pt(w, met.rowH)}
	})
}
