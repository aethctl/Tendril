package plugins

import "embed"

//go:embed */plugin.json
var Catalog embed.FS
