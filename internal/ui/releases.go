package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/desktop"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// releasesPage lists a repository's releases and manages one.
type releasesPage struct {
	list      scroller
	clicks    map[int64]*kit.Click
	releases  []gh.Release
	loadedFor string
	loading   bool
	sel       int64
	notes     markdownView
	body      scroller
	create    kit.Plaque
	edit      kit.Plaque
	publish   kit.Plaque
	remove    kit.Plaque
	upload    kit.Plaque
	browse    kit.IconPlaque
	assetGet  map[int64]*kit.Plaque
	assetDel  map[int64]*kit.IconPlaque
}

func (p *releasesPage) ensure(a *App) {
	if p.loadedFor != a.scopeSlug() {
		p.load(a)
	}
}

func (p *releasesPage) scopeChanged(a *App) {
	p.loadedFor = ""
	p.sel = 0
	if a.page == pageReleases {
		p.load(a)
	}
}

func (p *releasesPage) load(a *App) {
	slug := a.scopeSlug()
	if !a.session.signedIn() || slug == "" {
		return
	}
	p.loadedFor, p.loading = slug, true
	a.task("releases", func(ctx context.Context) (func(), error) {
		list, err := a.gh.Releases(ctx, slug)
		return func() {
			if p.loadedFor != slug {
				return
			}
			p.loading = false
			if err == nil {
				p.releases = list
			}
		}, err
	})
}

func (p *releasesPage) current() *gh.Release {
	for i := range p.releases {
		if p.releases[i].ID == p.sel {
			return &p.releases[i]
		}
	}
	if len(p.releases) > 0 {
		p.sel = p.releases[0].ID
		return &p.releases[0]
	}
	return nil
}

func releaseClaim(r *gh.Release) (palette.Tone, string) {
	switch {
	case r.Draft:
		return palette.Paused, "Draft"
	case r.Prerelease:
		return palette.Attention, "Pre-release"
	}
	return palette.Alive, "Published"
}

func (p *releasesPage) layout(gtx C, a *App) D {
	th := a.th
	slug := a.scopeSlug()
	if slug == "" {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return emptyNote(gtx, th, "Open a repository with a GitHub remote, or choose one in Repositories, to see its releases.")
		})
	}
	p.ensure(a)
	listW := min(max(gtx.Dp(320), gtx.Constraints.Max.X*30/100), gtx.Dp(440))
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 13, Top: 8}.Layout(gtx, func(gtx C) D {
				p.create.Kind, p.create.Label, p.create.Small = kit.PlaqueLine, "New release", true
				if p.create.Clicked(gtx) {
					p.newRelease(a)
				}
				return col(gtx,
					rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							flexed(func(gtx C) D { return caps(gtx, th, th.T.Group, th.R.Fg2, 1.4, "Releases") }),
							rigid(func(gtx C) D { return p.create.Layout(gtx, th) }),
						)
					}),
					vgap(8),
					flexed(func(gtx C) D { return p.releaseList(gtx, a) }),
				)
			})
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.detail(gtx, a) }),
	)
}

func (p *releasesPage) releaseList(gtx C, a *App) D {
	th := a.th
	if len(p.releases) == 0 {
		if p.loading {
			sk := kit.Skeleton{Active: true, Rows: 5}
			return sk.Layout(gtx, th)
		}
		return emptyNote(gtx, th, "No releases yet.")
	}
	cur := p.current()
	return p.list.layout(gtx, th, len(p.releases), func(gtx C, i int) D {
		r := &p.releases[i]
		if p.clicks == nil {
			p.clicks = map[int64]*kit.Click{}
		}
		cl, ok := p.clicks[r.ID]
		if !ok {
			cl = &kit.Click{}
			p.clicks[r.ID] = cl
		}
		if cl.Clicked(gtx) {
			p.sel = r.ID
		}
		tone, word := releaseClaim(r)
		return listRow(gtx, th, cl, cur != nil && cur.ID == r.ID, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return glyph(gtx, iTag, 16, th.R.Amber) }),
				hgap(10),
				flexed(func(gtx C) D {
					name := r.Name
					if name == "" {
						name = r.TagName
					}
					when := r.CreatedAt
					if r.PublishedAt != nil {
						when = *r.PublishedAt
					}
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, name) }),
						rigid(func(gtx C) D {
							return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("%s · %s · %d assets", r.TagName, when.Format("2 Jan 2006"), len(r.Assets)))
						}),
					)
				}),
				rigid(claimW(th, tone, word)),
			)
		})
	})
}

