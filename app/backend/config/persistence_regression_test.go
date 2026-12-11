package config

import (
	"app/backend/types"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigWritesRejectDamagedConfig(t *testing.T) {
	const savedConnection = "connects:\n  - id: 8\n    name: saved\n    bootstrapservers: broker.test:9092\n"
	cases := map[string]string{
		"wrong field type":         savedConnection + "width: [1200]\n",
		"broken syntax":            savedConnection + "theme: [dark\n",
		"broken trailing document": savedConnection + "---\ntheme: [dark\n",
	}
	for name, original := range cases {
		t.Run(name, func(t *testing.T) {
			check := func(t *testing.T, operation func(a *AppConfig) string) {
				t.Helper()
				a := newTestApp(t)
				path := prepareConfigFixturePath(t, a)
				if err := os.WriteFile(path, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
				if err := operation(a); err == "" {
					t.Error("write unexpectedly reported success")
				}
				assertConfigFileBytes(t, path, original)
			}
			t.Run("theme", func(t *testing.T) {
				check(t, func(a *AppConfig) string { return a.SaveTheme("light") })
			})
			t.Run("preferences", func(t *testing.T) {
				check(t, func(a *AppConfig) string { return a.SavePreferences(1200, 760, "light", "en-US") })
			})
			t.Run("language", func(t *testing.T) {
				check(t, func(a *AppConfig) string {
					_, err := a.EnsureLanguage("en-US")
					return errorString(err)
				})
			})
			t.Run("registry", func(t *testing.T) {
				check(t, func(a *AppConfig) string {
					return a.SaveSchemaRegistry(types.SRConfig{URL: "https://registry.invalid"})
				})
			})
			t.Run("whole config", func(t *testing.T) {
				check(t, func(a *AppConfig) string { return a.SaveConfig(&types.Config{}) })
			})
			t.Run("import", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "connections.json")
				if err := os.WriteFile(path, []byte(`{"connects":[{"name":"imported","bootstrap_servers":"new.test:9092"}]}`), 0600); err != nil {
					t.Fatal(err)
				}
				check(t, func(a *AppConfig) string { return a.ImportConnects(path, true).Err })
			})
			t.Run("export", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "existing-backup.yaml")
				if err := os.WriteFile(path, []byte(savedConnection), 0600); err != nil {
					t.Fatal(err)
				}
				check(t, func(a *AppConfig) string { return a.ExportConnects(path).Err })
				assertConfigFileBytes(t, path, savedConnection)
			})
		})
	}
}

func TestExportConnectsDoesNotReplaceActiveConfig(t *testing.T) {
	a := newTestApp(t)
	path := prepareConfigFixturePath(t, a)
	const original = "width: 1200\nlanguage: ja-JP\nconnects:\n  - id: 8\n    name: saved\n    bootstrapservers: broker.test:9092\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.ExportConnects(path); res.Err == "" {
		t.Error("export to the active config path unexpectedly reported success")
	}
	assertConfigFileBytes(t, path, original)
}

func TestSaveConfigRejectsNil(t *testing.T) {
	a := newTestApp(t)
	path := prepareConfigFixturePath(t, a)
	const original = "language: ja-JP\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveConfig(nil); err == "" {
		t.Error("nil config unexpectedly reported success")
	}
	assertConfigFileBytes(t, path, original)
}

func prepareConfigFixturePath(t *testing.T, a *AppConfig) string {
	t.Helper()
	path, err := a.getConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertConfigFileBytes(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s changed: got %q, want %q", filepath.Base(path), got, want)
	}
}

