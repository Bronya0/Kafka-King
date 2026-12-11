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
	"app/backend/common"
	"app/backend/types"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"gopkg.in/yaml.v3"
)

type AppConfig struct {
	ctx context.Context
	mu  sync.Mutex
}

func (a *AppConfig) Start(ctx context.Context) {
	a.ctx = ctx
}

func (a *AppConfig) GetConfig() *types.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, config, err := a.loadConfigLocked()
	if err != nil {
		// Keep the UI usable, but never use this fallback as the basis of a write.
		return defaultConfig()
	}
	return config
}

func defaultConfig() *types.Config {
	return &types.Config{
		Width:    common.Width,
		Height:   common.Height,
		Theme:    common.Theme,
		Connects: make([]types.Connect, 0),
	}
}

// loadConfigLocked does not hide errors from the caller. Hold a.mu while using it.
func (a *AppConfig) loadConfigLocked() (string, *types.Config, error) {
	path, err := a.getConfigPath()
	if err != nil {
		return "", nil, err
	}
	config, err := readConfig(path)
	return path, config, err
}

func readConfig(path string) (*types.Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			// An existing but unreadable path (e.g. a dangling link) is not a new config.
			return nil, fmt.Errorf("read config: %w", err)
		}
		return defaultConfig(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	config := defaultConfig()
	if err := decodeSingleYAML(data, config); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return config, nil
}

func decodeSingleYAML(data []byte, value any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(value); err != nil {
		if err == io.EOF { // An empty file contains no settings.
			return nil
		}
		return err
	}
	// yaml.Unmarshal only reads the first document. Reject extra content rather
	// than silently dropping it on the next write or skipping part of an import.
	if err := decoder.Decode(new(yaml.Node)); err != io.EOF {
		if err == nil {
			return fmt.Errorf("expected a single YAML document")
		}
		return err
	}
	return nil
}

// SaveConfig replaces a whole configuration. UI edits should use the methods
// below so that a cached snapshot cannot overwrite unrelated settings.
func (a *AppConfig) SaveConfig(config *types.Config) string {
	if config == nil {
		return "config is required"
	}
	_, err := a.changeConfig(func(current *types.Config) (bool, error) {
		*current = *config
		return true, nil
	})
	return errorString(err)
}

func (a *AppConfig) SaveTheme(theme string) string {
	_, err := a.changeConfig(func(config *types.Config) (bool, error) {
		config.Theme = theme
		return true, nil
	})
	return errorString(err)
}

// SavePreferences only updates fields owned by the Settings page, keeping
// connections and Schema Registry settings saved after that page was mounted.
func (a *AppConfig) SavePreferences(width, height int, theme, language string) string {
	_, err := a.changeConfig(func(config *types.Config) (bool, error) {
		config.Width = width
		config.Height = height
		config.Theme = theme
		config.Language = language
		return true, nil
	})
	return errorString(err)
}

// EnsureLanguage sets the detected startup language only if no language was
// saved, and returns the current preference if another call already saved one.
func (a *AppConfig) EnsureLanguage(language string) (string, error) {
	config, err := a.changeConfig(func(config *types.Config) (bool, error) {
		if config.Language != "" || language == "" {
			return false, nil
		}
		config.Language = language
		return true, nil
	})
	if err != nil {
		return "", err
	}
	return config.Language, nil
}

func (a *AppConfig) SaveSchemaRegistry(settings types.SRConfig) string {
	if strings.TrimSpace(settings.URL) == "" {
		return "Schema Registry URL is required"
	}
	_, err := a.changeConfig(func(config *types.Config) (bool, error) {
		config.SchemaRegistry = &settings
		return true, nil
	})
	return errorString(err)
}

