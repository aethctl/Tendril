package ui

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/aethctl/tendril/internal/store"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	repoAll = iota
	repoMine
	repoOrgs
	repoLocal
	repoFavourite
)

// reposPage lists every repository the account reaches, and the local ones.
type reposPage struct {
	all            []gh.Repo
	more           bool // more pages exist than were read
	loaded         bool
	loading        bool
	local          []store.LocalRepo
	favs           map[string]bool
	filter         kit.Filters
	search         kit.Search
	discover       bool
	discoverToggle kit.Plaque
	searchSubmit   kit.Plaque
	searchNext     kit.Plaque
	searchPrev     kit.Plaque
	searchResult   gh.RepositorySearch
	searchQuery    string
	searchPage     int
	searchError    string
	searching      bool
	fullDetail     bool
	detailToggle   kit.Plaque
	resultList     scroller
	fileList       scroller
	list           scroller
	clicks         map[string]*kit.Click
	stars          map[string]*kit.Click
	sel            string // slug, or a local path for repositories without one

	// detail
	detail     *gh.Repo
	detailFor  string
	readme     markdownView
	readmeFor  string
	readmeErr  string
	tabs       kit.Tabs
	dir        string
	entries    []gh.Content
	entriesFor string
	entryClick map[string]*kit.Click
	crumbs     map[int]*kit.Click
	file       codeView
	fileFor    string
	fileErr    string
	body       scroller
	clone      kit.Plaque
	jumps      [4]kit.Plaque
	open       kit.Plaque
	browse     kit.Plaque
	create     kit.Plaque
	cloneURL   kit.Plaque
	cloning    string
	cloneFrac  float64
}

func (p *reposPage) ensure(a *App) {
	if !p.loaded && !p.loading {
		p.load(a, false)
	}
}

// load reads the repository list (every page, bounded) and the local list.
func (p *reposPage) load(a *App, user bool) {
	a.task("repos-local", func(ctx context.Context) (func(), error) {
		local, err := a.store.LocalRepos(ctx)
		remote, _ := a.store.RemoteRepos(ctx)
		return func() {
			p.local = local
			p.favs = map[string]bool{}
			for _, r := range remote {
				if r.Favourite {
					p.favs[r.Slug] = true
				}
			}
			for _, l := range local {
				if l.Favourite {
					p.favs["local:"+l.Path] = true
				}
			}
		}, err
	})
	if !a.session.signedIn() {
		return
	}
	p.loading = true
	a.task("repos", func(ctx context.Context) (func(), error) {
		repos, more, err := a.gh.Repos(ctx, 10)
		return func() {
			p.loading = false
			if err != nil {
				return
			}
			p.all, p.more, p.loaded = repos, more, true
		}, err
	})
}

// openSlug shows a GitHub repository on this page.
func (p *reposPage) openSlug(a *App, slug string) {
	p.sel = slug
	p.fullDetail = true
	p.tabs.Selected = 0
	p.body.Position = layout.Position{}
	a.goTo(pageRepos)
}

// entry is one line of the repository list: a GitHub repository, a local
// clone, or both.
type entry struct {
	key    string
	slug   string
	repo   *gh.Repo
	local  string
	opened time.Time
}

