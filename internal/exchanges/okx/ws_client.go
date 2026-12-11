package okx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	privateWSURL           = "wss://ws.okx.com:8443/ws/v5/private"
	privateWSTestnetURL    = "wss://wspap.okx.com:8443/ws/v5/private?brokerId=9999"
	wsReconnectDelay       = 5 * time.Second
	wsMaxReconnectAttempts = 10
	wsPingInterval         = 25 * time.Second
)

type WSClient struct {
	*Client

	conn *websocket.Conn

	connected atomic.Bool

	connectCount atomic.Uint64
	mu           sync.RWMutex

	onPosition       func([]models.Position)
	onBalance        func([]models.SpotAsset)
	onFuturesBalance func([]models.FuturesAsset)
	onOrder          func(models.OrderInfoData)

	ctx    context.Context
	cancel context.CancelFunc
	wsURL  string
}

func NewWSClient(cfg models.ExchangeConfig) (*WSClient, error) {
	restClient, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}

	wsBase := privateWSURL
	if cfg.Testnet {
		wsBase = privateWSTestnetURL
	}

	return &WSClient{
		Client: restClient,
		wsURL:  wsBase,
	}, nil
}

func (ws *WSClient) Connect(ctx context.Context) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if ws.connected.Load() {
		return nil
	}

	dialOpts := &websocket.DialOptions{}
	if ws.Client.httpClient.Transport != nil {
		if t, ok := ws.Client.httpClient.Transport.(*http.Transport); ok {
			dialOpts.HTTPClient = &http.Client{Transport: t}
		}
	}

	conn, _, err := websocket.Dial(ctx, ws.wsURL, dialOpts)
	if err != nil {
		return fmt.Errorf("OKX WebSocket 连接失败: %w", err)
	}

	conn.SetReadLimit(1 << 20)
	ws.conn = conn
	ws.ctx, ws.cancel = context.WithCancel(context.Background())

	if err := ws.authenticate(); err != nil {
		conn.Close(websocket.StatusNormalClosure, "auth failed")
		return fmt.Errorf("OKX WebSocket 认证失败: %w", err)
	}

	ws.connectCount.Add(1)
	ws.connected.Store(true)
	slog.Info("OKX WS connected and authenticated")

	go ws.readLoop()
	go ws.pingLoop()

	return nil
}

