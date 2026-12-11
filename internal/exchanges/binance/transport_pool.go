package binance

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	sharedIdleConnTimeout = 90 * time.Second

	h2PingAfterIdle = 30 * time.Second
	h2PingTimeout   = 10 * time.Second
)

var restTransports = struct {
	mu sync.Mutex
	m  map[string]*http.Transport
}{m: make(map[string]*http.Transport)}

func parseProxy(proxyURL string) (*url.URL, error) {
	if proxyURL == "" {
		return nil, nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func sharedRESTTransport(proxyURL string) (*http.Transport, error) {
	proxy, err := parseProxy(proxyURL)
	if err != nil {
		return nil, fmt.Errorf("代理地址解析失败")
	}

	restTransports.mu.Lock()
	defer restTransports.mu.Unlock()
	if t, ok := restTransports.m[proxyURL]; ok {
		return t, nil
	}

	t := &http.Transport{

		ForceAttemptHTTP2: true,
		HTTP2: &http.HTTP2Config{
			SendPingTimeout: h2PingAfterIdle,
			PingTimeout:     h2PingTimeout,
		},

		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     sharedIdleConnTimeout,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableCompression:  false,
	}
	if proxy != nil {
		t.Proxy = http.ProxyURL(proxy)
	}
	restTransports.m[proxyURL] = t
	return t, nil
}

func newWSDialTransport(proxyURL string) (*http.Transport, error) {
	proxy, err := parseProxy(proxyURL)
	if err != nil {
		return nil, fmt.Errorf("代理地址解析失败")
	}
	t := &http.Transport{
		MaxIdleConns:       10,
		IdleConnTimeout:    30 * time.Second,
		DisableCompression: false,
	}
	if proxy != nil {
		t.Proxy = http.ProxyURL(proxy)
	}
	return t, nil
}
