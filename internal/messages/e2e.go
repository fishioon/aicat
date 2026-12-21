//go:build e2e

package messages

import "os"

func addNativeTestContext(values map[string]string) {
	if script := os.Getenv("AICAT_E2E_WECOM_INITIALIZER"); script != "" {
		values["AICAT_NATIVE_INITIALIZER"] = script
	}
	if script := os.Getenv("AICAT_E2E_WECOM_SEND_SCRIPT"); script != "" {
		values["AICAT_NATIVE_SEND_SCRIPT"] = script
	}
}
