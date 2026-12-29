package channelplugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

func TestAgentIcon(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "package")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "logo.svg"), []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.svg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	m := Manifest{Icon: "logo.svg"}
	if err := checkAgentMetadata(dir, &m); err != nil || m.Icon != "data:image/svg+xml;base64,Zml4dHVyZQ==" {
		t.Fatal(m.Icon, err)
	}
	if checkAgentMetadata(dir, &Manifest{Icon: "../logo.svg"}) == nil {
		t.Fatal("accepted external icon")
	}
}

func TestAgentManifest(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "package")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "index.js"), filepath.Join(root, "escape.js")} {
		if err := os.WriteFile(path, []byte("throw Error('never run')"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := Descriptor{ID: "assistant", Package: "@test/assistant", Format: AgentFormat, Version: "1.0.0"}
	for _, tc := range []struct {
		bin, agent string
		ok         bool
	}{
		{`"index.js"`, `{"modelApi":"chat","protocol":"acp","bin":"assistant"}`, true},
		{`"index.js"`, `{"protocol":"acp","bin":"assistant"}`, true},
		{`"index.js"`, `{"protocol":"acp","bin":"assistant","modelApi":"invalid"}`, false},
		{`{"run":"index.js"}`, `{"modelApi":"chat","protocol":"acp","bin":"run","args":["--acp"]}`, true},
		{`{"run":"../escape.js"}`, `{"modelApi":"chat","protocol":"acp","bin":"run"}`, false},
		{`{"run":"index.js"}`, `{"modelApi":"chat","protocol":"app-server","bin":"run"}`, false},
		{`"index.js"`, `{"modelApi":"chat","protocol":"acp","bin":"missing"}`, false},
		{`"index.js"`, `{"modelApi":"chat","protocol":"acp","bin":"assistant","roomArgs":["\u0000"]}`, false},
	} {
		data := `{"name":"@test/assistant","version":"1.0.0","bin":` + tc.bin + `,"aicat":{"api":1,"id":"assistant","agent":` + tc.agent + `}}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		files, err := inspectAgent(dir, d)
		if (err == nil) != tc.ok || (tc.ok && filepath.Base(files.entry) != "index.js") {
			t.Errorf("%s: %+v %v", data, files, err)
		}
	}
}

func TestNativePackageIdentity(t *testing.T) {
	for _, spec := range agentcatalog.Packages() {
		official := Descriptor{ID: spec.ID, Package: spec.NPM, Format: AgentFormat}
		if _, ok := official.nativeAgent(); !ok {
			t.Fatalf("missing native agent %q", spec.ID)
		}
		for _, d := range []Descriptor{
			{ID: spec.ID, Package: spec.NPM, Format: AgentFormat, Source: "local.tgz"},
			{ID: spec.ID, Package: "@other/agent", Format: AgentFormat},
			{ID: "other", Package: spec.NPM, Format: AgentFormat},
		} {
			if _, ok := d.nativeAgent(); ok {
				t.Fatalf("incorrectly trusted %+v", d)
			}
		}
	}
}
