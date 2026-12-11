package crypto

import (
	"encoding/hex"
	"testing"
)

func TestDeriveKeyDeterministic(t *testing.T) {
	params := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	salt, err := GenerateSalt()
	if err != nil {
		t.Fatalf("GenerateSalt: %v", err)
	}

	k1 := DeriveKey("correct horse battery", salt, params)
	if len(k1) != 32 {
		t.Fatalf("key length = %d, want 32", len(k1))
	}

	k2 := DeriveKey("correct horse battery", salt, params)
	if hex.EncodeToString(k1) != hex.EncodeToString(k2) {
		t.Fatal("same password+salt should derive identical key")
	}

	kWrong := DeriveKey("wrong password", salt, params)
	if hex.EncodeToString(kWrong) == hex.EncodeToString(k1) {
		t.Fatal("different password should derive a different key")
	}

	salt2, _ := GenerateSalt()
	kSalt2 := DeriveKey("correct horse battery", salt2, params)
	if hex.EncodeToString(kSalt2) == hex.EncodeToString(k1) {
		t.Fatal("different salt should derive a different key")
	}
}

func TestDerivedKeyEncryptsAndDecrypts(t *testing.T) {
	params := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	salt, _ := GenerateSalt()

	right := NewLockedAESCrypto()
	if err := right.SetKey(DeriveKey("pw-right", salt, params)); err != nil {
		t.Fatalf("SetKey: %v", err)
	}

	enc, err := right.Encrypt("api-secret-value")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	dec, err := right.Decrypt(enc)
	if err != nil || dec != "api-secret-value" {
		t.Fatalf("Decrypt(right): got %q, %v", dec, err)
	}

	wrong := NewLockedAESCrypto()
	_ = wrong.SetKey(DeriveKey("pw-wrong", salt, params))
	if _, err := wrong.Decrypt(enc); err == nil {
		t.Fatal("wrong-password key should NOT decrypt the data")
	}
}

func TestLockableAESCryptoAndFields(t *testing.T) {
	c := NewLockedAESCrypto()
	if c.IsUnlocked() {
		t.Fatal("new instance should be locked")
	}
	if _, err := c.Encrypt("secret"); err != ErrVaultLocked {
		t.Fatalf("locked Encrypt: got %v, want ErrVaultLocked", err)
	}

	salt, _ := GenerateSalt()
	if err := c.SetKey(DeriveKey("pw-for-test", salt, KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1})); err != nil {
		t.Fatalf("SetKey: %v", err)
	}

	enc, err := c.Encrypt("api-secret-value")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	dec, err := c.Decrypt(enc)
	if err != nil || dec != "api-secret-value" {
		t.Fatalf("Decrypt: got %q, %v", dec, err)
	}

	fenc, err := c.EncryptField("bot-token")
	if err != nil {
		t.Fatalf("EncryptField: %v", err)
	}
	if !IsFieldEncrypted(fenc) {
		t.Fatal("EncryptField output should be detected as encrypted")
	}
	if fdec, _ := c.DecryptField(fenc); fdec != "bot-token" {
		t.Fatalf("DecryptField round trip failed: %q", fdec)
	}

	if fdec, _ := c.DecryptField("legacy-plaintext"); fdec != "legacy-plaintext" {
		t.Fatalf("legacy passthrough failed: %q", fdec)
	}

	if fenc, _ := c.EncryptField(""); fenc != "" {
		t.Fatalf("EncryptField(\"\") = %q, want empty", fenc)
	}

	c.Lock()
	if c.IsUnlocked() {
		t.Fatal("instance should be locked after Lock()")
	}
}
