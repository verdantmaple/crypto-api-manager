package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerTime(t *testing.T) {
	body := `{"serverTime":1796720878663}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/time" {
			t.Errorf("path = %s, want /api/v3/time", r.URL.Path)
		}
		if r.URL.Query().Get("signature") != "" {
			t.Errorf("查询服务器时间不应带签名")
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", spotURL: srv.URL, httpClient: srv.Client()}
	got, err := c.ServerTime(context.Background())
	if err != nil || got != 1796720878663 {
		t.Fatalf("ServerTime = %d, %v", got, err)
	}

	body = `{"serverTime":0}`
	if _, err := c.ServerTime(context.Background()); err == nil {
		t.Fatal("serverTime=0 应报错")
	}
}
