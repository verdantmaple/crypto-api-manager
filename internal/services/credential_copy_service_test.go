package services

import (
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

type fakeClipboard struct {
	text string
}

func (c *fakeClipboard) SetText(text string) bool { c.text = text; return true }
func (c *fakeClipboard) Text() (string, bool)     { return c.text, true }

func newCopyEnv(t *testing.T) (*CredentialCopyService, *fakeClipboard, uint, *[]func()) {
	t.Helper()
	keySvc := newUsageEnv(t)
	rec, err := keySvc.Create(CreateAPIKeyRequest{
		UserID: 1, Label: "子账户A", AccountName: "子账户A", Exchange: models.ExchangeBinance,
		APIMode: models.APIModeREST, APIKey: "full-api-key-0123456789", SecretKey: "full-secret-9876543210",
	})
	if err != nil {
		t.Fatal(err)
	}
	vault := &VaultService{}
	vault.rememberPassword("right-password")

	svc := NewCredentialCopyService(keySvc, vault, nil)
	clip := &fakeClipboard{}
	svc.clipboard = clip
	pending := make([]func(), 0)
	svc.afterFunc = func(d time.Duration, f func()) { pending = append(pending, f) }
	return svc, clip, rec.ID, &pending
}

func TestCopyCredentialNeedsPasswordEveryTime(t *testing.T) {
	svc, clip, id, _ := newCopyEnv(t)

	r, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "secret_key", Password: "right-password"})
	if err != nil {
		t.Fatal(err)
	}
	if clip.text != "full-secret-9876543210" {
		t.Fatalf("剪贴板内容不对: %q", clip.text)
	}
	if strings.Contains(r.Masked, "full-secret-9876543210") || r.FieldName != "Secret Key" || r.ClearAfterSeconds != 60 {
		t.Fatalf("返回值不对(不能含明文): %+v", r)
	}

	clip.text = ""
	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "api_key"}); err == nil {
		t.Fatal("没带密码也复制成功了")
	}
	if clip.text != "" {
		t.Fatal("被拒时不能写剪贴板")
	}
}

func TestCopyCredentialWrongPasswordLock(t *testing.T) {
	svc, clip, id, _ := newCopyEnv(t)
	now := time.Date(2026, 12, 10, 17, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	for i := 0; i < credentialMaxPasswordFails; i++ {
		if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "api_key", Password: "wrong"}); err == nil {
			t.Fatal("错密码复制成功了")
		}
	}
	_, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "api_key", Password: "right-password"})
	if err == nil || !strings.Contains(err.Error(), "秒后再试") {
		t.Fatalf("锁定期内应拒绝: %v", err)
	}
	if clip.text != "" {
		t.Fatal("锁定期内不能写剪贴板")
	}

	now = now.Add(credentialLockDuration + time.Second)
	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "api_key", Password: "right-password"}); err != nil {
		t.Fatalf("过了锁定期应恢复: %v", err)
	}
	if clip.text != "full-api-key-0123456789" {
		t.Fatalf("剪贴板内容不对: %q", clip.text)
	}
}

func TestCopyCredentialAutoClear(t *testing.T) {
	svc, clip, id, pending := newCopyEnv(t)

	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "secret_key", Password: "right-password"}); err != nil {
		t.Fatal(err)
	}
	(*pending)[0]()
	if clip.text != "" {
		t.Fatalf("应清空剪贴板: %q", clip.text)
	}

	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "secret_key", Password: "right-password"}); err != nil {
		t.Fatal(err)
	}
	clip.text = "用户后来复制的别的东西"
	(*pending)[1]()
	if clip.text != "用户后来复制的别的东西" {
		t.Fatal("剪贴板已换成别的内容,不能清空")
	}
}

func TestCopyCredentialBadInput(t *testing.T) {
	svc, clip, id, _ := newCopyEnv(t)

	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "password", Password: "right-password"}); err == nil {
		t.Fatal("不认识的字段应拒绝")
	}

	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "ws_private_key", Password: "right-password"}); err == nil {
		t.Fatal("没有的字段应报错")
	}

	svc.vaultService.rememberPassword("")
	if _, err := svc.CopyCredential(CredentialCopyRequest{KeyID: id, Field: "api_key", Password: "right-password"}); err == nil {
		t.Fatal("已锁定时应拒绝")
	}
	if clip.text != "" {
		t.Fatal("出错时不能写剪贴板")
	}
}
