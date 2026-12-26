// Package agentcatalog declares trusted native extensions without loading their drivers.
package agentcatalog

type Package struct {
	ID, Name, Publisher, Summary, NPM      string
	Protocol, Bin, ModelAPI, VersionPrefix string
	UserAgents                             []string
}

const DefaultID = CodexID

func Packages() []Package {
	return []Package{codexPackage}
}

func Lookup(id string) (Package, bool) {
	for _, p := range Packages() {
		if p.ID == id {
			return p, true
		}
	}
	return Package{}, false
}
