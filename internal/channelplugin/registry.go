//go:build !e2e

package channelplugin

const useUserGitCredentials = true

func registry() string { return "https://registry.npmjs.org" }

func catalogVersion(version string) string { return version }

func acpRegistryURL() string { return acpIndex }
