package services

import (
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func uintPtr(v uint) *uint { return &v }

func TestPickProxyForKey(t *testing.T) {
	proxies := []models.ProxyConfig{
		{ID: 1, Label: "停用的", IsActive: false},
		{ID: 2, Label: "普通", IsActive: true},
		{ID: 3, Label: "默认", IsActive: true, IsDefault: true},
	}
	noDefault := []models.ProxyConfig{
		{ID: 1, Label: "停用的", IsActive: false},
		{ID: 2, Label: "普通", IsActive: true},
	}

	cases := []struct {
		name     string
		list     []models.ProxyConfig
		bound    *uint
		global   bool
		useProxy bool
		wantID   uint
		wantErr  string
	}{
		{"两个开关都关 → 直连（即使绑定了）", proxies, uintPtr(2), false, false, 0, ""},
		{"勾了使用代理+绑定 → 用绑定的", proxies, uintPtr(2), false, true, 2, ""},
		{"绑定的即使停用也照用", proxies, uintPtr(1), false, true, 1, ""},
		{"勾了使用代理但没选 → 默认代理（本次修的 bug）", proxies, nil, false, true, 3, ""},
		{"没选、没有默认 → 第一个启用的", noDefault, nil, false, true, 2, ""},
		{"绑定的已删除 → 默认代理", proxies, uintPtr(99), false, true, 3, ""},
		{"全局开、没勾 → 默认代理", proxies, nil, true, false, 3, ""},
		{"勾了但没有可用代理 → 报错", []models.ProxyConfig{{ID: 1, IsActive: false}}, nil, false, true, 0, "已勾选'使用代理'"},
		{"全局开但没有代理 → 报错", nil, nil, true, false, 0, "已启用全局代理"},
	}
	for _, c := range cases {
		got, err := pickProxyForKey(c.list, c.bound, c.global, c.useProxy)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("%s: want error containing %q, got %v", c.name, c.wantErr, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error %v", c.name, err)
		}
		gotID := uint(0)
		if got != nil {
			gotID = got.ID
		}
		if gotID != c.wantID {
			t.Fatalf("%s: got proxy %d want %d", c.name, gotID, c.wantID)
		}
	}
}
