package httpapi

import (
	"crypto/tls"
	"net/http"
	"testing"
)

func TestTLSClient(t *testing.T) {
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	_ = c
}