func (p *reposPage) entries_(a *App) []entry {
	byslug := map[string]string{}
	for _, l := range p.local {
		if l.Slug != "" {
			if _, ok := byslug[l.Slug]; !ok {
				byslug[l.Slug] = l.Path
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(p.search.Text()))
	match := func(s ...string) bool {
		if q == "" {
			return true
		}
		for _, x := range s {
			if strings.Contains(strings.ToLower(x), q) {
				return true
			}
		}
		return false
	}
	login := strings.ToLower(a.session.login)
	var out []entry
	if p.filter.Selected != repoLocal {
		for i := range p.all {
			r := &p.all[i]
			switch p.filter.Selected {
			case repoMine:
				if strings.ToLower(r.Owner.Login) != login {
					continue
				}
			case repoOrgs:
				if r.Owner.Type != "Organization" {
					continue
				}
			case repoFavourite:
				if !p.favs[r.FullName] {
					continue
				}
			}
			if !match(r.FullName, r.Description, r.Language, strings.Join(r.Topics, " ")) {
				continue
			}
			out = append(out, entry{key: r.FullName, slug: r.FullName, repo: r, local: byslug[r.FullName]})
		}
	}
	if p.filter.Selected == repoLocal || p.filter.Selected == repoFavourite {
		seen := map[string]bool{}
		for _, e := range out {
			seen[e.slug] = true
		}
		for _, l := range p.local {
			if p.filter.Selected == repoFavourite && !p.favs["local:"+l.Path] {
				continue
			}
			if l.Slug != "" && seen[l.Slug] {
				continue
			}
			if !match(l.Path, l.Slug) {
				continue
			}
			e := entry{key: "local:" + l.Path, slug: l.Slug, local: l.Path, opened: l.Opened}
			for i := range p.all {
				if p.all[i].FullName == l.Slug {
					e.repo = &p.all[i]
				}
			}
			out = append(out, e)
		}
	}
	// favourites first, the rest as GitHub sorted them (recently pushed)
	sort.SliceStable(out, func(i, j int) bool { return p.favs[out[i].key] && !p.favs[out[j].key] })
	return out
}

func (p *reposPage) layout(gtx C, a *App) D {
	th := a.th
	p.ensure(a)
	if p.discoverToggle.Clicked(gtx) {
		p.discover = !p.discover
		p.fullDetail = false
		p.search.SetText("")
		p.searchQuery = ""
		p.searchResult = gh.RepositorySearch{}
		p.searchError = ""
		p.searching = false
		a.cancelTask("repository-search")
		p.sel = ""
		p.resultList.Position = layout.Position{}
	}
	if p.detailToggle.Clicked(gtx) {
		p.fullDetail = false
		p.sel = ""
	}
	p.discoverToggle.Kind = kit.PlaqueQuiet
	p.discoverToggle.Label = "Search GitHub"
	if p.discover {
		p.discoverToggle.Label = "Your repositories"
	}
	p.detailToggle.Kind = kit.PlaqueQuiet
	p.detailToggle.Label = "Expand"
	if p.fullDetail {
		p.detailToggle.Label = "Back to repositories"
	}
	list := p.entries_(a)
	if p.discover {
		list = nil
		for i := range p.searchResult.Items {
			r := &p.searchResult.Items[i]
			e := entry{key: r.FullName, slug: r.FullName, repo: r}
			for _, l := range p.local {
				if l.Slug == r.FullName {
					e.local = l.Path
					break
				}
			}
			list = append(list, e)
		}
	}
	own, orgs := 0, 0
	for _, r := range p.all {
		if strings.EqualFold(r.Owner.Login, a.session.login) {
			own++
		}
		if r.Owner.Type == "Organization" {
			orgs++
		}
	}
	favs := 0
	for range p.favs {
		favs++
	}
	p.filter.Labels = []string{"All", "Yours", "Orgs", "Local", "Starred"}
	p.filter.Counts = []int{len(p.all), own, orgs, len(p.local), favs}
	p.search.Placeholder = "Filter your repositories"
	if p.discover {
		p.search.Placeholder = "Search all GitHub repositories"
	}
	submit := p.searchSubmit.Clicked(gtx)
	if p.discover {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &p.search.Editor, Name: key.NameReturn}, key.Filter{Focus: &p.search.Editor, Name: key.NameEnter})
			if !ok {
				break
			}
			if k, ok := ev.(key.Event); ok && k.State == key.Press {
				submit = true
			}
		}
	}
	if p.discover && submit {
		p.runSearch(a, strings.TrimSpace(p.search.Text()), 1)
	}
	if p.discover && p.searchNext.Clicked(gtx) {
		p.runSearch(a, p.searchQuery, p.searchPage+1)
	}
	if p.discover && p.searchPrev.Clicked(gtx) {
		p.runSearch(a, p.searchQuery, p.searchPage-1)
	}

	var chosen *entry
	for i := range list {
		if list[i].key == p.sel || list[i].slug == p.sel {
			chosen = &list[i]
		}
	}
	if chosen == nil && p.sel != "" && !strings.HasPrefix(p.sel, "local:") {
		chosen = &entry{key: p.sel, slug: p.sel}
	}
	if p.fullDetail && chosen != nil {
		return col(gtx, rigid(func(gtx C) D {
			return layout.Inset{Left: 20, Top: 4}.Layout(gtx, func(gtx C) D { return p.detailToggle.Layout(gtx, th) })
		}), flexed(func(gtx C) D { return p.detailPane(gtx, a, *chosen) }))
	}
	return layout.Inset{Left: 24, Right: 24, Top: 8, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				return row(gtx, flexed(func(gtx C) D {
					return txt(gtx, th, th.T.Section, th.R.Fg, func() string {
						if p.discover {
							return "Discover repositories"
						}
						return "Your repositories"
					}())
				}), rigid(func(gtx C) D { return p.discoverToggle.Layout(gtx, th) }))
			}), vgap(12),
			rigid(func(gtx C) D {
				return row(gtx, flexed(func(gtx C) D { return p.search.Layout(gtx, th) }), hgap(12), rigid(func(gtx C) D {
					if p.discover {
						p.searchSubmit.Kind = kit.PlaqueGold
						p.searchSubmit.Label = "Search"
						return p.searchSubmit.Layout(gtx, th)
					}
					return p.newActions(gtx, a)
				}))
			}), vgap(12),
			rigid(func(gtx C) D {
				if p.discover {
					return p.searchStatus(gtx, a)
				}
				return p.filter.Layout(gtx, th)
			}), vgap(12),
			flexed(func(gtx C) D { return p.repoList(gtx, a, list) }))
	})
}

