package download

import (
	"io"
	"os"
	"path/filepath"

	"github.com/govdbot/govd/internal/config"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/util"
)

func defaultSettings() *models.DownloadSettings {
	return &models.DownloadSettings{
		NumConnections: 4,
		ChunkSize:      5 * 1024 * 1024, // 5 MB
		Retries:        3,
	}
}

func ensureDownloadSettings(settings *models.DownloadSettings) *models.DownloadSettings {
	defaultSettings := defaultSettings()
	if settings == nil {
		return defaultSettings
	}
	if settings.NumConnections <= 0 {
		settings.NumConnections = defaultSettings.NumConnections
	}
	if settings.ChunkSize <= 0 {
		settings.ChunkSize = defaultSettings.ChunkSize
	}
	if settings.Retries <= 0 {
		settings.Retries = defaultSettings.Retries
	}
	return settings
}

func EnsureDownloadDir() {
	dir := config.Env.DownloadsDirectory
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				logger.L.Fatalf("failed to create download directory: %v", err)
			}
		} else {
			logger.L.Fatalf("failed to stat download directory: %v", err)
		}
	}
}

// constructs the full file path for a given file name
func ToPath(fileName string) string {
	return filepath.Join(config.Env.DownloadsDirectory, fileName)
}

// copies src into dst, stops past the max file size
func copyWithLimit(dst io.Writer, src io.Reader) error {
	n, err := io.Copy(dst, io.LimitReader(src, config.Env.MaxFileSize+1))
	if err != nil {
		return err
	}
	if util.ExceedsMaxFileSize(n) {
		return util.ErrFileTooLarge
	}
	return nil
}

// reads src, stops past the max file size
func readAllWithLimit(src io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(src, config.Env.MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if util.ExceedsMaxFileSize(int64(len(data))) {
		return nil, util.ErrFileTooLarge
	}
	return data, nil
}
