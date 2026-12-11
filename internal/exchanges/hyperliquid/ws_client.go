package hyperliquid

import (
	"context"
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
	wsURL                  = "wss://api.hyperliquid.xyz/ws"
	wsReconnectDelay       = 5 * time.Second
	wsMaxReconnectAttempts = 10
	wsPingInterval         = 50 * time.Second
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
}

func NewWSClient(cfg models.ExchangeConfig) (*WSClient, error) {
	restClient, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}

	return &WSClient{
		Client: restClient,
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

	conn, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {
		return fmt.Errorf("Hyperliquid WebSocket 连接失败: %w", err)
	}

	conn.SetReadLimit(1 << 20)
	ws.conn = conn
	ws.connectCount.Add(1)
	ws.connected.Store(true)
	ws.ctx, ws.cancel = context.WithCancel(context.Background())

	slog.Info("Hyperliquid WS connected")

	go ws.readLoop()
	go ws.pingLoop()

	return nil
}

func (ws *WSClient) SubscribeAccount(ctx context.Context) error {
	if ws.walletAddress == "" {
		return fmt.Errorf("未设置钱包地址，无法订阅")
	}

	msg := map[string]interface{}{
		"method": "subscribe",
		"subscription": map[string]interface{}{
			"type": "userEvents",
			"user": ws.walletAddress,
		},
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
	slog.Info("Hyperliquid WS closed")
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
			slog.Error("Hyperliquid WS read error", "error", err)
			ws.logWS(runtimelog.Warning, "连接断开: %v,准备重连", err)
			go ws.reconnectWithBackoff()
			return
		}

		ws.handleMessage(data)
	}
}

