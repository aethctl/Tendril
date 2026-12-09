<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/tendril-logo-white.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/tendril-logo-black.svg">
    <img src="assets/tendril-logo-black.svg" width="132" alt="Tendril logo">
  </picture>

  <h1>Tendril</h1>
  <p><strong>Your entire GitHub workflow, natively.</strong></p>
  <p>A native GitHub desktop client for Linux, built for the way you develop.</p>
  <p>
    <img src="https://img.shields.io/badge/Linux-0d1117?style=flat-square&logo=linux&logoColor=white" alt="Linux">
    <img src="https://img.shields.io/badge/Go-0d1117?style=flat-square&logo=go&logoColor=00ADD8" alt="Go">
    <img src="https://img.shields.io/badge/Wayland%20%2B%20X11-0d1117?style=flat-square" alt="Wayland and X11">
    <img src="https://img.shields.io/badge/Neovim-0d1117?style=flat-square&logo=neovim&logoColor=57A143" alt="Neovim">
    <img src="https://img.shields.io/badge/Nix-0d1117?style=flat-square&logo=nixos&logoColor=7EBAE4" alt="Nix">
  </p>
  <p><a href="#install">Install</a> · <a href="#workflow">Workflow</a> · <a href="#make-it-yours">Appearance</a> · <a href="#plugins">Plugins</a> · <a href="#contributing">Contribute</a></p>
  <a href="assets/previews/dashboard.png"><img src="assets/previews/dashboard.png" width="100%" alt="Tendril dashboard showing GitHub contributions, repository statistics, and recent builds"></a>
  <sub>Actual Tendril interface, running natively on Linux.</sub>
</div>

## One workspace. Less switching.

Tendril brings GitHub, local Git, neovim and your shell into a single app. Browse repos, review a PR, inspect workflows, make a change and return to your development dashboard without switching to another application.

