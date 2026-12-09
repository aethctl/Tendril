package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/config"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/aethctl/tendril/internal/plugins"
	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

type pluginState struct {
	catalog                      []plugins.Manifest
	problems                     []string
	enable, remove               map[string]*kit.Plaque
	install, reloadButton, check kit.Plaque
	providerStatus               string
}

func pluginDir() string { return filepath.Join(xdg.ConfigDir(), "plugins") }

func (p *pluginState) reload() {
	p.catalog, p.problems = plugins.Load(pluginDir())
	if p.enable == nil {
		p.enable = map[string]*kit.Plaque{}
		p.remove = map[string]*kit.Plaque{}
	}
}

func (a *App) pluginRows() []W {
	p := &a.plugins
	th := a.th
	rows := []W{
		headRow(a, "Plugins", "04 / 07"),
		func(g C) D {
			return para(g, th, th.T.Body, th.R.Fg2, 0, "Optional extensions for pull requests and local conflicts. Plugins are disabled until approved. The Prowl provider may send selected repository context to your configured AI service.")
		},
		func(g C) D {
			p.install.Label, p.install.Kind = "Install manifest", kit.PlaqueGold
			p.reloadButton.Label, p.reloadButton.Kind = "Reload", kit.PlaqueQuiet
			if p.reloadButton.Clicked(g) {
				p.reload()
				for id, digest := range a.settings.Plugins {
					found := false
					for _, m := range p.catalog {
						if m.ID == id && m.Digest == digest {
							found = true
							break
						}
					}
					if !found {
						delete(a.settings.Plugins, id)
						a.cancelTask("plugin")
					}
				}
				a.saveSettings()
			}
			if p.install.Clicked(g) {
				f := newForm("Install a plugin", "Select a local plugin.json file. Tendril validates its API and supported actions. Installation does not enable the plugin.", "Install", func(v []string, _ []bool) {
					raw, err := plugins.ReadManifest(expandHome(v[0]))
					if err != nil {
						a.fail(err)
						return
					}
					p.reload()
					m, err := plugins.ValidateInstall(raw, p.catalog)
					if err != nil {
						a.fail(err)
						return
					}
					target := filepath.Join(pluginDir(), m.ID+".json")
					if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
						a.fail(errors.New("plugin file already exists"))
						return
					}
					if err := config.WriteAtomic(target, raw); err != nil {
						a.fail(err)
						return
					}
					p.reload()
					a.notify("Plugin installed", "", nil)
				})
				f.text("Manifest path", "", "/path/to/plugin.json", true, nil)
				a.openModal(f)
			}
			return layout.Flex{}.Layout(g, rigid(func(g C) D { return p.install.Layout(g, th) }), hgap(8), rigid(func(g C) D { return p.reloadButton.Layout(g, th) }))
		},
	}
	rows = append(rows, settingRow(a, "Prowl gateway", "Use your existing provider connection. "+p.providerStatus, func(g C) D {
		p.check.Kind, p.check.Label = kit.PlaqueLine, "Check connection"
		p.check.Busy = a.isBusy("plugin-provider")
		if p.check.Clicked(g) && !p.check.Busy {
			p.providerStatus = "Checking…"
			a.task("plugin-provider", func(ctx context.Context) (func(), error) {
				provider, err := plugins.LocalProwl()
				if err == nil {
					err = provider.Ready(ctx)
				}
				status := "Ready"
				if err != nil {
					status = err.Error()
				}
				return func() { p.providerStatus = status }, nil
			})
		}
		return p.check.Layout(g, th)
	}))
	if a.isBusy("plugin") {
		rows = append(rows, func(g C) D {
			return para(g, th, th.T.Detail, th.R.Fg2, 0, "A plugin request is running. You can cancel it using its notification or disable the plugin.")
		})
	}
	for _, m := range p.catalog {
		m := m
		if p.enable[m.ID] == nil {
			p.enable[m.ID] = &kit.Plaque{}
			p.remove[m.ID] = &kit.Plaque{}
		}
		rows = append(rows, settingRow(a, m.Name+" · "+m.Version, m.Description+" Provider: Prowl. "+fmt.Sprintf("%d actions.", len(m.Actions)), func(g C) D {
			b := p.enable[m.ID]
			b.Kind, b.Label = kit.PlaqueLine, "Enable"
			enabled := plugins.Enabled(m, a.settings.Plugins)
			if enabled {
				b.Kind, b.Label = kit.PlaqueQuiet, "Disable"
			}
			if b.Clicked(g) {
				if enabled {
					delete(a.settings.Plugins, m.ID)
					a.cancelTask("plugin")
					a.saveSettings()
				} else {
					a.ask("Enable "+m.Name+"?", "This plugin can send explicitly approved repository context to your configured Prowl provider and propose local patches. It cannot run commands or apply changes by itself.", "Enable plugin", false, "", func() {
						if a.settings.Plugins == nil {
							a.settings.Plugins = map[string]string{}
						}
						a.settings.Plugins[m.ID] = m.Digest
						a.saveSettings()
					})
				}
			}
			return b.Layout(g, th)
		}))
		if m.Local {
			rows = append(rows, func(g C) D {
				b := p.remove[m.ID]
				b.Label, b.Kind = "Remove "+m.Name, kit.PlaqueQuiet
				if b.Clicked(g) {
					a.ask("Remove "+m.Name+"?", "The local manifest will be removed.", "Remove plugin", true, "", func() {
						if err := os.Remove(filepath.Join(pluginDir(), m.ID+".json")); err != nil {
							a.fail(err)
							return
						}
						delete(a.settings.Plugins, m.ID)
						a.cancelTask("plugin")
						a.saveSettings()
						p.reload()
					})
				}
				return b.Layout(g, th)
			})
		}
	}
	for _, problem := range p.problems {
		problem := problem
		rows = append(rows, func(g C) D { return para(g, th, th.T.Detail, th.R.Fg2, 0, problem) })
	}
	return rows
}

