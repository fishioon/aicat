package channelplugin

import (
	"os"
	"path/filepath"
	"testing"
)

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
		{`"index.js"`, `{"protocol":"acp","bin":"assistant"}`, true},
		{`{"run":"index.js"}`, `{"protocol":"acp","bin":"run","args":["--acp"]}`, true},
		{`{"run":"../escape.js"}`, `{"protocol":"acp","bin":"run"}`, false},
		{`{"run":"index.js"}`, `{"protocol":"app-server","bin":"run"}`, false},
		{`"index.js"`, `{"protocol":"acp","bin":"missing"}`, false},
		{`"index.js"`, `{"protocol":"acp","bin":"assistant","roomArgs":["\u0000"]}`, false},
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
