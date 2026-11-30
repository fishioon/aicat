//go:build darwin && cgo

package agent

/*
#cgo LDFLAGS: -framework Security -framework Foundation -framework LocalAuthentication
#include <stdlib.h>
int read_private_message_key(const char*, const char*, const char*, unsigned char*, int*);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func readPrivateMessageKey(config privateMessageProfile) ([]byte, error) {
	path := C.CString(config.Keychain)
	account := C.CString(config.Account)
	requirement := C.CString(config.Requirement)
	defer C.free(unsafe.Pointer(path))
	defer C.free(unsafe.Pointer(account))
	defer C.free(unsafe.Pointer(requirement))
	data := make([]byte, 4096)
	size := C.int(len(data))
	status := C.read_private_message_key(path, account, requirement, (*C.uchar)(unsafe.Pointer(&data[0])), &size)
	if status != 0 {
		return nil, fmt.Errorf("macOS 私聊消息钥匙串读取失败 (OSStatus %d)", int(status))
	}
	return data[:int(size)], nil
}