func (p *releasesPage) detail(gtx C, a *App) D {
	th := a.th
	r := p.current()
	if r == nil {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, "Releases you publish appear here.") })
	}
	notes := r.Body
	if strings.TrimSpace(notes) == "" {
		notes = "No release notes."
	}
	p.notes.set(notes)
	p.actions(gtx, a, r)
	tone, word := releaseClaim(r)
	name := r.Name
	if name == "" {
		name = r.TagName
	}
	return layout.Inset{Left: 28, Right: 18, Top: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Start}.Layout(gtx,
					flexed(func(gtx C) D { return para(gtx, th, th.T.Section, th.R.Fg, 2, name) }),
					hgap(8),
					rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							rigid(func(gtx C) D { return p.remove.Layout(gtx, th) }),
							rigid(func(gtx C) D { return p.edit.Layout(gtx, th) }),
							rigid(func(gtx C) D {
								if !r.Draft {
									return D{}
								}
								return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return p.publish.Layout(gtx, th) })
							}),
							rigid(func(gtx C) D { return p.browse.Layout(gtx, th) }),
						)
					}),
				)
			}),
			vgap(6),
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(claimW(th, tone, word)),
					hgap(13),
					rigid(func(gtx C) D {
						return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s by %s · from %s", r.TagName, r.Author.Login, r.Target))
					}),
				)
			}),
			vgap(13),
			rigid(func(gtx C) D { return p.assets(gtx, a, r) }),
			vgap(13),
			flexed(func(gtx C) D {
				return p.body.layout(gtx, th, p.notes.count(), func(gtx C, i int) D {
					return layout.Inset{Right: 13}.Layout(gtx, func(gtx C) D { return p.notes.block(gtx, a, i) })
				})
			}),
		)
	})
}

func (p *releasesPage) actions(gtx C, a *App, r *gh.Release) {
	slug, id, tag := a.scopeSlug(), r.ID, r.TagName
	p.edit.Kind, p.edit.Small, p.edit.Label = kit.PlaqueQuiet, true, "Edit"
	p.remove.Kind, p.remove.Small, p.remove.Label = kit.PlaqueQuiet, true, "Delete"
	p.publish.Kind, p.publish.Small, p.publish.Label = kit.PlaqueGold, true, "Publish"
	p.browse.Kind, p.browse.Small, p.browse.Icon, p.browse.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open on GitHub"
	if p.browse.Clicked(gtx) {
		openURL(a, r.HTMLURL)
	}
	save := func(key, done string, f gh.ReleaseFields) {
		a.task(key, func(ctx context.Context) (func(), error) {
			if _, err := a.gh.EditRelease(ctx, slug, id, f); err != nil {
				return nil, err
			}
			return func() { a.notify(done, "", nil); p.load(a) }, nil
		})
	}
	if p.publish.Clicked(gtx) && r.Draft {
		f := gh.ReleaseFields{TagName: r.TagName, Target: r.Target, Name: r.Name, Body: r.Body, Prerelease: r.Prerelease}
		a.ask("Publish "+tag+"?",
			"The release becomes public to everyone who can see the repository, watchers are notified, and the tag "+tag+" is created on "+r.Target+" if it does not exist.",
			"Publish release", false, "", func() { save("release-publish", tag+" published", f) })
	}
	if p.edit.Clicked(gtx) {
		f := newForm("Edit "+tag, "", "Save", func(v []string, flags []bool) {
			fields := gh.ReleaseFields{TagName: r.TagName, Target: r.Target, Name: v[0], Body: v[1], Draft: r.Draft, Prerelease: flags[2]}
			save("release-edit", "Release updated", fields)
		})
		f.text("Title", r.Name, tag, false, nil)
		f.long("Notes", r.Body, "")
		f.flag("Pre-release", r.Prerelease)
		a.openModal(f)
	}
	if p.remove.Clicked(gtx) {
		body := "The release and its " + plural(len(r.Assets), "asset", "assets") + " are deleted from GitHub. The tag " + tag + " stays. This cannot be undone. Type the tag to confirm."
		a.ask("Delete the release "+tag+"?", body, "Delete release", true, tag, func() {
			a.task("release-delete", func(ctx context.Context) (func(), error) {
				if err := a.gh.DeleteRelease(ctx, slug, id); err != nil {
					return nil, err
				}
				return func() { a.notify("Release "+tag+" deleted", "", nil); p.sel = 0; p.load(a) }, nil
			})
		})
	}
	p.upload.Kind, p.upload.Small, p.upload.Label = kit.PlaqueLine, true, "Upload assets"
	p.upload.Busy = a.isBusy("asset-upload")
	if p.upload.Clicked(gtx) && !p.upload.Busy {
		go func() {
			paths, err := desktop.PickFiles(a.ctx, "Upload to "+tag, true)
			if errors.Is(err, desktop.ErrNoPortal) {
				a.post(func() { a.fail(err) })
				return
			}
			if err != nil || len(paths) == 0 {
				return
			}
			a.post(func() {
				a.task("asset-upload", func(ctx context.Context) (func(), error) {
					for _, path := range paths {
						if _, err := a.gh.UploadAsset(ctx, slug, id, path); err != nil {
							return func() { p.load(a) }, fmt.Errorf("%s: %w", filepath.Base(path), err)
						}
					}
					return func() { a.notify(plural(len(paths), "asset uploaded", "assets uploaded"), "", nil); p.load(a) }, nil
				})
			})
		}()
	}
}