func (p *reposPage) runSearch(a *App, q string, page int) {
	if q == "" || page < 1 || page > 20 {
		return
	}
	p.searchQuery, p.searchPage, p.searching, p.searchError = q, page, true, ""
	p.searchResult = gh.RepositorySearch{}
	p.sel = ""
	p.resultList.Position = layout.Position{}
	a.task("repository-search", func(ctx context.Context) (func(), error) {
		result, err := a.gh.SearchRepositories(ctx, q, page)
		return func() {
			p.searching = false
			if err != nil {
				p.searchError = err.Error()
				return
			}
			p.searchResult = result
		}, nil
	})
}

func (p *reposPage) searchStatus(gtx C, a *App) D {
	th := a.th
	if p.searching {
		return txt(gtx, th, th.T.Caption, th.R.Fg2, "Searching GitHub…")
	}
	if p.searchError != "" {
		return para(gtx, th, th.T.Caption, th.R.Jasper, 3, p.searchError)
	}
	if p.searchQuery == "" {
		return para(gtx, th, th.T.Caption, th.R.Fg3, 2, "Search by name, topic, language or GitHub qualifiers.")
	}
	p.searchPrev.Kind, p.searchPrev.Small, p.searchPrev.Label = kit.PlaqueQuiet, true, "Previous"
	p.searchNext.Kind, p.searchNext.Small, p.searchNext.Label = kit.PlaqueQuiet, true, "Next"
	return col(gtx, rigid(func(gtx C) D {
		return txt(gtx, th, th.T.Caption, th.R.Fg2, fmt.Sprintf("%s results · page %d", thousands(p.searchResult.Total), p.searchPage))
	}), rigid(func(gtx C) D {
		return row(gtx, rigid(func(gtx C) D {
			if p.searchPage <= 1 {
				return D{}
			}
			return p.searchPrev.Layout(gtx, th)
		}), rigid(func(gtx C) D {
			if p.searchPage >= 20 || p.searchPage*50 >= p.searchResult.Total {
				return D{}
			}
			return p.searchNext.Layout(gtx, th)
		}))
	}))
}

func (p *reposPage) newActions(gtx C, a *App) D {
	th := a.th
	p.create.Kind, p.create.Label, p.create.Small = kit.PlaqueQuiet, "New", true
	p.cloneURL.Kind, p.cloneURL.Label, p.cloneURL.Small = kit.PlaqueQuiet, "Clone URL", true
	if p.create.Clicked(gtx) {
		p.newRepo(a)
	}
	if p.cloneURL.Clicked(gtx) {
		p.cloneForm(a, "")
	}
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D { return p.cloneURL.Layout(gtx, th) }),
		rigid(func(gtx C) D {
			if !a.session.signedIn() {
				return D{}
			}
			return p.create.Layout(gtx, th)
		}),
	)
}

