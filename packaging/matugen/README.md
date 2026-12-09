# Matugen template

Tendril reads Matugen colours from `~/.cache/matugen/tendril.json` first. Add
this to `~/.config/matugen/config.toml`:

```toml
[templates.tendril]
input_path = "/usr/share/tendril/matugen/tendril.json"   # or this repository's copy
output_path = "~/.cache/matugen/tendril.json"
```

Tendril watches the output file and recolours as soon as Matugen rewrites it.
With the palette source set to Automatic it also picks up Matugen's plain
`colors.json` and Ryoku's palette when no Tendril template output exists.
