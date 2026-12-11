package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

type fakeCondOps struct {
	placeErrs []error
	open      []string
	cancelErr error
	queryErr  error
	calls     []string
	placed    []models.ConditionalOrderRequest
}

func (f *fakeCondOps) PlaceConditionalOrder(_ context.Context, req models.ConditionalOrderRequest) (string, error) {
	n := len(f.placed)
	f.placed = append(f.placed, req)
	f.calls = append(f.calls, "place "+req.TriggerPrice)
	if n < len(f.placeErrs) && f.placeErrs[n] != nil {
		return "", f.placeErrs[n]
	}
	return "new" + string(rune('1'+n)), nil
}
func (f *fakeCondOps) GetOpenConditionalOrders(context.Context, string) ([]models.OrderInfoData, error) {
	f.calls = append(f.calls, "query")
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	out := []models.OrderInfoData{}
	for _, id := range f.open {
		out = append(out, models.OrderInfoData{OrderID: id})
	}
	return out, nil
}
func (f *fakeCondOps) CancelConditionalOrder(_ context.Context, _ string, id string) error {
	f.calls = append(f.calls, "cancel "+id)
	return f.cancelErr
}

var existsErr = errors.New("下条件单失败: Binance API 错误 [-4130]: An open stop or take profit order with GTE and closePosition in the direction is existing.")

func replaceReq() models.ConditionalOrderRequest {
	return models.ConditionalOrderRequest{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL,
		TriggerPrice: "0.0240", ReplaceOrderID: "old1", ReplaceTriggerPrice: "0.0245", ReplaceTriggerBy: "mark"}
}

func TestReplaceCloseAllOrder(t *testing.T) {
	ctx := context.Background()
	type tc struct {
		name       string
		ops        *fakeCondOps
		wantStatus string
		wantCalls  string
		wantMsg    string
	}
	cases := []tc{
		{"币安自动替换", &fakeCondOps{}, "success", "place 0.0240|query", "自动替换"},
		{"两张并存,撤原单", &fakeCondOps{open: []string{"old1", "new1"}}, "success", "place 0.0240|query|cancel old1", "再撤原单"},
		{"并存但撤原单失败", &fakeCondOps{open: []string{"old1"}, cancelErr: errors.New("x")}, "warning", "place 0.0240|query|cancel old1", "同方向有两张"},
		{"复查失败", &fakeCondOps{queryErr: errors.New("timeout")}, "warning", "place 0.0240|query", "查不到原单"},
		{"其它错误原单不动", &fakeCondOps{placeErrs: []error{errors.New("[-2021] Order would immediately trigger.")}}, "failed", "place 0.0240", "原止损未改动"},
		{"只允许一张:先撤后下", &fakeCondOps{placeErrs: []error{existsErr}}, "success", "place 0.0240|cancel old1|place 0.0240", "先撤原单"},
		{"先撤后下仍失败:恢复原单", &fakeCondOps{placeErrs: []error{existsErr, errors.New("[-2021] x")}}, "warning", "place 0.0240|cancel old1|place 0.0240|place 0.0245", "已按原触发价 0.0245 恢复"},
		{"恢复也失败", &fakeCondOps{placeErrs: []error{existsErr, errors.New("a"), errors.New("b")}}, "failed", "place 0.0240|cancel old1|place 0.0240|place 0.0245", "请立即处理"},
		{"只允许一张但撤原单失败", &fakeCondOps{placeErrs: []error{existsErr}, cancelErr: errors.New("x")}, "failed", "place 0.0240|cancel old1", "未修改"},
	}
	for _, c := range cases {
		_, status, msg := replaceCloseAllOrder(ctx, c.ops, replaceReq())
		if status != c.wantStatus || strings.Join(c.ops.calls, "|") != c.wantCalls || !strings.Contains(msg, c.wantMsg) {
			t.Fatalf("%s: status=%s calls=%v msg=%s", c.name, status, c.ops.calls, msg)
		}
	}

	ops := &fakeCondOps{placeErrs: []error{existsErr, errors.New("x")}}
	req := replaceReq()
	req.TriggerBy = "last"
	replaceCloseAllOrder(ctx, ops, req)
	if r := ops.placed[2]; r.TriggerBy != "mark" || r.ReplaceOrderID != "" {
		t.Fatalf("restore req: %+v", r)
	}
}

func newRuleService() *ExchangeService {
	return &ExchangeService{
		futuresRules: map[models.Exchange]map[string]futuresTradingRule{models.ExchangeBinance: {
			"FIGHTUSDT": {QtyMin: 1, QtyStep: 1, QtyDecimals: 0, MarketQtyMin: 1, MarketQtyStep: 1, MarketQtyDecimals: 0, PriceTick: 0.000001, PriceDecimals: 6},
		}},
		rulesUpdated: map[models.Exchange]time.Time{models.ExchangeBinance: time.Now()},
		rulesTTL:     time.Hour,
	}
}

func TestNormalizeConditionalOrder(t *testing.T) {
	s := newRuleService()
	base := models.ConditionalOrderRequest{Symbol: "fightusdt", PositionSide: models.PositionSideLong}

	r := base
	r.Kind, r.TriggerPrice, r.Quantity, r.TriggerBy = models.ConditionalKindPositionSL, "0.02512345", "100", ""
	out, err := s.normalizeConditionalOrder(models.ExchangeBinance, r)
	if err != nil || out.TriggerPrice != "0.025123" || out.Quantity != "" || out.TriggerBy != "mark" || out.Symbol != "FIGHTUSDT" {
		t.Fatalf("position sl: %+v %v", out, err)
	}

	r = base
	r.Kind, r.TriggerPrice, r.OrderPrice, r.Quantity, r.TriggerBy = models.ConditionalKindTPLimit, "0.03", "0.0299999", "123.9", "last"
	out, err = s.normalizeConditionalOrder(models.ExchangeBinance, r)
	if err != nil || out.Quantity != "123" || out.OrderPrice != "0.03" || out.TriggerBy != "last" {
		t.Fatalf("tp limit: %+v %v", out, err)
	}

	r = base
	r.Kind, r.CallbackRate, r.Quantity = models.ConditionalKindTrailing, "1.5", "50"
	if out, err = s.normalizeConditionalOrder(models.ExchangeBinance, r); err != nil || out.CallbackRate != "1.5" || out.ActivatePrice != "" || out.TriggerPrice != "" {
		t.Fatalf("trailing: %+v %v", out, err)
	}

	bad := []models.ConditionalOrderRequest{
		{Symbol: "FIGHTUSDT", PositionSide: "both", Kind: models.ConditionalKindPositionSL, TriggerPrice: "1"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: "nope", TriggerPrice: "1"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindPositionSL, TriggerPrice: "-1"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindSLMarket, TriggerPrice: "1", Quantity: "0.4"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindSLLimit, TriggerPrice: "1", Quantity: "5"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindTrailing, CallbackRate: "20", Quantity: "5"},
		{Symbol: "FIGHTUSDT", PositionSide: models.PositionSideLong, Kind: models.ConditionalKindTrailing, CallbackRate: "1", Quantity: "5", ActivatePrice: "abc"},
	}
	for i, b := range bad {
		if _, err := s.normalizeConditionalOrder(models.ExchangeBinance, b); err == nil {
			t.Fatalf("bad[%d] should fail: %+v", i, b)
		}
	}
}
