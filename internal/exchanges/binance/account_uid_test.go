package binance

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseAccountUID(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    string
		wantErr string
	}{
		{name: "正常数字", body: `{"canTrade":true,"uid":354937868,"balances":[]}`, want: "354937868"},
		{name: "超过 2^53 不丢精度", body: `{"uid":9007199254740993}`, want: "9007199254740993"},
		{name: "字符串形式也接受", body: `{"uid":"123456"}`, want: "123456"},
		{name: "前导 0 去掉", body: `{"uid":"000123"}`, want: "123"},
		{name: "没有 uid 字段", body: `{"canTrade":true}`, wantErr: "没有返回 UID"},
		{name: "uid 为 null", body: `{"uid":null}`, wantErr: "没有返回 UID"},
		{name: "uid 为 0", body: `{"uid":0}`, wantErr: "为 0"},
		{name: "负数", body: `{"uid":-5}`, wantErr: "不是整数"},
		{name: "小数", body: `{"uid":12.5}`, wantErr: "不是整数"},
		{name: "不是 JSON", body: `<html>`, wantErr: "解析币安账户信息失败"},
		{name: "是数组不是对象", body: `[1,2]`, wantErr: "解析币安账户信息失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseAccountUID([]byte(tc.body))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("期望错误包含 %q,实际 err=%v got=%q", tc.wantErr, err, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("期望 %q,实际 %q err=%v", tc.want, got, err)
			}
		})
	}
}

func newUIDTestServer(t *testing.T, sawSig *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/account" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("omitZeroBalances") != "true" || q.Get("timestamp") == "" || q.Get("signature") == "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"code":-1102,"msg":"missing param"}`)
			return
		}
		if r.Header.Get("X-MBX-APIKEY") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":-2014,"msg":"API-key format invalid."}`)
			return
		}
		*sawSig = q.Get("signature")
		fmt.Fprint(w, `{"uid":10001,"balances":[]}`)
	}))
}

func TestGetAccountUIDHMACAndEd25519(t *testing.T) {
	var sig string
	srv := newUIDTestServer(t, &sig)
	defer srv.Close()

	hmacClient := &Client{apiKey: "k", secretKey: "s", httpClient: srv.Client(), spotURL: srv.URL}
	uid, err := hmacClient.GetAccountUID(context.Background())
	if err != nil || uid != "10001" {
		t.Fatalf("HMAC 查询失败: uid=%q err=%v", uid, err)
	}
	if len(sig) != 64 {
		t.Fatalf("HMAC 签名应为 64 位十六进制,实际 %q", sig)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	edKey, err := ParseEd25519PrivateKeyPEM(pemText)
	if err != nil {
		t.Fatal(err)
	}
	edClient := &Client{apiKey: "k", secretKey: pemText, edKey: edKey, httpClient: srv.Client(), spotURL: srv.URL}
	uid, err = edClient.GetAccountUID(context.Background())
	if err != nil || uid != "10001" {
		t.Fatalf("Ed25519 查询失败: uid=%q err=%v", uid, err)
	}
	if len(sig) != 88 {
		t.Fatalf("Ed25519 签名应为 88 位 base64,实际 %q", sig)
	}
}

func TestGetAccountUIDKeepsBinanceErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action, request ip: 198.51.100.4"}`)
	}))
	defer srv.Close()

	c := &Client{apiKey: "k", secretKey: "s", httpClient: srv.Client(), spotURL: srv.URL}
	_, err := c.GetAccountUID(context.Background())
	if err == nil || !strings.Contains(err.Error(), "[-2015]") {
		t.Fatalf("错误里应保留 [-2015],实际 %v", err)
	}
}
