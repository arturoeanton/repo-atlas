package httpapi

import (
	"crypto/tls"
	"net/http"
	"time"
)

// newUpstreamClient builds the client for the billing upstream. Verification
// can only be skipped with the explicit -insecure-dev flag.
func newUpstreamClient(insecureDev bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecureDev {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // dev only
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

// newPartnerClient talks to the partner API.
func newPartnerClient() *http.Client {
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // want: tls-verify-disabled
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}
