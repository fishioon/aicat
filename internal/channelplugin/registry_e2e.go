//go:build e2e

package channelplugin

import "os"

func registry() string {
	if value := os.Getenv("AICAT_E2E_PLUGIN_REGISTRY"); value != "" {
		return value
	}
	return "https://registry.npmjs.org"
}

func catalogSource(d Descriptor) string {
	if os.Getenv("AICAT_E2E_PLUGIN_REGISTRY") != "" {
		return d.Package
	}
	return d.Source
}

func catalogVersion(version string) string {
	if value := os.Getenv("AICAT_E2E_PLUGIN_VERSION"); value != "" {
		return value
	}
	return version
}

func (s *Store) Register(d Descriptor) error {
	defer s.invalidateStatuses()
	return s.register(d, false)
}
