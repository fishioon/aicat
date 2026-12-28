package config

import "testing"

func TestACPSourceModels(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatal(err)
	}
	const id = "acp-test"
	var last string
	check := func(want string) {
		t.Helper()
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		s := cfg.Extensions[id]
		if s.DefaultModel != want || s.ACPRevision == last || s.ACPRevision == "" || s.AccountSession != "" {
			t.Fatalf("unexpected native profile %+v", s)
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
	check("native")
	gateway := true
	must(ChangeACPProfile(home, id, &gateway))
	check("")
	must(SetAgentModel(home, id, "provider/model", false))
	gateway = false
	must(ChangeACPProfile(home, id, &gateway))
	check("native")
	gateway = true
	must(ChangeACPProfile(home, id, &gateway))
	check("provider/model")
}
