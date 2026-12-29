package config

import "testing"

func TestACPSourceModels(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatal(err)
	}
	const id = "acp-test"
	var last string
	check := func(want string, gateway bool) {
		t.Helper()
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		s := cfg.Extensions[id]
		if s.DefaultModel != want || s.ACPGateway != gateway || s.ACPRevision == last || s.ACPRevision == "" || s.AccountSession != "" {
			t.Fatalf("unexpected ACP profile %+v", s)
		}
		last = s.ACPRevision
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(SetAgentModel(home, id, "native", false))
	must(ChangeACPProfile(home, id, nil))
	check("native", false)
	gateway := true
	must(ChangeACPProfile(home, id, &gateway))
	check("", true)
	must(SetAgentModel(home, id, "provider/model", false))
	gateway = false
	must(ChangeACPProfile(home, id, &gateway))
	check("native", false)
	gateway = true
	must(ChangeACPProfile(home, id, &gateway))
	check("provider/model", true)
}
