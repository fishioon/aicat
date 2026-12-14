package certificate

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/lqqyt2423/go-mitmproxy/cert"
)

var (
	ErrCanceled = errors.New("已取消证书授权")
	caFiles     = []string{"mitmproxy-ca-cert.cer", "mitmproxy-ca-cert.pem", "mitmproxy-ca.pem"}
)

type Status struct {
	Name            string    `json:"name"`
	Fingerprint     string    `json:"fingerprint"`
	NotBefore       time.Time `json:"notBefore"`
	NotAfter        time.Time `json:"notAfter"`
	Trusted         bool      `json:"trusted"`
	Expired         bool      `json:"expired"`
	Supported       bool      `json:"supported"`
	Exists          bool      `json:"exists"`
	PendingDeletion bool      `json:"pendingDeletion"`
}

func expired(c *x509.Certificate) bool {
	now := time.Now()
	return now.Before(c.NotBefore) || !now.Before(c.NotAfter)
}

func readCertificate(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("无效的公开 CA 证书")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	if !c.IsCA || !c.BasicConstraintsValid {
		return nil, errors.New("证书不是有效的 CA")
	}
	return c, c.CheckSignatureFrom(c)
}

func firstCertDER(data []byte) ([]byte, bool) {
	for len(data) > 0 {
		block, rest := pem.Decode(data)
		if block == nil {
			return nil, false
		}
		if data = rest; block.Type == "CERTIFICATE" {
			return block.Bytes, true
		}
	}
	return nil, false
}

type Authority struct {
	mu        sync.RWMutex
	directory string
	ca        cert.CA
	root      *x509.Certificate
	pending   bool
}

func Open(directory string) (*Authority, error) {
	a := &Authority{directory: directory}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(a.tombstone()); err == nil {
		for _, name := range caFiles {
			b, e := os.ReadFile(filepath.Join(directory, name))
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			der, ok := firstCertDER(b)
			if !ok {
				return nil, errors.New("无法读取待删除的根证书")
			}
			if a.root, e = x509.ParseCertificate(der); e != nil {
				return nil, e
			}
			if !a.root.IsCA || a.root.CheckSignatureFrom(a.root) != nil {
				return nil, errors.New("待删除的 CA 身份无效")
			}
			a.pending = true
			return a, nil
		}
		return a, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var err error
	if a.ca, err = LoadOrCreate(directory); err != nil {
		return nil, err
	}
	a.root = a.ca.GetRootCA()
	return a, nil
}

func (a *Authority) tombstone() string  { return filepath.Join(a.directory, "identity-deleted") }
func (a *Authority) PublicPath() string { return filepath.Join(a.directory, "mitmproxy-ca-cert.pem") }

func (a *Authority) Available() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ca != nil && a.root != nil && !expired(a.root)
}

func (a *Authority) GetRootCA() *x509.Certificate {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.root
}

func (a *Authority) GetCert(host string) (*tls.Certificate, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.ca == nil || a.root == nil || expired(a.root) {
		return nil, errors.New("本机根证书不可用，HTTPS 解密已停用")
	}
	return a.ca.GetCert(host)
}

func (a *Authority) Inspect(ctx context.Context) (Status, error) {
	a.mu.RLock()
	root, pending := a.root, a.pending
	a.mu.RUnlock()
	if root == nil {
		return Status{Supported: TrustSupported}, nil
	}
	s := Status{
		Name: root.Subject.CommonName, Fingerprint: fmt.Sprintf("%X", sha256.Sum256(root.Raw)),
		NotBefore: root.NotBefore, NotAfter: root.NotAfter, Expired: expired(root),
		Supported: TrustSupported, Exists: true, PendingDeletion: pending,
	}
	if _, err := a.public(); err != nil {
		return s, err
	}
	if s.Expired || pending {
		return s, nil
	}
	var err error
	s.Trusted, err = Trusted(ctx, a.PublicPath())
	return s, err
}

