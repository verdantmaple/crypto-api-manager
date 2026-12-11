package binance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func checkSignedGET(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Method != http.MethodGet {
		t.Errorf("第 1 期只能有 GET,实际 %s %s", r.Method, r.URL.Path)
	}
	raw := r.URL.RawQuery
	i := strings.LastIndex(raw, "&signature=")
	if i < 0 {
		t.Fatalf("没有签名: %s", r.URL.Path)
	}
	mac := hmac.New(sha256.New, []byte("test-secret"))
	mac.Write([]byte(raw[:i]))
	if want := hex.EncodeToString(mac.Sum(nil)); want != raw[i+len("&signature="):] {
		t.Errorf("签名不对: %s", r.URL.Path)
	}
	if r.Header.Get("X-MBX-APIKEY") != "test-key" {
		t.Errorf("请求头缺少 Key")
	}
}

func TestListSubAccountsPaging(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkSignedGET(t, r)
		if r.URL.Path != "/sapi/v1/sub-account/list" || r.URL.Query().Get("limit") != "200" {
			t.Errorf("路径或 limit 不对: %s %s", r.URL.Path, r.URL.Query().Get("limit"))
		}
		pages++
		count := 200
		if r.URL.Query().Get("page") == "2" {
			count = 1
		}
		items := make([]string, 0, count)
		for i := 0; i < count; i++ {
			items = append(items, fmt.Sprintf(`{"subUserId":1,"email":"p%s-%d@example.com","remark":"r","isFreeze":true,"createTime":1544433328000,"isManagedSubAccount":false,"isAssetManagementSubAccount":true}`, r.URL.Query().Get("page"), i))
		}
		_, _ = w.Write([]byte(`{"subAccounts":[` + strings.Join(items, ",") + `]}`))
	}))
	defer server.Close()

	got, err := newTestClient(server.URL).ListSubAccounts(context.Background())
	if err != nil || len(got) != 201 || pages != 2 {
		t.Fatalf("len=%d pages=%d err=%v", len(got), pages, err)
	}
	if last := got[200]; last.Email != "p2-0@example.com" || !last.IsFrozen || !last.IsAssetManagement || last.IsManaged {
		t.Fatalf("解析不对: %+v", last)
	}
}

func TestListSubAccountKeys(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkSignedGET(t, r)
		q := r.URL.Query()
		if r.URL.Path != "/sapi/v1/sub-account/subAccountApi" || q.Get("email") != "a+b@example.com" || q.Get("size") != "100" {
			t.Errorf("请求不对: %s email=%s size=%s", r.URL.Path, q.Get("email"), q.Get("size"))
		}
		_, _ = w.Write([]byte(`{"total":1,"rows":[{"email":"a+b@example.com","apiName":"myKey","apikey":"FULLKEY","canTrade":true,"canMarginLoanRepay":false,"canFuturesTrade":true,"canUniversalTransfer":true,"canVanillaOptions":false,"canFixApiTrading":false,"canFixApiReading":false,"timestamp":1640000000000}]}`))
	}))
	defer server.Close()

	got, err := newTestClient(server.URL).ListSubAccountKeys(context.Background(), "a+b@example.com")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Name != "myKey" || got[0].APIKey != "FULLKEY" || got[0].UpdateTime != 1640000000000 ||
		strings.Join(got[0].Permissions, ",") != models.SubKeyPermSpotMargin+","+models.SubKeyPermFutures+","+models.SubKeyPermUniversalTransfer {
		t.Fatalf("解析不对: %+v", got[0])
	}
}

func TestGetSubAccountKeyIP(t *testing.T) {
	body := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkSignedGET(t, r)
		if r.URL.Path != "/sapi/v1/sub-account/subAccountApi/ipRestriction" || r.URL.Query().Get("subAccountApiKey") != "FULLKEY" {
			t.Errorf("请求不对: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	client := newTestClient(server.URL)

	body = `{"ipRestrict":"true","ipList":["69.210.67.14","8.34.21.10"],"updateTime":1636371437000,"apiKey":"FULLKEY"}`
	got, err := client.GetSubAccountKeyIP(context.Background(), "a@example.com", "FULLKEY")
	if err != nil || !got.Restrict || len(got.IPList) != 2 || got.UpdateTime != 1636371437000 {
		t.Fatalf("%+v %v", got, err)
	}

	body = `{"ipRestrict":false,"apiKey":"FULLKEY"}`
	got, err = client.GetSubAccountKeyIP(context.Background(), "a@example.com", "FULLKEY")
	if err != nil || got.Restrict || got.IPList == nil || len(got.IPList) != 0 {
		t.Fatalf("%+v %v", got, err)
	}

	for _, bad := range []string{`{"ipList":[]}`, `{"ipRestrict":"maybe"}`, `{"ipRestrict":null}`} {
		body = bad
		if _, err := client.GetSubAccountKeyIP(context.Background(), "a@example.com", "FULLKEY"); err == nil {
			t.Fatalf("状态认不出来应报错: %s", bad)
		}
	}
	if _, err := client.GetSubAccountKeyIP(context.Background(), "a@example.com", " "); err == nil {
		t.Fatal("Key 为空应报错")
	}
}

func TestGetAPIRestrictions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkSignedGET(t, r)
		_, _ = w.Write([]byte(`{"ipRestrict":true,"enableReading":true,"enableSpotAndMarginTrading":false}`))
	}))
	defer server.Close()
	got, err := newTestClient(server.URL).GetAPIRestrictions(context.Background())
	if err != nil || !got.IPRestrict || got.EnableSpotAndMargin {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSubAccountAPIErrorPassesThrough(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action."}`))
	}))
	defer server.Close()
	_, err := newTestClient(server.URL).ListSubAccountKeys(context.Background(), "a@example.com")
	if err == nil || !strings.Contains(err.Error(), "-2015") {
		t.Fatalf("err=%v", err)
	}
}