func (p *reposPage) repoList(gtx C, a *App, list []entry) D {
	th := a.th
	if len(list) == 0 {
		if p.loading || p.searching {
			sk := kit.Skeleton{Active: true, Rows: 6}
			return sk.Layout(gtx, th)
		}
		msg := "No repository matches."
		if p.filter.Selected == repoLocal && len(p.local) == 0 {
			msg = "Repositories you open or clone with Tendril appear here."
		}
		return emptyNote(gtx, th, msg)
	}
	sc := &p.list
	if p.discover {
		sc = &p.resultList
	}
	return sc.layout(gtx, th, len(list), func(gtx C, i int) D {
		e := list[i]
		click := clickIn(&p.clicks, e.key)
		star := clickIn(&p.stars, e.key)
		if click.Clicked(gtx) {
			p.sel = e.key
			p.tabs.Selected = 0
			p.dir = ""
			p.body.Position = layout.Position{}
			p.fullDetail = true
		}
		if star.Clicked(gtx) {
			p.toggleFavourite(a, e)
		}
		return listRow(gtx, th, click, e.key == p.sel, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					g, ink := iStar, th.R.Fg3
					if p.favs[e.key] {
						g, ink = iStarFill, th.R.Amber
					}
					if !p.favs[e.key] && !click.Hovered() {
						ink = palette.WithAlpha(ink, 0.35)
					}
					return star.Layout(gtx, func(gtx C) D { return glyph(gtx, g, 16, ink) })
				}),
				hgap(10),
				flexed(func(gtx C) D {
					name := e.slug
					if name == "" {
						name = filepath.Base(e.local)
					}
					return col(gtx,
						rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								flexed(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, name) }),
								rigid(func(gtx C) D { return repoMarks(gtx, a, e) }),
							)
						}),
						rigid(func(gtx C) D {
							var meta []string
							if e.repo != nil {
								if e.repo.Language != "" {
									meta = append(meta, e.repo.Language)
								}
								if e.repo.Stars > 0 {
									meta = append(meta, fmt.Sprintf("★ %s", thousands(e.repo.Stars)))
								}
								if !e.repo.PushedAt.IsZero() {
									meta = append(meta, "pushed "+gh.Since(e.repo.PushedAt, gtx.Now)+" ago")
								}
							}
							if e.local != "" {
								meta = append(meta, tildePath(e.local))
							}
							return txt(gtx, th, th.T.Caption, th.R.Fg2, strings.Join(meta, " · "))
						}),
					)
				}),
			)
		})
	})
}

