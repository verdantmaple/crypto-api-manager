package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	futuresWSBaseURL = "wss://fstream.binance.com/private/stream"

	futuresWSTestnetURL = "wss://stream.binancefuture.com/private/stream"

	wsSubscribeID = 1

	wsSubscribeTimeout     = 10 * time.Second
	listenKeyEndpoint      = "/fapi/v1/listenKey"
	listenKeyKeepAliveInt  = 30 * time.Minute
	wsReconnectDelay       = 5 * time.Second
	wsMaxReconnectAttempts = 10
	wsPingInterval         = 15 * time.Minute
)

type WSClient struct {
	*Client

	conn      *websocket.Conn
	listenKey string

	connected atomic.Bool

	connectCount atomic.Uint64
	mu           sync.RWMutex

	onAccountPush    func(models.AccountPush)
	onPosition       func([]models.Position)
	onBalance        func([]models.SpotAsset)
	onFuturesBalance func([]models.FuturesAsset)
	onOrder          func(models.OrderInfoData)

	onOrderPush func(models.OrderPush)

	ctx      context.Context
	cancel   context.CancelFunc
	stopChan chan struct{}
	wsURL    string
}

func NewWSClient(cfg models.ExchangeConfig) (*WSClient, error) {
	restClient, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}

	wsBase := futuresWSBaseURL
	if cfg.Testnet {
		wsBase = futuresWSTestnetURL
	}

	return &WSClient{
		Client:   restClient,
		wsURL:    wsBase,
		stopChan: make(chan struct{}),
	}, nil
}

func (ws *WSClient) Connect(ctx context.Context) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if ws.connected.Load() {
		return nil
	}

	listenKey, err := ws.createListenKey(ctx)
	if err != nil {
		return fmt.Errorf("创建 ListenKey 失败: %w", err)
	}
	ws.listenKey = listenKey

	wsURL := ws.wsURL

	dialOpts := &websocket.DialOptions{}
	if hc := ws.Client.wsDialHTTPClient(); hc != nil {
		dialOpts.HTTPClient = hc
	}

	conn, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {

		return fmt.Errorf("WebSocket 连接失败: %s", hideListenKey(err.Error(), listenKey))
	}

	conn.SetReadLimit(1 << 20)

	early, err := subscribeUserData(ctx, conn, listenKey)
	if err != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "subscribe failed")

		return fmt.Errorf("订阅账户推送失败: %s", hideListenKey(err.Error(), listenKey))
	}

	ws.conn = conn
	ws.connectCount.Add(1)
	ws.connected.Store(true)
	ws.ctx, ws.cancel = context.WithCancel(context.Background())

	slog.Info("Binance WS connected", "account", ws.Client.account)

	go ws.readLoop(ws.ctx, conn, early)
	go ws.keepAliveLoop(ws.ctx)

	return nil
}

func (ws *WSClient) SubscribeAccount(ctx context.Context) error {

	return nil
}

func (ws *WSClient) OnAccountPush(callback func(models.AccountPush)) {
	ws.onAccountPush = callback
}

func (ws *WSClient) OnPositionUpdate(callback func([]models.Position)) {
	ws.onPosition = callback
}

func (ws *WSClient) OnBalanceUpdate(callback func([]models.SpotAsset)) {
	ws.onBalance = callback
}

func (ws *WSClient) OnFuturesBalanceUpdate(callback func([]models.FuturesAsset)) {
	ws.onFuturesBalance = callback
}

func (ws *WSClient) OnOrderUpdate(callback func(models.OrderInfoData)) {
	ws.onOrder = callback
}

func (ws *WSClient) OnOrderPush(callback func(models.OrderPush)) {
	ws.onOrderPush = callback
}

func (ws *WSClient) IsConnected() bool {
	return ws.connected.Load()
}

func (ws *WSClient) ConnectCount() uint64 {
	return ws.connectCount.Load()
}

func (ws *WSClient) Reconnect(ctx context.Context) error {
	ws.closeConnection()
	return ws.Connect(ctx)
}

func (ws *WSClient) Close() error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if ws.cancel != nil {
		ws.cancel()
	}

	if ws.conn != nil {
		ws.conn.Close(websocket.StatusNormalClosure, "closing")
		ws.conn = nil
	}
	ws.connected.Store(false)

	slog.Info("Binance WS closed")
	return nil
}

func (ws *WSClient) readLoop(ctx context.Context, conn *websocket.Conn, early [][]byte) {
	defer func() {
		ws.mu.Lock()
		ws.connected.Store(false)
		ws.mu.Unlock()
	}()

	for _, data := range early {
		ws.handleMessage(data)
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("Binance WS read error", "error", err)
			ws.logWS(runtimelog.Warning, "连接断开: %v,准备重连", err)
			go ws.reconnectWithBackoff()
			return
		}

		ws.handleMessage(data)
	}
}

