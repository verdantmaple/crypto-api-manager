package services

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func TestResolveRuntimeCredentialsEd25519Fallback(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)

	pemText := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))

	k, s, err := resolveRuntimeCredentials(models.ExchangeBinance, models.APIModeWebSocket, "ed-key", pemText, "ed-key", pemText)
	if err != nil || k != "ed-key" || s != pemText {
		t.Fatalf("ws-only binance: k=%q err=%v", k, err)
	}

	k, s, err = resolveRuntimeCredentials(models.ExchangeBinance, models.APIModeREST, "hmac-key", "hmac-secret", "", "")
	if err != nil || k != "hmac-key" || s != "hmac-secret" {
		t.Fatalf("rest binance: k=%q s=%q err=%v", k, s, err)
	}

	rsaLike := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("x")}))
	if _, _, err = resolveRuntimeCredentials(models.ExchangeBinance, models.APIModeWebSocket, "k", rsaLike, "k", rsaLike); err == nil {
		t.Fatal("rsa pem should error")
	}

	if _, _, err = resolveRuntimeCredentials(models.ExchangeOKX, models.APIModeWebSocket, "k", pemText, "k", pemText); err == nil {
		t.Fatal("okx with pem should error")
	}
}
