package binance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeMarketServer struct {
	mu    sync.Mutex
	reqs  []map[string]any
	paths []string
	conns chan *websocket.Conn
	srv   *httptest.Server
}

func newFakeMarketServer(t *testing.T) *fakeMarketServer {
	t.Helper()
	f := &fakeMarketServer{conns: make(chan *websocket.Conn, 4)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path)
		f.mu.Unlock()
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		f.conns <- conn
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req map[string]any
			_ = json.Unmarshal(data, &req)
			f.mu.Lock()
			f.reqs = append(f.reqs, req)
			f.mu.Unlock()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"result":null,"id":1}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMarketServer) url() string {
	return "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/market/stream"
}

func (f *fakeMarketServer) waitReqs(t *testing.T, n int) []map[string]any {
	t.Helper()
	for i := 0; i < 200; i++ {
		f.mu.Lock()
		if len(f.reqs) >= n {
			out := append([]map[string]any{}, f.reqs...)
			f.mu.Unlock()
			return out
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("want %d requests", n)
	return nil
}

func push(t *testing.T, conn *websocket.Conn, symbol, price string) {
	t.Helper()
	msg := `{"stream":"` + strings.ToLower(symbol) + `@markPrice@1s","data":{"e":"markPriceUpdate","E":1,"s":"` + symbol +
		`","p":"` + price + `","ap":"1","i":"1","P":"9","r":"0.0001","T":2}}`
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

func paramsOf(req map[string]any) string {
	list, _ := req["params"].([]any)
	parts := make([]string, 0, len(list))
	for _, p := range list {
		parts = append(parts, p.(string))
	}
	return req["method"].(string) + " " + strings.Join(parts, ",")
}

func TestMarkPriceStream(t *testing.T) {
	f := newFakeMarketServer(t)
	type got struct{ symbol, price string }
	prices := make(chan got, 10)
	s := NewMarkPriceStream(f.url(), nil, func(sym, p string) { prices <- got{sym, p} })
	defer s.Close()

	s.SetSymbols([]string{"btcusdt", "ETHUSDT", " "})
	conn := <-f.conns
	reqs := f.waitReqs(t, 1)
	if paramsOf(reqs[0]) != "SUBSCRIBE btcusdt@markPrice@1s,ethusdt@markPrice@1s" {
		t.Fatalf("subscribe = %v", reqs[0])
	}
	if f.paths[0] != "/market/stream" {
		t.Fatalf("path = %s", f.paths[0])
	}

	push(t, conn, "BTCUSDT", "60000.5")
	select {
	case g := <-prices:
		if g.symbol != "BTCUSDT" || g.price != "60000.5" {
			t.Fatalf("got %+v", g)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no price")
	}
	if !s.Fresh("btcusdt", time.Second) || s.Fresh("ETHUSDT", time.Second) {
		t.Fatal("fresh wrong")
	}

	s.SetSymbols([]string{"BTCUSDT", "SOLUSDT"})
	reqs = f.waitReqs(t, 3)
	if paramsOf(reqs[1]) != "UNSUBSCRIBE ethusdt@markPrice@1s" || paramsOf(reqs[2]) != "SUBSCRIBE solusdt@markPrice@1s" {
		t.Fatalf("diff = %v / %v", reqs[1], reqs[2])
	}

	push(t, conn, "ETHUSDT", "3000")
	push(t, conn, "SOLUSDT", "150")
	select {
	case g := <-prices:
		if g.symbol != "SOLUSDT" {
			t.Fatalf("late push for unsubscribed symbol: %+v", g)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no SOL price")
	}

	_ = conn.CloseNow()
	select {
	case <-f.conns:
	case <-time.After(markPriceReconnectDelays[0] + 5*time.Second):
		t.Fatal("no reconnect")
	}
	reqs = f.waitReqs(t, 4)
	if paramsOf(reqs[3]) != "SUBSCRIBE btcusdt@markPrice@1s,solusdt@markPrice@1s" {
		t.Fatalf("resubscribe = %v", reqs[3])
	}

	s.Close()
	s.SetSymbols([]string{"XRPUSDT"})
	time.Sleep(200 * time.Millisecond)
	f.mu.Lock()
	n := len(f.reqs)
	f.mu.Unlock()
	if n != 4 {
		t.Fatalf("requests after close: %d", n)
	}
}
