package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type fakeRecvWindowServer struct {
	mu         sync.Mutex
	failTimes  int
	failMsg    string
	calls      int
	recvWindow []string
	timestamps []string
}

func (f *fakeRecvWindowServer) handler(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.recvWindow = append(f.recvWindow, r.Form.Get("recvWindow"))
	f.timestamps = append(f.timestamps, r.Form.Get("timestamp"))
	if f.calls <= f.failTimes {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":-1021,"msg":"` + f.failMsg + `"}`))
		return
	}
	_, _ = w.Write([]byte(`{}`))
}

func newRecvWindowClient(t *testing.T, f *fakeRecvWindowServer) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	return &Client{apiKey: "k", secretKey: "s", spotURL: srv.URL, futuresURL: srv.URL, httpClient: srv.Client()}
}

const msgTooLate = "Timestamp for this request is outside of the recvWindow."
const msgAhead = "Timestamp for this request was 1000ms ahead of the server's time."

func TestQueryRetriesOnceWhenTooLate(t *testing.T) {
	f := &fakeRecvWindowServer{failTimes: 1, failMsg: msgTooLate}
	c := newRecvWindowClient(t, f)
	if _, err := c.doSignedRequest(context.Background(), http.MethodGet, c.spotURL, "/api/v3/account", nil); err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if f.calls != 2 || f.recvWindow[0] != queryRecvWindow || f.recvWindow[1] != queryRecvWindow {
		t.Fatalf("calls=%d recvWindow=%v", f.calls, f.recvWindow)
	}

	f2 := &fakeRecvWindowServer{failTimes: 1, failMsg: msgTooLate}
	c2 := newRecvWindowClient(t, f2)
	if _, err := c2.doSignedRequest(context.Background(), http.MethodPost, c2.spotURL, "/sapi/v1/asset/get-funding-asset", nil); err != nil || f2.calls != 2 {
		t.Fatalf("资金账户查询应重试一次: calls=%d err=%v", f2.calls, err)
	}
}

func TestQueryRetryOnlyOnce(t *testing.T) {
	f := &fakeRecvWindowServer{failTimes: 5, failMsg: msgTooLate}
	c := newRecvWindowClient(t, f)
	_, err := c.doSignedRequest(context.Background(), http.MethodGet, c.futuresURL, "/fapi/v2/balance", nil)
	if err == nil || f.calls != 2 || !isRecvWindowExpired(err) {
		t.Fatalf("应只发两次并返回 -1021: calls=%d err=%v", f.calls, err)
	}
	if err.Error() != "Binance API 错误 [-1021]: "+msgTooLate {
		t.Fatalf("错误文字应与改前相同: %q", err.Error())
	}
}

func TestNoRetryForOrdersOrClockAhead(t *testing.T) {
	f := &fakeRecvWindowServer{failTimes: 5, failMsg: msgTooLate}
	c := newRecvWindowClient(t, f)
	_, _ = c.doSignedRequest(context.Background(), http.MethodPost, c.futuresURL, "/fapi/v1/order", nil)
	if f.calls != 1 || f.recvWindow[0] != defaultRecvWindow {
		t.Fatalf("下单应只发一次且有效期 5000: calls=%d recvWindow=%v", f.calls, f.recvWindow)
	}

	f2 := &fakeRecvWindowServer{failTimes: 5, failMsg: msgAhead}
	c2 := newRecvWindowClient(t, f2)
	_, err := c2.doSignedRequest(context.Background(), http.MethodGet, c2.spotURL, "/api/v3/account", nil)
	if err == nil || f2.calls != 1 {
		t.Fatalf("本机时间快的 -1021 不应重试: calls=%d err=%v", f2.calls, err)
	}
}
