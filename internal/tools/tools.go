//go:build tools

// Package tools pins build tools to the versions in go.mod and vendors them,
// so `go run github.com/a-h/templ/cmd/templ generate` uses exactly the templ
// that matches the vendored templ runtime (Docker, Nix and local builds alike).
package tools

import (
	_ "github.com/a-h/templ/cmd/templ"
)
