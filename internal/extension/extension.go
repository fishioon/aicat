// Package extension manages the lifecycle of built-ins and installed channels.
package extension

import "github.com/fishioon/aicat/internal/channelplugin"

// Extension describes what the extensions page displays.
type Extension struct {
	StatusMessages map[string]map[string]string `json:"statusMessages,omitempty"`
	AutomaticSetup bool                         `json:"automaticSetup"`
	CanSend        bool                         `json:"canSend"`
	PackageSource  string                       `json:"packageSource,omitempty"`
	PackageOrigin  string                       `json:"packageOrigin,omitempty"`
	PackageFormat  string                       `json:"packageFormat,omitempty"`
	ConfigFields   []channelplugin.Field        `json:"configFields"`
	// ID names its section in aicat.yaml (extensions.<ID>). A built-in's ID
	// has no dot; a community package's is publisher.name.
	ID        string `json:"id"`
	Package   string `json:"package"`
	Registry  string `json:"registry"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	// Name, Summary, Lede and Categories are shown on the extensions page,
	// in the source language; the page translates them.
	Name       string   `json:"name"`
	Summary    string   `json:"summary"`
	Lede       string   `json:"lede"`
	Categories []string `json:"categories"`
	// NeedsTrust: the extension decrypts HTTPS, so it is turned on only once
	// the root certificate is trusted.
	NeedsTrust bool `json:"needsTrust"`
	// Restart says what must be restarted for turning it on or off to take
	// full effect, if anything.
	Restart string `json:"restart,omitempty"`
}
