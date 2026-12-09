package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/aethctl/tendril/internal/symbols"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

type (
	C = layout.Context
	D = layout.Dimensions
	W = layout.Widget
)

// Icons are decoded once and kept.
var (
	iAdd        = symbols.Add
	iArrowBack  = symbols.ArrowBack
	iArrowFwd   = symbols.ArrowForward
	iUp         = symbols.ArrowUpward
	iDown       = symbols.ArrowDownward
	iBranch     = symbols.AccountTree
	iBug        = symbols.BugReport
	iMerge      = symbols.Merge
	iSplit      = symbols.CallSplit
	iCancel     = symbols.Cancel
	iCheck      = symbols.Check
	iCheckBox   = symbols.CheckBox
	iUnchecked  = symbols.CheckBoxOutlineBlank
	iPartial    = symbols.IndeterminateCheckBox
	iChevron    = symbols.ChevronRight
	iClose      = symbols.Close
	iCloudOff   = symbols.CloudOff
	iSync       = symbols.Sync
	iCode       = symbols.Code
	iCommit     = symbols.Commit
	iCompare    = symbols.CompareArrows
	iCopy       = symbols.ContentCopy
	iDelete     = symbols.Delete
	iDiff       = symbols.Difference
	iDownload   = symbols.Download
	iEdit       = symbols.Edit
	iError      = symbols.Error
	iExpandMore = symbols.ExpandMore
	iExpandLess = symbols.ExpandLess
	iFolder     = symbols.Folder
	iFolderOpen = symbols.FolderOpen
	iFork       = symbols.ForkRight
	iForum      = symbols.Forum
	iHistory    = symbols.History
	iInfo       = symbols.Info
	iMore       = symbols.MoreVert
	iNotify     = symbols.Notifications
	iOpen       = symbols.OpenInNew
	iPerson     = symbols.Person
	iPlay       = symbols.PlayArrow
	iPublic     = symbols.Public
	iLock       = symbols.Lock
	iRefresh    = symbols.Refresh
	iReplay     = symbols.Replay
	iRocket     = symbols.RocketLaunch
	iSearch     = symbols.Search
	iTag        = symbols.Sell
	iSettings   = symbols.Settings
	iStar       = symbols.Star
	iStarFill   = symbols.StarFill
	iStop       = symbols.Stop
	iTerminal   = symbols.Terminal
	iUndo       = symbols.Undo
	iUpload     = symbols.Upload
	iWarning    = symbols.Warning
	iMinimize   = symbols.Minimize
	iMaximize   = symbols.CropSquare
	iArchive    = symbols.Archive
	iRelease    = symbols.Inventory2
	iLogin      = symbols.Login
	iLogout     = symbols.Logout
	iMonitor    = symbols.Monitoring
	iUnfold     = symbols.UnfoldMore
	iFold       = symbols.UnfoldLess
	iLabel      = symbols.Label
	iSchedule   = symbols.Schedule
	iKey        = symbols.Key
)

var iconCache = map[*byte]*widget.Icon{}

func icon(data []byte) *widget.Icon {
	if len(data) == 0 {
		return nil
	}
	if ic, ok := iconCache[&data[0]]; ok {
		return ic
	}
	ic := kit.Icon(data)
	iconCache[&data[0]] = ic
	return ic
}

// glyph draws an icon at size in ink.
func glyph(gtx C, data []byte, size unit.Dp, ink color.NRGBA) D {
	px := gtx.Dp(size)
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return icon(data).Layout(gtx, ink)
}

// Text styles beyond the Lithic scale, built from its faces.
func codeStyle(th *theme.Theme) theme.TextStyle {
	return theme.TextStyle{Face: th.T.Mono.Face, Size: 12, Line: 19}
}

func monoStyle(th *theme.Theme, size, line unit.Sp) theme.TextStyle {
	return theme.TextStyle{Face: th.T.Mono.Face, Size: size, Line: line}
}

func bold(s theme.TextStyle) theme.TextStyle {
	s.Face.Weight = font.Bold
	return s
}

func semibold(s theme.TextStyle) theme.TextStyle {
	s.Face.Weight = font.SemiBold
	return s
}

func sized(s theme.TextStyle, size, line unit.Sp) theme.TextStyle {
	s.Size, s.Line = size, line
	return s
}

// txt draws one line, cut short with an ellipsis when it does not fit.
func txt(gtx C, th *theme.Theme, style theme.TextStyle, ink color.NRGBA, s string) D {
	return kit.Label{Style: style, Color: ink, MaxLines: 1}.Layout(gtx, th, s)
}