func (p *releasesPage) assets(gtx C, a *App, r *gh.Release) D {
	th := a.th
	slug := a.scopeSlug()
	children := []layout.FlexChild{
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return caps(gtx, th, th.T.Group, th.R.Fg2, 1.4, "Assets") }),
				hgap(8),
				rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(len(r.Assets))) }),
				flexed(func(gtx C) D {
					w := gtx.Constraints.Max.X
					hairline(gtx, gtx.Dp(10), w-gtx.Dp(10), gtx.Dp(8), th.R.Guide())
					return D{Size: image.Pt(w, gtx.Dp(16))}
				}),
				rigid(func(gtx C) D { return p.upload.Layout(gtx, th) }),
			)
		}),
		vgap(6),
	}
	for _, as := range r.Assets {
		as := as
		children = append(children, rigid(func(gtx C) D {
			if p.assetGet == nil {
				p.assetGet, p.assetDel = map[int64]*kit.Plaque{}, map[int64]*kit.IconPlaque{}
			}
			get, ok := p.assetGet[as.ID]
			if !ok {
				get, p.assetDel[as.ID] = &kit.Plaque{}, &kit.IconPlaque{}
				p.assetGet[as.ID] = get
			}
			del := p.assetDel[as.ID]
			get.Kind, get.Small, get.Label = kit.PlaqueQuiet, true, "Download"
			get.Busy = a.isBusy(fmt.Sprint("asset", as.ID))
			del.Kind, del.Small, del.Icon, del.Description = kit.PlaqueQuiet, true, icon(iDelete), "Delete this asset"
			if get.Clicked(gtx) && !get.Busy {
				downloadTo(a, fmt.Sprint("asset", as.ID), as.Name, gh.AssetPath(slug, as.ID), "application/octet-stream")
			}
			if del.Clicked(gtx) {
				id, name := as.ID, as.Name
				a.ask("Delete "+name+"?", "The file is removed from the release on GitHub. This cannot be undone.", "Delete asset", true, "", func() {
					a.task("asset-delete", func(ctx context.Context) (func(), error) {
						if err := a.gh.DeleteAsset(ctx, slug, id); err != nil {
							return nil, err
						}
						return func() { a.notify(name+" deleted", "", nil); p.load(a) }, nil
					})
				})
			}
			return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return glyph(gtx, iArchive, 16, th.R.Fg2) }),
					hgap(10),
					flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, as.Name) }),
					rigid(func(gtx C) D {
						return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("%s · %s downloads", sizeText(as.Size), thousands(as.DownloadCount)))
					}),
					hgap(8),
					rigid(func(gtx C) D { return del.Layout(gtx, th) }),
					rigid(func(gtx C) D { return get.Layout(gtx, th) }),
				)
			})
		}))
	}
	return col(gtx, children...)
}

// newRelease drafts a release; publishing is a separate, confirmed step.
func (p *releasesPage) newRelease(a *App) {
	slug := a.scopeSlug()
	target := ""
	if a.repo != nil && a.repo.slug == slug {
		target = defaultBranch(a.repo)
	}
	f := newForm("New release", "The release is saved as a draft, visible only to people with push access, until you publish it.", "Save draft", func(v []string, flags []bool) {
		fields := gh.ReleaseFields{TagName: v[0], Target: v[1], Name: v[2], Body: v[3], Draft: true, Prerelease: flags[4]}
		a.task("release-create", func(ctx context.Context) (func(), error) {
			r, err := a.gh.CreateRelease(ctx, slug, fields)
			if err != nil {
				return nil, err
			}
			return func() {
				a.notify("Draft "+r.TagName+" saved", "", nil)
				p.sel = r.ID
				p.load(a)
			}, nil
		})
	})
	f.text("Tag", "", "v1.2.0", true, func(s string) string {
		for _, r := range p.releases {
			if r.TagName == s {
				return "A release already uses this tag."
			}
		}
		return ""
	})
	f.text("Target", target, "main, or a commit", false, nil)
	f.text("Title", "", "Optional", false, nil)
	f.long("Notes", "", "What changed")
	f.flag("Pre-release", false)
	a.openModal(f)
}
