package networking

import (
	"crypto/tls"
	"net/http"

	"github.com/govdbot/govd/internal/logger"
)

// default go tls 1.2 suites without the cbc ones, shouldn't break anything
var impersonateCipherSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
}

func impersonate(client *HTTPClient) {
	httpClient, ok := client.Client.(*http.Client)
	if !ok {
		logger.L.Debug("impersonate is not supported with edge proxy")
		return
	}
	transport, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		return
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	}
	transport.TLSClientConfig.CipherSuites = impersonateCipherSuites
}
