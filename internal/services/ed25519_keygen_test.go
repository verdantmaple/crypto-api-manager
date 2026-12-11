package services

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/exchanges/binance"
)

func TestGenerateEd25519PEMNoPlusSlash(t *testing.T) {
	for i := 0; i < 100; i++ {
		privatePEM, publicPEM, err := generateEd25519PEM()
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(publicPEM, "+/") {
			t.Fatalf("公钥里有 + 或 /: %s", publicPEM)
		}
		priv, err := binance.ParseEd25519PrivateKeyPEM(privatePEM)
		if err != nil {
			t.Fatalf("私钥解析失败: %v", err)
		}
		block, _ := pem.Decode([]byte(publicPEM))
		if block == nil {
			t.Fatal("公钥 PEM 解析失败")
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if !priv.Public().(ed25519.PublicKey).Equal(pub) {
			t.Fatal("私钥和公钥不是一对")
		}
	}
}
