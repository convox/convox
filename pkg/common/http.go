package common

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"
)

func InsecureHTTPClient() *http.Client {
	t := NewDefaultTransport()

	t.TLSClientConfig = &tls.Config{
		InsecureSkipVerify: true,
	}

	return &http.Client{Transport: t}
}

func NewDefaultTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
			DualStack: true,
		}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}
