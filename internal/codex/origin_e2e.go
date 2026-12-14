//go:build e2e

package codex

import (
	"cmp"
	"os"
)

func backendOrigin() string { return os.Getenv("AICAT_E2E_CODEX_BACKEND") }

func modelsDevURL() string { return cmp.Or(os.Getenv("AICAT_E2E_MODELS_DEV"), modelsDevDefaultURL) }
