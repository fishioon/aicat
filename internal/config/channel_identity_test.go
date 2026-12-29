package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnverifiedLegacyAccountsDoNotBlockStartup(t *testing.T) {
	home := t.TempDir()
	raw := `extensions:
  wechat-linux:one:
    channel: {plugin_id: wechat-linux, channel_id: wechat, username: one}
  wechat-linux:two:
    channel: {plugin_id: wechat-linux, channel_id: wechat, username: two}
  channel@wechat:verified:
    channel: {plugin_id: wechat-linux, channel_id: wechat, account_id: verified}
`
	if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		for _, ext := range cfg.Extensions {
			if ext.Channel != nil && ext.Channel.AccountID != "verified" {
				t.Fatal("unverified account was activated")
			}
		}
		if cfg.Extensions["channel@wechat:verified"].Channel == nil {
			t.Fatal("lost verified account")
		}
		data, err := os.ReadFile(filepath.Join(home, "state", "aicat.yaml.before-channels"))
		if err != nil || string(data) != raw {
			t.Fatal("missing original config", err)
		}
	}
}

func TestProfilesBecomeIndependentAccounts(t *testing.T) {
	home := t.TempDir()
	raw := `extensions:
  setup@wecom-local:
    channel: {plugin_id: wecom-local, channel_id: wecom}
    enabled: true
    profiles:
      "12345": {direct_remark_pattern: "^one"}
      "67890": {direct_remark_pattern: "^two"}
`
	if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, found := cfg.Extensions["setup@wecom-local"]; found {
			t.Fatal("legacy connection retained")
		}
		for id, pattern := range map[string]string{"12345": "^one", "67890": "^two"} {
			ext := cfg.Extensions["channel@wecom:"+id]
			settings, _ := ext.Values["settings"].(map[string]any)
			if ext.Enabled || ext.Channel == nil || ext.Channel.AccountID != id || settings["direct_remark_pattern"] != pattern {
				t.Fatalf("wrong profile for %s: %+v", id, ext)
			}
		}
	}
}
