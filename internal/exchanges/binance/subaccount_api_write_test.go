package binance

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

const testPublicPEM = "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA+/AB=\n-----END PUBLIC KEY-----"

type captured struct {
	method, path, rawQuery, body string
	query                        url.Values
}

func newWriteServer(t *testing.T, reply func(n int) (int, string)) (*Client, *[]captured) {
	t.Helper()
	var got []captured
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, captured{r.Method, r.URL.Path, r.URL.RawQuery, string(body), r.URL.Query()})
		code, text := reply(len(got))
		w.WriteHeader(code)
		_, _ = w.Write([]byte(text))
	}))
	t.Cleanup(server.Close)
	return newTestClient(server.URL), &got
}

func okReply(text string) func(int) (int, string) {
	return func(int) (int, string) { return 200, text }
}

func checkQuerySigned(t *testing.T, c captured) {
	t.Helper()
	i := strings.LastIndex(c.rawQuery, "&signature=")
	if c.body != "" || i < 0 || c.rawQuery[i+11:] != HMACQuerySigner("test-secret")(c.rawQuery[:i]) {
		t.Fatalf("签名或参数位置不对: %+v", c)
	}
}

func TestSetSubAccountKeyIP(t *testing.T) {
	client, got := newWriteServer(t, okReply(`{}`))
	ctx := context.Background()
	if err := client.SetSubAccountKeyIP(ctx, "a+b@example.com", "K", true, []string{"192.0.2.1", "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	if err := client.SetSubAccountKeyIP(ctx, "a+b@example.com", "K", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.SetSubAccountKeyIP(ctx, "a+b@example.com", "K", true, nil); err == nil {
		t.Fatal("白名单为空应拒绝")
	}
	if err := client.SetSubAccountKeyIP(ctx, " ", "K", true, []string{"192.0.2.1"}); err == nil {
		t.Fatal("邮箱为空应拒绝")
	}
	if len(*got) != 2 {
		t.Fatalf("请求数 %d", len(*got))
	}
	for _, c := range *got {
		checkQuerySigned(t, c)
		if c.method != "POST" || c.path != "/sapi/v2/sub-account/subAccountApi/ipRestriction" || c.query.Get("email") != "a+b@example.com" || c.query.Get("subAccountApiKey") != "K" {
			t.Fatalf("%+v", c)
		}
	}
	if q := (*got)[0].query; q.Get("status") != "2" || q.Get("ipAddress") != "192.0.2.1,192.0.2.2" {
		t.Fatalf("%v", q)
	}
	if q := (*got)[1].query; q.Get("status") != "1" || q.Has("ipAddress") {
		t.Fatalf("%v", q)
	}
}

func TestDeleteSubAccountKeyIPsAndKey(t *testing.T) {
	client, got := newWriteServer(t, okReply(`{}`))
	ctx := context.Background()
	if err := client.DeleteSubAccountKeyIPs(ctx, "a@example.com", "K", []string{"192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteSubAccountKeyIPs(ctx, "a@example.com", "K", nil); err == nil {
		t.Fatal("没有 IP 应拒绝")
	}
	if err := client.DeleteSubAccountKey(ctx, "a@example.com", "K"); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteSubAccountKey(ctx, "a@example.com", " "); err == nil {
		t.Fatal("Key 为空应拒绝")
	}
	if len(*got) != 2 {
		t.Fatalf("请求数 %d", len(*got))
	}
	checkQuerySigned(t, (*got)[0])
	checkQuerySigned(t, (*got)[1])
	if c := (*got)[0]; c.method != "DELETE" || c.path != "/sapi/v1/sub-account/subAccountApi/ipRestriction/ipList" || c.query.Get("ipAddress") != "192.0.2.1" {
		t.Fatalf("%+v", c)
	}
	if c := (*got)[1]; c.method != "DELETE" || c.path != "/sapi/v1/sub-account/subAccountApi" || c.query.Has("ipAddress") {
		t.Fatalf("%+v", c)
	}
}

func TestSetSubAccountKeyPermissions(t *testing.T) {
	client, got := newWriteServer(t, okReply(`{}`))
	ctx := context.Background()
	if err := client.SetSubAccountKeyPermissions(ctx, "a@example.com", "K", []string{models.SubKeyPermFutures}); err != nil {
		t.Fatal(err)
	}
	if err := client.SetSubAccountKeyPermissions(ctx, "a@example.com", "K", []string{models.SubKeyPermFIXTrading}); err == nil {
		t.Fatal("FIX 应拒绝")
	}
	if len(*got) != 1 {
		t.Fatalf("请求数 %d", len(*got))
	}
	c := (*got)[0]
	checkQuerySigned(t, c)
	if c.path != "/sapi/v1/sub-account/subAccountApiPermission" || c.query.Get("canFuturesTrade") != "true" || c.query.Has("canFixApiTrading") {
		t.Fatalf("%+v", c)
	}
	for _, off := range []string{"canTrade", "canMarginLoanRepay", "canUniversalTransfer", "canVanillaOptions"} {
		if c.query.Get(off) != "false" {
			t.Fatalf("%s 应为 false", off)
		}
	}
}

func TestCreateHMACKey(t *testing.T) {
	client, got := newWriteServer(t, okReply(`{"apiName":"n","apiKey":"NEWKEY","secretKey":"SEC","status":2,"ipList":["192.0.2.1"]}`))
	req := models.RemoteCreateKeyRequest{Email: "a@example.com", Name: "n", IPs: []string{"192.0.2.1"}, Permissions: []string{models.SubKeyPermFutures}}
	out, err := client.CreateSubAccountKey(context.Background(), req)
	if err != nil || out.APIKey != "NEWKEY" || out.SecretKey != "SEC" || out.Status != "2" || len(out.IPList) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	c := (*got)[0]
	checkQuerySigned(t, c)
	if c.method != "POST" || c.path != "/sapi/v1/sub-account/subAccountApi" || c.query.Get("status") != "2" || c.query.Has("publicKey") {
		t.Fatalf("%+v", c)
	}
	req.IPs = nil
	if _, err := client.CreateSubAccountKey(context.Background(), req); err == nil || len(*got) != 1 {
		t.Fatal("没有 IP 应拒绝且不发请求")
	}
}

func TestCreateEd25519Key(t *testing.T) {
	client, got := newWriteServer(t, okReply(`{"apiKey":"NEWKEY","status":"2","ipList":["192.0.2.1"]}`))
	req := models.RemoteCreateKeyRequest{Email: "a@example.com", Name: "n", IPs: []string{"192.0.2.1"}, PublicKeyPEM: testPublicPEM}
	out, err := client.CreateSubAccountKey(context.Background(), req)
	if err != nil || out.APIKey != "NEWKEY" || len(*got) != 1 {
		t.Fatalf("%+v %v %d", out, err, len(*got))
	}
	c := (*got)[0]
	checkQuerySigned(t, c)
	if c.method != "POST" || c.path != "/sapi/v1/sub-account/subAccountApi" || c.query.Get("publicKey") != testPublicPEM || c.query.Get("email") != "a@example.com" {
		t.Fatalf("参数位置不对: %+v", c)
	}
}

func TestCreateEd25519KeyFallback(t *testing.T) {
	client, got := newWriteServer(t, func(n int) (int, string) {
		switch n {
		case 1:
			return 400, `{"code":-1102,"msg":"Mandatory parameter was not sent, was empty/null, or malformed."}`
		case 2:
			return 400, `{"code":-1022,"msg":"Signature for this request is not valid."}`
		}
		return 200, `{"apiKey":"NEWKEY","status":"2","ipList":["192.0.2.1"]}`
	})
	req := models.RemoteCreateKeyRequest{Email: "a@example.com", Name: "n", IPs: []string{"192.0.2.1"}, PublicKeyPEM: testPublicPEM}
	out, err := client.CreateSubAccountKey(context.Background(), req)
	if err != nil || out.APIKey != "NEWKEY" || len(*got) != 3 {
		t.Fatalf("%+v %v %d", out, err, len(*got))
	}
	if (*got)[0].path != "/sapi/v1/sub-account/subAccountApi" {
		t.Fatalf("第 1 次应走 V1: %+v", (*got)[0])
	}
	for i, c := range (*got)[1:] {
		form, _ := url.ParseQuery(c.body)
		if c.path != "/sapi/v2/sub-account/subAccountApi" || c.query.Has("publicKey") || c.query.Has("signature") || form.Get("publicKey") != testPublicPEM {
			t.Fatalf("V2 第 %d 次参数位置不对: %+v", i+1, c)
		}
		payload := c.rawQuery + c.body[:strings.LastIndex(c.body, "&signature=")]
		if i == 1 {
			payload = c.rawQuery + "publicKey=" + testPublicPEM
		}
		if form.Get("signature") != HMACQuerySigner("test-secret")(payload) {
			t.Fatalf("V2 第 %d 次签名不对", i+1)
		}
	}
}

func TestCreateEd25519AllRejected(t *testing.T) {
	client, got := newWriteServer(t, func(int) (int, string) {
		return 400, `{"code":-1022,"msg":"Signature for this request is not valid."}`
	})
	_, err := client.CreateSubAccountKey(context.Background(), models.RemoteCreateKeyRequest{Email: "a@example.com", Name: "n", IPs: []string{"192.0.2.1"}, PublicKeyPEM: testPublicPEM})
	if err == nil || len(*got) != 3 || !strings.Contains(err.Error(), "V1 参数放 URL") || !strings.Contains(err.Error(), "签编码前") {
		t.Fatalf("err=%v 次数=%d", err, len(*got))
	}
}

func TestCreateNoRetryExceptSignature(t *testing.T) {
	for _, reply := range []func(int) (int, string){
		func(int) (int, string) { return 400, `{"code":-9000,"msg":"x"}` },
		func(int) (int, string) { return 500, `oops` },
		func(int) (int, string) { return 200, `{"secretKey":"LEAK"}` },
	} {
		client, got := newWriteServer(t, reply)
		_, err := client.CreateSubAccountKey(context.Background(), models.RemoteCreateKeyRequest{Email: "a@example.com", Name: "n", IPs: []string{"192.0.2.1"}, PublicKeyPEM: testPublicPEM})
		if err == nil || len(*got) != 1 || strings.Contains(err.Error(), "LEAK") {
			t.Fatalf("err=%v 次数=%d", err, len(*got))
		}
	}
}

func TestSignPayloadEd25519(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := &Client{edKey: priv}
	text, _ := url.QueryUnescape(c.signPayload("abc"))
	sig, err := base64.StdEncoding.DecodeString(text)
	if err != nil || !ed25519.Verify(pub, []byte("abc"), sig) {
		t.Fatal("签名不对")
	}
}
