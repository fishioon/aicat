//go:build darwin && cgo && !nogui

package workscreen

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework ApplicationServices -framework ColorSync
#include <stdlib.h>
char *aicat_work_screen_step(const char *, const char *);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

func nativeStep(operation, bundle string) (result, error) {
	arg, id := C.CString(operation), C.CString(bundle)
	defer C.free(unsafe.Pointer(arg))
	defer C.free(unsafe.Pointer(id))
	raw := C.aicat_work_screen_step(arg, id)
	defer C.free(unsafe.Pointer(raw))
	var value result
	if err := json.Unmarshal([]byte(C.GoString(raw)), &value); err != nil {
		return result{}, err
	}
	if value.Error != "" {
		return value, errors.New(value.Error)
	}
	return value, nil
}
