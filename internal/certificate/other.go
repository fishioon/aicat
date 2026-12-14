//go:build !darwin && !e2e

package certificate

import (
	"context"
	"errors"
)

const TrustSupported = false

func Trusted(context.Context, string) (bool, error) {
	return false, errors.New("当前平台不支持钥匙串信任检测")
}
func Install(context.Context, string) error {
	return errors.New("自动安装证书需要 macOS 桌面版")
}
func Remove(context.Context, string) error {
	return errors.New("自动移除证书需要 macOS 桌面版")
}