// SaveConnection edits or adds one connection without replacing other settings.
func (a *AppConfig) SaveConnection(conn types.Connect, editing bool) *types.ResultResp {
	if strings.TrimSpace(conn.Name) == "" || strings.TrimSpace(conn.BootstrapServers) == "" {
		return &types.ResultResp{Err: "connection name and bootstrap servers are required"}
	}
	return a.changeConnections(func(connects []types.Connect) ([]types.Connect, error) {
		if editing {
			for i, current := range connects {
				if current.Id == conn.Id {
					connects[i] = conn
					return connects, nil
				}
			}
			return nil, fmt.Errorf("connection %d no longer exists", conn.Id)
		}
		maxID := 0
		for _, current := range connects {
			maxID = max(maxID, current.Id)
		}
		conn.Id = maxID + 1
		return append(connects, conn), nil
	})
}

func (a *AppConfig) DeleteConnection(id int) *types.ResultResp {
	return a.changeConnections(func(connects []types.Connect) ([]types.Connect, error) {
		for i, conn := range connects {
			if conn.Id == id {
				return slices.Delete(connects, i, i+1), nil
			}
		}
		return nil, fmt.Errorf("connection %d no longer exists", id)
	})
}

func (a *AppConfig) changeConnections(change func([]types.Connect) ([]types.Connect, error)) *types.ResultResp {
	config, err := a.changeConfig(func(config *types.Config) (bool, error) {
		connects, err := change(config.Connects)
		if err != nil {
			return false, err
		}
		config.Connects = connects
		return true, nil
	})
	if err != nil {
		return &types.ResultResp{Err: err.Error()}
	}
	return &types.ResultResp{Result: map[string]any{"connects": config.Connects}}
}

