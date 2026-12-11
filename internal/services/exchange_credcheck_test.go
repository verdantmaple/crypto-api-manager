package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

type fakeBinance struct {
	restrictionsJSON string
	rejectCode       int
	edPub            ed25519.PublicKey
	edKey            string

	sharedListenKey bool
}

func newFakeBinanceServer(t *testing.T, fb *fakeBinance) (*httptest.Server, binanceCredEndpoints) {
	t.Helper()
	srv := httptest.NewServer(buildFakeBinanceMux(fb))
	return srv, fakeEndpoints(srv.URL)
}

func newFakeBinanceTLSServer(t *testing.T, fb *fakeBinance) (*httptest.Server, binanceCredEndpoints) {
	t.Helper()
	srv := httptest.NewTLSServer(buildFakeBinanceMux(fb))
	return srv, fakeEndpoints(srv.URL)
}

func fakeEndpoints(base string) binanceCredEndpoints {
	return binanceCredEndpoints{
		SpotURL:    base,
		FuturesURL: base,
		WSFAPIURL:  "ws" + strings.TrimPrefix(base, "http") + "/ws-fapi/v1",

		PrivateStreamURL: "ws" + strings.TrimPrefix(base, "http") + "/private/stream",
	}
}

func buildFakeBinanceMux(fb *fakeBinance) *http.ServeMux {
	mux := http.NewServeMux()
	writeReject := func(w http.ResponseWriter) bool {
		if fb.rejectCode == 0 {
			return false
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":` + strconv.Itoa(fb.rejectCode) + `,"msg":"Invalid API-key, IP, or permissions for action, request ip: 198.51.100.4"}`))
		return true
	}
	mux.HandleFunc("/sapi/v1/account/apiRestrictions", func(w http.ResponseWriter, r *http.Request) {
		if writeReject(w) {
			return
		}
		_, _ = w.Write([]byte(fb.restrictionsJSON))
	})
	mux.HandleFunc("/fapi/v2/balance", func(w http.ResponseWriter, r *http.Request) {
		if writeReject(w) {
			return
		}
		_, _ = w.Write([]byte(`[{"asset":"USDT","balance":"50","availableBalance":"40"}]`))
	})

	mux.HandleFunc("/fapi/v1/listenKey", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {

			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if writeReject(w) {
			return
		}
		listenKey := "LK-" + r.Header.Get("X-MBX-APIKEY")
		if fb.sharedListenKey {
			listenKey = "LK-SHARED-ACCOUNT"
		}
		_, _ = w.Write([]byte(`{"listenKey":"` + listenKey + `"}`))
	})
	mux.HandleFunc("/private/stream", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, data, err := conn.Read(ctx)
		if err != nil || !strings.Contains(string(data), `"SUBSCRIBE"`) {
			return
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"result":null,"id":1}`))
		_, _, _ = conn.Read(ctx)
	})
	mux.HandleFunc("/ws-fapi/v1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req struct {
			ID     string `json:"id"`
			Params struct {
				APIKey    string `json:"apiKey"`
				Signature string `json:"signature"`
				Timestamp int64  `json:"timestamp"`
			} `json:"params"`
		}
		_ = json.Unmarshal(data, &req)
		payload := binance.BuildWSSignPayload(map[string]string{
			"apiKey": req.Params.APIKey, "timestamp": strconv.FormatInt(req.Params.Timestamp, 10),
		})
		sig, _ := base64.StdEncoding.DecodeString(req.Params.Signature)
		status := 200
		if fb.rejectCode != 0 || req.Params.APIKey != fb.edKey || !ed25519.Verify(fb.edPub, []byte(payload), sig) {
			status = 401
		}
		reply, _ := json.Marshal(map[string]any{"id": req.ID, "status": status, "error": map[string]any{"code": -2015, "msg": "rejected"}})
		if status == 200 {
			reply, _ = json.Marshal(map[string]any{"id": req.ID, "status": 200, "result": map[string]any{}})
		}
		_ = conn.Write(ctx, websocket.MessageText, reply)
		_, _, _ = conn.Read(ctx)
	})
	return mux
}

func genTestEd25519(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	return priv, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func itemByKey(t *testing.T, sec CredentialCheckSection, key string) CredentialCheckItem {
	t.Helper()
	for _, it := range sec.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("item %q not found in %+v", key, sec.Items)
	return CredentialCheckItem{}
}

func TestRunBinanceCredChecksMainAccount(t *testing.T) {
	priv, pemText := genTestEd25519(t)
	fb := &fakeBinance{

		restrictionsJSON: `{"ipRestrict":true,"enableFutures":true,"enableInternalTransfer":false,"enableWithdrawals":true}`,
		edPub:            priv.Public().(ed25519.PublicKey),
		edKey:            "ed-key",
	}
	srv, ep := newFakeBinanceServer(t, fb)
	defer srv.Close()
	clients, _ := newCredCheckClients("")

	secs := runBinanceCredChecks(clients, ep, true, true, "rest-key", "rest-secret", "ed-key", pemText, false)
	if len(secs) != 2 || secs[0].Mode != models.APIModeREST || secs[1].Mode != models.APIModeWebSocket {
		t.Fatalf("sections order wrong: %+v", secs)
	}
	for _, sec := range secs {
		if got := itemByKey(t, sec, "key_valid").Status; got != credStatusPass {
			t.Fatalf("%s key_valid=%s", sec.Title, got)
		}
		if got := itemByKey(t, sec, "futures").Status; got != credStatusPass {
			t.Fatalf("%s futures=%s", sec.Title, got)
		}
		if got := itemByKey(t, sec, "internal_transfer"); got.Status != credStatusFail ||
			!strings.Contains(got.Reason, "按主账号判定") || !strings.Contains(got.Fix, "附属主账户") {
			t.Fatalf("%s internal_transfer=%+v want fail for main account with clear hint", sec.Title, got)
		}

		if got := itemByKey(t, sec, "universal_transfer"); got.Status != credStatusInfo || !strings.HasPrefix(got.Reason, "未开启") {
			t.Fatalf("%s universal_transfer=%+v", sec.Title, got)
		}

		if got := itemByKey(t, sec, "withdrawals").Status; got != credStatusPass {
			t.Fatalf("%s withdrawals=%s want pass", sec.Title, got)
		}
		if got := itemByKey(t, sec, "ip_restrict"); got.Status != credStatusInfo || got.Reason != "已绑定 IP 白名单" {
			t.Fatalf("%s ip_restrict=%+v", sec.Title, got)
		}
		if sec.Passed {
			t.Fatalf("%s should not pass (internal transfer off on main account)", sec.Title)
		}
	}
	if got := itemByKey(t, secs[0], "futures_balance"); got.Status != credStatusPass || !strings.Contains(got.Reason, "40") {
		t.Fatalf("futures_balance=%+v", got)
	}
	if got := itemByKey(t, secs[1], "pem").Status; got != credStatusPass {
		t.Fatalf("pem=%s", got)
	}
	if got := itemByKey(t, secs[1], "ws_logon").Status; got != credStatusPass {
		t.Fatalf("ws_logon=%s", got)
	}

	for _, sec := range secs {
		if got := itemByKey(t, sec, "ws_push"); got.Status != credStatusPass || !strings.Contains(got.Reason, "订阅成功") {
			t.Fatalf("%s ws_push=%+v", sec.Title, got)
		}
	}
}

func TestRunBinanceCredChecksSubAccountAllGood(t *testing.T) {
	priv, pemText := genTestEd25519(t)
	fb := &fakeBinance{
		restrictionsJSON: `{"ipRestrict":false,"enableFutures":true,"enableInternalTransfer":false,"enableWithdrawals":false}`,
		edPub:            priv.Public().(ed25519.PublicKey),
		edKey:            "ed-key",
	}
	srv, ep := newFakeBinanceServer(t, fb)
	defer srv.Close()
	clients, _ := newCredCheckClients("")

	secs := runBinanceCredChecks(clients, ep, false, true, "", "", "ed-key", pemText, true)
	if len(secs) != 1 || !secs[0].Passed {
		t.Fatalf("want 1 passed section, got %+v", secs)
	}
	it := itemByKey(t, secs[0], "internal_transfer")
	if it.Status != credStatusInfo || !strings.Contains(it.Reason, "子账号不要求") {
		t.Fatalf("internal_transfer=%+v", it)
	}

	res := sectionToValidationResult(secs[0], "直连")

	if !strings.Contains(res.Message, "WS 账户推送订阅成功") {
		t.Fatalf("message=%q", res.Message)
	}
	if !res.Valid || !strings.Contains(res.Permissions, "合约✓") || !strings.Contains(res.Permissions, "提币✗") ||
		!strings.Contains(res.Permissions, "划转✗") || !strings.Contains(res.Permissions, "IP绑定✗") {
		t.Fatalf("validation result=%+v", res)
	}
}

func TestRunBinanceCredChecks2015(t *testing.T) {
	priv, pemText := genTestEd25519(t)
	fb := &fakeBinance{rejectCode: -2015, edPub: priv.Public().(ed25519.PublicKey), edKey: "ed-key"}
	srv, ep := newFakeBinanceServer(t, fb)
	defer srv.Close()
	clients, _ := newCredCheckClients("")

	secs := runBinanceCredChecks(clients, ep, true, true, "rest-key", "rest-secret", "ed-key", pemText, false)
	rest := secs[0]
	kv := itemByKey(t, rest, "key_valid")
	if kv.Status != credStatusFail || !strings.Contains(kv.Fix, "本机测不了") || !strings.Contains(kv.Reason, "request ip: 198.51.100.4") {
		t.Fatalf("key_valid=%+v", kv)
	}
	if fb := itemByKey(t, rest, "futures_balance"); fb.Status != credStatusInfo {
		t.Fatalf("futures_balance should be skipped: %+v", fb)
	}
	ws := secs[1]
	if lg := itemByKey(t, ws, "ws_logon"); lg.Status != credStatusFail || !strings.Contains(lg.Fix, "本机测不了") {
		t.Fatalf("ws_logon=%+v", lg)
	}

	if p := itemByKey(t, rest, "ws_push"); p.Status != credStatusInfo {
		t.Fatalf("rest ws_push should be skipped: %+v", p)
	}
	if p := itemByKey(t, ws, "ws_push"); p.Status != credStatusFail || !strings.HasPrefix(p.Reason, "申请 listenKey 失败") || !strings.Contains(p.Fix, "本机测不了") {
		t.Fatalf("ws ws_push=%+v", p)
	}

	raw, _ := json.Marshal(secs)
	for _, secret := range []string{"rest-secret", "rest-key", "ed-key", "PRIVATE KEY-----\nMC"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("report leaks %q", secret)
		}
	}
}

func TestRunBinanceCredChecksBadPEM(t *testing.T) {
	encPEM := string(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("x")}))
	clients, _ := newCredCheckClients("")

	ep := binanceCredEndpoints{SpotURL: "http://127.0.0.1:1", FuturesURL: "http://127.0.0.1:1", WSFAPIURL: "ws://127.0.0.1:1", PrivateStreamURL: "ws://127.0.0.1:1"}

	secs := runBinanceCredChecks(clients, ep, true, true, "", "", "ed-key", encPEM, false)
	if got := itemByKey(t, secs[0], "filled").Status; got != credStatusFail {
		t.Fatalf("rest filled=%s", got)
	}
	p := itemByKey(t, secs[1], "pem")
	if p.Status != credStatusFail || !strings.Contains(p.Fix, "openssl pkey -in old.pem -out plain.pem") {
		t.Fatalf("pem=%+v", p)
	}
	if lg := itemByKey(t, secs[1], "ws_logon"); lg.Status != credStatusInfo {
		t.Fatalf("ws_logon should be skipped: %+v", lg)
	}
	if p := itemByKey(t, secs[1], "ws_push"); p.Status != credStatusInfo {
		t.Fatalf("ws_push should be skipped: %+v", p)
	}
}

func TestComparePushListenKeys(t *testing.T) {
	priv, pemText := genTestEd25519(t)
	for _, shared := range []bool{true, false} {
		fb := &fakeBinance{
			restrictionsJSON: `{"ipRestrict":true,"enableFutures":true,"enableInternalTransfer":true,"enableWithdrawals":false}`,
			edPub:            priv.Public().(ed25519.PublicKey),
			edKey:            "ed-key",
			sharedListenKey:  shared,
		}
		srv, ep := newFakeBinanceServer(t, fb)
		clients, _ := newCredCheckClients("")
		secs := runBinanceCredChecks(clients, ep, true, true, "rest-key", "rest-secret", "ed-key", pemText, false)
		srv.Close()

		text := comparePushListenKeys(secs)
		if shared && !strings.Contains(text, "同一个 listenKey") {
			t.Fatalf("shared: %q", text)
		}
		if !shared && !strings.Contains(text, "不同") {
			t.Fatalf("per-key: %q", text)
		}
		raw, _ := json.Marshal(secs)
		for _, s := range []string{string(raw), text} {
			if strings.Contains(s, "LK-") {
				t.Fatalf("listenKey leaked: %s", s)
			}
		}
	}

	if text := comparePushListenKeys([]CredentialCheckSection{{pushListenKey: "a"}, {}}); !strings.Contains(text, "没法比较") {
		t.Fatalf("missing: %q", text)
	}

	if text := comparePushListenKeys([]CredentialCheckSection{{pushListenKey: "a"}}); text != "" {
		t.Fatalf("single: %q", text)
	}
}

func TestTranslateBinanceProbeError(t *testing.T) {
	cases := []struct {
		perr       *binance.ProbeError
		kind       string
		wantReason string
		wantFix    string
	}{
		{&binance.ProbeError{HTTPStatus: 400, Code: -1021}, "rest", "本机时间偏差", "同步时间"},
		{&binance.ProbeError{HTTPStatus: 400, Code: -2014}, "rest", "Key 格式不对或不存在", "Ed25519"},
		{&binance.ProbeError{HTTPStatus: 400, Code: -2008}, "ws", "Key 格式不对或不存在", "HMAC"},
		{&binance.ProbeError{HTTPStatus: 400, Code: -1022}, "rest", "Secret Key", "WebSocket 模式"},
		{&binance.ProbeError{HTTPStatus: 400, Code: -1022}, "ws", "私钥", "REST 模式"},
		{&binance.ProbeError{HTTPStatus: 403, Msg: "<html>"}, "rest", "403", "代理"},
		{&binance.ProbeError{Network: true, Detail: "timeout"}, "rest", "连不上币安", "使用代理"},
	}
	for i, c := range cases {
		reason, fix := translateBinanceProbeError(c.perr, c.kind)
		if !strings.Contains(reason, c.wantReason) || !strings.Contains(fix, c.wantFix) {
			t.Fatalf("case %d: reason=%q fix=%q", i, reason, fix)
		}
	}
}

func TestCheckBinanceWSPrivateKey(t *testing.T) {
	_, good := genTestEd25519(t)
	if err := checkBinanceWSPrivateKey(models.ExchangeBinance, good); err != nil {
		t.Fatalf("good key rejected: %v", err)
	}
	rsaLike := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("x")}))
	if err := checkBinanceWSPrivateKey(models.ExchangeBinance, rsaLike); err == nil {
		t.Fatal("RSA PRIVATE KEY should be rejected for binance")
	}
	if err := checkBinanceWSPrivateKey(models.ExchangeOKX, rsaLike); err != nil {
		t.Fatal("non-binance exchange must not be checked")
	}
	if err := checkBinanceWSPrivateKey(models.ExchangeBinance, ""); err != nil {
		t.Fatal("empty value is handled elsewhere")
	}
}

func TestDescribeNetworkHidesPassword(t *testing.T) {
	got := describeNetwork("socks5://user:pa55@10.0.0.1:1080")
	if strings.Contains(got, "pa55") || strings.Contains(got, "user") || !strings.Contains(got, "10.0.0.1:1080") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(describeNetwork(""), "直连") {
		t.Fatal("empty proxy should be direct")
	}
}

func newConnectProxy(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT", http.StatusMethodNotAllowed)
			return
		}
		hits.Add(1)
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			upstream.Close()
			return
		}
		client, _, err := hj.Hijack()
		if err != nil {
			upstream.Close()
			return
		}
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(upstream, client); upstream.Close() }()
		go func() { _, _ = io.Copy(client, upstream); client.Close() }()
	}))
}

func TestCredChecksGoThroughProxy(t *testing.T) {
	priv, pemText := genTestEd25519(t)
	fb := &fakeBinance{
		restrictionsJSON: `{"ipRestrict":true,"enableFutures":true,"enableInternalTransfer":true,"enableWithdrawals":false}`,
		edPub:            priv.Public().(ed25519.PublicKey),
		edKey:            "ed-key",
	}
	srv, ep := newFakeBinanceTLSServer(t, fb)
	defer srv.Close()

	var hits atomic.Int32
	proxySrv := newConnectProxy(t, &hits)
	defer proxySrv.Close()

	clients, err := newCredCheckClients(proxySrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	clients.rest.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig

	secs := runBinanceCredChecks(clients, ep, true, true, "rest-key", "rest-secret", "ed-key", pemText, false)
	for _, sec := range secs {
		if !sec.Passed {
			t.Fatalf("%s should pass through proxy: %+v", sec.Title, sec.Items)
		}
	}
	if got := itemByKey(t, secs[1], "ws_logon").Status; got != credStatusPass {
		t.Fatalf("ws_logon via proxy = %s", got)
	}

	if hits.Load() < 2 {
		t.Fatalf("proxy saw %d CONNECT, want >= 2", hits.Load())
	}

	before := hits.Load()
	direct, _ := newCredCheckClients("")
	direct.rest.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	_ = runBinanceCredChecks(direct, ep, true, false, "rest-key", "rest-secret", "", "", false)
	if hits.Load() != before {
		t.Fatal("direct client must not use the proxy")
	}
}

func TestRestrictionItemsWithdraw(t *testing.T) {
	on := &binance.APIRestrictions{EnableFutures: true, EnableInternalTransfer: true, EnableWithdrawals: true}
	off := &binance.APIRestrictions{EnableFutures: true, EnableInternalTransfer: true, EnableWithdrawals: false}

	find := func(items []CredentialCheckItem) CredentialCheckItem {
		for _, it := range items {
			if it.Key == "withdrawals" {
				return it
			}
		}
		t.Fatal("withdrawals item missing")
		return CredentialCheckItem{}
	}
	cases := []struct {
		name   string
		r      *binance.APIRestrictions
		status string
		perm   string
	}{
		{"开着", on, credStatusPass, "提币✓"},
		{"关着", off, credStatusInfo, "提币✗"},
	}
	for _, c := range cases {
		items := restrictionItems(c.r, false)
		it := find(items)
		if it.Status != c.status {
			t.Fatalf("%s: status=%s want %s (%+v)", c.name, it.Status, c.status, it)
		}
		res := sectionToValidationResult(CredentialCheckSection{Title: "REST（HMAC）", Passed: true, Items: items}, "直连")
		if !strings.Contains(res.Permissions, c.perm) {
			t.Fatalf("%s: permissions=%q want %s", c.name, res.Permissions, c.perm)
		}

		if c.name == "开着" && strings.Contains(res.Suggestion, "提币") {
			t.Fatalf("%s: suggestion 不应提提币: %q", c.name, res.Suggestion)
		}
	}
}