func (ws *WSClient) handleMessage(data []byte) {

	var wrapper struct {
		Stream string          `json:"stream"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Data) > 0 && wrapper.Data[0] == '{' {
		data = wrapper.Data
	}

	var msg struct {
		EventType string `json:"e"`
		EventTime int64  `json:"E"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Warn("Binance WS: failed to parse event type", "error", err)
		return
	}

	switch msg.EventType {
	case "ACCOUNT_UPDATE":
		ws.handleAccountUpdate(data)
	case "ORDER_TRADE_UPDATE":
		ws.handleOrderUpdate(data)
	case "ALGO_UPDATE":

		ws.handleAlgoUpdate(data)
	case "listenKeyExpired":
		slog.Warn("Binance WS: listenKey expired, reconnecting")
		ws.logWS(runtimelog.Warning, "登录凭证已过期,重新连接")
		go ws.reconnectWithBackoff()
	default:
		slog.Debug("Binance WS: unhandled event", "type", msg.EventType)
	}
}

func (ws *WSClient) handleAccountUpdate(data []byte) {
	var event struct {
		EventType string `json:"e"`
		Time      int64  `json:"E"`
		Account   struct {
			Reason   string `json:"m"`
			Balances []struct {
				Asset  string `json:"a"`
				Wallet string `json:"wb"`
			} `json:"B"`
			Positions []struct {
				Symbol        string `json:"s"`
				PositionAmt   string `json:"pa"`
				EntryPrice    string `json:"ep"`
				UnrealizedPnl string `json:"up"`
				MarginType    string `json:"mt"`
				PositionSide  string `json:"ps"`
			} `json:"P"`
		} `json:"a"`
	}

	if err := json.Unmarshal(data, &event); err != nil {
		slog.Warn("Binance WS: failed to parse ACCOUNT_UPDATE", "error", err)
		return
	}
	if ws.onAccountPush == nil {
		return
	}

	push := models.AccountPush{EventTime: event.Time, Reason: event.Account.Reason}
	for _, b := range event.Account.Balances {
		push.Balances = append(push.Balances, models.AccountPushBalance{
			Asset:         b.Asset,
			WalletBalance: b.Wallet,
		})
	}
	for _, p := range event.Account.Positions {
		push.Positions = append(push.Positions, models.AccountPushPosition{
			Symbol:        p.Symbol,
			PositionSide:  strings.ToUpper(p.PositionSide),
			Amount:        p.PositionAmt,
			EntryPrice:    p.EntryPrice,
			UnrealizedPnL: p.UnrealizedPnl,
			MarginType:    strings.ToLower(p.MarginType),
		})
	}
	ws.onAccountPush(push)
}

func (ws *WSClient) handleOrderUpdate(data []byte) {
	var event struct {
		EventType string `json:"e"`
		Time      int64  `json:"E"`
		Order     struct {
			Symbol       string `json:"s"`
			Side         string `json:"S"`
			OrderType    string `json:"o"`
			TimeInForce  string `json:"f"`
			Quantity     string `json:"q"`
			Price        string `json:"p"`
			StopPrice    string `json:"sp"`
			Status       string `json:"X"`
			OrderID      int64  `json:"i"`
			FilledQty    string `json:"z"`
			AvgPrice     string `json:"ap"`
			PositionSide string `json:"ps"`
			ReduceOnly   bool   `json:"R"`
			RealizedPnl  string `json:"rp"`
			Fee          string `json:"n"`
			FeeAsset     string `json:"N"`
			OrderTime    int64  `json:"T"`

			ExecType      string `json:"x"`
			TradeID       int64  `json:"t"`
			ActivatePrice string `json:"AP"`

			LastQty   string `json:"l"`
			LastPrice string `json:"L"`
			IsMaker   bool   `json:"m"`
			UpperM    string `json:"M"`
		} `json:"o"`
	}

	if err := json.Unmarshal(data, &event); err != nil {
		slog.Warn("Binance WS: failed to parse ORDER_TRADE_UPDATE", "error", err)
		return
	}

	if ws.onOrderPush != nil {
		o := event.Order
		resp := binanceOrderDetailResp{
			OrderID:      o.OrderID,
			Symbol:       o.Symbol,
			Side:         o.Side,
			Type:         o.OrderType,
			PositionSide: o.PositionSide,
			Price:        o.Price,
			OrigQty:      o.Quantity,
			ExecutedQty:  o.FilledQty,
			AvgPrice:     o.AvgPrice,
			Status:       o.Status,
			StopPrice:    o.StopPrice,
			ReduceOnly:   o.ReduceOnly,

			Time:       o.OrderTime,
			UpdateTime: event.Time,
		}
		info := ws.Client.toOrderInfo(resp)
		markOpenOrderCategory(&info, resp, "futures")
		open, known := normalOrderOpen(o.Status)
		ws.onOrderPush(models.OrderPush{Order: info, Open: open, Complete: known})
		return
	}

	if ws.onOrder != nil {
		o := event.Order
		ws.onOrder(models.OrderInfoData{
			OrderID:      strconv.FormatInt(o.OrderID, 10),
			Symbol:       o.Symbol,
			Side:         parseOrderSide(o.Side),
			Type:         parseOrderType(o.OrderType),
			PositionSide: parsePositionSide(o.PositionSide),
			Price:        o.Price,
			Quantity:     o.Quantity,
			FilledQty:    o.FilledQty,
			AvgPrice:     o.AvgPrice,
			Status:       parseOrderStatus(o.Status),
			StopPrice:    o.StopPrice,
			PnL:          o.RealizedPnl,
			Fee:          o.Fee,
			FeeAsset:     o.FeeAsset,
			ReduceOnly:   o.ReduceOnly,
			CreatedTime:  o.OrderTime,
			UpdatedTime:  event.Time,
		})
	}
}

