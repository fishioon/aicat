// Package manifest describes trusted Agent packages without importing their drivers.
package manifest

type Package struct {
	Version                                string
	ID, Name, Publisher, Summary, NPM      string
	Protocol, Bin, ModelAPI, VersionPrefix string
	UserAgents                             []string
}
