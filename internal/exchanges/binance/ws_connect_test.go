package binance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/models"
)

const testListenKey = "FAKELISTENKEYFORTEST0000000000001"

func newTestWS(t *testing.T, wsHandler http.HandlerFunc) *WSClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(listenKeyEndpoint, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"listenKey":"` + testListenKey + `"}`))
	})
	mux.HandleFunc("/private/stream", wsHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	ws, err := NewWSClient(models.ExchangeConfig{APIKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	ws.Client.futuresURL = server.URL
	ws.wsURL = "ws" + strings.TrimPrefix(server.URL, "http") + "/private/stream"
	return ws
}

func acceptAndAck(t *testing.T, w http.ResponseWriter, r *http.Request, wantKey string) *websocket.Conn {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Errorf("accept: %v", err)
		return nil
	}
	_, data, err := conn.Read(r.Context())
	if err != nil {
		t.Errorf("read subscribe: %v", err)
		return nil
	}
	var req struct {
		Method string   `json:"method"`
		Params []string `json:"params"`
		ID     int64    `json:"id"`
	}
	if err := json.Unmarshal(data, &req); err != nil || req.Method != "SUBSCRIBE" || len(req.Params) != 1 || req.Params[0] != wantKey || req.ID != wsSubscribeID {
		t.Errorf("bad subscribe request: %s", data)
		return nil
	}
	if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"result":null,"id":1}`)); err != nil {
		t.Errorf("write ack: %v", err)
		return nil
	}
	return conn
}

func wrapPush(event string) string {
	return `{"stream":"` + testListenKey + `","data":` + event + `}`
}

func TestWSConnectErrorHidesListenKey(t *testing.T) {
	ws := newTestWS(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	err := ws.Connect(context.Background())
	if err == nil {
		t.Fatal("want error")
	}

	if strings.Contains(err.Error(), testListenKey) || !strings.Contains(err.Error(), "WebSocket 连接失败") {
		t.Fatalf("error = %v", err)
	}
	if ws.IsConnected() || ws.ConnectCount() != 0 {
		t.Fatal("failed connect must not count")
	}
}

func TestWSConnectTimeout(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ws := newTestWS(t, func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ws.Connect(ctx) }()

	<-entered
	checked := make(chan bool, 1)
	go func() { checked <- ws.IsConnected() }()
	select {
	case online := <-checked:
		if online {
			t.Fatal("should be offline while connecting")
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("IsConnected blocked by Connect")
	}

	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), testListenKey) {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Connect ignored ctx timeout")
	}
}

func TestWSStaysAliveAfterCtxCancel(t *testing.T) {
	conns := make(chan *websocket.Conn, 2)
	ws := newTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		conn := acceptAndAck(t, w, r, testListenKey)
		if conn == nil {
			return
		}
		conns <- conn
		conn.CloseRead(context.Background())
		<-r.Context().Done()
	})
	pushed := make(chan models.AccountPush, 1)
	ws.OnAccountPush(func(p models.AccountPush) { pushed <- p })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := ws.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(200 * time.Millisecond)
	msg := wrapPush(`{"e":"ACCOUNT_UPDATE","E":1,"T":1,"a":{"m":"ORDER","B":[{"a":"USDT","wb":"9","cw":"9","bc":"0"}],"P":[]}}`)
	first := <-conns
	if err := first.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pushed:
	case <-time.After(3 * time.Second):
		t.Fatal("no push after ctx cancel")
	}
	if !ws.IsConnected() || ws.ConnectCount() != 1 {
		t.Fatalf("connected=%v count=%d", ws.IsConnected(), ws.ConnectCount())
	}

	_ = first.CloseNow()
	select {
	case <-conns:
	case <-time.After(wsReconnectDelay + 5*time.Second):
		t.Fatal("no auto reconnect")
	}
	for i := 0; i < 100 && !ws.IsConnected(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !ws.IsConnected() || ws.ConnectCount() != 2 {
		t.Fatalf("after reconnect connected=%v count=%d", ws.IsConnected(), ws.ConnectCount())
	}
	_ = ws.Close()
}

func TestWSSubscribeFlow(t *testing.T) {
	var gotPath, gotQuery string
	conns := make(chan *websocket.Conn, 1)
	ws := newTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(wrapPush(`{"e":"ACCOUNT_UPDATE","E":1,"T":1,"a":{"m":"ORDER","B":[],"P":[{"s":"BTCUSDT","pa":"0.1","ep":"1","up":"0","mt":"cross","ps":"BOTH"}]}}`)))
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"result":null,"id":1}`))
		conns <- conn
		conn.CloseRead(context.Background())
		<-r.Context().Done()
	})
	pushes := make(chan models.AccountPush, 2)
	orders := make(chan models.OrderInfoData, 2)
	ws.OnAccountPush(func(p models.AccountPush) { pushes <- p })
	ws.OnOrderUpdate(func(o models.OrderInfoData) { orders <- o })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ws.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if gotPath != "/private/stream" || strings.Contains(gotQuery, testListenKey) {
		t.Fatalf("path=%q query=%q", gotPath, gotQuery)
	}

	select {
	case p := <-pushes:
		if len(p.Positions) != 1 || p.Positions[0].Symbol != "BTCUSDT" || p.Positions[0].Amount != "0.1" {
			t.Fatalf("early push = %+v", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("early push lost")
	}
	conn := <-conns
	for _, ev := range []string{
		`{"e":"ORDER_TRADE_UPDATE","E":2,"T":2,"o":{"s":"ETHUSDT","S":"BUY","o":"LIMIT","X":"NEW","i":7,"x":"NEW","t":0,"T":2}}`,
		`{"e":"ALGO_UPDATE","E":3,"T":3,"o":{"aid":9,"s":"SOLUSDT","S":"SELL","X":"NEW"}}`,
	} {
		if err := conn.Write(context.Background(), websocket.MessageText, []byte(wrapPush(ev))); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"ETHUSDT", "SOLUSDT"} {
		select {
		case o := <-orders:
			if o.Symbol != want {
				t.Fatalf("order symbol = %q, want %q", o.Symbol, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("no order push for %s", want)
		}
	}
}

func TestWSSubscribeRejected(t *testing.T) {
	ws := newTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"error":{"code":2,"msg":"Invalid request: `+testListenKey+`"},"id":1}`))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
	err := ws.Connect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "币安拒绝订阅") || strings.Contains(err.Error(), testListenKey) {
		t.Fatalf("err = %v", err)
	}
	if ws.IsConnected() || ws.ConnectCount() != 0 {
		t.Fatal("rejected subscribe must not count as connected")
	}
}

func TestWSSubscribeNoReply(t *testing.T) {
	ws := newTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}

		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	err := ws.Connect(ctx)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second || ws.IsConnected() {
		t.Fatalf("took %v, connected=%v", time.Since(start), ws.IsConnected())
	}
}
