//go:build darwin && cgo && !nogui && !e2e

package app

/*
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework CoreFoundation
#include <ApplicationServices/ApplicationServices.h>
#include <dlfcn.h>
#include <stdlib.h>

// macOS 27.3 supports permissions scoped to a target app. Older SDKs lack the key.
static bool canControlApp(const char *bundle, bool prompt) {
	if (CGPreflightPostEventAccess()) return true;
	CFStringRef *target = dlsym(RTLD_DEFAULT, "kAXTrustedCheckOptionTargetBundleIdentifier");
	if (!target) return prompt && CGRequestPostEventAccess();
	CFStringRef app = CFStringCreateWithCString(NULL, bundle, kCFStringEncodingUTF8);
	if (!app) return false;
	const void *keys[] = { *target, kAXTrustedCheckOptionPrompt };
	const void *values[] = { app, prompt ? kCFBooleanTrue : kCFBooleanFalse };
	CFDictionaryRef options = CFDictionaryCreate(NULL, keys, values, 2, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	bool allowed = AXIsProcessTrustedWithOptions(options);
	CFRelease(options);
	CFRelease(app);
	return allowed;
}
*/
import "C"

import "unsafe"

func postEventAccess(bundleID string, request bool) (bool, error) {
	bundle := C.CString(bundleID)
	defer C.free(unsafe.Pointer(bundle))
	return bool(C.canControlApp(bundle, C.bool(request))), nil
}