// txtAlign draws one line aligned within the available width.
func txtAlign(gtx C, th *theme.Theme, style theme.TextStyle, ink color.NRGBA, align text.Alignment, s string) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return kit.Label{Style: style, Color: ink, MaxLines: 1, Align: align}.Layout(gtx, th, s)
}

// para draws wrapping text, at most lines lines (0: no limit).
func para(gtx C, th *theme.Theme, style theme.TextStyle, ink color.NRGBA, lines int, s string) D {
	return kit.Label{Style: style, Color: ink, MaxLines: lines}.Layout(gtx, th, s)
}

// caps draws a running head in spaced capitals. Strings stay in sentence
// case in the source; capitals are a rendering choice, as Lithic asks.
func caps(gtx C, th *theme.Theme, style theme.TextStyle, ink color.NRGBA, tracking float32, s string) D {
	return kit.LayoutTracked(gtx, th, style, ink, tracking, strings.ToUpper(s))
}

func clipRect(gtx C, r image.Rectangle) clip.Stack {
	return clip.Rect(r).Push(gtx.Ops)
}

func fillRect(gtx C, r image.Rectangle, ink color.NRGBA) {
	if r.Empty() || ink.A == 0 {
		return
	}
	paint.FillShape(gtx.Ops, ink, clip.Rect(r).Op())
}

// hairline draws a 1 px horizontal line.
func hairline(gtx C, x0, x1, y int, ink color.NRGBA) {
	fillRect(gtx, image.Rect(x0, y, x1, y+max(1, gtx.Dp(1))), ink)
}

// vline draws a 1 px vertical line.
func vline(gtx C, x, y0, y1 int, ink color.NRGBA) {
	fillRect(gtx, image.Rect(x, y0, x+max(1, gtx.Dp(1)), y1), ink)
}

// fillCut fills a cut shape in the theme's design.
func fillCut(gtx C, th *theme.Theme, r image.Rectangle, cut unit.Dp, ink color.NRGBA) {
	kit.Fill(gtx, th, r, gtx.Dp(cut), ink)
}

// strokeCut draws a 1 px hairline along a cut shape.
func strokeCut(gtx C, th *theme.Theme, r image.Rectangle, cut unit.Dp, ink color.NRGBA) {
	kit.Stroke(gtx, th, r, gtx.Dp(cut), max(1, gtx.Dp(1)), ink)
}

// pad2 zero-pads a number to two digits, as Lithic numbers everything.
func pad2(n int) string { return kit.Pad2(n) }

// pad3 zero-pads to three digits.
func pad3(n int) string {
	if n < 0 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%03d", n)
}

// thousands writes 1204 as 1,204.
func thousands(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// short abbreviates a commit id.
func short(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

// firstLine returns the first line of s.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimRight(s[:i], "\r")
	}
	return s
}

// truncateRunes cuts s to n runes.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// spec is one fact of a spec strip: a label and a zero-padded value.
type spec struct {
	Label string
	Value string
	Lit   bool // the value takes the accent
	Tone  palette.Tone
}

// specStrip draws the page head's counts, as the Hub's PageHeader does:
// labels in mono capitals fg3, values in mono fg or lit, 18 apart.
func specStrip(gtx C, th *theme.Theme, facts []spec) D {
	var children []layout.FlexChild
	style := th.T.MonoSm
	for i, f := range facts {
		f := f
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 18}.Layout))
		}
		children = append(children,
			layout.Rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, f.Label) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				ink := th.R.Fg
				if f.Lit {
					ink = th.R.Sel
				}
				if f.Tone != palette.Idle {
					ink = th.R.Stone(f.Tone)
				}
				return txt(gtx, th, style, ink, f.Value)
			}),
		)
	}
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, children...)
}

// sectionHead keeps section titles visually quiet.
func sectionHead(gtx C, th *theme.Theme, title, _ string) D {
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min.X = 0
	d := txt(gtx, th, th.T.Section, th.R.Fg, title)
	return D{Size: image.Pt(width, d.Size.Y), Baseline: d.Baseline}
}

func smallHead(gtx C, th *theme.Theme, title string, count int) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return row(gtx,
		flexed(func(gtx C) D { return txt(gtx, th, semibold(th.T.Label), th.R.Fg2, title) }),
		rigid(func(gtx C) D {
			if count < 0 {
				return D{}
			}
			return txt(gtx, th, th.T.MonoSm, th.R.Fg3, fmt.Sprint(count))
		}),
		rigid(func(gtx C) D { return D{Size: image.Pt(0, 0)} }),
	)
}

