package services

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

func TestPickUIDQueryRecordAccountUID(t *testing.T) {
	cases := []struct {
		name   string
		group  []models.APIKey
		wantID uint
	}{
		{
			name: "HMAC 优先于 Ed25519",
			group: []models.APIKey{
				{ID: 1, APIMode: models.APIModeWebSocket, IsActive: true},
				{ID: 2, APIMode: models.APIModeREST, IsActive: true},
			},
			wantID: 2,
		},
		{
			name: "启用的优先于禁用的 HMAC",
			group: []models.APIKey{
				{ID: 1, APIMode: models.APIModeREST, IsActive: false},
				{ID: 2, APIMode: models.APIModeWebSocket, IsActive: true},
			},
			wantID: 2,
		},
		{
			name: "同类取 ID 小的",
			group: []models.APIKey{
				{ID: 9, APIMode: models.APIModeREST, IsActive: true},
				{ID: 3, APIMode: models.APIModeREST, IsActive: true},
			},
			wantID: 3,
		},
		{name: "空组", group: nil, wantID: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pickUIDQueryRecord(tc.group)
			if tc.wantID == 0 {
				if got != nil {
					t.Fatalf("应返回 nil,实际选了 %d", got.ID)
				}
				return
			}
			if got == nil || got.ID != tc.wantID {
				t.Fatalf("应选 %d,实际 %+v", tc.wantID, got)
			}
		})
	}
}

func TestFirstStoredUIDAccountUID(t *testing.T) {
	group := []models.APIKey{{ID: 1, AccountUID: " "}, {ID: 2, AccountUID: "123"}, {ID: 3, AccountUID: "456"}}
	if got := firstStoredUID(group); got != "123" {
		t.Fatalf("应为 123,实际 %q", got)
	}
	if got := firstStoredUID([]models.APIKey{{ID: 1}}); got != "" {
		t.Fatalf("没存过应为空,实际 %q", got)
	}
}

func TestExplainAccountUIDErrorAccountUID(t *testing.T) {
	signedURL := "https://api.binance.com/api/v3/account?omitZeroBalances=true&timestamp=1&signature=SECRETSIG"
	cases := []struct {
		name       string
		err        error
		keyKind    string
		wantMsg    string
		wantFix    string
		mustNotHas string
	}{
		{
			name:    "-2015 权限不足或 IP 不在白名单",
			err:     errors.New("Binance API 错误 [-2015]: Invalid API-key, IP, or permissions for action, request ip: 198.51.100.4"),
			keyKind: "rest",
			wantMsg: "IP 不在白名单",
			wantFix: "读取",
		},
		{
			name:    "-1022 Ed25519 签名错,改法说私钥",
			err:     errors.New("Binance API 错误 [-1022]: Signature for this request is not valid."),
			keyKind: "ws",
			wantMsg: "签名错",
			wantFix: "私钥",
		},
		{
			name:    "-1021 时间偏差",
			err:     errors.New("Binance API 错误 [-1021]: Timestamp for this request is outside of the recvWindow."),
			keyKind: "rest",
			wantMsg: "时间偏差",
		},
		{
			name:    "限频错误原样说明",
			err:     &binance.RateLimitError{Host: "api.binance.com", Until: time.Now().Add(time.Minute), Original: "[-1003] too many"},
			keyKind: "rest",
			wantMsg: "限频",
			wantFix: "等恢复后再查",
		},
		{
			name:       "网络错误不带签名 URL",
			err:        fmt.Errorf("请求失败: %w", &url.Error{Op: "Get", URL: signedURL, Err: errors.New("dial tcp: i/o timeout")}),
			keyKind:    "rest",
			wantMsg:    "连不上币安",
			wantFix:    "代理",
			mustNotHas: "SECRETSIG",
		},
		{
			name:    "HTTP 451 地区受限",
			err:     errors.New("HTTP 451: blocked"),
			keyKind: "rest",
			wantMsg: "451",
			wantFix: "代理",
		},
		{
			name:    "HTTP 502 不认识的状态码保留原文",
			err:     errors.New("HTTP 502: Bad Gateway"),
			keyKind: "rest",
			wantMsg: "Bad Gateway",
		},
		{
			name:    "其它错误原样返回",
			err:     errors.New("币安没有返回 UID(响应里没有 uid 字段)"),
			keyKind: "rest",
			wantMsg: "没有返回 UID",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg, fix := explainAccountUIDError(tc.err, tc.keyKind)
			if !strings.Contains(msg, tc.wantMsg) {
				t.Fatalf("原因应包含 %q,实际 %q", tc.wantMsg, msg)
			}
			if tc.wantFix != "" && !strings.Contains(fix, tc.wantFix) {
				t.Fatalf("改法应包含 %q,实际 %q", tc.wantFix, fix)
			}
			if tc.mustNotHas != "" && (strings.Contains(msg, tc.mustNotHas) || strings.Contains(fix, tc.mustNotHas)) {
				t.Fatalf("不应包含 %q,实际 msg=%q fix=%q", tc.mustNotHas, msg, fix)
			}
		})
	}
	if msg, fix := explainAccountUIDError(nil, "rest"); msg != "" || fix != "" {
		t.Fatalf("nil 错误应返回空,实际 %q %q", msg, fix)
	}
}
