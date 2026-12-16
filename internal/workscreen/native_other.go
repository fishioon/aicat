//go:build !darwin || !cgo || nogui

package workscreen

import "errors"

func nativeStep(operation, bundle string) (result, error) {
	s := result{WorkScreen: WorkScreen{Apps: []Application{}}}
	if operation == "status" {
		return s, nil
	}
	return s, errors.New("虚拟工作屏需要 macOS 桌面构建")
}
