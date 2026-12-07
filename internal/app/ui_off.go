//go:build nogui

package app

import "fmt"

func Version(fallback string) string { return fallback }
func Run(Options, string) error      { return fmt.Errorf("this CLI build has no UI; use aicat serve") }