// toneOf maps GitHub's states to Lithic's minerals.
func toneOf(state string) palette.Tone {
	switch strings.ToUpper(state) {
	case "SUCCESS", "APPROVED", "MERGED", "COMPLETED", "MERGEABLE", "CLEAN", "OPEN_OK":
		return palette.Alive
	case "PENDING", "IN_PROGRESS", "QUEUED", "WAITING", "REQUESTED", "EXPECTED", "BECOMING":
		return palette.Becoming
	case "CHANGES_REQUESTED", "REVIEW_REQUIRED", "BLOCKED", "BEHIND", "ACTION_REQUIRED", "ATTENTION":
		return palette.Attention
	case "FAILURE", "ERROR", "TIMED_OUT", "CONFLICTING", "DIRTY", "STARTUP_FAILURE":
		return palette.Failed
	case "CANCELLED", "SKIPPED", "NEUTRAL", "STALE":
		return palette.Paused
	}
	return palette.Idle
}

// mineral returns the ink of a tone, or fg3 for idle.
func mineral(th *theme.Theme, t palette.Tone) color.NRGBA {
	if t == palette.Idle || t == palette.Paused {
		return th.R.Fg3
	}
	return th.R.Stone(t)
}

// claimW is a tone flake and a state word.
func claimW(th *theme.Theme, t palette.Tone, word string) W {
	return kit.Claim(th, t, word)
}

// square draws a small filled square, the Activity map's cell.
func square(gtx C, r image.Rectangle, ink color.NRGBA) { fillRect(gtx, r, ink) }

// hoverWash paints the row hover or press wash in a cut.
func hoverWash(gtx C, th *theme.Theme, r image.Rectangle, click *kit.Click) {
	switch {
	case click.Pressed():
		fillCut(gtx, th, r, th.Cut.Small, th.R.Press())
	case click.Hovered():
		fillCut(gtx, th, r, th.Cut.Small, th.R.Hover())
	}
}

// inset is a uniform inset.
func inset(v unit.Dp) layout.Inset { return layout.UniformInset(v) }

// hgap and vgap are spacers.
func hgap(v unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: v}.Layout) }
func vgap(v unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Height: v}.Layout) }

func rigid(w W) layout.FlexChild { return layout.Rigid(w) }

func flexed(w W) layout.FlexChild { return layout.Flexed(1, w) }

func col(gtx C, children ...layout.FlexChild) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func row(gtx C, children ...layout.FlexChild) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func rowBase(gtx C, children ...layout.FlexChild) D {
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, children...)
}

// fixedWidth lays w at exactly px wide.
func fixedWidth(gtx C, px int, w W) D {
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
	return w(gtx)
}

// fullWidth stretches w to the available width.
func fullWidth(gtx C, w W) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return w(gtx)
}

// lift records w and returns its dimensions and replayable call.
func lift(gtx C, w W) (D, op.CallOp) {
	gtx.Constraints.Min = image.Point{}
	m := op.Record(gtx.Ops)
	d := w(gtx)
	return d, m.Stop()
}

// place draws a recorded call at p.
func place(gtx C, p image.Point, c op.CallOp) {
	s := op.Offset(p).Push(gtx.Ops)
	c.Add(gtx.Ops)
	s.Pop()
}

// rightAlign draws w at the right edge of the available width.
func rightAlign(gtx C, w W) D {
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min.X = 0
	d, c := lift(gtx, w)
	place(gtx, image.Pt(width-d.Size.X, 0), c)
	return D{Size: image.Pt(width, d.Size.Y), Baseline: d.Baseline}
}

// emptyNote is a quiet line where a list has nothing.
func emptyNote(gtx C, th *theme.Theme, s string) D {
	return inset(8).Layout(gtx, func(gtx C) D { return para(gtx, th, th.T.Detail, th.R.Fg3, 0, s) })
}

type color4 = color.NRGBA

func layoutExact(p image.Point) layout.Constraints { return layout.Exact(p) }

// centered draws w centred in the constraints.
func centered(gtx C, w W) D {
	return layout.Center.Layout(gtx, w)
}

type themeT = *theme.Theme

func opOffset(gtx C, p image.Point) op.TransformStack { return op.Offset(p).Push(gtx.Ops) }

type layoutList = layout.List
type timeT = time.Time
