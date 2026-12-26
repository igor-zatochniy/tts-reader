package main

import (
	"embed"
	"io/fs"
)

//go:embed ui/index.html
var localDashboardHTML string

//go:embed ui/assets
var assets embed.FS

var dashboardFiles = func() fs.FS {
	sub, err := fs.Sub(assets, "ui")
	if err != nil {
		panic(err)
	}
	return sub
}()
