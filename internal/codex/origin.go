//go:build !e2e

package codex

import "github.com/fishioon/aicat/internal/codex/catalog"

func backendOrigin() string { return "" }

func modelsDevURL() string { return catalog.URL }