func (ws *WSClient) handleMessage(data []byte) {
	var msg struct {
		Channel string          `json:"channel"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Debug("Hyperliquid WS: failed to parse message", "error", err, "raw", string(data))
		return
	}

	switch msg.Channel {
	case "userEvents":
		ws.handleUserEvents(msg.Data)
	case "subscriptionResponse":
		slog.Debug("Hyperliquid WS: subscription confirmed")
	case "pong":

	default:
		slog.Debug("Hyperliquid WS: unhandled channel", "channel", msg.Channel)
	}
}

func (ws *WSClient) handleUserEvents(data json.RawMessage) {

	var events struct {
		Fills []struct {
			Coin      string `json:"coin"`
			Px        string `json:"px"`
			Sz        string `json:"sz"`
			Side      string `json:"side"`
			Time      int64  `json:"time"`
			Fee       string `json:"fee"`
			ClosedPnl string `json:"closedPnl"`
			OID       int64  `json:"oid"`
		} `json:"fills"`
		Funding       json.RawMessage `json:"funding"`
		Liquidation   json.RawMessage `json:"liquidation"`
		NonUserCancel []struct {
			Coin string `json:"coin"`
			OID  int64  `json:"oid"`
		} `json:"nonUserCancel"`
	}

	if err := json.Unmarshal(data, &events); err != nil {
		slog.Warn("Hyperliquid WS: failed to parse userEvents", "error", err)
		return
	}

	if ws.onOrder != nil {
		for _, f := range events.Fills {
			ws.onOrder(models.OrderInfoData{
				OrderID:     strconv.FormatInt(f.OID, 10),
				Symbol:      f.Coin,
				Side:        parseSide(f.Side),
				Price:       f.Px,
				Quantity:    f.Sz,
				FilledQty:   f.Sz,
				AvgPrice:    f.Px,
				Status:      models.OrderStatusFilled,
				Fee:         f.Fee,
				FeeAsset:    "USDC",
				PnL:         f.ClosedPnl,
				CreatedTime: f.Time,
				UpdatedTime: f.Time,
			})
		}
	}

	if ws.onPosition != nil || ws.onFuturesBalance != nil {
		go ws.refreshAccountData()
	}
}

func (ws *WSClient) refreshAccountData() {
	ctx, cancel := context.WithTimeout(ws.ctx, 10*time.Second)
	defer cancel()

	state, err := ws.Client.getClearinghouseState(ctx)
	if err != nil {
		slog.Warn("Hyperliquid WS: failed to refresh account data", "error", err)
		return
	}

	if ws.onPosition != nil {
		var positions []models.Position
		for _, ap := range state.AssetPositions {
			p := ap.Position
			szi := safeParseFloat(p.Szi)
			if szi == 0 {
				continue
			}

			side := models.PositionSideLong
			if szi < 0 {
				side = models.PositionSideShort
			}

			leverage := 0
			if p.Leverage.Value > 0 {
				leverage = p.Leverage.Value
			}

			positions = append(positions, models.Position{
				Exchange:      models.ExchangeHyperliquid,
				Symbol:        p.Coin,
				Side:          side,
				Size:          p.Szi,
				EntryPrice:    p.EntryPx,
				MarkPrice:     p.MarkPx,
				LiqPrice:      p.LiquidationPx,
				UnrealizedPnL: p.UnrealizedPnl,
				Leverage:      leverage,
				MarginType:    p.Leverage.Type,
				Notional:      p.PositionValue,
				ROE:           p.ReturnOnEquity,
			})
		}
		if len(positions) > 0 {
			ws.onPosition(positions)
		}
	}

	if ws.onFuturesBalance != nil {
		summary := state.CrossMarginSummary
		accountValue := safeParseFloat(summary.AccountValue)
		if accountValue > 0 {
			ws.onFuturesBalance([]models.FuturesAsset{
				{
					Exchange:         models.ExchangeHyperliquid,
					Asset:            "USDC",
					WalletBalance:    summary.TotalRawUsd,
					UnrealizedProfit: formatFloat(accountValue - safeParseFloat(summary.TotalRawUsd)),
					MarginBalance:    summary.AccountValue,
					AvailableBalance: state.Withdrawable,
					UsedMargin:       summary.TotalMarginUsed,
					TotalEquity:      summary.AccountValue,
				},
			})
		}
	}

	if ws.onBalance != nil {
		withdrawable := safeParseFloat(state.Withdrawable)
		totalRawUsd := safeParseFloat(state.CrossMarginSummary.TotalRawUsd)
		accountValue := safeParseFloat(state.CrossMarginSummary.AccountValue)
		if accountValue > 0 {
			ws.onBalance([]models.SpotAsset{
				{
					Exchange: models.ExchangeHyperliquid,
					Asset:    "USDC",
					Free:     formatFloat(withdrawable),
					Locked:   formatFloat(totalRawUsd - withdrawable),
					Total:    formatFloat(totalRawUsd),
					USDValue: formatFloat(accountValue),
				},
			})
		}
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
			msg := map[string]string{"method": "ping"}
			if err := ws.sendJSON(msg); err != nil {
				slog.Warn("Hyperliquid WS: ping failed", "error", err)
			}
		}
	}
}

func (ws *WSClient) reconnectWithBackoff() {
	ws.closeConnection()

	for attempt := 1; attempt <= wsMaxReconnectAttempts; attempt++ {
		delay := wsReconnectDelay * time.Duration(attempt)
		slog.Info("Hyperliquid WS: reconnecting", "attempt", attempt, "delay", delay)
		ws.logWS(runtimelog.Info, "第 %d 次重连,%d 秒后开始", attempt, int(delay.Seconds()))
		time.Sleep(delay)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := ws.Connect(ctx)
		if err == nil {
			ws.SubscribeAccount(ctx)
			cancel()
			slog.Info("Hyperliquid WS: reconnected successfully")
			ws.logWS(runtimelog.Success, "第 %d 次重连成功", attempt)
			return
		}
		cancel()
		slog.Error("Hyperliquid WS: reconnect failed", "attempt", attempt, "error", err)
		ws.logWS(runtimelog.Error, "第 %d 次重连失败: %v", attempt, err)
	}

	slog.Error("Hyperliquid WS: max reconnect attempts reached, giving up")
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
	runtimelog.Addf(level, runtimelog.ModuleWS, string(models.ExchangeHyperliquid), ws.Client.account, format, args...)
}
