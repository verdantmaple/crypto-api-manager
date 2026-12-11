package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/models"
)

func TestWSCloseDoesNotDeleteListenKey(t *testing.T) {
	var deletes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc(listenKeyEndpoint, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes.Add(1)
		}
		_, _ = w.Write([]byte(`{"listenKey":"` + testListenKey + `"}`))
	})
	mux.HandleFunc("/private/stream", func(w http.ResponseWriter, r *http.Request) {
		conn := acceptAndAck(t, w, r, testListenKey)
		if conn == nil {
			return
		}
		conn.CloseRead(context.Background())
		<-r.Context().Done()
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	_, pemText := genEd25519PEM(t)
	for _, secret := range []string{"hmac-secret", pemText} {
		ws, err := NewWSClient(models.ExchangeConfig{APIKey: "k", SecretKey: secret})
		if err != nil {
			t.Fatal(err)
		}
		ws.Client.futuresURL = server.URL
		ws.wsURL = "ws" + strings.TrimPrefix(server.URL, "http") + "/private/stream"

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := ws.Connect(ctx); err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
		_ = ws.Close()
	}

	time.Sleep(500 * time.Millisecond)
	if n := deletes.Load(); n != 0 {
		t.Fatalf("关闭时发了 %d 次 DELETE listenKey,应为 0", n)
	}
}
