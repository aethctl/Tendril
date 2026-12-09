module github.com/aethctl/tendril

go 1.26

require (
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0
	golang.org/x/image v0.26.0
)

require (
	gioui.org v0.10.3
	github.com/alecthomas/chroma/v2 v2.27.0
	github.com/creack/pty v1.1.24
	github.com/godbus/dbus/v5 v5.2.4
	github.com/hinshun/vt10x v0.0.0-20220301184237-5011da428d02
	github.com/mattn/go-sqlite3 v1.14.53
	github.com/neovim/go-client v1.2.1
	github.com/ryoku-dev/ryoku/docs/lithic/library/go v0.0.0
	github.com/yuin/goldmark v1.7.13
	golang.org/x/net v0.48.0
)

require (
	gioui.org/shader v1.0.9 // indirect
	github.com/dlclark/regexp2/v2 v2.2.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/sys v0.39.0 // indirect
	golang.org/x/text v0.32.0 // indirect
)

replace github.com/ryoku-dev/ryoku/docs/lithic/library/go => ./third_party/lithic
