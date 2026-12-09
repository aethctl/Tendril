package ui

import (
	"strings"

	"gioui.org/layout"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

// field is one entry of a form dialog.
type field struct {
	kit.TextField
	multi    bool
	required bool
	check    func(string) string // returns a problem, or ""
	toggle   *kit.Toggle         // a yes/no entry instead of text
}

// form is a dialog that asks for a few values and runs one action.
type form struct {
	dialog  kit.Dialog
	title   string
	intro   string
	fields  []*field
	action  string
	gold    bool
	danger  bool
	submit  func(values []string, flags []bool)
	go_     kit.Plaque
	cancel  kit.Plaque
	focused bool
}

// newForm builds a form; entries are added with text and flag.
func newForm(title, intro, action string, submit func(values []string, flags []bool)) *form {
	f := &form{title: title, intro: intro, action: action, submit: submit, gold: true}
	f.dialog.Open = true
	f.dialog.Width = 520
	return f
}

// text adds a text entry.
func (f *form) text(label, value, placeholder string, required bool, check func(string) string) *field {
	e := &field{required: required, check: check}
	e.Label, e.Placeholder = label, placeholder
	e.SingleLine = true
	e.SetText(value)
	f.fields = append(f.fields, e)
	return e
}

// long adds a multi-line entry.
func (f *form) long(label, value, placeholder string) *field {
	e := &field{multi: true}
	e.Label, e.Placeholder = label, placeholder
	e.SetText(value)
	f.fields = append(f.fields, e)
	return e
}

// flag adds a yes/no entry.
func (f *form) flag(label string, value bool) *field {
	e := &field{toggle: &kit.Toggle{Label: label, Value: value}}
	e.Label = label
	f.fields = append(f.fields, e)
	return e
}

func (f *form) valid() bool {
	for _, e := range f.fields {
		if e.toggle != nil {
			continue
		}
		v := strings.TrimSpace(e.Text())
		e.Error = ""
		if e.required && v == "" {
			return false
		}
		if e.check != nil && v != "" {
			if problem := e.check(v); problem != "" {
				e.Error = problem
				return false
			}
		}
	}
	return true
}

func (f *form) layout(gtx C, a *App) bool {
	th := a.th
	if !f.focused && len(f.fields) > 0 && f.fields[0].toggle == nil {
		f.fields[0].Focus(gtx)
		f.focused = true
	}
	f.go_.Label = f.action
	f.go_.Kind = kit.PlaqueLine
	if f.gold {
		f.go_.Kind = kit.PlaqueGold
	}
	if f.danger {
		f.go_.Kind = kit.PlaqueDanger
	}
	f.cancel.Kind, f.cancel.Label = kit.PlaqueQuiet, "Cancel"
	ok := f.valid()
	if f.cancel.Clicked(gtx) {
		f.dialog.Dismiss(gtx)
	}
	if f.go_.Clicked(gtx) && ok {
		values := make([]string, len(f.fields))
		flags := make([]bool, len(f.fields))
		for i, e := range f.fields {
			if e.toggle != nil {
				flags[i] = e.toggle.Value
			} else if e.multi {
				values[i] = strings.TrimSpace(e.Text())
			} else {
				values[i] = strings.TrimSpace(e.Text())
			}
		}
		f.dialog.Dismiss(gtx)
		f.submit(values, flags)
	}
	body := func(gtx C) D {
		var children []layout.FlexChild
		if f.intro != "" {
			children = append(children, rigid(func(gtx C) D { return para(gtx, th, th.T.Body, th.R.Fg2, 0, f.intro) }), vgap(13))
		}
		for _, e := range f.fields {
			e := e
			children = append(children, rigid(func(gtx C) D {
				if e.toggle != nil {
					return e.toggle.Layout(gtx, th)
				}
				if e.multi {
					gtx.Constraints.Min.Y = gtx.Dp(96)
					gtx.Constraints.Max.Y = gtx.Dp(220)
				}
				return e.TextField.Layout(gtx, th)
			}), vgap(13))
		}
		return col(gtx, children...)
	}
	f.dialog.Layout(gtx, th, f.title, body,
		func(gtx C) D {
			if !ok {
				gtx = gtx.Disabled()
			}
			return f.go_.Layout(gtx, th)
		},
		func(gtx C) D { return f.cancel.Layout(gtx, th) },
	)
	// stay mounted until the exit animation finishes
	return f.dialog.Open || !f.dialog.Closed()
}