type pluginChoice struct {
	manifest plugins.Manifest
	action   plugins.Action
	click    kit.Plaque
}
type pluginMenu struct {
	dialog  kit.Dialog
	choices []pluginChoice
	list    scroller
	close   kit.Plaque
	run     func(pluginChoice)
}

func (a *App) choices(kind string) []pluginChoice {
	var out []pluginChoice
	for _, m := range a.plugins.catalog {
		if !plugins.Enabled(m, a.settings.Plugins) {
			continue
		}
		for _, action := range m.Actions {
			if action.Context == kind {
				out = append(out, pluginChoice{manifest: m, action: action})
			}
		}
	}
	return out
}
func (a *App) openPluginMenu(choices []pluginChoice, run func(pluginChoice)) {
	m := &pluginMenu{choices: choices, run: run}
	m.dialog.Open = true
	m.dialog.Width = 520
	a.openModal(m)
}

func (m *pluginMenu) layout(g C, a *App) bool {
	th := a.th
	m.close.Label, m.close.Kind = "Cancel", kit.PlaqueQuiet
	if m.close.Clicked(g) {
		m.dialog.Dismiss(g)
	}
	for i := range m.choices {
		c := &m.choices[i]
		c.click.Label, c.click.Kind = c.manifest.Name+" · "+c.action.Title, kit.PlaqueLine
		if c.click.Clicked(g) {
			m.dialog.Dismiss(g)
			choice := *c
			a.post(func() { m.run(choice) })
			break
		}
	}
	m.dialog.Layout(g, th, "Plugin actions", func(g C) D {
		g.Constraints.Max.Y = min(g.Constraints.Max.Y, g.Dp(380))
		return m.list.layout(g, th, len(m.choices), func(g C, i int) D {
			return layout.Inset{Bottom: 8}.Layout(g, func(g C) D { return m.choices[i].click.Layout(g, th) })
		})
	}, func(g C) D { return m.close.Layout(g, th) }, func(g C) D { return D{} })
	return m.dialog.Open || !m.dialog.Closed()
}

