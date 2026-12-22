package config

import (
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/joho/godotenv"
	"go.uber.org/zap"
)

var Env = GetDefaultConfig()

func loadFromEnv() {
	godotenv.Load()
	parseEnvString("DB_HOST", &Env.DBHost, false)
	parseEnvInt("DB_PORT", &Env.DBPort, false)
	parseEnvString("DB_NAME", &Env.DBName, false)
	parseEnvString("DB_USER", &Env.DBUser, false)
	parseEnvString("DB_PASSWORD", &Env.DBPassword, false)
	parseEnvString("BOT_TOKEN", &Env.BotToken, true)
	parseEnvString("BOT_API_URL", &Env.BotAPIURL, false)
	parseEnvInt("CONCURRENT_UPDATES", &Env.ConcurrentUpdates, false)
	parseEnvString("DOWNLOADS_DIR", &Env.DownloadsDirectory, false)
	parseEnvString("PROXY", &Env.Proxy, false)
	parseEnvDuration("MAX_DURATION", &Env.MaxDuration, false)
	Env.MaxFileSize = defaultMaxFileSize(Env.BotAPIURL)
	parseEnvMegabytes("MAX_FILE_SIZE", &Env.MaxFileSize, false)
	parseEnvString("REPO_URL", &Env.RepoURL, false)
	parseEnvInt("PROFILER_PORT", &Env.ProfilerPort, false)
	parseEnvInt("METRICS_PORT", &Env.MetricsPort, false)
	parseEnvLevel("LOG_LEVEL", &Env.LogLevel, false)
	parseEnvInt64Slice("WHITELIST", &Env.Whitelist, false)
	parseEnvInt64Slice("ADMINS", &Env.Admins, false)
	parseEnvBool("CACHING", &Env.Caching, false)
	parseEnvString("CAPTIONS_HEADER", &Env.CaptionsHeader, false)
	parseEnvString("CAPTIONS_DESCRIPTION", &Env.CaptionsDescription, false)
	parseEnvBool("DEFAULT_ENABLE_CAPTIONS", &Env.DefaultCaptions, false)
	parseEnvBool("DEFAULT_ENABLE_SILENT", &Env.DefaultSilent, false)
	parseEnvBool("DEFAULT_ENABLE_NSFW", &Env.DefaultNSFW, false)
	parseEnvInt32Range("DEFAULT_MEDIA_ALBUM_LIMIT", &Env.DefaultMediaAlbumLimit, 1, 20, false)
	parseEnvLanguage("DEFAULT_LANGUAGE", &Env.DefaultLanguage, false)
	parseEnvBool("DEFAULT_DELETE_LINKS", &Env.DefaultDeleteLinks, false)
	parseEnvBool("AUTOMATIC_LANGUAGE_DETECTION", &Env.AutomaticLanguageDetection, false)
}

// telegram upload limit: 50 MB on official bot api, 2000 MB on local one
func defaultMaxFileSize(botAPIURL string) int64 {
	if strings.TrimSuffix(botAPIURL, "/") == gotgbot.DefaultAPIURL {
		return 50 * 1024 * 1024
	}
	return 2000 * 1024 * 1024
}

func GetDefaultConfig() *EnvConfig {
	return &EnvConfig{
		DBHost: "db",
		DBPort: 5432,
		DBName: "govd",
		DBUser: "govd",

		BotAPIURL:         gotgbot.DefaultAPIURL,
		ConcurrentUpdates: ext.DefaultMaxRoutines,

		DownloadsDirectory: "downloads",

		MaxDuration: time.Hour,
		MaxFileSize: defaultMaxFileSize(gotgbot.DefaultAPIURL),
		RepoURL:     "https://github.com/crocchetto/crovd",
		LogLevel:    zap.InfoLevel,
		Caching:     true,

		CaptionsHeader:      "<a href='{{url}}'>source</a> - @{{username}}",
		CaptionsDescription: "<blockquote expandable>{{text}}</blockquote>",

		DefaultCaptions:        true,
		DefaultSilent:          false,
		DefaultNSFW:            false,
		DefaultMediaAlbumLimit: 10,
		DefaultLanguage:        "en",
		DefaultDeleteLinks:     false,

		AutomaticLanguageDetection: true,
	}
}
