package runtimelog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

func TestRedact(t *testing.T) {
	cases := []struct {
		in    string
		leaks []string
		keeps []string
	}{
		{`Get "https://fapi.binance.com/fapi/v2/balance?timestamp=1&signature=abc123": timeout`, []string{"abc123", "timestamp=1"}, []string{"fapi.binance.com/fapi/v2/balance", "timeout"}},
		{`failed to dial wss://fstream.binance.com/ws/SECRETLISTEN: eof`, []string{"SECRETLISTEN"}, []string{"fstream.binance.com", "eof"}},

		{`failed to WebSocket dial: failed to send handshake request: Get "https://fstream.binance.com/ws/FAKELISTENKEY0001": EOF`, []string{"FAKELISTENKEY0001"}, []string{"https://fstream.binance.com/ws/***", "EOF"}},
		{`HTTPS://FSTREAM.BINANCE.COM/WS/FAKELISTENKEY0002?x=1 refused`, []string{"FAKELISTENKEY0002", "x=1"}, []string{"refused"}},
		{`Get https://u:p9@h.com/ws/FAKELISTENKEY0003/more: EOF`, []string{"FAKELISTENKEY0003", "more", "p9"}, []string{"h.com/ws/***"}},
		{`Post "https://api.hyperliquid.xyz/info": EOF`, nil, []string{"https://api.hyperliquid.xyz/info"}},
		{`proxy socks5://user:pa55@198.51.100.4:1080 refused`, []string{"pa55", "user"}, []string{"198.51.100.4:1080"}},
		{`proxy http://u:p4@h:8080/ bad`, []string{"p4"}, []string{"h:8080"}},
		{`{"listenKey":"LK999"} signature=zzz9&x=1 passphrase: hunter2`, []string{"LK999", "zzz9", "hunter2"}, nil},
		{`apiKey=AK123 "secretKey": "SK456"`, []string{"AK123", "SK456"}, nil},
		{"-----BEGIN PRIVATE KEY-----\nMC4CAQ\n-----END PRIVATE KEY-----", []string{"MC4CAQ"}, nil},
		{`请求失败 GET /fapi/v2/balance [-1003] 预计北京时间 2026-11-30 12:45:12 +08:00 恢复`, nil, []string{"[-1003]", "12:45:12 +08:00"}},
	}
	for _, c := range cases {
		got := Redact(c.in)
		for _, s := range c.leaks {
			if strings.Contains(got, s) {
				t.Errorf("leak %q in %q", s, got)
			}
		}
		for _, s := range c.keeps {
			if !strings.Contains(got, s) {
				t.Errorf("lost %q in %q", s, got)
			}
		}
	}
}

func TestMergeAndLimit(t *testing.T) {
	r := newRecorder()
	now := time.Now()
	r.now = func() time.Time { return now }
	var got []models.RuntimeLogEntry
	r.emit = func(b []models.RuntimeLogEntry) { got = append(got, b...) }

	for i := 0; i < 5; i++ {
		r.add(Error, ModuleREST, "binance", "a", "超时")
	}
	r.add(Error, ModuleREST, "binance", "b", "超时")
	if len(r.entries) != 2 || r.entries[0].Repeat != 5 {
		t.Fatalf("entries = %+v", r.entries)
	}
	r.flush()
	if len(got) != 2 || got[0].Seq != 1 || got[0].Repeat != 5 {
		t.Fatalf("emitted = %+v", got)
	}
	now = now.Add(mergeWindow)
	r.add(Error, ModuleREST, "binance", "a", "超时")
	if len(r.entries) != 3 {
		t.Fatal("new window should start a new entry")
	}
	for i := 0; i < maxEntries+50; i++ {
		r.add(Info, ModuleREST, "", "", "相同信息")
	}
	if len(r.entries) != maxEntries || r.entries[maxEntries-1].Repeat != 1 {
		t.Fatalf("len = %d", len(r.entries))
	}
}