func (a *Authority) public() ([]byte, error) {
	root := a.GetRootCA()
	if root == nil {
		return nil, errors.New("尚未创建根证书")
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw})
	if disk, err := os.ReadFile(a.PublicPath()); err == nil {
		if !bytes.Equal(bytes.TrimSpace(disk), bytes.TrimSpace(b)) {
			return nil, errors.New("公开证书与当前 CA 不一致")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return b, nil
}

func (a *Authority) Export(path string) error {
	b, err := a.public()
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(a.directory)
	if err != nil {
		return err
	}
	if rel, e := filepath.Rel(dir, filepath.Join(parent, filepath.Base(path))); e != nil || rel == "." || (rel != ".." && !bytes.HasPrefix([]byte(rel), []byte(".."+string(os.PathSeparator)))) {
		return errors.New("请选择证书目录以外的导出位置")
	}
	return fileio.WriteAtomic(path, b)
}

func (a *Authority) Create() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.root != nil {
		return errors.New("请先完成现有根证书的删除")
	}
	ca, err := LoadOrCreate(a.directory)
	if err != nil {
		return err
	}
	if err = os.Remove(a.tombstone()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	a.root, a.ca, a.pending = ca.GetRootCA(), ca, false
	return fileio.SyncDir(a.directory)
}

func (a *Authority) Delete(ctx context.Context, disconnect func()) error {
	root := a.GetRootCA()
	if root == nil {
		return nil
	}
	b, err := a.public()
	if err != nil {
		return err
	}
	if err = fileio.WriteAtomic(a.tombstone(), []byte(fmt.Sprintf("%X\n", sha256.Sum256(root.Raw)))); err != nil {
		return err
	}
	a.mu.Lock()
	a.ca, a.pending = nil, true
	a.mu.Unlock()
	disconnect()
	if err = fileio.WriteAtomic(a.PublicPath(), b); err != nil {
		return err
	}
	if err = Remove(ctx, a.PublicPath()); err != nil {
		return err
	}
	for _, name := range caFiles {
		path := filepath.Join(a.directory, name)
		if disk, e := os.ReadFile(path); e == nil {
			if der, ok := firstCertDER(disk); !ok || !bytes.Equal(der, root.Raw) {
				return errors.New("证书文件已被替换，已保留文件，请检查后重试")
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err = fileio.SyncDir(a.directory); err != nil {
		return err
	}
	a.mu.Lock()
	a.root, a.pending = nil, false
	a.mu.Unlock()
	return nil
}

func LoadOrCreate(directory string) (cert.CA, error) {
	privatePath, publicPath := filepath.Join(directory, "mitmproxy-ca.pem"), filepath.Join(directory, "mitmproxy-ca-cert.pem")
	info, err := os.Lstat(privatePath)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Lstat(publicPath); !errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("CA 私钥缺失，保留现有证书以避免意外更换身份")
		}
		if err = createIdentity(directory, privatePath); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("CA 身份必须是普通文件")
	}
	if err = os.Chmod(privatePath, 0600); err != nil {
		return nil, err
	}
	ca, err := cert.NewSelfSignCA(directory)
	if err != nil {
		return nil, err
	}
	if pair, err := os.ReadFile(privatePath); err != nil {
		return nil, err
	} else if _, err = tls.X509KeyPair(pair, pair); err != nil {
		return nil, fmt.Errorf("CA 证书与私钥不匹配: %w", err)
	}
	root := ca.GetRootCA()
	if !root.IsCA || root.CheckSignatureFrom(root) != nil {
		return nil, errors.New("CA 身份无效")
	}
	return ca, fileio.WriteAtomic(publicPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw}))
}

func createIdentity(directory, privatePath string) error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "aicat", Organization: []string{"aicat"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(3 * 365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	content := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	tmp, err := os.CreateTemp(directory, ".identity-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(content); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), privatePath); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
