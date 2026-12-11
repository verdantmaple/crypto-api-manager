package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crypto-manager/internal/models"
)

func TestBuildAlgoOrderParams(t *testing.T) {
	type want map[string]string
	cases := []struct {
		req  models.ConditionalOrderRequest
		want want
		none []string
	}{
		{models.ConditionalOrderRequest{Symbol: "fightusdt", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL, TriggerPrice: "0.024", PriceProtect: true},
			want{"algoType": "CONDITIONAL", "symbol": "FIGHTUSDT", "side": "SELL", "type": "STOP_MARKET", "triggerPrice": "0.024", "closePosition": "true", "workingType": "MARK_PRICE", "priceProtect": "true"},
			[]string{"quantity", "price"}},
		{models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideShort, Kind: models.ConditionalKindPositionTP, TriggerPrice: "1", TriggerBy: "last"},
			want{"side": "BUY", "type": "TAKE_PROFIT_MARKET", "workingType": "CONTRACT_PRICE", "closePosition": "true"},
			[]string{"quantity", "priceProtect"}},
		{models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindTPLimit, TriggerPrice: "2", OrderPrice: "1.99", Quantity: "5", PriceProtect: true},
			want{"type": "TAKE_PROFIT", "price": "1.99", "quantity": "5", "timeInForce": "GTC"},
			[]string{"closePosition", "priceProtect"}},
		{models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindSLMarket, TriggerPrice: "1", Quantity: "5"},
			want{"type": "STOP_MARKET", "quantity": "5"},
			[]string{"closePosition", "price"}},
		{models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindTrailing, CallbackRate: "1.5", Quantity: "5", ActivatePrice: "3"},
			want{"type": "TRAILING_STOP_MARKET", "callbackRate": "1.5", "activatePrice": "3", "quantity": "5"},
			[]string{"triggerPrice", "closePosition"}},
	}
	for i, c := range cases {
		p, err := buildAlgoOrderParams(c.req)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		for k, v := range c.want {
			if p.Get(k) != v {
				t.Fatalf("case %d: %s=%q want %q (%v)", i, k, p.Get(k), v, p)
			}
		}
		for _, k := range c.none {
			if p.Has(k) {
				t.Fatalf("case %d: unexpected %s (%v)", i, k, p)
			}
		}
	}

	for _, bad := range []models.ConditionalOrderRequest{
		{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL},
		{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindTPLimit, TriggerPrice: "1", Quantity: "1"},
		{Symbol: "X", PositionSide: "both", Kind: models.ConditionalKindPositionSL, TriggerPrice: "1"},
		{Symbol: "X", PositionSide: models.PositionSideLong, Kind: "x", TriggerPrice: "1"},
	} {
		if _, err := buildAlgoOrderParams(bad); err == nil {
			t.Fatalf("should fail: %+v", bad)
		}
	}
}

func TestApplyAlgoPositionMode(t *testing.T) {
	short := models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideShort, Kind: models.ConditionalKindSLMarket, TriggerPrice: "1", Quantity: "1"}
	p, _ := buildAlgoOrderParams(short)
	applyAlgoPositionMode(p, short, true)
	if p.Get("positionSide") != "SHORT" || p.Has("reduceOnly") {
		t.Fatalf("hedge: %v", p)
	}
	p, _ = buildAlgoOrderParams(short)
	applyAlgoPositionMode(p, short, false)
	if p.Get("positionSide") != "BOTH" || p.Get("reduceOnly") != "true" {
		t.Fatalf("one-way: %v", p)
	}
	closeAll := models.ConditionalOrderRequest{Symbol: "X", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL, TriggerPrice: "1"}
	p, _ = buildAlgoOrderParams(closeAll)
	applyAlgoPositionMode(p, closeAll, false)
	if p.Get("positionSide") != "BOTH" || p.Has("reduceOnly") {
		t.Fatalf("one-way close all: %v", p)
	}
}

func TestPlaceConditionalOrder(t *testing.T) {
	var got http.Header
	var form map[string]string
	reject := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fapi/v1/positionSide/dual":
			_, _ = w.Write([]byte(`{"dualSidePosition":true}`))
		case "/fapi/v1/algoOrder":
			got = r.Header
			_ = r.ParseForm()
			form = map[string]string{}
			for k := range r.Form {
				form[k] = r.Form.Get(k)
			}
			if r.Method != http.MethodPost {
				w.WriteHeader(405)
				return
			}
			if reject {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"code":-4130,"msg":"An open stop or take profit order with GTE and closePosition in the direction is existing."}`))
				return
			}
			_, _ = w.Write([]byte(`{"algoId":2146760,"clientAlgoId":"x","algoType":"CONDITIONAL"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c, err := NewClient(models.ExchangeConfig{APIKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	c.futuresURL = srv.URL

	req := models.ConditionalOrderRequest{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL, TriggerPrice: "0.024"}
	id, err := c.PlaceConditionalOrder(context.Background(), req)
	if err != nil || id != "2146760" {
		t.Fatalf("id=%s err=%v", id, err)
	}
	if form["positionSide"] != "LONG" || form["type"] != "STOP_MARKET" || !strings.HasPrefix(form["clientAlgoId"], "cm-") || form["signature"] == "" || got.Get("X-MBX-APIKEY") != "k" {
		t.Fatalf("form=%v", form)
	}

	reject = true
	_, err = c.PlaceConditionalOrder(context.Background(), req)
	if err == nil || !IsCloseAllOrderExistsErr(err) {
		t.Fatalf("want -4130 err, got %v", err)
	}
}
