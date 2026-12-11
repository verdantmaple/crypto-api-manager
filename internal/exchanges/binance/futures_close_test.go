package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func fakeFuturesServer(t *testing.T, dual string, rejectWithPositionSide bool) (*httptest.Server, func() []map[string]string) {
	var mu sync.Mutex
	var orders []map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fapi/v1/positionSide/dual":
			if dual == "error" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":-1000,"msg":"mock error"}`))
				return
			}
			_, _ = w.Write([]byte(`{"dualSidePosition":` + dual + `}`))
		case "/fapi/v1/order":

			_ = r.ParseForm()
			got := map[string]string{}
			for k := range r.Form {
				got[k] = r.Form.Get(k)
			}
			mu.Lock()
			orders = append(orders, got)
			mu.Unlock()
			if rejectWithPositionSide && got["positionSide"] != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":-2022,"msg":"ReduceOnly Order is rejected."}`))
				return
			}
			_, _ = w.Write([]byte(`{"orderId":1,"symbol":"ARKUSDT","side":"SELL","type":"MARKET","status":"NEW"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	return server, func() []map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]string(nil), orders...)
	}
}

func closeLongRequest() models.OrderRequest {
	return models.OrderRequest{
		Symbol:       "ARKUSDT",
		Side:         models.OrderSideSell,
		Type:         models.OrderTypeMarket,
		Quantity:     "838",
		PositionSide: models.PositionSideLong,
		ReduceOnly:   true,
	}
}

func TestFuturesCloseOneWayMode(t *testing.T) {
	server, getOrders := fakeFuturesServer(t, "false", true)
	defer server.Close()

	if _, err := newTestClient(server.URL).FuturesOrder(context.Background(), closeLongRequest()); err != nil {
		t.Fatalf("close should succeed, got %v", err)
	}
	orders := getOrders()
	if len(orders) != 1 {
		t.Fatalf("want 1 order request, got %d", len(orders))
	}
	if orders[0]["positionSide"] != "" {
		t.Errorf("one-way mode should not send positionSide, got %q", orders[0]["positionSide"])
	}
	if orders[0]["reduceOnly"] != "true" {
		t.Errorf("one-way mode should send reduceOnly=true, got %q", orders[0]["reduceOnly"])
	}
}

func TestFuturesCloseHedgeMode(t *testing.T) {
	server, getOrders := fakeFuturesServer(t, "true", false)
	defer server.Close()

	if _, err := newTestClient(server.URL).FuturesOrder(context.Background(), closeLongRequest()); err != nil {
		t.Fatalf("close should succeed, got %v", err)
	}
	orders := getOrders()
	if len(orders) != 1 {
		t.Fatalf("want 1 order request, got %d", len(orders))
	}
	if orders[0]["positionSide"] != "LONG" {
		t.Errorf("hedge mode should send positionSide=LONG, got %q", orders[0]["positionSide"])
	}
	if orders[0]["reduceOnly"] != "" {
		t.Errorf("hedge mode should not send reduceOnly, got %q", orders[0]["reduceOnly"])
	}
}

func TestFuturesCloseModeQueryFailsRetryOn2022(t *testing.T) {
	server, getOrders := fakeFuturesServer(t, "error", true)
	defer server.Close()

	if _, err := newTestClient(server.URL).FuturesOrder(context.Background(), closeLongRequest()); err != nil {
		t.Fatalf("close should succeed after retry, got %v", err)
	}
	orders := getOrders()
	if len(orders) != 2 {
		t.Fatalf("want 2 order requests (first rejected, then retry), got %d", len(orders))
	}
	if orders[1]["positionSide"] != "" || orders[1]["reduceOnly"] != "true" {
		t.Errorf("retry should drop positionSide and keep reduceOnly, got %v", orders[1])
	}
}
