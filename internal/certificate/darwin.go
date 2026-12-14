//go:build darwin && !e2e

package certificate

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const TrustSupported = true

func securityCmd(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "/usr/bin/security", args...).CombinedOutput()
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

func Trusted(ctx context.Context, path string) (bool, error) {
	c, err := readCertificate(path)
	if err != nil || ctx.Err() != nil {
		return false, errors.Join(err, ctx.Err())
	}
	if trusted, err := alwaysTrusted(ctx, c.Raw); err != nil || !trusted {
		return false, err
	}
	out, err := securityCmd(ctx, "verify-cert", "-c", path, "-p", "ssl", "-l", "-L", "-q")
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if exitCode(err) == 1 {
		return false, nil
	}
	return false, fmt.Errorf("检查证书信任：%s (%w)", strings.TrimSpace(string(out)), err)
}

func Install(ctx context.Context, path string) error {
	c, err := readCertificate(path)
	if err != nil {
		return err
	}
	if c.CheckSignatureFrom(c) != nil {
		return errors.New("只能安装自签名的 aicat 根证书")
	}
	keychain, err := defaultKeychain(ctx)
	if err != nil {
		return err
	}
	if out, err := securityCmd(ctx, "add-trusted-cert", "-r", "trustRoot", "-k", keychain, path); err != nil {
		return commandError(ctx, "安装并信任当前用户证书", out, err)
	}
	return nil
}

func Remove(ctx context.Context, path string) error {
	root, err := readCertificate(path)
	if err != nil {
		return err
	}
	keychains, err := userKeychains(ctx)
	if err != nil {
		return err
	}
	if _, exists, e := userTrustEntry(ctx, root.Raw); e != nil {
		return e
	} else if exists {
		if out, e := securityCmd(ctx, "remove-trusted-cert", path); e != nil {
			return commandError(ctx, "移除当前用户证书信任", out, e)
		}
	}
	hash := fmt.Sprintf("%X", sha256.Sum256(root.Raw))
	for _, keychain := range keychains {
		present, e := keychainContains(ctx, keychain, root.Raw)
		if e != nil {
			return e
		}
		if present {
			if out, e := securityCmd(ctx, "delete-certificate", "-Z", hash, keychain); e != nil {
				return commandError(ctx, "删除钥匙串中的根证书", out, e)
			}
		}
		if present, e = keychainContains(ctx, keychain, root.Raw); e != nil {
			return e
		} else if present {
			return errors.New("钥匙串仍保留根证书，请重试删除")
		}
	}
	if _, exists, e := userTrustEntry(ctx, root.Raw); e != nil {
		return e
	} else if exists {
		return errors.New("系统仍保留根证书的用户信任，请重试删除")
	}
	return nil
}

func defaultKeychain(ctx context.Context) (string, error) {
	out, err := securityCmd(ctx, "default-keychain", "-d", "user")
	if err != nil {
		return "", commandError(ctx, "读取用户默认钥匙串", out, err)
	}
	p, err := strconv.Unquote(strings.TrimSpace(string(out)))
	if err != nil || !filepath.IsAbs(p) {
		return "", errors.New("无法识别用户默认钥匙串路径")
	}
	return p, nil
}

func userKeychains(ctx context.Context) ([]string, error) {
	primary, err := defaultKeychain(ctx)
	if err != nil {
		return nil, err
	}
	out, err := securityCmd(ctx, "list-keychains", "-d", "user")
	if err != nil {
		return nil, commandError(ctx, "读取当前用户钥匙串", out, err)
	}
	var result []string
	seen := map[string]bool{}
	for _, line := range append([]string{strconv.Quote(primary)}, strings.Split(string(out), "\n")...) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		p, e := strconv.Unquote(line)
		if e != nil || !filepath.IsAbs(p) {
			return nil, errors.New("无法识别当前用户钥匙串路径")
		}
		p = filepath.Clean(p)
		if !strings.HasPrefix(p, "/System/") && !strings.HasPrefix(p, "/Library/Keychains/") && !seen[p] {
			seen[p] = true
			result = append(result, p)
		}
	}
	return result, nil
}

