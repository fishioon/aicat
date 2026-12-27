package channelplugin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent/manifest"
)

type release struct{ Version, URL, SHA512 string }

func fetchRelease(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("下载官方发行包失败（HTTP %d）", res.StatusCode)
	}
	return res.Body, nil
}

func releaseName(spec manifest.Package) string {
	if runtime.GOOS == "windows" {
		return spec.Bin + ".exe"
	}
	return spec.Bin
}

// Extract exactly one executable from the verified archive. Never run a shell installer.
func extractRelease(src io.Reader, archive bool, member, dest string) error {
	if archive {
		gz, err := gzip.NewReader(src)
		if err != nil {
			return err
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err != nil {
				return errors.New("官方发行包缺少可执行文件")
			}
			if h.Name == member && h.Typeflag == tar.TypeReg {
				break
			}
		}
		src = tr
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, 1<<30))
	err = errors.Join(err, f.Close())
	if n == 0 || n >= 1<<30 {
		return errors.New("官方发行包大小异常")
	}
	return err
}

func (s *Store) installRelease(ctx context.Context, d Descriptor, spec manifest.Package, stage string, current *Installation) error {
	body, err := fetchRelease(ctx, spec.ReleaseManifest+runtime.GOOS+"_"+runtime.GOARCH+".json")
	if err != nil {
		return err
	}
	var rel release
	err = json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&rel)
	body.Close()
	if err != nil || !validVersion(rel.Version) || !strings.HasPrefix(rel.URL, spec.ReleasePrefix) || spec.ReleasePrefix == "" || len(rel.SHA512) != 128 {
		return errors.New("官方发行信息无效")
	}
	if current != nil && current.Version == rel.Version {
		return errUnchanged
	}
	content, err := fetchRelease(ctx, rel.URL)
	if err != nil {
		return err
	}
	defer content.Close()
	tmp, err := os.CreateTemp(stage, "payload-")
	if err != nil {
		return err
	}
	defer tmp.Close()
	hash := sha512.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(content, 512<<20))
	if err != nil {
		return err
	}
	if err = s.stage(ctx, d.ID, "verifying"); err != nil {
		return err
	}
	if n >= 512<<20 || hex.EncodeToString(hash.Sum(nil)) != rel.SHA512 {
		return errors.New("官方发行包校验失败")
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	path := filepath.Join(stage, releaseName(spec))
	if err = extractRelease(tmp, strings.HasSuffix(rel.URL, ".tar.gz"), spec.ArchiveEntry, path); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Remove(tmp.Name()); err != nil {
		return err
	}
	if err = verifyAgentVersion(ctx, stage, pluginFiles{entry: path, version: rel.Version}, spec); err != nil {
		return err
	}
	installed := Installation{Package: d.Package, Version: rel.Version, Directory: rel.Version + "-" + strings.TrimPrefix(filepath.Base(stage), ".install-"), InstalledAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return s.commitInstallation(ctx, d, d.ID, stage, installed)
}

func verifyRelease(dir string, spec manifest.Package, inst Installation) (pluginFiles, error) {
	entry, err := safeEntry(dir, releaseName(spec))
	if err != nil {
		return pluginFiles{}, err
	}
	return pluginFiles{entry: entry, version: inst.Version, agent: &AgentManifest{Protocol: spec.Protocol, Bin: spec.Bin, ModelAPI: spec.ModelAPI}}, nil
}
