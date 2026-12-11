package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetDepositAddressWithNetwork(t *testing.T) {
	body := `{"address":"0xabc123","coin":"USDT","tag":"","url":"https://bscscan.com/address/0xabc123"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sapi/v1/capital/deposit/address" {
			t.Errorf("path = %s, want /sapi/v1/capital/deposit/address", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("coin") != "USDT" || q.Get("network") != "BSC" {
			t.Errorf("coin/network = %s/%s, want USDT/BSC", q.Get("coin"), q.Get("network"))
		}
		if q.Get("signature") == "" {
			t.Errorf("充值地址是签名接口,应带 signature")
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", spotURL: srv.URL, httpClient: srv.Client()}
	got, err := c.GetDepositAddress(context.Background(), "USDT", "BSC")
	if err != nil {
		t.Fatalf("GetDepositAddress err = %v", err)
	}
	if len(got) != 1 || got[0].Address != "0xabc123" || got[0].Chain != "BSC" || got[0].Coin != "USDT" {
		t.Fatalf("GetDepositAddress = %+v", got)
	}

	body = `{"address":"","coin":"USDT","tag":"","url":""}`
	if _, err := c.GetDepositAddress(context.Background(), "USDT", "BSC"); err == nil {
		t.Fatal("空地址应报错")
	}
}

func TestGetDepositAddressDefaultNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sapi/v1/capital/deposit/address/list" {
			t.Errorf("path = %s, want /sapi/v1/capital/deposit/address/list", r.URL.Path)
		}
		w.Write([]byte(`[{"coin":"USDT","address":"TXyz","tag":"","isDefault":1}]`))
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", spotURL: srv.URL, httpClient: srv.Client()}
	got, err := c.GetDepositAddress(context.Background(), "USDT", "")
	if err != nil {
		t.Fatalf("GetDepositAddress err = %v", err)
	}
	if len(got) != 1 || got[0].Address != "TXyz" || got[0].Chain != "" || !got[0].Selected {
		t.Fatalf("GetDepositAddress = %+v", got)
	}
}
