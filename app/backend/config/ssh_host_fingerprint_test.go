package config

import (
	"app/backend/types"
	"os"
	"path/filepath"
	"testing"
)

func TestSSHHostFingerprintConfigRoundTrip(t *testing.T) {
	a := newTestApp(t)
	const pin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const connections = `{"connects":[
		{"name":"pinned","bootstrap_servers":"broker.test:9092","use_ssh":"enable","ssh_host_fingerprint":"` + pin + `"},
		{"name":"legacy","bootstrap_servers":"broker.test:9092","use_ssh":"enable"}
	]}`
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "connections.json")
	if err := os.WriteFile(jsonPath, []byte(connections), 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.ImportConnects(jsonPath, false); res.Err != "" {
		t.Fatalf("import JSON: %s", res.Err)
	}
	checkSaved := func() {
		t.Helper()
		got := a.GetConfig().Connects
		if len(got) != 2 || got[0].Name != "pinned" || got[0].SshHostFingerprint != pin ||
			got[1].Name != "legacy" || got[1].SshHostFingerprint != "" {
			t.Fatal("pinned and legacy SSH fingerprints did not survive config persistence")
		}
	}
	checkSaved()

	yamlPath := filepath.Join(dir, "backup.yaml")
	if res := a.ExportConnects(yamlPath); res.Err != "" {
		t.Fatalf("export YAML: %s", res.Err)
	}
	if err := a.SaveConfig(&types.Config{}); err != "" {
		t.Fatalf("clear saved config: %s", err)
	}
	if res := a.ImportConnects(yamlPath, false); res.Err != "" {
		t.Fatalf("import YAML: %s", res.Err)
	}
	checkSaved()
}
