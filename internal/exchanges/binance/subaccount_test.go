package binance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func newTestClient(serverURL string) *Client {
	return &Client{
		apiKey:     "test-key",
		secretKey:  "test-secret",
		httpClient: &http.Client{},
		spotURL:    serverURL,
		futuresURL: serverURL,
	}
}

func TestSubAccountTransferSubToMaster(t *testing.T) {
	var gotForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sapi/v1/sub-account/universalTransfer" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) != 0 {
			t.Errorf("request body should be empty, got %q", string(body))
		}

		rawQuery := r.URL.RawQuery
		sigIndex := strings.LastIndex(rawQuery, "&signature=")
		if sigIndex < 0 {
			t.Errorf("signature missing in query: %s", rawQuery)
		} else {
			payload := rawQuery[:sigIndex]
			gotSig := rawQuery[sigIndex+len("&signature="):]
			mac := hmac.New(sha256.New, []byte("test-secret"))
			mac.Write([]byte(payload))
			if wantSig := hex.EncodeToString(mac.Sum(nil)); gotSig != wantSig {
				t.Errorf("signature mismatch: got %s want %s", gotSig, wantSig)
			}
			if !strings.Contains(payload, "fromEmail=sub1%40example.com") {
				t.Errorf("email should be percent-encoded in signed payload: %s", payload)
			}
		}

		gotForm = r.URL.Query()
		_, _ = w.Write([]byte(`{"tranId":11945860693,"clientTranId":""}`))
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	resp, err := client.SubAccountTransfer(context.Background(), models.SubAccountTransferRequest{
		Coin:      "usdt",
		Amount:    "12.5",
		FromEmail: "sub1@example.com",
		From:      models.AccountFutures,
		To:        models.AccountSpot,
	})
	if err != nil {
		t.Fatalf("transfer failed: %v", err)
	}
	if resp.TransferID != "11945860693" {
		t.Fatalf("transfer id = %s", resp.TransferID)
	}
	if gotForm.Get("fromEmail") != "sub1@example.com" || gotForm.Has("toEmail") {
		t.Fatalf("email params wrong: %v", gotForm)
	}
	if gotForm.Get("fromAccountType") != "USDT_FUTURE" || gotForm.Get("toAccountType") != "SPOT" {
		t.Fatalf("account types wrong: %v", gotForm)
	}
	if gotForm.Get("asset") != "USDT" || gotForm.Get("amount") != "12.5" {
		t.Fatalf("asset/amount wrong: %v", gotForm)
	}
	if gotForm.Get("signature") == "" {
		t.Fatal("request not signed")
	}
}

func TestSubAccountTransferRejectsBadDirection(t *testing.T) {
	client := newTestClient("http://127.0.0.1:1")
	cases := []models.SubAccountTransferRequest{
		{Coin: "USDT", Amount: "1", From: models.AccountSpot, To: models.AccountSpot},
		{Coin: "USDT", Amount: "1", FromEmail: "a@x.com", ToEmail: "b@x.com", From: models.AccountSpot, To: models.AccountSpot},
		{Coin: "USDT", Amount: "1", ToEmail: "a@x.com", From: models.AccountFunding, To: models.AccountSpot},
	}
	for i, req := range cases {
		if _, err := client.SubAccountTransfer(context.Background(), req); err == nil {
			t.Fatalf("case %d should fail", i)
		}
	}
}

func TestGetTransferableAmount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/account":
			_, _ = w.Write([]byte(`{"balances":[{"asset":"USDT","free":"30.4","locked":"1"},{"asset":"BTC","free":"0.1","locked":"0"}]}`))
		case "/fapi/v2/balance":
			_, _ = w.Write([]byte(`[{"asset":"USDT","balance":"51","availableBalance":"50","maxWithdrawAmount":"48.25"}]`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server.URL)
	ctx := context.Background()

	if got, err := client.GetTransferableAmount(ctx, models.AccountSpot, "usdt"); err != nil || got != "30.4" {
		t.Fatalf("spot usdt = %q, %v", got, err)
	}
	if got, err := client.GetTransferableAmount(ctx, models.AccountSpot, "ETH"); err != nil || got != "0" {
		t.Fatalf("spot eth = %q, %v", got, err)
	}
	if got, err := client.GetTransferableAmount(ctx, models.AccountFutures, "USDT"); err != nil || got != "48.25" {
		t.Fatalf("futures usdt = %q, %v", got, err)
	}
	if _, err := client.GetTransferableAmount(ctx, models.AccountMargin, "USDT"); err == nil {
		t.Fatal("margin should be unsupported")
	}
}