func (a *App) pullPluginButton(g C, p *pullsPage, d *gh.PullDetail) D {
	choices := a.choices("pull")
	if len(choices) == 0 {
		return D{}
	}
	b := &p.pluginMenu
	b.Label, b.Kind, b.Small = "Plugins", kit.PlaqueLine, true
	b.Busy = a.isBusy("plugin")
	if b.Clicked(g) && !b.Busy {
		detail := *d
		var repo *gitx.Repo
		if a.repo != nil {
			r := a.repo.repo
			repo = &r
		}
		a.openPluginMenu(choices, func(c pluginChoice) {
			a.requestPlugin(c, "PR #"+fmt.Sprint(detail.Number)+" · "+detail.Repo, func(ctx context.Context) (plugins.Snapshot, string, error) {
				return a.pullPluginContext(ctx, c.action, detail, repo)
			})
		})
	}
	return layout.Inset{Bottom: 8}.Layout(g, func(g C) D { return b.Layout(g, a.th) })
}

func (a *App) pullPluginContext(ctx context.Context, action plugins.Action, d gh.PullDetail, repo *gitx.Repo) (plugins.Snapshot, string, error) {
	var snap plugins.Snapshot
	latest, err := a.gh.PullDetail(ctx, d.Repo, d.Number)
	if err != nil {
		return snap, "", err
	}
	if latest.HeadOid != d.HeadOid {
		return snap, "", errors.New("PR head changed; reopen the pull request")
	}
	files, err := a.gh.PullFiles(ctx, d.Repo, d.Number)
	if err != nil {
		return snap, "", err
	}
	if len(files) != latest.ChangedFiles {
		return snap, "", errors.New("PR file list is incomplete")
	}
	reviews, err := a.gh.PullReviewComments(ctx, d.Repo, d.Number)
	if err != nil {
		return snap, "", err
	}
	allowed := []string{}
	for _, f := range files {
		if f.Status == "modified" || f.Status == "added" || f.Status == "renamed" {
			allowed = append(allowed, f.Filename)
		}
	}
	if action.Result == "patch" {
		if repo == nil {
			return snap, "", errors.New("open a local checkout of the PR head first")
		}
		snap, err = plugins.PullSnapshot(ctx, *repo, d.HeadOid, allowed)
		if err != nil {
			return snap, "", err
		}
		allowed = snap.AllowedPaths()
	}
	// Serialize only the review context, never credentials or the whole workspace.
	payload := struct {
		Title, Body, Repository, Head string
		Files                         []gh.PullFile
		Reviews                       []gh.PullReviewComment
		Timeline                      []gh.TimelineItem
		Checks                        []gh.Check
		AllowedPaths                  []string
		LocalSource                   map[string]string `json:",omitempty"`
	}{latest.Title, latest.Body, latest.Repo, latest.HeadOid, files, reviews, latest.Timeline, latest.Checks, allowed, nil}
	data, err := json.Marshal(payload)
	if err != nil {
		return snap, "", err
	}
	if len(data) > plugins.MaxContext {
		return snap, "", errors.New("PR context exceeds 96 KiB; narrow the pull request before using this action")
	}
	if action.Result == "patch" {
		payload.LocalSource, err = snap.Source(ctx, plugins.MaxContext-len(data)-128)
		if err != nil {
			return snap, "", err
		}
		data, err = json.Marshal(payload)
		if err != nil {
			return snap, "", err
		}
		if len(data) > plugins.MaxContext {
			return snap, "", errors.New("PR context exceeds 96 KiB")
		}
	}
	current, err := a.gh.Pull(ctx, d.Repo, d.Number)
	if err != nil {
		return snap, "", err
	}
	if current.Head.SHA != d.HeadOid {
		return snap, "", errors.New("PR head changed while reading context")
	}

	return snap, string(data), nil
}

