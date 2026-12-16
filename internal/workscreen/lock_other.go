//go:build !darwin

package workscreen

func lockDesktop() (func(), error) { return func() {}, nil }
