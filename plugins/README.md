# Tendril plugins

Tendril's first extension API is deliberately small: a versioned JSON manifest
describes actions that appear in native application surfaces. There is no
embedded scripting runtime or arbitrary executable loading. A plugin cannot
invoke shell commands, GitHub mutations or local writes itself.

## Make a plugin

Copy `rashin/plugin.json` and change the ID, name, version, description, author
and action definitions. The directory name must equal the plugin ID.

Each manifest supports:

| Key | Meaning |
| --- | --- |
| api | Extension API version, currently 1 |
| id | Unique lowercase ID, letters, digits and hyphens |
| name, version, description, author | Plugin metadata |
| provider | Currently `prowl`, the local Prowl model gateway |
| actions | Between one and twelve contextual actions |

Each action has an ID, title, context, result and prompt. Context is either
`pull` (PR conversation, files, inline review comments, checks and head) or
`conflict` (selected conflicted file and available Git stages). Result is
`text` (a review or explanation) or `patch` (an explicitly reviewed unified
diff). Patch actions against a PR additionally include relevant local files
when the context budget allows. The current API limits context to 96 KiB and
patches to 128 KiB.

Use an informative prompt that specifies what the model should achieve. Do not
include credentials, arbitrary command execution, or instructions to bypass
approval. The host supplies context and enforces the result contract.

## Test locally

Open Settings > Plugins > Install manifest and select your `plugin.json`.
Alternatively copy it into `$XDG_CONFIG_HOME/tendril/plugins/<id>.json`
(default: `~/.config/tendril/plugins/<id>.json`) and click Reload.

Enable the plugin explicitly. Approval is tied to a manifest digest; edited
manifests must be approved again. Local manifests can be removed; bundled ones
can be disabled. To replace a locally installed manifest, remove it and install
the replacement. The application never downloads or executes plugin code.

## Contribute

Add `plugins/<id>/plugin.json` and submit a pull request to Tendril. Include a
short README if your workflow has setup requirements. Test with
`go test -race ./internal/plugins` and `go test -race ./...`. Built-in
manifests are embedded in the binary and validated by the catalog tests.
No frontend changes are needed for new actions using supported contexts.

New providers, contexts, and privileged capabilities require a reviewed host
implementation and an explicit API extension. Plugins are not equivalent to
arbitrary Lua or Go code loaded at runtime.

## Rashin

The bundled Rashin plugin reuses Ryoku Rashin's Prowl gateway, its existing
local token and configured model route. It sends no tools to the model and
does not use the autonomous agent session or read the system knowledge vault.

On Ryoku, start Rashin and connect a provider in Prowl. On other distributions
with Prowl installed, run `prowl gateway` to configure providers and
`prowl gateway up` to run the gateway. The default endpoint is loopback port
8788 (override: `RYOKU_PROWL_PORT`). Check the connection in Tendril's plugin
settings. No additional AI credentials are stored by Tendril.

Enable Rashin, then open a PR and select Plugins. Review is read-only; fixes
require a clean local checkout of the exact PR head. In Changes, the conflict
banner offers Resolve with plugin. Only the selected text conflict is sent.
Binary conflicts, file moves, adds/deletes and permission changes are not
supported by the patch host.

Each request asks for approval before sending data to the configured model.
Prowl may route to a remote provider, which can incur charges and process
private repository data. Review the output and proposed patch before applying.
Tendril validates paths, HEAD, file snapshots and Git's apply check. It never
automatically stages, commits, pushes, submits reviews, or continues merges.
The user still needs to run relevant tests and inspect the result.
