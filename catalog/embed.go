// Package catalog embeds the tool catalog data: catalog.toml with the
// catalog release, tools/<id>.toml with one tool per file,
// repos/<id>.toml with the third-party apt repositories and envs/<id>.toml
// with the environment packages, and mise-names.txt with the curated list
// of mise registry short names that pack looks for as loose programs.
//
// The files are plain data; internal/catalog decodes and validates them.
// This package lives at the repository root because go:embed cannot reach
// files in parent directories.
package catalog

import (
	"embed"
	"io/fs"
)

//go:embed catalog.toml mise-names.txt tools/*.toml repos/*.toml envs/*.toml
var files embed.FS

// FS returns the embedded catalog files, rooted at the catalog directory.
func FS() fs.FS {
	return files
}