func (a *App) conflictPluginButton(g C, p *changesPage) D {
	choices := a.choices("conflict")
	if len(choices) == 0 || a.repo == nil {
		return D{}
	}
	path := ""
	for _, c := range a.repo.status.Changes {
		if c.Conflict && !c.Submodule {
			if path == "" || c.Path == p.path {
				path = c.Path
			}
		}
	}
	if path == "" {
		return D{}
	}
	b := &p.pluginMenu
	b.Label, b.Kind, b.Small = "Resolve with plugin", kit.PlaqueLine, true
	b.Busy = a.isBusy("plugin")
	if b.Clicked(g) && !b.Busy {
		repo := a.repo.repo
		a.openPluginMenu(choices, func(c pluginChoice) {
			a.requestPlugin(c, path, func(ctx context.Context) (plugins.Snapshot, string, error) {
				return plugins.ConflictSnapshot(ctx, repo, path)
			})
		})
	}
	return b.Layout(g, a.th)
}

func (a *App) requestPlugin(c pluginChoice, target string, collect func(context.Context) (plugins.Snapshot, string, error)) {
	if !plugins.Enabled(c.manifest, a.settings.Plugins) {
		return
	}
	if a.isBusy("plugin") {
		a.fail(errors.New("another plugin request is running"))
		return
	}
	f := newForm(c.action.Title, "Target: "+target+". This sends PR diffs, review comments, check metadata and relevant local files, or the selected conflict and its Git stages, to your configured Prowl model, which may be a remote provider. Do not send confidential material unless authorised. No files will be changed automatically.", "Send to Prowl", func(v []string, _ []bool) {
		if !plugins.Enabled(c.manifest, a.settings.Plugins) {
			return
		}
		action := c.action
		if strings.TrimSpace(v[0]) != "" {
			action.Prompt += "\nUser guidance: " + v[0]
		}
		a.task("plugin", func(ctx context.Context) (func(), error) {
			provider, err := plugins.LocalProwl()
			if err != nil {
				return nil, err
			}
			snap, data, err := collect(ctx)
			if err != nil {
				return nil, err
			}
			proposal, err := provider.Run(ctx, action, data)
			if err != nil {
				return nil, err
			}
			validErr := ""
			if proposal.Patch != "" {
				if err := snap.Validate(ctx, proposal.Patch); err != nil {
					validErr = err.Error()
				}
			}
			return func() {
				if !plugins.Enabled(c.manifest, a.settings.Plugins) {
					return
				}
				a.openPluginResult(c, target, snap, proposal, validErr)
			}, nil
		})
		a.notify("Plugin request started", "Cancel", func() { a.cancelTask("plugin") })
	})
	f.long("Optional instructions", "", "Focus on a particular review finding")
	a.openModal(f)
}

func (a *App) openPluginResult(c pluginChoice, target string, snap plugins.Snapshot, p plugins.Proposal, invalid string) {
	intro := target + " · " + c.manifest.Name
	if p.Patch == "" {
		f := newForm(c.action.Title, intro, "Close", func([]string, []bool) {})
		// Keep the full response selectable in the text field.
		f.intro = target
		f.long("Review", p.Summary, "")
		a.openModal(f)
		return
	}
	if invalid != "" {
		intro += "\nPatch validation failed: " + invalid
	}
	f := newForm("Review proposed patch", intro, "Apply to working tree", func(v []string, _ []bool) {
		if !plugins.Enabled(c.manifest, a.settings.Plugins) {
			return
		}
		if a.repo == nil || a.repo.repo.Dir != snap.Repo.Dir {
			a.fail(errors.New("return to the original local repository"))
			return
		}
		patch := v[1]
		if !strings.HasSuffix(patch, "\n") {
			patch += "\n"
		}
		a.ask("Apply this patch?", "Only the approved local files are modified. Changes are not staged, committed, pushed or submitted to GitHub.", "Apply patch", false, "", func() {
			if !plugins.Enabled(c.manifest, a.settings.Plugins) {
				return
			}
			a.gitOp("plugin-apply", "Plugin patch applied locally", func(ctx context.Context, r gitx.Repo) error {
				if r.Dir != snap.Repo.Dir {
					return errors.New("repository changed")
				}
				return snap.Apply(ctx, patch)
			})
		})
	})
	f.dialog.Width = 760
	f.long("Explanation", p.Summary, "")
	f.long("Unified diff", p.Patch, "")
	a.openModal(f)
}
