/*
 * Copyright 2025 Bronya0 <tangssst@163.com>.
 * Author Github: https://github.com/Bronya0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package config

import (
	"app/backend/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestApp 把配置目录重定向到临时目录，避免测试读写真实的 ~/.kafka-king
func newTestApp(t *testing.T) *AppConfig {
	t.Helper()
	home := t.TempDir()
	// os.UserHomeDir: Unix 读 HOME，Windows 读 USERPROFILE，都指到临时目录
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return &AppConfig{}
}

func TestExportImportConnects(t *testing.T) {
	a := newTestApp(t)

	cfg := &types.Config{
		Width:  1248,
		Height: 768,
		Theme:  "darkTheme",
		Connects: []types.Connect{
			{Id: 1, Name: "prod", BootstrapServers: "b1:9092,b2:9092", Sasl: "enable", SaslMechanism: "SCRAM-SHA-512", SaslUser: "u", SaslPwd: "p", SaslSessionToken: "token123", UseKerberos: "enable"},
			{Id: 2, Name: "dev", BootstrapServers: "localhost:9092"},
		},
	}
	if errStr := a.SaveConfig(cfg); errStr != "" {
		t.Fatalf("SaveConfig failed: %s", errStr)
	}

	// 导出
	exportPath := filepath.Join(t.TempDir(), "conns.yaml")
	res := a.ExportConnects(exportPath)
	if res.Err != "" {
		t.Fatalf("ExportConnects failed: %s", res.Err)
	}
	if got := res.Result["count"].(int); got != 2 {
		t.Fatalf("export count = %d, want 2", got)
	}
	if _, err := os.Stat(exportPath); err != nil {
		t.Fatalf("export file missing: %v", err)
	}

	// 清空后导入（跳过模式）
	if errStr := a.SaveConfig(&types.Config{Connects: []types.Connect{}}); errStr != "" {
		t.Fatalf("SaveConfig failed: %s", errStr)
	}
	res = a.ImportConnects(exportPath, false)
	if res.Err != "" {
		t.Fatalf("ImportConnects failed: %s", res.Err)
	}
	if res.Result["imported"].(int) != 2 || res.Result["skipped"].(int) != 0 {
		t.Fatalf("import result = %+v, want imported=2 skipped=0", res.Result)
	}
	got := a.GetConfig()
	if len(got.Connects) != 2 {
		t.Fatalf("after import connects = %d, want 2", len(got.Connects))
	}
	var prod *types.Connect
	for i := range got.Connects {
		if got.Connects[i].Name == "prod" {
			prod = &got.Connects[i]
		}
	}
	if prod == nil || prod.SaslPwd != "p" || prod.BootstrapServers != "b1:9092,b2:9092" || prod.SaslSessionToken != "token123" || prod.UseKerberos != "enable" {
		t.Fatalf("imported prod conn fields lost: %+v", prod)
	}

	// 再次导入：跳过模式下应全部 skipped，不产生重复
	res = a.ImportConnects(exportPath, false)
	if res.Result["imported"].(int) != 0 || res.Result["skipped"].(int) != 2 {
		t.Fatalf("second import result = %+v, want imported=0 skipped=2", res.Result)
	}
	if len(a.GetConfig().Connects) != 2 {
		t.Fatalf("duplicate connections created: %d", len(a.GetConfig().Connects))
	}

	// 覆盖模式：同名被更新
	cfg.Connects[1].BootstrapServers = "localhost:9093"
	if errStr := a.SaveConfig(cfg); errStr != "" {
		t.Fatalf("SaveConfig failed: %s", errStr)
	}
	res = a.ImportConnects(exportPath, true)
	if res.Result["updated"].(int) != 2 {
		t.Fatalf("overwrite import result = %+v, want updated=2", res.Result)
	}
	for _, c := range a.GetConfig().Connects {
		if c.Name == "dev" && c.BootstrapServers != "localhost:9092" {
			t.Fatalf("overwrite import did not restore dev conn: %+v", c)
		}
	}
}

func TestImportConnectsBadFile(t *testing.T) {
	a := newTestApp(t)
	dir := t.TempDir()

	// 不存在的文件
	if res := a.ImportConnects(filepath.Join(dir, "nope.yaml"), true); res.Err == "" {
		t.Fatal("expected error for missing file")
	}
	// 非 connects 格式
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("foo: bar\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if res := a.ImportConnects(bad, true); res.Err == "" {
		t.Fatal("expected error for file without connects list")
	}
}

func TestImportConnectsJSON(t *testing.T) {
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "connections.json")
	data := []byte(`{"connects":[{"name":"JSON connection","bootstrap_servers":"localhost:9092","sasl":"enable","sasl_mechanism":"SCRAM-SHA-256","sasl_user":"test-user","sasl_pwd":"test-password","use_ssh":"enable","ssh_port":2222}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	res := a.ImportConnects(path, false)
	if res.Err != "" || res.Result["imported"] != 1 {
		t.Fatalf("import result = %+v, want one imported connection", res)
	}
	connects := a.GetConfig().Connects
	if len(connects) != 1 {
		t.Fatalf("saved connections = %d, want 1", len(connects))
	}
	got := connects[0]
	if got.BootstrapServers != "localhost:9092" || got.SaslMechanism != "SCRAM-SHA-256" ||
		got.SaslUser != "test-user" || got.SaslPwd != "test-password" || got.UseSsh != "enable" || got.SshPort != 2222 {
		t.Fatal("JSON connection settings were not preserved")
	}
}

func TestSavePreferencesPreservesLatestConnectionsAndRegistry(t *testing.T) {
	a := newTestApp(t)
	openedSettings := a.GetConfig()
	latest := a.GetConfig()
	latest.Connects = append(latest.Connects, types.Connect{Id: 1, Name: "New connection", BootstrapServers: "localhost:9092"})
	latest.SchemaRegistry = &types.SRConfig{URL: "http://localhost:8081"}
	if err := a.SaveConfig(latest); err != "" {
		t.Fatalf("SaveConfig: %s", err)
	}

	width, height := openedSettings.Width+10, openedSettings.Height+10
	if err := a.SavePreferences(width, height, "light", "zh-CN"); err != "" {
		t.Fatalf("SavePreferences: %s", err)
	}
	got := a.GetConfig()
	if got.Width != width || got.Height != height || got.Theme != "light" || got.Language != "zh-CN" {
		t.Fatal("window and language preferences were not saved")
	}
	if len(got.Connects) != 1 || got.Connects[0] != latest.Connects[0] {
		t.Fatal("a previously opened Settings page overwrote newly added connections")
	}
	if got.SchemaRegistry == nil || *got.SchemaRegistry != *latest.SchemaRegistry {
		t.Fatal("a previously opened Settings page overwrote the Schema Registry settings")
	}
}

func TestImportAndExportTemporaryMSKCredentials(t *testing.T) {
	a := newTestApp(t)
	const sessionToken = "example-session-token"
	dir := t.TempDir()
	path := filepath.Join(dir, "temporary-msk.json")
	data := []byte(`{"connects":[{"name":"Temporary MSK","bootstrap_servers":"localhost:9092","sasl":"enable","sasl_mechanism":"AWS_MSK_IAM","sasl_session_token":"` + sessionToken + `"}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.ImportConnects(path, false); res.Err != "" || res.Result["imported"] != 1 {
		t.Fatalf("ImportConnects did not import the connection: %v", res.Err)
	}

	exportPath := filepath.Join(dir, "exported.yaml")
	if res := a.ExportConnects(exportPath); res.Err != "" {
		t.Fatalf("ExportConnects: %s", res.Err)
	}
	exported, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(exported), sessionToken) {
		t.Fatal("temporary AWS MSK session token was lost during persistence")
	}
}

func TestConnectionEditsUseLatestConfig(t *testing.T) {
	a := newTestApp(t)
	cfg := a.GetConfig()
	cfg.Connects = []types.Connect{{Id: 5, Name: "Local", BootstrapServers: "localhost:9092"}}
	cfg.SchemaRegistry = &types.SRConfig{URL: "http://localhost:8081"}
	if err := a.SaveConfig(cfg); err != "" {
		t.Fatalf("SaveConfig: %s", err)
	}
	if err := a.SavePreferences(1280, 720, "light", "en-US"); err != "" {
		t.Fatalf("SavePreferences: %s", err)
	}

	added := types.Connect{Id: 5, Name: "Added", BootstrapServers: "localhost:9093", SaslSessionToken: "example-session-token"}
	res := a.SaveConnection(added, false)
	if res.Err != "" {
		t.Fatalf("SaveConnection(add): %s", res.Err)
	}
	added.Id = 6 // The backend, not the previously loaded list, assigns the ID.
	if connects := res.Result["connects"].([]types.Connect); len(connects) != 2 || connects[1] != added {
		t.Fatal("save did not return the committed connection list")
	}
	added.Name = "Edited"
	if res := a.SaveConnection(added, true); res.Err != "" {
		t.Fatalf("SaveConnection(edit): %s", res.Err)
	}
	if res := a.DeleteConnection(5); res.Err != "" {
		t.Fatalf("DeleteConnection: %s", res.Err)
	}
	if res := a.DeleteConnection(5); res.Err == "" {
		t.Fatal("deleting a missing connection reported success")
	}
	if res := a.SaveConnection(cfg.Connects[0], true); res.Err == "" {
		t.Fatal("editing a removed connection reported success")
	}
	got := a.GetConfig()
	if got.Width != 1280 || got.Height != 720 || got.Theme != "light" || got.Language != "en-US" {
		t.Fatal("connection edits overwrote the current preferences")
	}
	if got.SchemaRegistry == nil || *got.SchemaRegistry != *cfg.SchemaRegistry {
		t.Fatal("connection edits overwrote the Schema Registry config")
	}
	if len(got.Connects) != 1 || got.Connects[0] != added {
		t.Fatal("the saved config did not contain the edited connection")
	}
}

func TestConnectionEditsPreserveUnreadableConfig(t *testing.T) {
	a := newTestApp(t)
	path := prepareConfigFixturePath(t, a)
	const original = "theme: dark\nconnects: [bad YAML\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.SaveConnection(types.Connect{Name: "New", BootstrapServers: "localhost:9092"}, false); res.Err == "" {
		t.Fatal("adding a connection to an unreadable config reported success")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("unreadable config was modified: %v", err)
	}
}
