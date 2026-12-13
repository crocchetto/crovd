package util

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/aki237/nscjar"
	"github.com/govdbot/govd/internal/logger"
)

var (
	cookiesCache   = make(map[string][]*http.Cookie)
	cookiesCacheMu sync.RWMutex
)

func GetExtractorCookies(extractorID string) []*http.Cookie {
	if extractorID == "" {
		return nil
	}
	cookieFile := extractorID + ".txt"
	return ParseCookieFile(cookieFile)
}

func ParseCookieFile(fileName string) []*http.Cookie {
	cookiesCacheMu.RLock()
	cachedCookies, ok := cookiesCache[fileName]
	cookiesCacheMu.RUnlock()
	if ok {
		return cachedCookies
	}

	cookiePath := filepath.Join("private/cookies", fileName)

	cookieFile, err := os.Open(cookiePath)
	if err != nil {
		return nil
	}
	defer cookieFile.Close()

	var parser nscjar.Parser
	cookies, err := parser.Unmarshal(cookieFile)
	if err != nil {
		logger.L.Warnf("failed parsing cookie file %s: %v", fileName, err)
		return nil
	}
	cookiesCacheMu.Lock()
	cookiesCache[fileName] = cookies
	cookiesCacheMu.Unlock()

	logger.L.Debugf("parsed cookie file: %s", fileName)
	return cookies
}