// changeConfig serializes the entire read-modify-write and refuses to modify an
// unreadable config. Return false from change to leave the file untouched.
func (a *AppConfig) changeConfig(change func(*types.Config) (bool, error)) (*types.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	path, config, err := a.loadConfigLocked()
	if err != nil {
		return nil, err
	}
	changed, err := change(config)
	if err != nil {
		return nil, err
	}
	if !changed {
		return config, nil
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil && !os.IsExist(err) {
		return nil, fmt.Errorf("create config directory: %w", err)
	}
	if err := writePrivateFile(path, bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return config, nil
}

// Write settings and backups to a private temporary file. Only replace the
// destination after a complete write so disk errors cannot truncate a backup.
func writePrivateFile(path string, data io.Reader) error {
	info, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".kafka-king-*.tmp")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	defer file.Close()
	if _, err := io.Copy(file, data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func errorString(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

// connectsFile 连接配置导出/导入文件的格式：只包含连接，不含窗口等本机配置。
type connectsFile struct {
	Connects []types.Connect `json:"connects" yaml:"connects"`
}

// ExportConnects 将已保存的全部连接导出到 path（YAML）。无扩展名时自动补 .yaml。
func (a *AppConfig) ExportConnects(path string) *types.ResultResp {
	result := &types.ResultResp{}
	if path == "" {
		result.Err = "path is required"
		return result
	}
	if filepath.Ext(path) == "" {
		path += ".yaml"
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	configPath, cfg, err := a.loadConfigLocked()
	if err != nil {
		result.Err = err.Error()
		return result
	}
	if sameConfigFile(path, configPath) {
		result.Err = "cannot export connections over the active config file"
		return result
	}
	data, err := yaml.Marshal(connectsFile{Connects: cfg.Connects})
	if err != nil {
		result.Err = err.Error()
		return result
	}
	if err := writePrivateFile(path, bytes.NewReader(data)); err != nil {
		result.Err = err.Error()
		return result
	}
	result.Result = map[string]any{"count": len(cfg.Connects), "path": path}
	return result
}

func sameConfigFile(path, configPath string) bool {
	if dest, err := filepath.Abs(path); err == nil {
		if source, err := filepath.Abs(configPath); err == nil && dest == source {
			return true
		}
	}
	// Also reject alternate names for the same existing file (e.g. a hard link).
	dest, err := os.Stat(path)
	if err != nil {
		return false
	}
	source, err := os.Stat(configPath)
	return err == nil && os.SameFile(dest, source)
}

// ImportConnects 从 path 导入连接（YAML 或 JSON）。
// overwrite 为 true 时同名连接被覆盖（保留原 id），否则跳过；新增连接自动分配 id。
func (a *AppConfig) ImportConnects(path string, overwrite bool) *types.ResultResp {
	result := &types.ResultResp{}
	if path == "" {
		result.Err = "path is required"
		return result
	}
	data, err := os.ReadFile(path)
	if err != nil {
		result.Err = err.Error()
		return result
	}
	var file connectsFile
	// 旧 YAML 使用不同的字段名；JSON 必须按 Connect 的 JSON 标签解码。
	if json.Valid(data) {
		err = json.Unmarshal(data, &file)
	} else {
		err = decodeSingleYAML(data, &file)
	}
	if err != nil {
		result.Err = err.Error()
		return result
	}
	if len(file.Connects) == 0 {
		result.Err = "no connections found in file (expect a `connects` list)"
		return result
	}

	imported, updated, skipped := 0, 0, 0
	cfg, err := a.changeConfig(func(cfg *types.Config) (bool, error) {
		index := make(map[string]int, len(cfg.Connects))
		maxID := 0
		for i, c := range cfg.Connects {
			index[c.Name] = i
			if c.Id > maxID {
				maxID = c.Id
			}
		}

		for _, c := range file.Connects {
			// 过滤脏数据：无名字或无地址的连接不导入
			if c.Name == "" || c.BootstrapServers == "" {
				skipped++
				continue
			}
			if idx, ok := index[c.Name]; ok {
				if !overwrite {
					skipped++
					continue
				}
				c.Id = cfg.Connects[idx].Id // 保留本地 id，前端编辑/删除依赖它
				cfg.Connects[idx] = c
				updated++
			} else {
				maxID++
				c.Id = maxID
				cfg.Connects = append(cfg.Connects, c)
				index[c.Name] = len(cfg.Connects) - 1
				imported++
			}
		}
		return imported+updated > 0, nil
	})
	if err != nil {
		result.Err = err.Error()
		return result
	}
	result.Result = map[string]any{
		"imported": imported,
		"updated":  updated,
		"skipped":  skipped,
		"total":    len(cfg.Connects),
	}
	return result
}

func (a *AppConfig) getConfigPath() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find config directory: %w", err)
	}
	if !filepath.IsAbs(homeDir) {
		return "", fmt.Errorf("config home directory is not absolute")
	}
	home, err := os.Stat(homeDir)
	if err != nil {
		return "", fmt.Errorf("access config home directory: %w", err)
	}
	if !home.IsDir() {
		return "", fmt.Errorf("config home is not a directory: %s", homeDir)
	}
	dir := filepath.Join(homeDir, common.ConfigDir)
	// Windows can report PATH_NOT_FOUND for config.yaml if its parent is a file.
	// Distinguish that broken path from a first run before exporting an empty backup.
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() {
			info, err = os.Stat(dir) // Allow a valid directory symlink/junction.
			if err != nil {
				return "", fmt.Errorf("access config directory: %w", err)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("config directory is not a directory: %s", dir)
			}
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("access config directory: %w", err)
	}
	return filepath.Join(dir, common.ConfigPath), nil
}

// GetVersion returns the application version
func (a *AppConfig) GetVersion() string {
	return common.Version
}

func (a *AppConfig) GetAppName() string {
	return common.AppName
}

func (a *AppConfig) OpenFileDialog(options runtime.OpenDialogOptions) (string, error) {
	return runtime.OpenFileDialog(a.ctx, options)
}

func (a *AppConfig) SaveFileDialog(options runtime.SaveDialogOptions) (string, error) {
	return runtime.SaveFileDialog(a.ctx, options)
}
func (a *AppConfig) LogErrToFile(message string) {
	file, err := os.OpenFile(common.ErrLogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Println("Failed to open log file:", err)
		return
	}
	defer file.Close()

	if _, err := file.WriteString(message); err != nil {
		log.Println("Failed to write to log file:", err)
	}
}
