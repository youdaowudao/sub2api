package service

import (
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Connection data is resolved from the existing settings, never duplicated in
// the reference policy. The legacy target is kept only to drain old batches.
type referenceMediaConnection struct {
	endpoint, region, bucket, prefix, accessKeyID, secret string
	forcePathStyle, deploymentSecret                      bool
}

func (c *ReferenceMediaConfig) applyConnection(target referenceMediaConnection) {
	c.Endpoint, c.Region, c.Bucket, c.Prefix = target.endpoint, target.region, target.bucket, target.prefix
	c.AccessKeyID, c.SecretAccessKey = target.accessKeyID, target.secret
	c.ForcePathStyle, c.deploymentSecret = target.forcePathStyle, target.deploymentSecret
}

func (c ReferenceMediaConfig) policy() ReferenceMediaConfig {
	c.applyConnection(referenceMediaConnection{})
	c.sharedConnection = referenceMediaConnection{}
	c.legacyConnection = false
	return c
}

// StoredRecord retains an old independent target only until its reservations
// have been drained. New writes store only revision, enable and quota fields.
func (c ReferenceMediaConfig) StoredRecord() any {
	if c.legacyConnection {
		// Keep an explicit false: the legacy decoder defaults path style to true.
		return struct {
			ReferenceMediaConfig
			ForcePathStyle bool `json:"force_path_style"`
		}{c, c.ForcePathStyle}
	}
	return c.policy()
}

func (c ReferenceMediaConfig) useSharedConnection() ReferenceMediaConfig {
	if c.legacyConnection {
		c.applyConnection(c.sharedConnection)
		c.legacyConnection = false
	}
	return c
}

// ResolveReferenceMediaConfig consumes the setting rows already returned in
// the same repository query; it does not read the database again.
func ResolveReferenceMediaConfig(raw string, imageRaw *string, backupRaw string, fallback config.ImageStorageConfig) (ReferenceMediaConfig, error) {
	cfg, err := DecodeReferenceMediaConfig(raw)
	if err != nil {
		return cfg, err
	}
	cfg.sharedConnection = resolveReferenceMediaConnection(imageRaw, backupRaw, fallback)
	if cfg.SecretAccessKey != "" {
		// Do not issue fresh grants on the superseded independent target.
		// Retain its exact connection and keys for old confirmation/cleanup.
		cfg.legacyConnection = true
		cfg.Enabled = false
		return cfg, nil
	}
	cfg.applyConnection(cfg.sharedConnection)
	return cfg, nil
}

func resolveReferenceMediaConnection(imageRaw *string, backupRaw string, fallback config.ImageStorageConfig) referenceMediaConnection {
	var record *imageStorageRecord
	if imageRaw != nil {
		var err error
		record, err = readImageStorageRecord(&Setting{Value: *imageRaw})
		if err != nil {
			return referenceMediaConnection{}
		}
	}
	settings := imageStorageSettingsValues(record, fallback)
	cfg := imageStorageConfigFromSettings(&settings)
	deploymentSecret := record == nil || record.S3FromDeployment
	if settings.ReuseBackupS3 {
		var backupCfg *BackupS3Config
		if json.Unmarshal([]byte(backupRaw), &backupCfg) != nil || backupCfg == nil {
			return referenceMediaConnection{}
		}
		inheritStorageConnection(cfg, backupCfg)
		deploymentSecret = false
	}
	normalizeVideoStorageTarget(cfg)
	return referenceMediaConnection{
		endpoint: cfg.Endpoint, region: cfg.Region, bucket: cfg.Bucket,
		prefix:      strings.TrimSuffix(videoStorageObjectPrefix(normalizeVideoStoragePrefix(cfg.Prefix)), "/"),
		accessKeyID: cfg.AccessKeyID, secret: cfg.SecretAccessKey,
		forcePathStyle: cfg.ForcePathStyle, deploymentSecret: deploymentSecret,
	}
}

var (
	ErrSharedMediaConnectionInUse = infraerrors.Conflict("MEDIA_STORAGE_IN_USE", "已有参考素材尚未清理，暂不能更换正在使用的存储连接。请先关闭新素材上传，等待清理完成后再修改。")
	ErrSharedMediaConnectionBusy  = infraerrors.Conflict("MEDIA_STORAGE_BUSY", "存储设置或素材申请正在处理，本次未保存，请稍后重试。")
)