Written in Go with [Gio](https://gioui.org), Tendril uses your installed Git and GitHub CLI. No Electron or embedded webview. it runs on Wayland and X11 independently of any DE/ WM or distro.

<details>
<summary><strong>Watch a tour of Tendril</strong></summary>
<br>
<img src="assets/previews/tour.gif" width="100%" alt="animated slideshow ">
</details>

## Workflow

<table>
  <tr>
    <td width="50%" valign="top">
      <a href="assets/previews/repositories.png"><img src="assets/previews/repositories.png" width="100%" alt="Repository browser rendering a rich GitHub README with images"></a>
      <h3>Discover and explore</h3>
      Browse repos, discover open source projects, inspect files and read READMEs with their images rendered inside Tendril. Clone projects directly from the app.
    </td>
    <td width="50%" valign="top">
      <a href="assets/previews/actions.png"><img src="assets/previews/actions.png" width="100%" alt="GitHub Actions workflow with job timeline and searchable logs"></a>
      <h3>Understand every build</h3>
      Inspect workflow runs, job timelines and searchable logs. CI watch follows GitHub Actions for the commit you just pushed with progress and completion notifications.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a href="assets/previews/neovim.png"><img src="assets/previews/neovim.png" width="100%" alt="Embedded Neovim showing a Nix source file and project tree"></a>
      <h3>Neovim support</h3>
      An embedded Neovim session using your own config, plugins, keybindings and editing workflow directly inside Tendril.
    </td>
    <td width="50%" valign="top">
      <a href="assets/previews/terminal.png"><img src="assets/previews/terminal.png" width="100%" alt="Integrated PTY terminal running the user's Zsh shell and coloured file listing"></a>
      <h3>Bash, Zsh + Fish</h3>
      Open a real PTY-backed terminal in the active repository, with your installed shell and environment. 
    </td>
  </tr>
</table>

**Features**

| Workspace | Capabilities |
| :-- | :-- |
| Home | Contribution heatmap, activity, recent builds, review requests and repository overview |
| Repositories | Search, clone, create, star and browse files |
| Changes | Stage and unstage files, commit, amend, stash, fetch, pull and push |
| History | Commit graph, search and commit diffs |
| Branches | Branches, tags, remotes, worktrees, stashes and ref comparison |
| Pull requests | Conversation, changed files, checks, reviews and merging |
| Actions | Workflow runs, job timelines, searchable logs, artifacts, reruns and cancellation |
| Issues & releases | Issue management, release drafts, publishing and assets |

Destructive operations require confirmation. Tendril does not force push. GitHub authentication uses `gh`, so Tendril does not write GitHub tokens into its own configuration, cache or logs.

## Theming

<a href="assets/previews/appearance.png"><img src="assets/previews/appearance.png" width="100%" alt="Tendril appearance settings showing independent design styles, colour schemes, accent controls and theme import and export"></a>

| Interface styles | Colour schemes |
| :-- | :-- |
| Lithic (Ryoku) | Catppuccin |
| GitHub | Gruvbox |
| Material 3 (Google) | Rosé Pine |
| Adwaita (GNOME) | Nord |
| Fluent (Win11) | Tokyo Night |
| | Kanagawa |
| | Dracula |
| | Monochrome |

Includes Matugen integration, optional Ryoku palette integration (Requires Ryoku), custom palettes, theme import and export, high contrast, adjustable motion, interface scaling and a collapsible sidebar for tiled desktops.

Optional Discord Rich Presence changes its activity text and secondary artwork with the current page, including the Neovim logo in the editor. without requiring each user to configure an application ID. Repo names, branches and filenames arent shown.

## Plugins

Tendril has a versioned, manifest based extension system. Install local manifests, enable or disable plugins, and contribute new actions to the bundled catalog with a pull request. Approval is tied to the manifests digest, so modified plugins need to be approved again.

### Rashin

The first bundled plugin connects Tendril to [Prowl](https://github.com/neur0map/prowl), the model gateway behind Ryoku Rashin. It uses your existing provider configuration rather than introducing another account or credential store.

| Action | What it does |
| :-- | :-- |
| Review pull request | Analyses changed files, review comments and check metadata |
| Propose PR fixes | Generate a reviewable unified diff against a clean checkout of the exact PR head |
| Resolve conflict | Propose a resolution for a selected text conflict using the available Git stages |

Enable Rashin under **Settings → Plugins**. Connect a provider in Prowl and start its gateway, then check the connection in Tendril. On systems with Prowl installed, use:

```sh
prowl gateway
```

After configuring a provider, start the background gateway with:

```sh
prowl gateway up
```

Each AI request requires approval before sending repository context. Prowl may route that data to a remote provider. Proposed patches must be reviewed and confirmed before Tendril applies them locally. The plugin cannot run arbitrary shell commands, stage, commit, push or submit a review on your behalf.

See the [plugin development guide](plugins/README.md) for the manifest format, capabilities and contribution workflow.

## Install

### Nix

```sh
git clone https://github.com/aethctl/Tendril.git
cd Tendril
nix build .#tendril
./result/bin/tendril
```

### Build from source

Requirements: Go 1.26 or newer, Git, GitHub CLI, a C compiler, `pkg-config`, and the development libraries for Wayland, xkbcommon, EGL/GLES, Vulkan and X11 (including X11, Xcursor, Xfixes and XCB).

```sh
git clone https://github.com/aethctl/Tendril.git
cd Tendril
go build -trimpath -o tendril ./cmd/tendril
./tendril
```

For Arch Linux, see the [PKGBUILD](packaging/arch/PKGBUILD). The repository also contains a desktop entry and application icons. Neovim, Matugen, Prowl and Discord are optional integrations, not requirements for the core application.

Sign in with GitHub CLI or through Tendril's Accounts settings:

```sh
gh auth login
```

### Launch options

```sh
tendril
tendril --repo ~/src/project
tendril --page actions
tendril --monitor
```

The monitor is a compact view of development activity. The full application opens with your local repository and GitHub account available in one workspace.

## Contributing

Contribute fixes, new features, appearance improvements or plugins. Start by reading the source and the [plugin guide](plugins/README.md) if you're building an extension.

```sh
nix develop
go test -race ./...
go vet ./...
```
 See [LICENSE](LICENSE) for the project's licensing terms.

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/tendril-logo-white.svg">
    <img src="assets/tendril-logo-black.svg" width="42" alt="Tendril">
  </picture>
</div>
