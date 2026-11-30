//go:build !darwin || !cgo

package agent

import "errors"

func readPrivateMessageKey(privateMessageProfile) ([]byte, error) {
	return nil, errors.New("当前构建不支持 macOS 私聊消息钥匙串")
}
