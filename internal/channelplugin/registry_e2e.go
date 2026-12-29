//go:build e2e

package channelplugin

import "os"

const useUserGitCredentials = false

func registry() string {
	if value := os.Getenv("AICAT_E2E_PLUGIN_REGISTRY"); value != "" {
		return value
	}
	return "https://registry.npmjs.org"
}

func mirrorRegistry() string {
	if value := os.Getenv("AICAT_E2E_PLUGIN_MIRROR"); value != "" {
		return value
	}
	return "https://registry.npmmirror.com"
}

// Keep fixture installs on the local registry even when production uses private Git repositories.
func init() {
	if os.Getenv("AICAT_E2E_PLUGIN_REGISTRY") != "" {
		for i, d := range Catalog {
			if d.Source != "" {
				if v := os.Getenv("AICAT_E2E_PLUGIN_VERSION"); v != "" {
					Catalog[i].Source = ""
					Catalog[i].Version = v
				} else {
					Catalog[i].Source = d.Package
				}
			}
		}
	}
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

func acpRegistryURL() string {
	if u := os.Getenv("AICAT_E2E_ACP_REGISTRY"); u != "" {
		return u
	}
	return acpIndex
}
