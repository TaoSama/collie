// Duomu (collie CLI) — a quiet web console and super-agent for coding agents in herdr.
package main

import (
	_ "embed"

	"github.com/TaoSama/collie/internal/collie"
)

//go:embed LICENSE
var licenseText string

// version is set at release time (-ldflags "-X main.version=v0.1.0").
var version = "dev"

func main() {
	collie.SetLicense(licenseText)
	collie.Main(version)
}
