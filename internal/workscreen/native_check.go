//go:build workscreencheck && darwin && cgo && !nogui

package workscreen

/*
#cgo CFLAGS: -DAICAT_WORKSCREEN_CHECK=1
*/
import "C"
