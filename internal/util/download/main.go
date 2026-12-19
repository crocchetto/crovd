package download

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/govdbot/govd/internal/config"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
	"github.com/govdbot/govd/internal/util/download/chunked"
	"github.com/govdbot/govd/internal/util/download/segmented"
	"github.com/govdbot/govd/internal/util/libav"
)

func waitUntilAvailable(ctx *models.ExtractorContext, availableAt int64) {
	if availableAt <= 0 {
		return
	}
	target := time.Unix(availableAt, 0)
	wait := time.Until(target)
	if wait <= 0 {
		return
	}
	ctx.Debugf("waiting %s until media is available", wait.Round(time.Millisecond))
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Context.Done():
	case <-timer.C:
	}
}

func DownloadFile(
	ctx *models.ExtractorContext,
	urlList []string,
	fileName string,
	settings *models.DownloadSettings,
) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("nil extractor context")
	}
	settings = ensureDownloadSettings(settings)
	EnsureDownloadDir()

	client := ctx.HTTPClient.AsDownloadClient()

	filePath := ToPath(fileName)
	ctx.FilesTracker.Add(filePath)

	file, err := os.Create(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	var lastErr error
	for _, url := range urlList {
		waitUntilAvailable(ctx, settings.AvailableAt)
		ctx.Debugf("attempting download from: %s", url)

		cd, err := chunked.New(ctx.Context, client, url, settings)
		switch {
		case err != nil:
			// ranged requests not supported, fallback to sequential download
			err = downloadSequential(ctx, client, url, file, settings)
		case util.ExceedsMaxFileSize(cd.Size()):
			err = util.ErrFileTooLarge
		default:
			err = cd.Download(ctx, file, settings.NumConnections)
		}
		if errors.Is(err, util.ErrFileTooLarge) {
			return "", err
		}
		if err != nil {
			lastErr = err
			continue
		}

		outputPath := strings.TrimSuffix(
			filePath,
			filepath.Ext(filePath),
		) + "_remuxed" + filepath.Ext(filePath)
		ctx.FilesTracker.Add(outputPath)

		err = libav.RemuxFile(filePath, outputPath)
		if err != nil {
			ctx.Warnf("remuxing failed, using original file: %v", err)
			return filePath, nil
		}

		// replace original file with remuxed file
		os.Rename(outputPath, filePath)

		return filePath, nil
	}

	return "", lastErr
}

func DownloadFileWithSegments(
	ctx *models.ExtractorContext,
	initSegmentURL string,
	segmentURLs []string,
	fileName string,
	settings *models.DownloadSettings,
) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("nil extractor context")
	}
	settings = ensureDownloadSettings(settings)
	EnsureDownloadDir()

	client := ctx.HTTPClient.AsDownloadClient()

	filePath := ToPath(fileName)
	ctx.FilesTracker.Add(filePath)

	tempDir := ToPath("segments" + uuid.NewString()[:8])
	ctx.FilesTracker.Add(tempDir)

	if err := os.MkdirAll(tempDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create temporary directory: %w", err)
	}

	ctx.Debugf("attempting download from: %s", segmentURLs[0])

	sd := segmented.New(
		ctx.Context, client,
		tempDir, segmentURLs,
		&segmented.SegmentedDownloaderOptions{
			InitSegment:      initSegmentURL,
			DownloadSettings: settings,
			MaxSize:          config.Env.MaxFileSize,
		},
	)

	file, err := os.Create(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	err = sd.Download(ctx.Context, file, settings.NumConnections)
	if err != nil {
		return "", err
	}

	outputPath := strings.TrimSuffix(
		filePath,
		filepath.Ext(filePath),
	) + "_remuxed" + filepath.Ext(filePath)
	ctx.FilesTracker.Add(outputPath)

	err = libav.RemuxFile(filePath, outputPath)
	if err != nil {
		ctx.Warnf("remuxing failed, using original file: %v", err)
		return filePath, nil
	}

	// replace original file with remuxed file
	os.Rename(outputPath, filePath)

	return filePath, nil
}

func DownloadFileInMemory(
	ctx *models.ExtractorContext,
	urlList []string,
	settings *models.DownloadSettings,
) (*bytes.Reader, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil extractor context")
	}
	settings = ensureDownloadSettings(settings)

	client := ctx.HTTPClient.AsDownloadClient()
	maxRetries := max(settings.Retries, 1)

	for _, url := range urlList {
		for attempt := range maxRetries {
			ctx.Debugf("attempting download from: %s (attempt %d/%d)", url, attempt+1, maxRetries)
			resp, err := client.FetchWithContext(
				ctx.Context,
				http.MethodGet,
				url, &networking.RequestParams{
					Headers: settings.Headers,
					Cookies: settings.Cookies,
				},
			)
			if err != nil {
				continue
			}

			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				continue
			}

			data, err := readAllWithLimit(resp.Body)
			if errors.Is(err, util.ErrFileTooLarge) {
				resp.Body.Close()
				return nil, err
			}
			if err != nil {
				resp.Body.Close()
				continue
			}

			resp.Body.Close()
			return bytes.NewReader(data), nil
		}
	}

	return nil, fmt.Errorf("all download attempts failed")
}

func downloadSequential(
	ctx *models.ExtractorContext,
	client *networking.HTTPClient,
	url string,
	writer io.Writer,
	settings *models.DownloadSettings,
) error {
	settings = ensureDownloadSettings(settings)

	resp, err := client.FetchWithContext(
		ctx.Context,
		http.MethodGet, url,
		&networking.RequestParams{
			Headers: settings.Headers,
			Cookies: settings.Cookies,
		},
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}
	if util.ExceedsMaxFileSize(resp.ContentLength) {
		return util.ErrFileTooLarge
	}

	return copyWithLimit(writer, resp.Body)
}
