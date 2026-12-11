package runtimelog

import (
	"strings"
	"testing"
)

func TestEgressLabelHidesPassword(t *testing.T) {
	cases := map[string]string{
		"":                                 EgressDirect,
		"http://user:secret@198.51.100.4:8080":  "http://198.51.100.4:8080",
		"socks5://u:p%40ss@127.0.0.1:7890": "socks5://127.0.0.1:7890",
		"http://127.0.0.1:7890":            "http://127.0.0.1:7890",
		"::not a url::":                    "代理(地址无法解析)",
	}
	for in, want := range cases {
		got := EgressLabel(in)
		if got != want {
			t.Fatalf("EgressLabel(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, "secret") || strings.Contains(got, "p%40ss") {
			t.Fatalf("标签里带了密码: %q", got)
		}
	}
}

func TestUsedWeightsByEgress(t *testing.T) {
	host := "fapi.test.example"
	SetEgressUsedWeight("直连", host, 100)
	SetEgressUsedWeight("http://127.0.0.1:7890", host, 300)

	got := map[string]int{}
	for _, w := range UsedWeightsByEgress() {
		if w.Host == host {
			got[w.Egress] = w.Value
		}
	}
	if got["直连"] != 100 || got["http://127.0.0.1:7890"] != 300 {
		t.Fatalf("按出口的权重不对: %+v", got)
	}
	if v, ok := UsedWeight(host); !ok || v != 300 {
		t.Fatalf("UsedWeight 应返回最近一次的值 300,实际 %d %v", v, ok)
	}
}
