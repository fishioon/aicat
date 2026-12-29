package channelplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

func (s Status) CanCheckVersion() bool {
	if !s.Installed || s.Version != "" {
		return false
	}
	_, native := s.nativeAgent()
	return native
}

// LatestAgentVersion reads only the latest tag of a catalog Agent that follows
// npm. Custom sources and pinned packages have different update rules.
func (s Status) LatestAgentVersion(ctx context.Context) (string, error) {
	if !s.CanCheckVersion() {
		return "", errors.New("此扩展不跟随 npm 最新版本")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	endpoint := strings.TrimSuffix(s.Registry, "/") + "/" + s.Package + "/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("npm: HTTP %d", res.StatusCode)
	}
	var pkg struct{ Name, Version string }
	const max = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || len(raw) > max || json.Unmarshal(raw, &pkg) != nil || pkg.Name != s.Package ||
		!validVersion(pkg.Version) || !semver.IsValid("v"+pkg.Version) {
		return "", errors.New("npm 返回的包名或版本无效")
	}
	if semver.Compare("v"+pkg.Version, "v"+s.InstalledVersion) < 0 {
		return "", errors.New("下载源版本低于已安装版本")
	}
	return pkg.Version, nil
}
