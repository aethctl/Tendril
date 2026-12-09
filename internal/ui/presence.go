package ui

import (
	"context"
	"time"

	"gioui.org/op"
	"github.com/aethctl/tendril/internal/discord"
)

type presenceState struct {
	client                     discord.Client
	started, next, lastAttempt time.Time
	enabled                    bool
	status                     string
	lastActivity               discord.Activity
}

func (p *presenceState) close() { p.client.Close() }
func (a *App) updatePresence(gtx C) {
	if a.shot || a.opts.Monitor {
		return
	}
	p := &a.rpc
	if !a.settings.Discord {
		if p.enabled {
			p.enabled = false
			p.client.SetEnabled(false)
			p.status = "Disabled"
			a.cancelTask("discord")
			go p.client.ClearDisabled()
		}
		return
	}
	if !p.enabled {
		p.enabled = true
		p.client.SetEnabled(true)
		p.status = "Connecting…"
		p.started = time.Now()
		p.next = time.Time{}
	}
	activity := presenceActivity(a.page, a.editor.session != nil)
	if activity != p.lastActivity && !a.isBusy("discord") {
		p.next = maxTime(gtx.Now, p.lastAttempt.Add(5*time.Second))
	}
	if !gtx.Now.Before(p.next) && !a.isBusy("discord") {
		p.lastAttempt = gtx.Now
		p.next = gtx.Now.Add(15 * time.Second)
		p.lastActivity = activity
		started := p.started
		a.task("discord", func(ctx context.Context) (func(), error) {
			err := p.client.Update(ctx, activity, started)
			if ctx.Err() != nil {
				return nil, nil
			}
			return func() {
				p.status = "Connected"
				if err != nil {
					p.status = err.Error()
				}
			}, nil
		})
	}
	gtx.Execute(op.InvalidateCmd{At: maxTime(p.next, gtx.Now.Add(time.Second))})
}

func presenceActivity(page pageID, editorOpen bool) discord.Activity {
	var details, state, asset string
	switch page {
	case pageHome:
		details, state, asset = "Exploring the workspace", "Home", "home"
	case pageRepos:
		details, state, asset = "Browsing repositories", "Repositories", "repositories"
	case pageChanges:
		details, state, asset = "Preparing the next commit", "Changes", "changes"
	case pageHistory:
		details, state, asset = "Reviewing commits", "History", "history"
	case pageBranches:
		details, state, asset = "Managing branches", "Branches", "branches"
	case pagePulls:
		details, state, asset = "Reviewing pull requests", "Pull requests", "pulls"
	case pageActions:
		details, state, asset = "Watching workflows", "Actions", "actions"
	case pageIssues:
		details, state, asset = "Managing issues", "Issues", "issues"
	case pageReleases:
		details, state, asset = "Exploring releases", "Releases", "releases"
	case pageEditor:
		details = "Neovim workspace"
		if editorOpen {
			details = "Editing code with Neovim"
		}
		return discord.Activity{Details: details, State: "Editor · Neovim", SmallAsset: "tendril-editor", SmallText: "Neovim"}
	case pageTerminal:
		details, state, asset = "Working from the command line", "Terminal", "terminal"
	default:
		details, state, asset = "Customising Tendril", "Settings", "settings"
	}
	return discord.Activity{Details: details, State: state, SmallAsset: "tendril-" + asset, SmallText: state}
}
