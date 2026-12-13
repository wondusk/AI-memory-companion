package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/backup"
	"amc/internal/config"
	"amc/internal/logging"
	"amc/internal/secret"
)

// WebDAVSettings 是暴露给界面的 WebDAV 配置（不含明文密码）。
type WebDAVSettings struct {
	URL         string `json:"url"`
	Username    string `json:"username"`
	HasPassword bool   `json:"has_password"`
}

func (a *App) webdavConfigPath() string {
	return filepath.Join(config.RootDir(), "data", "webdav.json")
}

func (a *App) webdavSecretPath() string {
	return filepath.Join(config.RootDir(), "data", "webdav.secret")
}

type webdavStored struct {
	URL      string `json:"url"`
	Username string `json:"username"`
}

// GetWebDAV 返回当前 WebDAV 配置（密码不回传，只告知是否已保存）。
func (a *App) GetWebDAV() WebDAVSettings {
	var st webdavStored
	if data, err := os.ReadFile(a.webdavConfigPath()); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return WebDAVSettings{
		URL: st.URL, Username: st.Username,
		HasPassword: secret.Exists(a.webdavSecretPath()),
	}
}

// SaveWebDAV 保存 WebDAV 配置；password 留空则保留已保存的密码（DPAPI 加密）。
func (a *App) SaveWebDAV(url, username, password string) (WebDAVSettings, error) {
	url = strings.TrimSpace(url)
	username = strings.TrimSpace(username)
	if url != "" {
		if !strings.HasPrefix(url, "https://") {
			return a.GetWebDAV(), fmt.Errorf("WebDAV 地址必须使用 https://（已禁用明文 http，防止凭证明文传输）")
		}
	}
	if err := os.MkdirAll(filepath.Dir(a.webdavConfigPath()), 0o755); err != nil {
		return a.GetWebDAV(), err
	}
	st := webdavStored{URL: url, Username: username}
	data, _ := json.MarshalIndent(st, "", "  ")
	if err := os.WriteFile(a.webdavConfigPath(), data, 0o600); err != nil {
		return a.GetWebDAV(), err
	}
	if strings.TrimSpace(password) != "" {
		if err := secret.Save(a.webdavSecretPath(), password); err != nil {
			return a.GetWebDAV(), err
		}
	}
	logging.Info("WebDAV 配置已保存：%s（用户 %s）", url, username)
	return a.GetWebDAV(), nil
}

// ClearWebDAVPassword 删除已保存的 WebDAV 密码。
func (a *App) ClearWebDAVPassword() (WebDAVSettings, error) {
	if err := secret.Remove(a.webdavSecretPath()); err != nil {
		return a.GetWebDAV(), err
	}
	return a.GetWebDAV(), nil
}

// loadWebDAVConfig 组装完整配置（含解密后的密码）。
func (a *App) loadWebDAVConfig() (backup.WebDAVConfig, error) {
	var st webdavStored
	if data, err := os.ReadFile(a.webdavConfigPath()); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	if strings.TrimSpace(st.URL) == "" {
		return backup.WebDAVConfig{}, fmt.Errorf("尚未配置 WebDAV 地址")
	}
	pass, _, err := secret.Load(a.webdavSecretPath())
	if err != nil {
		return backup.WebDAVConfig{}, err
	}
	return backup.WebDAVConfig{BaseURL: st.URL, Username: st.Username, Password: pass}, nil
}

// UploadBackupWebDAV 生成一份备份并立即上传到 WebDAV（手动触发）。
// passphrase 非空时上传口令加密的 .amcbackup（云端副本不含明文记忆）。
func (a *App) UploadBackupWebDAV(passphrase string) (backup.WebDAVResult, error) {
	if err := a.ensureDB(); err != nil {
		return backup.WebDAVResult{}, err
	}
	cfg, err := a.loadWebDAVConfig()
	if err != nil {
		return backup.WebDAVResult{}, err
	}
	var res backup.Result
	if strings.TrimSpace(passphrase) != "" {
		res, err = backup.CreateEncrypted(a.db, config.RootDir(), config.DBPath(), passphrase)
	} else {
		res, err = backup.Create(a.db, config.RootDir(), config.DBPath())
	}
	if err != nil {
		return backup.WebDAVResult{}, err
	}
	// 隐私保护：未加密备份包含整库明文记忆（历史版本还会打包 .env，可能含明文 API key），
	// 一律不允许直接上传到第三方 WebDAV 服务器；请使用口令加密备份。
	if !res.Encrypted {
		return backup.WebDAVResult{}, fmt.Errorf(
			"出于隐私保护，未加密的备份不允许上传到云端（内含整库明文记忆）：" +
				"请在「备份并上传」时填写口令生成加密备份，或在本地手动备份后自行加密传输")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := backup.UploadWebDAV(ctx, cfg, res.Path)
	if err != nil {
		logging.Info("WebDAV 上传失败：%v", err)
		return backup.WebDAVResult{}, err
	}
	logging.Info("WebDAV 上传完成：%s（%d 字节）", out.URL, out.Bytes)
	return out, nil
}

// TestWebDAV 上传一个极小的探针文件，验证地址/凭据可用。
func (a *App) TestWebDAV() (bool, error) {
	cfg, err := a.loadWebDAVConfig()
	if err != nil {
		return false, err
	}
	dir := filepath.Join(config.RootDir(), "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	probe := filepath.Join(dir, "amc-webdav-probe.txt")
	if err := os.WriteFile(probe, []byte("amc webdav probe "+time.Now().Format(time.RFC3339)), 0o644); err != nil {
		return false, err
	}
	defer os.Remove(probe)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := backup.UploadWebDAV(ctx, cfg, probe); err != nil {
		return false, err
	}
	return true, nil
}

// ListWebDAVBackups 列出 WebDAV 目录下的备份 zip（供恢复选择）。
func (a *App) ListWebDAVBackups() ([]backup.RemoteFile, error) {
	cfg, err := a.loadWebDAVConfig()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return backup.ListWebDAV(ctx, cfg)
}

// RestoreFromWebDAV 从 WebDAV 下载指定备份并恢复数据库；加密备份需口令。
func (a *App) RestoreFromWebDAV(fileURL, passphrase string) (RestoreResult, error) {
	cfg, err := a.loadWebDAVConfig()
	if err != nil {
		return RestoreResult{}, err
	}
	if strings.TrimSpace(fileURL) == "" {
		return RestoreResult{}, fmt.Errorf("未指定要恢复的备份文件")
	}
	// 安全：恢复下载地址必须位于已保存的 WebDAV 地址之下，防 SSRF 拉到任意主机。
	if base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"); base != "" && !strings.HasPrefix(fileURL, base) {
		return RestoreResult{}, fmt.Errorf("恢复地址必须位于已保存的 WebDAV 地址之下（防 SSRF）")
	}
	name := fileURL
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	ext := ".zip"
	if strings.HasSuffix(strings.ToLower(name), backup.EncryptedExt) {
		ext = backup.EncryptedExt
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("amc-webdav-restore-%d%s", time.Now().UnixNano(), ext))
	defer os.Remove(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if _, err := backup.DownloadWebDAV(ctx, cfg, fileURL, tmp); err != nil {
		return RestoreResult{}, err
	}
	logging.Info("WebDAV 备份已下载，开始恢复：%s", fileURL)
	return a.restoreFromBackup(tmp, passphrase)
}