// repoMarks are small words for private, fork, archived and local.
func repoMarks(gtx C, a *App, e entry) D {
	th := a.th
	var words []string
	if e.repo != nil {
		if e.repo.Private {
			words = append(words, "Private")
		}
		if e.repo.Fork {
			words = append(words, "Fork")
		}
		if e.repo.Archived {
			words = append(words, "Archived")
		}
	}
	if e.local != "" {
		words = append(words, "Local")
	}
	var children []layout.FlexChild
	for _, w := range words {
		w := w
		children = append(children, hgap(6), rigid(func(gtx C) D {
			ink := th.R.Fg3
			if w == "Local" {
				ink = th.R.Sel
			}
			return caps(gtx, th, th.T.MonoSm, ink, 1.0, w)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (p *reposPage) toggleFavourite(a *App, e entry) {
	on := !p.favs[e.key]
	if p.favs == nil {
		p.favs = map[string]bool{}
	}
	if on {
		p.favs[e.key] = true
	} else {
		delete(p.favs, e.key)
	}
	a.task("favourite:"+e.key, func(ctx context.Context) (func(), error) {
		var err error
		if strings.HasPrefix(e.key, "local:") {
			err = a.store.SetLocalFavourite(ctx, e.local, on)
		} else {
			err = a.store.SetRemoteFavourite(ctx, e.slug, on)
		}
		return func() {}, err
	})
}

// detailPane is one repository: its facts, actions, README and files.
func (p *reposPage) detailPane(gtx C, a *App, e entry) D {
	th := a.th
	if e.slug != "" && p.detailFor != e.slug && a.session.signedIn() {
		p.detailFor = e.slug
		p.detail = e.repo
		slug := e.slug
		a.task("repo-detail", func(ctx context.Context) (func(), error) {
			r, err := a.gh.Repo(ctx, slug)
			return func() {
				if err == nil && p.detailFor == slug {
					p.detail = &r
				}
			}, err
		})
	}
	if e.slug == "" {
		p.detail = nil
	}
	r := p.detail
	if r != nil && r.FullName != e.slug {
		r = e.repo
	}
	tabs := []string{"Readme", "Files"}
	p.tabs.Labels = tabs
	p.actions(gtx, a, e)
	return layout.Inset{Left: 28, Right: 18, Top: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return p.head(gtx, a, e, r) }),
			vgap(13),
			rigid(func(gtx C) D {
				if e.slug == "" {
					return D{}
				}
				return p.tabs.Layout(gtx, th)
			}),
			vgap(13),
			flexed(func(gtx C) D {
				if e.slug == "" {
					return emptyNote(gtx, th, "This repository has no GitHub remote. Open it to work with its changes, history and branches.")
				}
				if p.tabs.Selected == 1 {
					return p.files(gtx, a, e.slug, r)
				}
				return p.readmePane(gtx, a, e.slug)
			}),
		)
	})
}

func (p *reposPage) actions(gtx C, a *App, e entry) {
	if p.open.Clicked(gtx) && e.local != "" {
		a.openRepo(e.local)
		a.goTo(pageChanges)
	}
	if p.clone.Clicked(gtx) && e.slug != "" && p.cloning == "" {
		p.cloneForm(a, e.slug)
	}
	if p.browse.Clicked(gtx) && e.slug != "" {
		openURL(a, "https://github.com/"+e.slug)
	}
}

func (p *reposPage) head(gtx C, a *App, e entry, r *gh.Repo) D {
	th := a.th
	name := e.slug
	if name == "" {
		name = filepath.Base(e.local)
	}
	p.open.Kind, p.open.Label = kit.PlaqueGold, "Open"
	p.clone.Kind, p.clone.Label = kit.PlaqueGold, "Clone"
	p.clone.Busy = p.cloning == e.slug && p.cloning != ""
	p.browse.Kind, p.browse.Label = kit.PlaqueQuiet, "View on GitHub"
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					if r == nil {
						return D{}
					}
					return layout.Inset{Right: 13}.Layout(gtx, func(gtx C) D { return a.avatar(gtx, r.Owner.AvatarURL, r.Owner.Login, 40) })
				}),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Section, th.R.Fg, name) }),
						rigid(func(gtx C) D {
							d := ""
							if r != nil {
								d = r.Description
							}
							if d == "" && e.local != "" {
								d = tildePath(e.local)
							}
							return para(gtx, th, th.T.Detail, th.R.Fg2, 2, d)
						}),
					)
				}),
				hgap(13),
				rigid(func(gtx C) D {
					if e.slug == "" {
						return D{}
					}
					return p.browse.Layout(gtx, th)
				}),
				hgap(4),
				rigid(func(gtx C) D {
					if e.local != "" {
						return p.open.Layout(gtx, th)
					}
					if e.slug == "" {
						return D{}
					}
					return p.clone.Layout(gtx, th)
				}),
			)
		}),
		rigid(func(gtx C) D {
			if p.cloning == "" || p.cloning != e.slug {
				return D{}
			}
			bp := kit.BladeProgress{Fraction: p.cloneFrac, Active: true}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return bp.Layout(gtx, th) })
		}),
		rigid(func(gtx C) D {
			if r == nil {
				return D{}
			}
			facts := []spec{
				{Label: "Stars", Value: thousands(r.Stars)},
				{Label: "Forks", Value: thousands(r.Forks)},
				{Label: "Issues", Value: thousands(r.OpenIssues)},
				{Label: "Branch", Value: r.DefaultBranch},
			}
			if r.License != nil && r.License.SPDXID != "" && r.License.SPDXID != "NOASSERTION" {
				facts = append(facts, spec{Label: "Licence", Value: r.License.SPDXID})
			}
			if r.Size > 0 {
				facts = append(facts, spec{Label: "Size", Value: sizeText(int64(r.Size) * 1024)})
			}
			return layout.Inset{Top: 13}.Layout(gtx, func(gtx C) D { return specStrip(gtx, th, facts) })
		}),
		rigid(func(gtx C) D {
			if e.slug == "" || !a.session.signedIn() {
				return D{}
			}
			targets := [4]pageID{pagePulls, pageActions, pageIssues, pageReleases}
			var children []layout.FlexChild
			for i := range p.jumps {
				i := i
				j := &p.jumps[i]
				j.Kind, j.Small, j.Label = kit.PlaqueQuiet, true, pages[targets[i]].name
				if j.Clicked(gtx) {
					a.setScope(e.slug)
					a.goTo(targets[i])
				}
				children = append(children, rigid(func(gtx C) D { return j.Layout(gtx, th) }))
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, children...) })
		}),
		rigid(func(gtx C) D {
			if r == nil || len(r.Topics) == 0 {
				return D{}
			}
			var labels []gh.Label
			for _, t := range r.Topics {
				labels = append(labels, gh.Label{Name: t})
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return labelChips(gtx, a, labels, 8) })
		}),
	)
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

