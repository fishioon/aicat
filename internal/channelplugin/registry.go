//go:build !e2e

package channelplugin

const useUserGitCredentials = true

func registry() string { return "https://registry.npmjs.org" }

func mirrorRegistry() string { return "https://registry.npmmirror.com" }

func catalogVersion(version string) string { return version }

func acpRegistryURL() string { return acpIndex }