func TestConfigPathFailureDoesNotSaveInWorkingDirectory(t *testing.T) {
	a := newTestApp(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	home := filepath.Join(t.TempDir(), "missing", "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	unrelated := filepath.Join(cwd, "config.yaml")
	const original = "language: ja-JP\n"
	if err := os.WriteFile(unrelated, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveTheme("light"); err == "" {
		t.Error("unavailable user home unexpectedly permitted a write")
	}
	assertConfigFileBytes(t, unrelated, original)
	if got := a.GetConfig().Language; got != "" {
		t.Errorf("read a config from the working directory: %q", got)
	}
}

func TestEnsureLanguageFirstRunAndNewerPreference(t *testing.T) {
	a := newTestApp(t)
	if got, err := a.EnsureLanguage("ja-JP"); err != nil || got != "ja-JP" {
		t.Fatalf("EnsureLanguage on first run = %q, %v", got, err)
	}
	if got := a.GetConfig().Language; got != "ja-JP" {
		t.Fatalf("detected language not saved: %q", got)
	}
	path := prepareConfigFixturePath(t, a)
	const newerPreference = "# keep this comment, too\nlanguage: ru-RU\nwidth: 1200\n"
	if err := os.WriteFile(path, []byte(newerPreference), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := a.EnsureLanguage("en-US"); err != nil || got != "ru-RU" {
		t.Fatalf("EnsureLanguage with a newer preference = %q, %v", got, err)
	}
	assertConfigFileBytes(t, path, newerPreference)
}

func TestSaveSchemaRegistryPreservesConnectionsAndPreferences(t *testing.T) {
	a := newTestApp(t)
	if err := a.SavePreferences(1260, 780, "light", "ja-JP"); err != "" {
		t.Fatalf("SavePreferences: %s", err)
	}
	conn := types.Connect{Id: 1, Name: "saved", BootstrapServers: "broker.test:9092", SaslPwd: "test-only"}
	if err := a.SaveConnection(conn, false).Err; err != "" {
		t.Fatalf("SaveConnection: %s", err)
	}
	settings := types.SRConfig{URL: "https://registry.invalid", User: "test", Pass: "test-only", SkipTLS: "true"}
	if err := a.SaveSchemaRegistry(settings); err != "" {
		t.Fatalf("SaveSchemaRegistry: %s", err)
	}
	got := a.GetConfig()
	if got.SchemaRegistry == nil || *got.SchemaRegistry != settings {
		t.Fatal("Schema Registry settings were not saved")
	}
	if got.Width != 1260 || got.Height != 780 || got.Theme != "light" || got.Language != "ja-JP" {
		t.Fatal("saving Registry changed application preferences")
	}
	if len(got.Connects) != 1 || got.Connects[0] != conn {
		t.Fatal("saving Registry changed the saved connection")
	}
}

func TestImportConnectsRejectsTrailingYAMLBeforeMerging(t *testing.T) {
	a := newTestApp(t)
	path := prepareConfigFixturePath(t, a)
	const original = "language: ja-JP\nconnects: []\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "connections.yaml")
	data := "connects:\n  - name: new\n    bootstrapservers: broker.test:9092\n---\nconnects: [\n"
	if err := os.WriteFile(input, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.ImportConnects(input, true); res.Err == "" {
		t.Error("import accepted only the first document and ignored a broken tail")
	}
	assertConfigFileBytes(t, path, original)
}

func TestExportConnectsPreservesBackupWhenConfigDirectoryIsAFile(t *testing.T) {
	a := newTestApp(t)
	path, err := a.getConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(path), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.yaml")
	const original = "connects:\n  - name: saved\n    bootstrapservers: broker.test:9092\n"
	if err := os.WriteFile(backup, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if res := a.ExportConnects(backup); res.Err == "" {
		t.Error("an unusable config directory was treated like an empty config")
	}
	assertConfigFileBytes(t, backup, original)
}

type configErrorReader struct{ err error }

func (r configErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestWritePrivateFilePreservesExistingDataOnIncompleteWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	const original = "connects:\n  - name: saved\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("simulated write interruption")
	if err := writePrivateFile(path, io.MultiReader(strings.NewReader("connects: ["), configErrorReader{failure})); !errors.Is(err, failure) {
		t.Fatalf("want the write failure, got %v", err)
	}
	assertConfigFileBytes(t, path, original)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected leftover temp files: %v, %v", entries, err)
	}
}

func TestConfigAndExportKeepConnectionSecretsPrivate(t *testing.T) {
	a := newTestApp(t)
	conn := types.Connect{Name: "private", BootstrapServers: "broker.test:9092", SaslPwd: "test"}
	if res := a.SaveConnection(conn, false); res.Err != "" {
		t.Fatal(res.Err)
	}
	cfg, err := a.getConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.yaml")
	if err := os.WriteFile(backup, []byte("old backup"), 0644); err != nil {
		t.Fatal(err)
	}
	if res := a.ExportConnects(backup); res.Err != "" {
		t.Fatal(res.Err)
	}
	for _, path := range []string{cfg, backup} {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "saslpwd: test") {
			t.Fatalf("missing saved connection in %s, read error: %v", path, err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0077 != 0 {
				t.Errorf("%s is accessible to other users: %v", path, info.Mode())
			}
		}
	}
}
