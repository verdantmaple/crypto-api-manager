package binance

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func genEd25519PEM(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return priv, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestParseEd25519PrivateKeyPEM(t *testing.T) {
	priv, goodPEM := genEd25519PEM(t)

	got, err := ParseEd25519PrivateKeyPEM("\n  " + goodPEM + "  \n")
	if err != nil {
		t.Fatalf("good pem rejected: %v", err)
	}
	if !got.Equal(priv) {
		t.Fatal("parsed key differs from generated key")
	}

	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalECPrivateKey(ecKey)
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecDER}))
	ecPKCS8DER, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	ecPKCS8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8DER}))

	rsaKey, _ := rsa.GenerateKey(rand.Reader, 1024)
	rsaPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}))

	encPEM := string(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("whatever")}))
	sshPEM := string(pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: []byte("whatever")}))
	junkPKCS8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not der")}))

	cases := []struct {
		name string
		in   string
		kind string
	}{
		{"empty", "   ", PEMFailEmpty},
		{"not pem", "abcdef0123456789", PEMFailNotPEM},
		{"encrypted", encPEM, PEMFailEncrypted},
		{"ec sec1", ecPEM, PEMFailWrongType},
		{"rsa pkcs1", rsaPEM, PEMFailWrongType},
		{"openssh", sshPEM, PEMFailWrongType},
		{"junk pkcs8", junkPKCS8, PEMFailNotPKCS8},
		{"ecdsa in pkcs8", ecPKCS8PEM, PEMFailNotEd25519},
	}
	for _, c := range cases {
		_, err := ParseEd25519PrivateKeyPEM(c.in)
		pe, ok := err.(*PEMCheckError)
		if !ok {
			t.Fatalf("%s: want *PEMCheckError, got %v", c.name, err)
		}
		if pe.Kind != c.kind {
			t.Fatalf("%s: kind=%s want %s", c.name, pe.Kind, c.kind)
		}

		if strings.Contains(err.Error(), "MII") || strings.Contains(err.Error(), "whatever") {
			t.Fatalf("%s: error leaks key material: %s", c.name, err.Error())
		}
	}
}

func TestBuildWSSignPayload(t *testing.T) {
	got := BuildWSSignPayload(map[string]string{"timestamp": "1649729878532", "apiKey": "a+b/c="})
	want := "apiKey=a+b/c=&timestamp=1649729878532"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEd25519QuerySignerIsEscaped(t *testing.T) {
	priv, _ := genEd25519PEM(t)
	query := "timestamp=1&recvWindow=5000"
	escaped := Ed25519QuerySigner(priv)(query)
	if strings.ContainsAny(escaped, "+/=") {
		t.Fatalf("signature not url-escaped: %s", escaped)
	}
	raw := SignEd25519Base64(priv, query)
	sig, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(priv.Public().(ed25519.PublicKey), []byte(query), sig) {
		t.Fatal("signature does not verify")
	}
}

const fakeRestrictionsJSON = `{"ipRestrict":true,"enableReading":true,"enableFutures":true,"enableInternalTransfer":false,"enableWithdrawals":true}`

func verifyQuerySig(r *http.Request, mode, secret string, pub ed25519.PublicKey) bool {
	rawQuery := r.URL.RawQuery
	idx := strings.Index(rawQuery, "&signature=")
	if idx < 0 {
		return false
	}
	payload := rawQuery[:idx]
	sigParam := r.URL.Query().Get("signature")
	if mode == "hmac" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(payload))
		return sigParam == hex.EncodeToString(mac.Sum(nil))
	}
	sig, err := base64.StdEncoding.DecodeString(sigParam)
	if err != nil {
		return false
	}
	return ed25519.Verify(pub, []byte(payload), sig)
}