func (ws *WSClient) handleAlgoUpdate(data []byte) {
	var event struct {
		EventType string `json:"e"`
		Time      int64  `json:"E"`
		Order     struct {
			AlgoID        int64  `json:"aid"`
			ClientAlgoID  string `json:"caid"`
			AlgoType      string `json:"at"`
			OrderType     string `json:"o"`
			Symbol        string `json:"s"`
			Side          string `json:"S"`
			PositionSide  string `json:"ps"`
			Quantity      string `json:"q"`
			Status        string `json:"X"`
			TriggerPrice  string `json:"tp"`
			Price         string `json:"p"`
			WorkingType   string `json:"wt"`
			ClosePosition bool   `json:"cp"`
			ReduceOnly    bool   `json:"R"`
		} `json:"o"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		slog.Warn("Binance WS: failed to parse ALGO_UPDATE", "error", err)
		return
	}

	if ws.onOrderPush != nil {
		o := event.Order
		info := toAlgoOrderInfo(binanceAlgoOrderResp{
			AlgoID:        o.AlgoID,
			ClientAlgoID:  o.ClientAlgoID,
			AlgoType:      o.AlgoType,
			OrderType:     o.OrderType,
			Symbol:        o.Symbol,
			Side:          o.Side,
			PositionSide:  o.PositionSide,
			Quantity:      flexString(o.Quantity),
			AlgoStatus:    o.Status,
			TriggerPrice:  flexString(o.TriggerPrice),
			Price:         flexString(o.Price),
			WorkingType:   o.WorkingType,
			ClosePosition: o.ClosePosition,
			ReduceOnly:    o.ReduceOnly,
			CreateTime:    event.Time,
			UpdateTime:    event.Time,
		})
		open, known := algoOrderOpen(o.Status)
		complete := known

		if open && strings.HasPrefix(strings.ToUpper(o.OrderType), "TRAILING") {
			complete = false
		}
		ws.onOrderPush(models.OrderPush{Order: info, Open: open, Complete: complete})
		return
	}

	if ws.onOrder != nil {
		ws.onOrder(models.OrderInfoData{
			OrderID:     strconv.FormatInt(event.Order.AlgoID, 10),
			Symbol:      event.Order.Symbol,
			Status:      parseOrderStatus(event.Order.Status),
			Market:      "futures",
			IsAlgo:      true,
			UpdatedTime: event.Time,
		})
	}
}

func normalOrderOpen(status string) (open bool, known bool) {
	switch strings.ToUpper(status) {
	case "NEW", "PARTIALLY_FILLED":
		return true, true
	case "FILLED", "CANCELED", "EXPIRED", "EXPIRED_IN_MATCH", "REJECTED":
		return false, true
	default:
		return false, false
	}
}

func algoOrderOpen(status string) (open bool, known bool) {
	switch strings.ToUpper(status) {
	case "NEW":
		return true, true
	case "CANCELED", "TRIGGERED", "FINISHED", "REJECTED", "EXPIRED":
		return false, true
	default:
		return false, false
	}
}

func (ws *WSClient) keepAliveLoop(connCtx context.Context) {
	ticker := time.NewTicker(listenKeyKeepAliveInt)
	defer ticker.Stop()

	for {
		select {
		case <-connCtx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(connCtx, 10*time.Second)
			if err := ws.keepAliveListenKey(ctx); err != nil {
				slog.Error("Binance WS: listen key keepalive failed", "error", err)
				ws.logWS(runtimelog.Warning, "登录凭证续期失败: %v", err)
			} else {
				slog.Debug("Binance WS: listen key keepalive ok")
			}
			cancel()
		}
	}
}

func (ws *WSClient) reconnectWithBackoff() {
	ws.closeConnection()

	for attempt := 1; attempt <= wsMaxReconnectAttempts; attempt++ {
		delay := wsReconnectDelay * time.Duration(attempt)
		slog.Info("Binance WS: reconnecting", "attempt", attempt, "delay", delay)
		ws.logWS(runtimelog.Info, "第 %d 次重连,%d 秒后开始", attempt, int(delay.Seconds()))
		time.Sleep(delay)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := ws.Connect(ctx)
		cancel()

		if err == nil {
			slog.Info("Binance WS: reconnected successfully")
			ws.logWS(runtimelog.Success, "第 %d 次重连成功", attempt)
			return
		}
		slog.Error("Binance WS: reconnect failed", "attempt", attempt, "error", err)
		ws.logWS(runtimelog.Error, "第 %d 次重连失败: %v", attempt, err)
	}

	slog.Error("Binance WS: max reconnect attempts reached, giving up")
	ws.logWS(runtimelog.Error, "已连续重连 %d 次失败,改由后台定时重建连接", wsMaxReconnectAttempts)
}

func (ws *WSClient) closeConnection() {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if ws.cancel != nil {
		ws.cancel()
	}
	if ws.conn != nil {
		ws.conn.Close(websocket.StatusNormalClosure, "reconnecting")
		ws.conn = nil
	}
	ws.connected.Store(false)
}

func (ws *WSClient) listenKeyRequest(ctx context.Context, method string, params url.Values) ([]byte, error) {
	if ws.Client.edKey != nil {
		return ws.doRequest(ctx, method, ws.Client.futuresURL, listenKeyEndpoint, nil, false)
	}
	return ws.doSignedRequest(ctx, method, ws.Client.futuresURL, listenKeyEndpoint, params)
}

func subscribeUserData(ctx context.Context, conn *websocket.Conn, listenKey string) ([][]byte, error) {
	subCtx, cancel := context.WithTimeout(ctx, wsSubscribeTimeout)
	defer cancel()

	request, err := json.Marshal(map[string]any{
		"method": "SUBSCRIBE",
		"params": []string{listenKey},
		"id":     wsSubscribeID,
	})
	if err != nil {
		return nil, fmt.Errorf("生成订阅请求失败: %w", err)
	}
	if err := conn.Write(subCtx, websocket.MessageText, request); err != nil {
		return nil, fmt.Errorf("发送订阅请求失败: %w", err)
	}

	var early [][]byte
	for {
		_, data, err := conn.Read(subCtx)
		if err != nil {
			if subCtx.Err() != nil {
				return nil, fmt.Errorf("等待币安确认订阅超时")
			}
			return nil, fmt.Errorf("等待订阅确认时连接断开: %w", err)
		}
		var reply struct {
			ID     *int64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &reply) != nil || reply.ID == nil {

			early = append(early, data)
			continue
		}
		if *reply.ID != wsSubscribeID {
			continue
		}
		if reply.Error != nil {
			return nil, fmt.Errorf("币安拒绝订阅 [%d]: %s", reply.Error.Code, reply.Error.Msg)
		}
		return early, nil
	}
}

func hideListenKey(text, listenKey string) string {
	if listenKey == "" {
		return text
	}
	return strings.ReplaceAll(text, listenKey, "***")
}

func (ws *WSClient) createListenKey(ctx context.Context) (string, error) {
	data, err := ws.listenKeyRequest(ctx, http.MethodPost, nil)
	if err != nil {
		return "", err
	}

	var resp struct {
		ListenKey string `json:"listenKey"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("解析 listenKey 响应失败: %w", err)
	}
	return resp.ListenKey, nil
}

func (ws *WSClient) keepAliveListenKey(ctx context.Context) error {
	params := url.Values{}
	params.Set("listenKey", ws.listenKey)
	_, err := ws.listenKeyRequest(ctx, http.MethodPut, params)
	return err
}

func (ws *WSClient) deleteListenKey(ctx context.Context) {
	params := url.Values{}
	params.Set("listenKey", ws.listenKey)
	ws.listenKeyRequest(ctx, http.MethodDelete, params)
}

func (ws *WSClient) logWS(level, format string, args ...any) {
	runtimelog.Addf(level, runtimelog.ModuleWS, string(models.ExchangeBinance), ws.Client.account, format, args...)
}