func (ws *WSClient) SubscribeAccount(ctx context.Context) error {

	channels := []map[string]interface{}{
		{"channel": "account"},
		{"channel": "positions", "instType": "ANY"},
		{"channel": "orders", "instType": "ANY"},
	}

	msg := map[string]interface{}{
		"op":   "subscribe",
		"args": channels,
	}

	return ws.sendJSON(msg)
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

func (ws *WSClient) IsConnected() bool {
	return ws.connected.Load()
}

func (ws *WSClient) ConnectCount() uint64 {
	return ws.connectCount.Load()
}

func (ws *WSClient) Reconnect(ctx context.Context) error {
	ws.closeConnection()
	if err := ws.Connect(ctx); err != nil {
		return err
	}
	return ws.SubscribeAccount(ctx)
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
	slog.Info("OKX WS closed")
	return nil
}

func (ws *WSClient) authenticate() error {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	preSign := timestamp + "GET" + "/users/self/verify"

	mac := hmac.New(sha256.New, []byte(ws.Client.secretKey))
	mac.Write([]byte(preSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	loginMsg := map[string]interface{}{
		"op": "login",
		"args": []map[string]interface{}{
			{
				"apiKey":     ws.Client.apiKey,
				"passphrase": ws.Client.passphrase,
				"timestamp":  timestamp,
				"sign":       signature,
			},
		},
	}

	if err := ws.sendJSON(loginMsg); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ws.ctx, 10*time.Second)
	defer cancel()

	_, data, err := ws.conn.Read(ctx)
	if err != nil {
		return fmt.Errorf("读取登录响应失败: %w", err)
	}

	var resp struct {
		Event string `json:"event"`
		Code  string `json:"code"`
		Msg   string `json:"msg"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("解析登录响应失败: %w", err)
	}

	if resp.Event != "login" || resp.Code != "0" {
		return fmt.Errorf("OKX 登录失败 [%s]: %s", resp.Code, resp.Msg)
	}

	return nil
}

func (ws *WSClient) readLoop() {
	defer func() {
		ws.mu.Lock()
		ws.connected.Store(false)
		ws.mu.Unlock()
	}()

	for {
		select {
		case <-ws.ctx.Done():
			return
		default:
		}

		_, data, err := ws.conn.Read(ws.ctx)
		if err != nil {
			if ws.ctx.Err() != nil {
				return
			}
			slog.Error("OKX WS read error", "error", err)
			ws.logWS(runtimelog.Warning, "连接断开: %v,准备重连", err)
			go ws.reconnectWithBackoff()
			return
		}

		ws.handleMessage(data)
	}
}

func (ws *WSClient) handleMessage(data []byte) {

	if string(data) == "pong" {
		return
	}

	var msg struct {
		Event string `json:"event"`
		Arg   struct {
			Channel string `json:"channel"`
		} `json:"arg"`
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Debug("OKX WS: failed to parse message", "error", err, "raw", string(data))
		return
	}

	if msg.Event == "subscribe" || msg.Event == "error" {
		slog.Debug("OKX WS event", "event", msg.Event, "raw", string(data))
		return
	}

	if len(msg.Data) == 0 {
		return
	}

	switch msg.Arg.Channel {
	case "account":
		ws.handleAccountUpdate(msg.Data)
	case "positions":
		ws.handlePositionUpdate(msg.Data)
	case "orders":
		ws.handleOrderUpdate(msg.Data)
	default:
		slog.Debug("OKX WS: unhandled channel", "channel", msg.Arg.Channel)
	}
}

func (ws *WSClient) handleAccountUpdate(dataArr []json.RawMessage) {
	for _, raw := range dataArr {
		var acct struct {
			Details []struct {
				Ccy       string `json:"ccy"`
				Eq        string `json:"eq"`
				CashBal   string `json:"cashBal"`
				AvailBal  string `json:"availBal"`
				FrozenBal string `json:"frozenBal"`
				Upl       string `json:"upl"`
				EqUsd     string `json:"eqUsd"`
			} `json:"details"`
		}
		if json.Unmarshal(raw, &acct) != nil {
			continue
		}

		if ws.onBalance != nil {
			var assets []models.SpotAsset
			for _, d := range acct.Details {
				avail := safeParseFloat(d.AvailBal)
				frozen := safeParseFloat(d.FrozenBal)
				if avail == 0 && frozen == 0 {
					continue
				}
				assets = append(assets, models.SpotAsset{
					Exchange: models.ExchangeOKX,
					Asset:    d.Ccy,
					Free:     d.AvailBal,
					Locked:   d.FrozenBal,
					Total:    formatFloat(avail + frozen),
					USDValue: d.EqUsd,
				})
			}
			if len(assets) > 0 {
				ws.onBalance(assets)
			}
		}

		if ws.onFuturesBalance != nil {
			var futAssets []models.FuturesAsset
			for _, d := range acct.Details {
				balance := safeParseFloat(d.CashBal)
				if balance == 0 && safeParseFloat(d.Eq) == 0 {
					continue
				}
				futAssets = append(futAssets, models.FuturesAsset{
					Exchange:         models.ExchangeOKX,
					Asset:            d.Ccy,
					WalletBalance:    d.CashBal,
					UnrealizedProfit: d.Upl,
					MarginBalance:    d.Eq,
					AvailableBalance: d.AvailBal,
					UsedMargin:       d.FrozenBal,
					TotalEquity:      d.Eq,
				})
			}
			if len(futAssets) > 0 {
				ws.onFuturesBalance(futAssets)
			}
		}
	}
}

func (ws *WSClient) handlePositionUpdate(dataArr []json.RawMessage) {
	if ws.onPosition == nil {
		return
	}

	var positions []models.Position
	for _, raw := range dataArr {
		var p struct {
			InstID      string `json:"instId"`
			Pos         string `json:"pos"`
			PosSide     string `json:"posSide"`
			AvgPx       string `json:"avgPx"`
			MarkPx      string `json:"markPx"`
			LiqPx       string `json:"liqPx"`
			Upl         string `json:"upl"`
			Lever       string `json:"lever"`
			MgnMode     string `json:"mgnMode"`
			NotionalUsd string `json:"notionalUsd"`
		}
		if json.Unmarshal(raw, &p) != nil {
			continue
		}

		pos := safeParseFloat(p.Pos)
		if pos == 0 {
			continue
		}

		side := models.PositionSideLong
		if pos < 0 || p.PosSide == "short" {
			side = models.PositionSideShort
		}

		leverage, _ := strconv.Atoi(p.Lever)

		positions = append(positions, models.Position{
			Exchange:      models.ExchangeOKX,
			Symbol:        p.InstID,
			Side:          side,
			Size:          p.Pos,
			EntryPrice:    p.AvgPx,
			MarkPrice:     p.MarkPx,
			LiqPrice:      p.LiqPx,
			UnrealizedPnL: p.Upl,
			Leverage:      leverage,
			MarginType:    p.MgnMode,
			Notional:      p.NotionalUsd,
		})
	}

	if len(positions) > 0 {
		ws.onPosition(positions)
	}
}

func (ws *WSClient) handleOrderUpdate(dataArr []json.RawMessage) {
	if ws.onOrder == nil {
		return
	}

	for _, raw := range dataArr {
		var o struct {
			OrdID      string `json:"ordId"`
			InstID     string `json:"instId"`
			Side       string `json:"side"`
			OrdType    string `json:"ordType"`
			PosSide    string `json:"posSide"`
			Px         string `json:"px"`
			Sz         string `json:"sz"`
			FillSz     string `json:"fillSz"`
			AvgPx      string `json:"avgPx"`
			State      string `json:"state"`
			Fee        string `json:"fee"`
			FeeCcy     string `json:"feeCcy"`
			Pnl        string `json:"pnl"`
			Lever      string `json:"lever"`
			ReduceOnly string `json:"reduceOnly"`
			CTime      string `json:"cTime"`
			UTime      string `json:"uTime"`
		}
		if json.Unmarshal(raw, &o) != nil {
			continue
		}

		cTime, _ := strconv.ParseInt(o.CTime, 10, 64)
		uTime, _ := strconv.ParseInt(o.UTime, 10, 64)
		leverage, _ := strconv.Atoi(o.Lever)

		ws.onOrder(models.OrderInfoData{
			OrderID:      o.OrdID,
			Symbol:       o.InstID,
			Side:         parseOrderSide(o.Side),
			Type:         parseOrderType(o.OrdType),
			PositionSide: parsePositionSide(o.PosSide),
			Price:        o.Px,
			Quantity:     o.Sz,
			FilledQty:    o.FillSz,
			AvgPrice:     o.AvgPx,
			Status:       parseOrderStatus(o.State),
			Fee:          o.Fee,
			FeeAsset:     o.FeeCcy,
			PnL:          o.Pnl,
			Leverage:     leverage,
			ReduceOnly:   o.ReduceOnly == "true",
			CreatedTime:  cTime,
			UpdatedTime:  uTime,
		})
	}
}

func (ws *WSClient) pingLoop() {
	ticker := time.NewTicker(wsPingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ws.ctx.Done():
			return
		case <-ticker.C:
			ws.mu.RLock()
			conn := ws.conn
			ws.mu.RUnlock()

			if conn != nil {
				if err := conn.Write(ws.ctx, websocket.MessageText, []byte("ping")); err != nil {
					slog.Warn("OKX WS: ping failed", "error", err)
				}
			}
		}
	}
}

func (ws *WSClient) reconnectWithBackoff() {
	ws.closeConnection()

	for attempt := 1; attempt <= wsMaxReconnectAttempts; attempt++ {
		delay := wsReconnectDelay * time.Duration(attempt)
		slog.Info("OKX WS: reconnecting", "attempt", attempt, "delay", delay)
		ws.logWS(runtimelog.Info, "第 %d 次重连,%d 秒后开始", attempt, int(delay.Seconds()))
		time.Sleep(delay)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := ws.Connect(ctx)
		if err == nil {

			ws.SubscribeAccount(ctx)
			cancel()
			slog.Info("OKX WS: reconnected successfully")
			ws.logWS(runtimelog.Success, "第 %d 次重连成功", attempt)
			return
		}
		cancel()
		slog.Error("OKX WS: reconnect failed", "attempt", attempt, "error", err)
		ws.logWS(runtimelog.Error, "第 %d 次重连失败: %v", attempt, err)
	}

	slog.Error("OKX WS: max reconnect attempts reached, giving up")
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

func (ws *WSClient) sendJSON(v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("JSON 序列化失败: %w", err)
	}

	ws.mu.RLock()
	conn := ws.conn
	ws.mu.RUnlock()

	if conn == nil {
		return fmt.Errorf("WebSocket 未连接")
	}

	ctx, cancel := context.WithTimeout(ws.ctx, 5*time.Second)
	defer cancel()

	return conn.Write(ctx, websocket.MessageText, data)
}

func (ws *WSClient) logWS(level, format string, args ...any) {
	runtimelog.Addf(level, runtimelog.ModuleWS, string(models.ExchangeOKX), ws.Client.account, format, args...)
}
