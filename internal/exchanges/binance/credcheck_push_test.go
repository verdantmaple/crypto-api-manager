package binance

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakePushServer struct {
	server     *httptest.Server
	mu         sync.Mutex
	methods    []string
	apiKeys    []string
	bodies     []string
	streamURL  string
	futuresURL string
}

func newFakePushServer(t *testing.T, listenKeyHandler http.HandlerFunc, wsHandler http.HandlerFunc) *fakePushServer {
	t.Helper()
	f := &fakePushServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/fapi/v1/listenKey", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.methods = append(f.methods, r.Method)
		f.apiKeys = append(f.apiKeys, r.Header.Get("X-MBX-APIKEY"))
		f.bodies = append(f.bodies, string(body))
		f.mu.Unlock()
		if listenKeyHandler != nil {
			listenKeyHandler(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"listenKey":"` + testListenKey + `"}`))
	})
	mux.HandleFunc("/private/stream", wsHandler)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	f.futuresURL = f.server.URL
	f.streamURL = "ws" + strings.TrimPrefix(f.server.URL, "http") + "/private/stream"
	return f
}

func (f *fakePushServer) probe(t *testing.T, apiKey string, signer QuerySigner) (UserDataStreamProbe, *ProbeError) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Second}
	return ProbeUserDataStream(ctx, client, &http.Client{}, f.futuresURL, f.streamURL, apiKey, signer)
}

func (f *fakePushServer) noDelete(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.methods {
		if m != http.MethodPost {
			t.Fatalf("listenKey 接口收到 %s，探测只允许 POST", m)
		}
	}
}

func ackHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn := acceptAndAck(t, w, r, testListenKey)
		if conn == nil {
			return
		}
		conn.CloseRead(context.Background())
		<-r.Context().Done()
	}
}

func TestProbeUserDataStreamHMAC(t *testing.T) {
	f := newFakePushServer(t, nil, ackHandler(t))
	secret := "test-secret"
	probe, perr := f.probe(t, "hmac-key", HMACQuerySigner(secret))
	if perr != nil || probe.Stage != "" {
		t.Fatalf("stage=%q perr=%v", probe.Stage, perr)
	}
	if probe.ListenKey != testListenKey {
		t.Fatalf("listenKey = %q", probe.ListenKey)
	}
	f.noDelete(t)

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 1 || f.apiKeys[0] != "hmac-key" {
		t.Fatalf("requests: keys=%v", f.apiKeys)
	}

	form, err := url.ParseQuery(f.bodies[0])
	if err != nil || form.Get("timestamp") == "" || form.Get("signature") == "" {
		t.Fatalf("body = %q", f.bodies[0])
	}
	query := f.bodies[0][:strings.Index(f.bodies[0], "&signature=")]
	if form.Get("signature") != HMACQuerySigner(secret)(query) {
		t.Fatal("HMAC 签名不对")
	}
}

func TestProbeUserDataStreamEd25519Unsigned(t *testing.T) {
	f := newFakePushServer(t, nil, ackHandler(t))
	probe, perr := f.probe(t, "ed-key", nil)
	if perr != nil || probe.Stage != "" || probe.ListenKey != testListenKey {
		t.Fatalf("stage=%q perr=%v key=%q", probe.Stage, perr, probe.ListenKey)
	}
	f.noDelete(t)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bodies[0] != "" || f.apiKeys[0] != "ed-key" {
		t.Fatalf("body=%q key=%q", f.bodies[0], f.apiKeys[0])
	}
}

func TestProbeUserDataStreamListenKeyRejected(t *testing.T) {
	wsCalled := false
	f := newFakePushServer(t,
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":-2015,"msg":"Invalid API-key, IP, or permissions for action, request ip: 198.51.100.4"}`))
		},
		func(w http.ResponseWriter, _ *http.Request) { wsCalled = true; w.WriteHeader(http.StatusBadRequest) },
	)
	probe, perr := f.probe(t, "bad-key", HMACQuerySigner("s"))
	if perr == nil || probe.Stage != PushStageListenKey || perr.Code != -2015 || perr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("stage=%q perr=%+v", probe.Stage, perr)
	}
	if probe.ListenKey != "" || wsCalled {
		t.Fatalf("listenKey=%q wsCalled=%v", probe.ListenKey, wsCalled)
	}
}

func TestProbeUserDataStreamSubscribeRejected(t *testing.T) {
	f := newFakePushServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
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
	probe, perr := f.probe(t, "k", HMACQuerySigner("s"))
	if perr == nil || probe.Stage != PushStageSubscribe {
		t.Fatalf("stage=%q perr=%v", probe.Stage, perr)
	}
	if strings.Contains(perr.Error(), testListenKey) || !strings.Contains(perr.Error(), "币安拒绝订阅") {
		t.Fatalf("err = %v", perr)
	}
	if probe.ListenKey != testListenKey {
		t.Fatalf("listenKey = %q", probe.ListenKey)
	}
	f.noDelete(t)
}

func TestProbeUserDataStreamConnectRefused(t *testing.T) {
	f := newFakePushServer(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	probe, perr := f.probe(t, "k", nil)
	if perr == nil || probe.Stage != PushStageConnect || perr.HTTPStatus != http.StatusForbidden {
		t.Fatalf("stage=%q perr=%+v", probe.Stage, perr)
	}
}