func TestRotateAndConcurrent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	f, err := openRotatingFile(filepath.Join(dir, "app.log"), 200, 2, 30)
	if err != nil {
		t.Fatal(err)
	}

	f.now = func() time.Time { return time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC) }
	r := newRecorder()
	r.file = f
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				r.add(Info, ModuleSystem, "binance", "账户", "第一行\n第二行")
			}
		}()
	}
	wg.Wait()
	_ = f.f.Close()

	last := f.part
	if last < 3 {
		t.Fatalf("应该切了好几次,实际最后序号 %d", last)
	}
	for p := last - 2; p <= last; p++ {
		info, err := os.Stat(f.fileName("2026-12-10", p))
		if err != nil || info.Size() > 200 {
			t.Fatalf("第 %d 个: %v %v", p, info, err)
		}
	}
	if _, err := os.Stat(f.fileName("2026-12-10", last-3)); err == nil {
		t.Fatal("当天文件数超过上限,最早的应被删除")
	}
	data, _ := os.ReadFile(f.fileName("2026-12-10", last))
	if !strings.Contains(string(data), "+08:00 [信息] [系统] 币安 账户 第一行 第二行\n") {
		t.Fatalf("line = %q", data)
	}
}

func TestDailyFileSwitchAndCleanup(t *testing.T) {
	dir := t.TempDir()

	for _, name := range []string{"app-2026-11-01.log", "app-2026-11-01.2.log", "app-2026-12-01.log", "app.log", "app.log.1", "other.txt", "app-xx.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := openRotatingFile(filepath.Join(dir, "app.log"), 1<<20, 3, 30)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 10, 15, 59, 0, 0, time.UTC)
	f.now = func() time.Time { return now }
	if _, err := f.Write([]byte("a\n")); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(f.currentPath()) != "app-2026-12-10.log" {
		t.Fatalf("当前文件 = %s", f.currentPath())
	}

	now = now.Add(2 * time.Minute)
	if _, err := f.Write([]byte("b\n")); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(f.currentPath()) != "app-2026-12-11.log" {
		t.Fatalf("过 0 点应换文件,当前 = %s", f.currentPath())
	}

	for name, want := range map[string]bool{
		"app-2026-11-01.log": false, "app-2026-11-01.2.log": false, "app-2026-12-01.log": true,
		"app.log": true, "app.log.1": true, "other.txt": true, "app-xx.log": true,
	} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (err == nil) != want {
			t.Errorf("%s 存在 = %v,应为 %v", name, err == nil, want)
		}
	}
	_ = f.f.Close()

	if err := os.WriteFile(filepath.Join(dir, "app-2026-12-11.1.log"), []byte("c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := openRotatingFile(filepath.Join(dir, "app.log"), 1<<20, 3, 30)
	if err != nil {
		t.Fatal(err)
	}
	g.now = func() time.Time { return now }
	if err := g.switchDay("2026-12-11"); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(g.currentPath()) != "app-2026-12-11.1.log" {
		t.Fatalf("重启后应接着写当天最后一个文件,当前 = %s", g.currentPath())
	}
	_ = g.f.Close()
}

func TestClearView(t *testing.T) {
	std = newRecorder()
	Add(Info, ModuleSystem, "", "", "一")
	Add(Info, ModuleSystem, "", "", "二")
	seq := ClearView()
	if seq == 0 || len(List()) != 0 || ClearedSeq() != seq {
		t.Fatalf("清空后应为空: seq=%d list=%d", seq, len(List()))
	}
	Add(Info, ModuleSystem, "", "", "三")
	list := List()
	if len(list) != 1 || list[0].Message != "三" {
		t.Fatalf("清空后的新日志应显示: %+v", list)
	}
	if ClearView() <= seq {
		t.Fatal("再次清空,清空点应往后走")
	}
}

func TestRecordRequest(t *testing.T) {
	std = newRecorder()
	ctx, stats := WithStats(context.Background())
	RecordRequest(ctx, Request{Exchange: "binance", Method: "GET", Path: "/a", Status: 200})
	if len(std.entries) != 0 {
		t.Fatal("success should be silent by default")
	}
	SetRestDetail(true)
	defer SetRestDetail(false)
	RecordRequest(ctx, Request{Exchange: "binance", Method: "GET", Path: "/a?x=1", Status: 200})
	RecordRequest(ctx, Request{Exchange: "okx", Account: "acc", Method: "GET", Path: "/b?sign=1", Status: 400, Err: errors.New("bad")})
	if total, failed := stats.Counts(); total != 3 || failed != 1 {
		t.Fatal(total, failed)
	}
	if len(std.entries) != 2 || strings.Contains(std.entries[0].Message+std.entries[1].Message, "?") {
		t.Fatalf("%+v", std.entries)
	}
}
