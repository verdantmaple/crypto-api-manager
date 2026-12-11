package binance

import (
	"testing"

	"github.com/crypto-manager/internal/models"
)

func newPushWS(t *testing.T) (*WSClient, *[]models.OrderPush, *int) {
	t.Helper()
	ws, err := NewWSClient(models.ExchangeConfig{APIKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	pushes := &[]models.OrderPush{}
	legacy := new(int)
	ws.OnOrderPush(func(p models.OrderPush) { *pushes = append(*pushes, p) })
	ws.OnOrderUpdate(func(models.OrderInfoData) { *legacy++ })
	return ws, pushes, legacy
}

func TestOrderTradeUpdatePush(t *testing.T) {
	ws, pushes, legacy := newPushWS(t)

	ws.handleMessage([]byte(`{"stream":"lk","data":{"e":"ORDER_TRADE_UPDATE","E":1700000000100,"T":1700000000099,"o":{
		"s":"BTCUSDT","c":"cid","S":"BUY","o":"LIMIT","f":"GTC","q":"0.01","p":"60000","ap":"0","sp":"0","x":"NEW","X":"NEW",
		"i":123,"l":"0","z":"0","L":"0","n":"0","N":"USDT","T":1700000000099,"t":0,"b":"0","a":"0","m":false,"R":false,
		"wt":"CONTRACT_PRICE","ot":"LIMIT","ps":"BOTH","cp":false,"rp":"0","pP":false,"si":0,"ss":0,"V":"NONE","pm":"NONE","gtd":0}}}`))

	ws.handleMessage([]byte(`{"e":"ORDER_TRADE_UPDATE","E":1700000000200,"T":1700000000199,"o":{
		"s":"BTCUSDT","S":"BUY","o":"LIMIT","q":"0.01","p":"60000","ap":"60000","sp":"0","x":"TRADE","X":"FILLED",
		"i":123,"l":"0.01","z":"0.01","L":"60000","T":1700000000199,"t":9,"m":true,"R":false,"ps":"BOTH"}}`))

	ws.handleMessage([]byte(`{"e":"ORDER_TRADE_UPDATE","E":3,"T":3,"o":{"s":"ETHUSDT","S":"SELL","o":"LIMIT","X":"SOMETHING_NEW","i":7,"x":"NEW","t":0,"T":3}}`))

	if *legacy != 0 || len(*pushes) != 3 {
		t.Fatalf("legacy=%d pushes=%d", *legacy, len(*pushes))
	}
	p := (*pushes)[0]
	o := p.Order
	if !p.Open || !p.Complete || o.OrderID != "123" || o.Symbol != "BTCUSDT" || o.Side != models.OrderSideBuy ||
		o.Price != "60000" || o.Quantity != "0.01" || o.Market != "futures" || o.Category != models.OrderCategoryNormal ||
		o.IsAlgo || o.UpdatedTime != 1700000000100 || o.Status != models.OrderStatusNew {
		t.Fatalf("new limit: %+v %+v", p, o)
	}
	if p := (*pushes)[1]; p.Open || !p.Complete || p.Order.FilledQty != "0.01" {
		t.Fatalf("filled: %+v", p)
	}
	if p := (*pushes)[2]; p.Complete {
		t.Fatalf("unknown status must be incomplete: %+v", p)
	}
}

func TestAlgoUpdatePush(t *testing.T) {
	ws, pushes, legacy := newPushWS(t)
	ws.handleMessage([]byte(`{"stream":"lk","data":{"e":"ALGO_UPDATE","E":1750515742297,"T":1750515742303,"o":{
		"caid":"c1","aid":2148719,"at":"CONDITIONAL","o":"STOP_MARKET","s":"BNBUSDT","S":"SELL","ps":"BOTH","f":"GTC",
		"q":"0","X":"NEW","ai":"","ap":"0.00000","aq":"0.00000","act":"0","tp":"750","p":"0","V":"EXPIRE_MAKER",
		"wt":"CONTRACT_PRICE","pm":"NONE","cp":true,"pP":false,"R":true,"tt":0,"gtd":0}}}`))
	ws.handleMessage([]byte(`{"e":"ALGO_UPDATE","E":2,"T":2,"o":{"aid":2148719,"o":"STOP_MARKET","s":"BNBUSDT","S":"SELL","X":"CANCELED","tp":"750","cp":true,"R":true}}`))
	ws.handleMessage([]byte(`{"e":"ALGO_UPDATE","E":3,"T":3,"o":{"aid":5,"o":"TRAILING_STOP_MARKET","s":"BNBUSDT","S":"SELL","X":"NEW","q":"1","R":true}}`))
	ws.handleMessage([]byte(`{"e":"ALGO_UPDATE","E":4,"T":4,"o":{"aid":6,"o":"TAKE_PROFIT_MARKET","s":"BNBUSDT","S":"SELL","X":"TRIGGERING","tp":"900","R":true}}`))

	if *legacy != 0 || len(*pushes) != 4 {
		t.Fatalf("legacy=%d pushes=%d", *legacy, len(*pushes))
	}
	p := (*pushes)[0]
	o := p.Order
	if !p.Open || !p.Complete || !o.IsAlgo || o.OrderID != "2148719" || o.Market != "futures" ||
		o.Category != models.OrderCategoryStopLoss || o.SlTriggerPrice != "750" || o.TriggerBy != "last" ||
		!o.ClosePosition || o.Price != "" || o.CreatedTime != 1750515742297 {
		t.Fatalf("new stop: %+v %+v", p, o)
	}
	if p := (*pushes)[1]; p.Open || !p.Complete {
		t.Fatalf("canceled: %+v", p)
	}
	if p := (*pushes)[2]; !p.Open || p.Complete || p.Order.Category != models.OrderCategoryTrailingStop {
		t.Fatalf("trailing must be incomplete: %+v", p)
	}
	if p := (*pushes)[3]; p.Complete {
		t.Fatalf("triggering must be incomplete: %+v", p)
	}
}