func keychainContains(ctx context.Context, keychain string, der []byte) (bool, error) {
	out, err := securityCmd(ctx, "find-certificate", "-a", "-p", keychain)
	if err != nil {
		if ctx.Err() == nil && exitCode(err) == 44 {
			return false, nil
		}
		return false, commandError(ctx, "读取钥匙串中的证书", out, err)
	}
	for len(out) > 0 {
		block, rest := pem.Decode(out)
		if block == nil {
			break
		}
		if out = rest; block.Type == "CERTIFICATE" && bytes.Equal(block.Bytes, der) {
			return true, nil
		}
	}
	return false, nil
}

func userTrustEntry(ctx context.Context, der []byte) (trustValue, bool, error) {
	dir, err := os.MkdirTemp("", "aicat-user-trust-")
	if err != nil {
		return trustValue{}, false, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "trust.plist")
	out, err := securityCmd(ctx, "trust-settings-export", path)
	if err != nil {
		if ctx.Err() == nil && exitCode(err) == 1 && strings.Contains(string(out), "No Trust Settings were found") {
			return trustValue{}, false, nil
		}
		return trustValue{}, false, commandError(ctx, "读取当前用户证书信任", out, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return trustValue{}, false, err
	}
	var root trustValue
	if err := xml.Unmarshal(data, &root); err != nil {
		return trustValue{}, false, fmt.Errorf("解析当前用户证书信任：%w", err)
	}
	if root.XMLName.Local != "plist" || len(root.Children) != 1 || !root.Children[0].dictionary() {
		return trustValue{}, false, errors.New("无效的当前用户证书信任 plist")
	}
	list, ok := root.Children[0].lookup("trustList")
	if !ok {
		return trustValue{}, false, nil
	}
	if !list.dictionary() {
		return trustValue{}, false, errors.New("无效的当前用户证书信任列表")
	}
	fp := sha1.Sum(der)
	entry, ok := list.lookup(strings.ToUpper(hex.EncodeToString(fp[:])))
	if ok && !entry.dictionary() {
		return trustValue{}, false, errors.New("无效的当前用户证书信任记录")
	}
	return entry, ok, nil
}

func alwaysTrusted(ctx context.Context, der []byte) (bool, error) {
	entry, exists, err := userTrustEntry(ctx, der)
	if err != nil || !exists {
		return false, err
	}
	rules, ok := entry.lookup("trustSettings")
	if !ok {
		return true, nil
	}
	if rules.XMLName.Local != "array" {
		return false, errors.New("无效的当前用户证书信任规则")
	}
	if len(rules.Children) == 0 {
		return true, nil
	}
	if len(rules.Children) != 1 || !rules.Children[0].dictionary() {
		return false, nil
	}
	rule := rules.Children[0]
	if len(rule.Children) == 0 {
		return true, nil
	}
	result, ok := rule.lookup("kSecTrustSettingsResult")
	return ok && len(rule.Children) == 2 && result.XMLName.Local == "integer" && strings.TrimSpace(result.Text) == "1", nil
}

type trustValue struct {
	XMLName  xml.Name
	Text     string       `xml:",chardata"`
	Children []trustValue `xml:",any"`
}

func (v trustValue) lookup(key string) (trustValue, bool) {
	for i := 0; i < len(v.Children); i += 2 {
		if v.Children[i].Text == key {
			return v.Children[i+1], true
		}
	}
	return trustValue{}, false
}

func (v trustValue) dictionary() bool {
	if v.XMLName.Local != "dict" || len(v.Children)%2 != 0 {
		return false
	}
	seen := make(map[string]bool)
	for i := 0; i < len(v.Children); i += 2 {
		if key := v.Children[i]; key.XMLName.Local != "key" || seen[key.Text] {
			return false
		} else {
			seen[key.Text] = true
		}
	}
	return true
}

func commandError(ctx context.Context, action string, output []byte, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg := strings.TrimSpace(string(output))
	for _, s := range []string{"User canceled", "user canceled", "canceled by the user", "(-128)", "(-60006)"} {
		if strings.Contains(msg, s) {
			return ErrCanceled
		}
	}
	return fmt.Errorf("%s：%s (%w)", action, msg, err)
}
