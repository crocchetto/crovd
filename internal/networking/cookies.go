package networking

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type redirectCookiesKey struct{}

// cookies only go to own domain and subdomains
func cookiesForURL(cookies []*http.Cookie, u *url.URL) []*http.Cookie {
	host := strings.ToLower(u.Hostname())
	matched := make([]*http.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if cookie.Secure && u.Scheme != "https" {
			continue
		}
		if !domainMatch(host, cookie.Domain) || !pathMatch(u.Path, cookie.Path) {
			continue
		}
		matched = append(matched, cookie)
	}
	return matched
}

func domainMatch(host string, domain string) bool {
	domain = strings.TrimPrefix(strings.ToLower(domain), ".")
	if domain == "" {
		return false
	}
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func pathMatch(path string, cookiePath string) bool {
	if cookiePath == "" || cookiePath == "/" {
		return true
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, cookiePath) {
		return false
	}
	return len(path) == len(cookiePath) ||
		strings.HasSuffix(cookiePath, "/") ||
		path[len(cookiePath)] == '/'
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.Header.Get("Cookie") != "" {
		return nil
	}
	cookies, _ := req.Context().Value(redirectCookiesKey{}).([]*http.Cookie)
	for _, cookie := range cookiesForURL(cookies, req.URL) {
		req.AddCookie(cookie)
	}
	return nil
}

func hasHeader(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}
