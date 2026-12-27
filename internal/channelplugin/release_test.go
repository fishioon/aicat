package channelplugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseExtractsOnlyDeclaredExecutable(t *testing.T) {
	for _, kind := range []byte{tar.TypeReg, tar.TypeSymlink} {
		var raw bytes.Buffer
		gz := gzip.NewWriter(&raw)
		tw := tar.NewWriter(gz)
		data := []byte("test binary")
		for _, h := range []*tar.Header{{Name: "../outside", Typeflag: tar.TypeReg}, {Name: "agent", Typeflag: kind}} {
			if h.Typeflag == tar.TypeReg {
				h.Size = int64(len(data))
			} else {
				h.Linkname = "../outside"
			}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if h.Size > 0 {
				if _, err := tw.Write(data); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		dest := filepath.Join(dir, "cli")
		err := extractRelease(&raw, true, "agent", dest)
		if kind == tar.TypeSymlink {
			if err == nil {
				t.Fatal("accepted linked executable")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(dest); err != nil || !bytes.Equal(b, data) {
			t.Fatal(err, string(b))
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
			t.Fatal(err, files)
		}
	}
}
