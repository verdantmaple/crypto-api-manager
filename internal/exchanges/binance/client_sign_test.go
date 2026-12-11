package binance

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func TestClientSignsWithEd25519OrHMAC(t *testing.T) {
	priv, pemText := genEd25519PEM(t)
	pub := priv.Public().(ed25519.PublicKey)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := false
		switch r.Header.Get("X-MBX-APIKEY") {
		case "ed-key":
			ok = verifyQuerySig(r, "ed25519", "", pub)
		case "hmac-key":
			ok = verifyQuerySig(r, "hmac", "hmac-secret", nil)
		}
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":-1022,"msg":"Signature for this request is not valid."}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	for _, c := range []struct{ key, secret string }{{"ed-key", pemText}, {"hmac-key", "hmac-secret"}} {
		cl, err := NewClient(models.ExchangeConfig{Exchange: models.ExchangeBinance, APIKey: c.key, SecretKey: c.secret})
		if err != nil {
			t.Fatalf("%s: NewClient: %v", c.key, err)
		}
		if _, err := cl.doSignedRequest(context.Background(), http.MethodGet, srv.URL, "/sapi/v1/account/apiRestrictions", nil); err != nil {
			t.Fatalf("%s: signed request rejected: %v", c.key, err)
		}
	}
}

func TestNewClientRejectsNonEd25519PEM(t *testing.T) {
	rsaLike := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("x")}))
	_, err := NewClient(models.ExchangeConfig{Exchange: models.ExchangeBinance, APIKey: "k", SecretKey: rsaLike})
	if err == nil {
		t.Fatal("want error for RSA PEM")
	}
	if strings.Contains(err.Error(), "BEGIN") {
		t.Fatalf("error leaks pem: %v", err)
	}

	_ = x509.MarshalPKCS8PrivateKey
}

func TestListenKeyRequestUnsignedForEd25519(t *testing.T) {
	_, pemText := genEd25519PEM(t)
	var gotSigned = map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotSigned[r.Header.Get("X-MBX-APIKEY")+" "+r.Method] = r.Form.Get("signature") != ""
		_, _ = w.Write([]byte(`{"listenKey":"lk123"}`))
	}))
	defer srv.Close()

	for _, c := range []struct{ key, secret string }{{"ed-key", pemText}, {"hmac-key", "hmac-secret"}} {
		wsc, err := NewWSClient(models.ExchangeConfig{Exchange: models.ExchangeBinance, APIKey: c.key, SecretKey: c.secret})
		if err != nil {
			t.Fatal(err)
		}
		wsc.Client.futuresURL = srv.URL
		lk, err := wsc.createListenKey(context.Background())
		if err != nil || lk != "lk123" {
			t.Fatalf("%s: lk=%q err=%v", c.key, lk, err)
		}
		wsc.listenKey = lk
		if err := wsc.keepAliveListenKey(context.Background()); err != nil {
			t.Fatalf("%s keepalive: %v", c.key, err)
		}
	}
	if gotSigned["ed-key POST"] || gotSigned["ed-key PUT"] {
		t.Fatalf("ed25519 listenKey requests must be unsigned: %v", gotSigned)
	}
	if !gotSigned["hmac-key POST"] || !gotSigned["hmac-key PUT"] {
		t.Fatalf("hmac listenKey requests should stay signed: %v", gotSigned)
	}
}