func (p *reposPage) readmePane(gtx C, a *App, slug string) D {
	th := a.th
	if p.readmeFor != slug {
		p.readmeFor = slug
		p.readme = markdownView{}
		p.body.Position = layout.Position{}
		p.readmeErr = ""
		a.task("readme", func(ctx context.Context) (func(), error) {
			text, file, err := a.gh.ReadmeDocument(ctx, slug, "")
			return func() {
				if p.readmeFor != slug {
					return
				}
				if err != nil {
					p.readmeErr = err.Error()
					return
				}
				p.readme.setReadme(text, slug, "", file)
			}, nil
		})
	}
	if p.readmeErr != "" {
		return emptyNote(gtx, th, p.readmeErr)
	}
	if p.readme.count() == 0 {
		return a.layoutWaiting(gtx, "Reading the README")
	}
	return p.body.layout(gtx, th, p.readme.count(), func(gtx C, i int) D {
		return layout.Inset{Right: 13}.Layout(gtx, func(gtx C) D { return p.readme.block(gtx, a, i) })
	})
}

// files browses the repository's default branch on GitHub.
func (p *reposPage) files(gtx C, a *App, slug string, r *gh.Repo) D {
	th := a.th
	key := slug + ":" + p.dir
	if p.entriesFor != key {
		p.entriesFor = key
		p.entries = nil
		p.fileFor = ""
		dir := p.dir
		a.task("contents", func(ctx context.Context) (func(), error) {
			list, err := a.gh.Contents(ctx, slug, dir, "")
			return func() {
				if p.entriesFor != key {
					return
				}
				sort.SliceStable(list, func(i, j int) bool {
					if (list[i].Type == "dir") != (list[j].Type == "dir") {
						return list[i].Type == "dir"
					}
					return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
				})
				p.entries = list
			}, err
		})
	}
	crumbs := []string{slug}
	if p.dir != "" {
		crumbs = append(crumbs, strings.Split(p.dir, "/")...)
	}
	listW := min(gtx.Dp(300), gtx.Constraints.Max.X/3)
	return col(gtx,
		rigid(func(gtx C) D {
			var children []layout.FlexChild
			for i, c := range crumbs {
				i, c := i, c
				if p.crumbs == nil {
					p.crumbs = map[int]*kit.Click{}
				}
				cl, ok := p.crumbs[i]
				if !ok {
					cl = &kit.Click{}
					p.crumbs[i] = cl
				}
				if cl.Clicked(gtx) {
					p.dir = strings.Join(crumbs[1:i+1], "/")
				}
				if i > 0 {
					children = append(children, rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg3, " / ") }))
				}
				children = append(children, rigid(func(gtx C) D {
					return cl.Layout(gtx, func(gtx C) D {
						ink := th.R.Lapis
						if i == len(crumbs)-1 {
							ink = th.R.Fg
						}
						return txt(gtx, th, monoStyle(th, 12, 17), ink, c)
					})
				}))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		}),
		vgap(8),
		flexed(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
					if p.entries == nil {
						sk := kit.Skeleton{Active: true, Rows: 8}
						return sk.Layout(gtx, th)
					}
					return p.fileList.layout(gtx, th, len(p.entries), func(gtx C, i int) D {
						en := p.entries[i]
						cl := clickIn(&p.entryClick, en.Path)
						if cl.Clicked(gtx) {
							if en.Type == "dir" {
								p.dir = en.Path
							} else {
								p.showFile(a, slug, en)
							}
						}
						return listRow(gtx, th, cl, p.fileFor == slug+":"+en.Path, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								rigid(func(gtx C) D {
									g, ink := iDiff, th.R.Fg3
									if en.Type == "dir" {
										g, ink = iFolder, th.R.Lapis
									}
									return glyph(gtx, g, 16, ink)
								}),
								hgap(8),
								flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, en.Name) }),
								rigid(func(gtx C) D {
									if en.Type == "dir" {
										return D{}
									}
									return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, sizeText(en.Size))
								}),
							)
						})
					})
				}),
				hgap(13),
				flexed(func(gtx C) D {
					switch {
					case p.fileErr != "":
						return emptyNote(gtx, th, p.fileErr)
					case p.fileFor == "":
						return emptyNote(gtx, th, "Choose a file to read it.")
					case len(p.file.lines) == 0:
						return a.layoutWaiting(gtx, "Reading the file")
					}
					return p.file.layout(gtx, a)
				}),
			)
		}),
	)
}