func TestQueryAPIRestrictionsSignatures(t *testing.T) {
	priv, _ := genEd25519PEM(t)
	pub := priv.Public().(ed25519.PublicKey)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sapi/v1/account/apiRestrictions" {
			http.NotFound(w, r)
			return
		}
		ok := false
		switch r.Header.Get("X-MBX-APIKEY") {
		case "hmac-key":
			ok = verifyQuerySig(r, "hmac", "hmac-secret", nil)
		case "ed-key":
			ok = verifyQuerySig(r, "ed25519", "", pub)
		}
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":-1022,"msg":"Signature for this request is not valid."}`))
			return
		}
		_, _ = w.Write([]byte(fakeRestrictionsJSON))
	}))
	defer srv.Close()

	ctx := context.Background()
	r, perr := QueryAPIRestrictions(ctx, srv.Client(), srv.URL, "hmac-key", HMACQuerySigner("hmac-secret"))
	if perr != nil || !r.EnableFutures || !r.IPRestrict || !r.EnableWithdrawals || r.EnableInternalTransfer {
		t.Fatalf("hmac: r=%+v perr=%v", r, perr)
	}
	r, perr = QueryAPIRestrictions(ctx, srv.Client(), srv.URL, "ed-key", Ed25519QuerySigner(priv))
	if perr != nil || !r.EnableFutures {
		t.Fatalf("ed25519: r=%+v perr=%v", r, perr)
	}

	_, perr = QueryAPIRestrictions(ctx, srv.Client(), srv.URL, "hmac-key", HMACQuerySigner("wrong"))
	if perr == nil || perr.Code != -1022 {
		t.Fatalf("want -1022, got %v", perr)
	}
	if strings.Contains(perr.Error(), "signature=") || strings.Contains(perr.Error(), "hmac-key") {
		t.Fatalf("error leaks secrets: %s", perr.Error())
	}
}

func TestNetworkErrorHidesSignedURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()

	_, perr := QueryAPIRestrictions(context.Background(), &http.Client{Timeout: 2 * time.Second}, base, "k", HMACQuerySigner("s"))
	if perr == nil || !perr.Network {
		t.Fatalf("want network error, got %v", perr)
	}
	if strings.Contains(perr.Error(), "signature") || strings.Contains(perr.Error(), "apiRestrictions") {
		t.Fatalf("network error leaks url: %s", perr.Error())
	}
}

func TestQueryFuturesUSDTBalance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"asset":"BNB","balance":"1","availableBalance":"1"},{"asset":"USDT","balance":"120.5","availableBalance":"100.25"}]`))
	}))
	defer srv.Close()
	bal, perr := QueryFuturesUSDTBalance(context.Background(), srv.Client(), srv.URL, "k", HMACQuerySigner("s"))
	if perr != nil || !bal.Found || bal.AvailableBalance != "100.25" || bal.Balance != "120.5" {
		t.Fatalf("bal=%+v perr=%v", bal, perr)
	}
}

func newFakeWSFAPI(t *testing.T, pub ed25519.PublicKey, wantKey string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			Method string `json:"method"`
			Params struct {
				APIKey    string `json:"apiKey"`
				Signature string `json:"signature"`
				Timestamp int64  `json:"timestamp"`
			} `json:"params"`
		}
		_ = json.Unmarshal(data, &req)

		payload := BuildWSSignPayload(map[string]string{
			"apiKey":    req.Params.APIKey,
			"timestamp": strconv.FormatInt(req.Params.Timestamp, 10),
		})
		sig, _ := base64.StdEncoding.DecodeString(req.Params.Signature)
		ok := req.Method == "session.logon" && req.Params.APIKey == wantKey && ed25519.Verify(pub, []byte(payload), sig)

		var reply []byte
		if ok {
			reply, _ = json.Marshal(map[string]any{"id": req.ID, "status": 200, "result": map[string]any{"apiKey": wantKey}})
		} else {
			reply, _ = json.Marshal(map[string]any{"id": req.ID, "status": 401, "error": map[string]any{"code": -2015, "msg": "Invalid API-key, IP, or permissions for action."}})
		}
		_ = conn.Write(ctx, websocket.MessageText, reply)

		_, _, _ = conn.Read(ctx)
	}))
}

func TestProbeWSFAPILogon(t *testing.T) {
	priv, _ := genEd25519PEM(t)
	srv := newFakeWSFAPI(t, priv.Public().(ed25519.PublicKey), "ed-key")
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if perr := ProbeWSFAPILogon(ctx, &http.Client{}, wsURL, "ed-key", priv); perr != nil {
		t.Fatalf("logon should pass: %v", perr)
	}

	other, _ := genEd25519PEM(t)
	perr := ProbeWSFAPILogon(ctx, &http.Client{}, wsURL, "ed-key", other)
	if perr == nil || perr.Code != -2015 || perr.HTTPStatus != 401 {
		t.Fatalf("want 401/-2015, got %v", perr)
	}
}
