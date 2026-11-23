//go:build e2e

package codex

import (
	"os"

	"github.com/fishioon/aicat/internal/codex/catalog"
)

func backendOrigin() string { return os.Getenv("AICAT_E2E_CODEX_BACKEND") }

func modelsDevURL() string {
	if u := os.Getenv("AICAT_E2E_MODELS_DEV"); u != "" {
		return u
	}
	return catalog.URL
}
