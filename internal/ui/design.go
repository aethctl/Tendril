package ui

import (
	"gioui.org/font"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

func applyDesign(th *theme.Theme, style design.Style) {
	th.Design = style
	var family string
	switch style {
	case design.GitHub:
		family = "Inter, system-ui, sans-serif"
	case design.Material:
		family = "Roboto, Noto Sans, sans-serif"
	case design.Adwaita:
		family = "Adwaita Sans, Cantarell, sans-serif"
	case design.Fluent:
		family = "Segoe UI, Inter, sans-serif"
	default:
		return
	}
	for _, t := range []*theme.TextStyle{
		&th.T.Name, &th.T.Sentence, &th.T.Section, &th.T.Title, &th.T.Row,
		&th.T.Body, &th.T.Proof, &th.T.Label, &th.T.Detail, &th.T.Caption, &th.T.Group,
	} {
		t.Face.Typeface = font.Typeface(family)
	}
}
