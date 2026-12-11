package binance

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func TestSharedTransportPerProxy(t *testing.T) {
	a, err := NewClient(models.ExchangeConfig{APIKey: "a", SecretKey: "s", ProxyURL: "http://127.0.0.1:7890"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewClient(models.ExchangeConfig{APIKey: "b", SecretKey: "s", ProxyURL: "http://127.0.0.1:7890"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(models.ExchangeConfig{APIKey: "c", SecretKey: "s", ProxyURL: "http://127.0.0.1:7891"})
	if err != nil {
		t.Fatal(err)
	}
	ta := a.httpClient.Transport.(*http.Transport)
	tb := b.httpClient.Transport.(*http.Transport)
	tc := c.httpClient.Transport.(*http.Transport)
	if ta != tb {
		t.Fatal("同一代理应共用 REST Transport")
	}
	if ta == tc {
		t.Fatal("不同代理不应共用")
	}
	if !ta.ForceAttemptHTTP2 {
		t.Fatal("共用 REST Transport 应开启 HTTP/2")
	}
	if a.wsTransport == nil || a.wsTransport == b.wsTransport || a.wsTransport.ForceAttemptHTTP2 {
		t.Fatal("WS 握手 Transport 应每个客户端一个、且不开 HTTP/2")
	}

	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(models.ExchangeConfig{APIKey: "x", ProxyURL: "://bad"}); err == nil {
		t.Fatal("无效代理地址应报错")
	}
}

func TestSharedTransportMultiplexesHTTP2(t *testing.T) {
	var newConns int32
	var h2Requests int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 {
			atomic.AddInt32(&h2Requests, 1)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	srv.EnableHTTP2 = true
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			atomic.AddInt32(&newConns, 1)
		}
	}
	srv.StartTLS()
	defer srv.Close()

	shared, err := sharedRESTTransport("test-only-h2-key")
	if err != nil {
		t.Fatal(err)
	}
	shared.Proxy = nil
	shared.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()

	clients := make([]*Client, 12)
	for i := range clients {
		clients[i] = &Client{apiKey: "k", secretKey: "s", spotURL: srv.URL, futuresURL: srv.URL,
			httpClient: &http.Client{Transport: shared, Timeout: defaultTimeout}}
	}

	if _, err := clients[0].doRequest(context.Background(), http.MethodGet, srv.URL, "/api/v3/time", nil, false); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for _, c := range clients {
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func(c *Client) {
				defer wg.Done()
				if _, err := c.doSignedRequest(context.Background(), http.MethodGet, srv.URL, "/fapi/v2/balance", nil); err != nil {
					t.Error(err)
				}
			}(c)
		}
	}
	wg.Wait()

	if got := atomic.LoadInt32(&h2Requests); got != 49 {
		t.Fatalf("应全部走 HTTP/2,实际 %d / 49", got)
	}
	if got := atomic.LoadInt32(&newConns); got > 2 {
		t.Fatalf("49 个请求应复用一两条连接,实际新建 %d 条", got)
	}
}

func TestSharedTransportHTTP2ThroughProxy(t *testing.T) {
	var h2Requests int32
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 {
			atomic.AddInt32(&h2Requests, 1)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	target.EnableHTTP2 = true
	target.StartTLS()
	defer target.Close()

	var tunnels int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT", http.StatusMethodNotAllowed)
			return
		}
		atomic.AddInt32(&tunnels, 1)
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, _ := w.(http.Hijacker)
		client, _, err := hj.Hijack()
		if err != nil {
			upstream.Close()
			return
		}
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer upstream.Close()
			defer client.Close()
			buf := make([]byte, 32*1024)
			for {
				n, err := client.Read(buf)
				if n > 0 {
					_, _ = upstream.Write(buf[:n])
				}
				if err != nil {
					return
				}
			}
		}()
		go func() {
			defer upstream.Close()
			defer client.Close()
			buf := make([]byte, 32*1024)
			for {
				n, err := upstream.Read(buf)
				if n > 0 {
					_, _ = client.Write(buf[:n])
				}
				if err != nil {
					return
				}
			}
		}()
	}))
	defer proxy.Close()

	shared, err := sharedRESTTransport(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	shared.TLSClientConfig = target.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	c := &Client{apiKey: "k", secretKey: "s", httpClient: &http.Client{Transport: shared, Timeout: defaultTimeout}, egress: proxy.URL}

	if _, err := c.doRequest(context.Background(), http.MethodGet, target.URL, "/api/v3/time", nil, false); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.doSignedRequest(context.Background(), http.MethodGet, target.URL, "/api/v3/account", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&h2Requests); got != 21 {
		t.Fatalf("经代理也应走 HTTP/2,实际 %d / 21", got)
	}
	if got := atomic.LoadInt32(&tunnels); got != 1 {
		t.Fatalf("21 个请求应只经代理建 1 条隧道,实际 %d", got)
	}
}