func (p *reposPage) showFile(a *App, slug string, en gh.Content) {
	key := slug + ":" + en.Path
	p.fileFor, p.fileErr = key, ""
	p.file.lines = nil
	if en.Size > 1<<20 {
		p.fileErr = "This file is larger than 1 MB. Open it on GitHub or clone the repository."
		return
	}
	a.task("file", func(ctx context.Context) (func(), error) {
		text, err := a.gh.File(ctx, slug, en.Path, "")
		return func() {
			if p.fileFor != key {
				return
			}
			if err != nil {
				p.fileErr = sentence(err.Error())
				return
			}
			if strings.IndexByte(text, 0) >= 0 {
				p.fileErr = "This is a binary file."
				return
			}
			p.file.set(en.Path, text)
		}, nil
	})
}

var slugPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// cloneForm asks where to clone a repository and clones it with progress.
func (p *reposPage) cloneForm(a *App, slug string) {
	base := expandHome(a.settings.CloneDir)
	f := newForm("Clone a repository", "Cloning uses your GitHub CLI sign-in for private repositories. Nothing is stored in Tendril.", "Clone", func(v []string, _ []bool) {
		src, dest := strings.TrimSpace(v[0]), expandHome(v[1])
		url := src
		if slugPattern.MatchString(src) {
			url = "https://github.com/" + src + ".git"
		}
		if dest == "" {
			name := strings.TrimSuffix(filepath.Base(url), ".git")
			dest = filepath.Join(base, name)
		}
		p.startClone(a, gitx.SlugFromURL(url), url, dest)
	})
	src := f.text("Repository", slug, "owner/name or a URL", true, nil)
	dest := ""
	if slug != "" {
		dest = filepath.Join(base, slug[strings.Index(slug, "/")+1:])
	}
	f.text("Into", tildePath(dest), tildePath(filepath.Join(base, "name")), false, func(s string) string {
		if _, err := os.Stat(expandHome(s)); err == nil {
			if entries, _ := os.ReadDir(expandHome(s)); len(entries) > 0 {
				return "That folder exists and is not empty. Tendril never clones over files."
			}
		}
		return ""
	})
	_ = src
	a.openModal(f)
}

func (p *reposPage) startClone(a *App, slug, url, dest string) {
	if p.cloning != "" {
		return
	}
	p.cloning, p.cloneFrac = slug, -1
	if p.cloning == "" {
		p.cloning = url
	}
	a.task("clone", func(ctx context.Context) (func(), error) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return func() { p.cloning = "" }, err
		}
		_, err := gitx.Clone(ctx, url, dest, func(_ string, f float64) {
			a.post(func() { p.cloneFrac = f })
		})
		if err == nil {
			_ = a.store.AddLocal(ctx, dest, slug)
		}
		return func() {
			p.cloning = ""
			if err != nil {
				a.fail(err)
				return
			}
			a.notify("Cloned into "+tildePath(dest), "", nil)
			a.openRepo(dest)
			p.load(a, false)
		}, nil
	})
}

// newRepo creates a repository on GitHub, then offers to clone it.
func (p *reposPage) newRepo(a *App) {
	f := newForm("New repository", "", "Create repository", func(v []string, flags []bool) {
		n := gh.NewRepo{Org: v[0], Name: v[1], Description: v[2], Private: flags[3], AutoInit: flags[4]}
		if strings.EqualFold(n.Org, a.session.login) {
			n.Org = ""
		}
		a.task("create-repo", func(ctx context.Context) (func(), error) {
			r, err := a.gh.CreateRepo(ctx, n)
			if err != nil {
				return nil, err
			}
			return func() {
				a.notify("Created "+r.FullName, "", nil)
				p.sel = r.FullName
				p.load(a, true)
				if n.AutoInit {
					p.cloneForm(a, r.FullName)
				}
			}, nil
		})
	})
	f.text("Owner", a.session.login, "your account or an organisation", true, nil)
	f.text("Name", "", "my-project", true, func(s string) string {
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(s) {
			return "Use letters, digits, hyphens, dots and underscores."
		}
		return ""
	})
	f.text("Description", "", "Optional", false, nil)
	f.flag("Private", true)
	f.flag("Start with a README", true)
	a.openModal(f)
}
