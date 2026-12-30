//go:build (!darwin || !cgo) && !nogui && !e2e

package app

func postEventAccess(string, bool) (bool, error) { return true, nil }
