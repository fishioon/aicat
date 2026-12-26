// Package manifest describes trusted Agent packages without importing their drivers.
package manifest

type Package struct {
	ID, Name, Publisher, Summary, NPM      string
	Protocol, Bin, ModelAPI, VersionPrefix string
	ProviderID, ProviderName               string
	ProviderAPIs                           []string
	LocalPaths                             []string
	UserAgents                             []string
}
