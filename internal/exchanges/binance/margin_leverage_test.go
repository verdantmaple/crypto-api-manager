package binance

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestGetUSDTPerpetualSymbols(t *testing.T) {
	body := `{"symbols":[
		{"symbol":"BTCUSDT","contractType":"PERPETUAL","quoteAsset":"USDT","status":"TRADING"},
		{"symbol":"BTCUSDT_261225","contractType":"CURRENT_QUARTER","quoteAsset":"USDT","status":"TRADING"},
		{"symbol":"BTCUSDC","contractType":"PERPETUAL","quoteAsset":"USDC","status":"TRADING"},
		{"symbol":"OLDUSDT","contractType":"PERPETUAL","quoteAsset":"USDT","status":"SETTLING"},
		{"symbol":"ethusdt","contractType":"PERPETUAL","quoteAsset":"USDT","status":"TRADING"}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fapi/v1/exchangeInfo" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("signature") != "" {
			t.Errorf("exchangeInfo 是公开接口,不应带签名")
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", futuresURL: srv.URL, httpClient: srv.Client()}
	got, err := c.GetUSDTPerpetualSymbols(context.Background())
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 2 || got[0] != "BTCUSDT" || got[1] != "ETHUSDT" {
		t.Fatalf("got = %v, want [BTCUSDT ETHUSDT]", got)
	}
}

func TestParseMaxLeverages(t *testing.T) {
	data := []byte(`[
		{"symbol":"BTCUSDT","notionalCoef":1.0,"brackets":[
			{"bracket":1,"initialLeverage":125,"notionalCap":50000,"notionalFloor":0,"maintMarginRatio":0.004,"cum":0},
			{"bracket":2,"initialLeverage":100,"notionalCap":600000,"notionalFloor":50000,"maintMarginRatio":0.005,"cum":50.0}]},
		{"symbol":"XYZUSDT","brackets":[{"bracket":2,"initialLeverage":3},{"bracket":1,"initialLeverage":5}]},
		{"symbol":"EMPTYUSDT","brackets":[]}
	]`)
	got, err := parseMaxLeverages(data)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got["BTCUSDT"] != 125 || got["XYZUSDT"] != 5 {
		t.Fatalf("got = %v", got)
	}
	if _, ok := got["EMPTYUSDT"]; ok {
		t.Fatalf("没有档位的交易对不应出现: %v", got)
	}
}

func TestParseSymbolConfigs(t *testing.T) {
	data := []byte(`[
		{"symbol":"BTCUSDT","marginType":"CROSSED","isAutoAddMargin":false,"leverage":20,"maxNotionalValue":"1000000"},
		{"symbol":"ETHUSDT","marginType":"isolated","leverage":10,"maxNotionalValue":"INF"}
	]`)
	got, err := parseSymbolConfigs(data)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got["BTCUSDT"].MarginType != "CROSSED" || got["BTCUSDT"].Leverage != 20 {
		t.Fatalf("BTCUSDT = %+v", got["BTCUSDT"])
	}
	if got["ETHUSDT"].MarginType != "ISOLATED" || got["ETHUSDT"].Leverage != 10 {
		t.Fatalf("ETHUSDT = %+v", got["ETHUSDT"])
	}
}

func TestChangeMarginTypeAndLeverage(t *testing.T) {
	var lastPath string
	var lastForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		raw, _ := io.ReadAll(r.Body)
		lastPath = r.URL.Path
		lastForm, _ = url.ParseQuery(string(raw))
		if lastForm.Get("signature") == "" {
			t.Errorf("应带签名")
		}
		switch {
		case r.URL.Path == "/fapi/v1/marginType" && lastForm.Get("symbol") == "POSUSDT":
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"code":-4048,"msg":"Margin type cannot be changed if there exists position."}`))
		case r.URL.Path == "/fapi/v1/marginType":
			w.Write([]byte(`{"code":200,"msg":"success"}`))
		case r.URL.Path == "/fapi/v1/leverage":
			w.Write([]byte(`{"leverage":10,"maxNotionalValue":"1000000","symbol":"BTCUSDT"}`))
		}
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", futuresURL: srv.URL, httpClient: srv.Client()}
	ctx := context.Background()

	if err := c.ChangeMarginType(ctx, "btcusdt", "ISOLATED"); err != nil {
		t.Fatalf("ChangeMarginType err = %v", err)
	}
	if lastPath != "/fapi/v1/marginType" || lastForm.Get("symbol") != "BTCUSDT" || lastForm.Get("marginType") != "ISOLATED" {
		t.Fatalf("参数不对: %s %v", lastPath, lastForm)
	}

	err := c.ChangeMarginType(ctx, "POSUSDT", "ISOLATED")
	code, _, ok := APIErrorCode(err)
	if !ok || code != -4048 {
		t.Fatalf("APIErrorCode = %d %v, err = %v", code, ok, err)
	}

	lastPath = ""
	if err := c.ChangeMarginType(ctx, "BTCUSDT", "isolated"); err == nil || lastPath != "" {
		t.Fatalf("非法模式应直接报错且不发请求: err=%v path=%s", err, lastPath)
	}

	got, err := c.ChangeLeverage(ctx, "BTCUSDT", 10)
	if err != nil || got != 10 {
		t.Fatalf("ChangeLeverage = %d, %v", got, err)
	}
	if lastPath != "/fapi/v1/leverage" || lastForm.Get("leverage") != "10" {
		t.Fatalf("参数不对: %s %v", lastPath, lastForm)
	}

	lastPath = ""
	if _, err := c.ChangeLeverage(ctx, "BTCUSDT", 0); err == nil || lastPath != "" {
		t.Fatalf("倍数 0 应直接报错且不发请求")
	}
	if _, err := c.ChangeLeverage(ctx, "BTCUSDT", 126); err == nil || lastPath != "" {
		t.Fatalf("倍数 126 应直接报错且不发请求")
	}
}

func TestDisableMultiAssetsMode(t *testing.T) {
	reply := `{"code":200,"msg":"success"}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		if r.Method != http.MethodPost || r.URL.Path != "/fapi/v1/multiAssetsMargin" {
			t.Errorf("请求 = %s %s", r.Method, r.URL.Path)
		}
		if form.Get("multiAssetsMargin") != "false" || form.Get("signature") == "" {
			t.Errorf("参数不对: %v", form)
		}
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", futuresURL: srv.URL, httpClient: srv.Client()}
	if err := c.DisableMultiAssetsMode(context.Background()); err != nil {
		t.Fatalf("err = %v", err)
	}

	reply = `{"code":-4171,"msg":"Adjusted asset mode is currently set and does not need to be adjusted repeatedly."}`
	status = http.StatusBadRequest
	code, _, ok := APIErrorCode(c.DisableMultiAssetsMode(context.Background()))
	if !ok || code != -4171 {
		t.Fatalf("code = %d ok = %v", code, ok)
	}
}
