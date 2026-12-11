package hyperliquid

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	infoURL        = "https://api.hyperliquid.xyz/info"
	exchangeURL    = "https://api.hyperliquid.xyz/exchange"
	defaultTimeout = 15 * time.Second
)

type Client struct {
	walletAddress string
	apiKey        string
	httpClient    *http.Client
	account       string

	universeMu       sync.Mutex
	assetNameToIndex map[string]int
	szDecimals       map[string]int

	frontendOrdersMu    sync.Mutex
	frontendOrdersAt    time.Time
	frontendOrdersCache []hlFrontendOrder
}

func NewClient(cfg models.ExchangeConfig) (*Client, error) {
	if cfg.WalletAddress == "" && cfg.APIKey == "" {
		return nil, fmt.Errorf("Hyperliquid 需要钱包地址")
	}

	c := &Client{
		walletAddress: cfg.WalletAddress,
		apiKey:        cfg.APIKey,
		account:       cfg.AccountLabel,
	}

	transport := &http.Transport{
		MaxIdleConns:       10,
		IdleConnTimeout:    30 * time.Second,
		DisableCompression: false,
	}

	if cfg.ProxyURL != "" {
		proxyURL, err := url.Parse(cfg.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("无效的代理地址: %w", err)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}

	c.httpClient = &http.Client{
		Transport: transport,
		Timeout:   defaultTimeout,
	}

	return c, nil
}

func (c *Client) GetName() models.Exchange {
	return models.ExchangeHyperliquid
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.postInfo(ctx, map[string]interface{}{"type": "meta"})
	return err
}

func (c *Client) Close() error {
	c.httpClient.CloseIdleConnections()
	return nil
}

func (c *Client) GetBalance(ctx context.Context) ([]models.SpotAsset, error) {
	state, err := c.getClearinghouseState(ctx)
	if err != nil {
		return nil, err
	}

	withdrawable := safeParseFloat(state.Withdrawable)
	totalRawUsd := safeParseFloat(state.CrossMarginSummary.TotalRawUsd)
	accountValue := safeParseFloat(state.CrossMarginSummary.AccountValue)

	var assets []models.SpotAsset
	if accountValue > 0 {
		assets = append(assets, models.SpotAsset{
			Exchange: models.ExchangeHyperliquid,
			Asset:    "USDC",
			Free:     formatFloat(withdrawable),
			Locked:   formatFloat(totalRawUsd - withdrawable),
			Total:    formatFloat(totalRawUsd),
			USDValue: formatFloat(accountValue),
		})
	}
	return assets, nil
}

func (c *Client) GetFuturesBalance(ctx context.Context) ([]models.FuturesAsset, error) {
	state, err := c.getClearinghouseState(ctx)
	if err != nil {
		return nil, err
	}

	summary := state.CrossMarginSummary
	accountValue := safeParseFloat(summary.AccountValue)
	if accountValue == 0 {
		return nil, nil
	}

	return []models.FuturesAsset{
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
	}, nil
}

func (c *Client) GetFundingBalance(ctx context.Context) ([]models.FundingAsset, error) {

	return nil, nil
}

func (c *Client) GetPositions(ctx context.Context) ([]models.Position, error) {
	state, err := c.getClearinghouseState(ctx)
	if err != nil {
		return nil, err
	}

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
	return positions, nil
}

func (c *Client) SpotOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {

	return nil, fmt.Errorf("Hyperliquid 现货交易暂不支持，请使用合约交易")
}

func (c *Client) CancelSpotOrder(ctx context.Context, symbol string, orderID string) error {
	return fmt.Errorf("Hyperliquid 现货撤单暂不支持，请使用合约撤单")
}

func (c *Client) FuturesOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("未配置私钥，无法进行交易操作")
	}

	coin := normalizeCoin(req.Symbol)

	assetIndex, err := c.getAssetIndex(ctx, coin)
	if err != nil {
		return nil, err
	}

	szDec, err := c.getSzDecimals(ctx, coin)
	if err != nil {
		return nil, err
	}

	qty := safeParseFloat(req.Quantity)
	if qty <= 0 {
		return nil, fmt.Errorf("数量必须大于 0")
	}

	isBuy := req.Side == models.OrderSideBuy

	var otWire orderTypeWire
	var limitPx string

	switch req.Type {
	case models.OrderTypeMarket:

		price, err := c.GetPrice(ctx, coin)
		if err != nil {
			return nil, fmt.Errorf("获取当前价格失败: %w", err)
		}
		currentPrice := safeParseFloat(price)
		if currentPrice <= 0 {
			return nil, fmt.Errorf("无效的市场价格: %s", price)
		}

		slippage := 0.03
		if isBuy {
			limitPx = floatToWire(currentPrice * (1 + slippage))
		} else {
			limitPx = floatToWire(currentPrice * (1 - slippage))
		}

		otWire = orderTypeWire{
			Limit: &limitOrderType{Tif: "Ioc"},
		}

	case models.OrderTypeLimit:
		px := safeParseFloat(req.Price)
		if px <= 0 {
			return nil, fmt.Errorf("限价单价格必须大于 0")
		}
		limitPx = floatToWire(px)

		tif := "Gtc"
		switch strings.ToUpper(req.TimeInForce) {
		case "IOC":
			tif = "Ioc"
		case "ALO", "POST_ONLY":
			tif = "Alo"
		}

		otWire = orderTypeWire{
			Limit: &limitOrderType{Tif: tif},
		}

	case models.OrderTypeStopMarket:
		if req.StopPrice == "" {
			return nil, fmt.Errorf("止损市价单需要设置触发价格")
		}
		triggerPx := floatToWire(safeParseFloat(req.StopPrice))

		tpsl := "sl"
		if (isBuy && safeParseFloat(req.StopPrice) > safeParseFloat(req.Price)) ||
			(!isBuy && safeParseFloat(req.StopPrice) < safeParseFloat(req.Price)) {
			tpsl = "tp"
		}

		price, _ := c.GetPrice(ctx, coin)
		currentPrice := safeParseFloat(price)
		if isBuy {
			limitPx = floatToWire(currentPrice * 1.05)
		} else {
			limitPx = floatToWire(currentPrice * 0.95)
		}

		otWire = orderTypeWire{
			Trigger: &triggerOrderType{
				IsMarket:  true,
				TriggerPx: triggerPx,
				TpSl:      tpsl,
			},
		}

	default:
		return nil, fmt.Errorf("Hyperliquid 暂不支持 %s 订单类型", req.Type)
	}

	wire := orderWire{
		Asset:      assetIndex,
		IsBuy:      isBuy,
		LimitPx:    limitPx,
		Sz:         formatSize(qty, szDec),
		ReduceOnly: req.ReduceOnly,
		OrderType:  otWire,
	}

	action := map[string]interface{}{
		"type":     "order",
		"orders":   []interface{}{orderWireToJSON(&wire)},
		"grouping": "na",
	}

	actionBytes := encodeOrderAction([]orderWire{wire}, "na")

	nonce := uint64(time.Now().UnixMilli())

	slog.Info("Hyperliquid placing order",
		"coin", coin, "side", req.Side, "type", req.Type,
		"price", limitPx, "size", wire.Sz, "reduceOnly", req.ReduceOnly)

	respData, err := c.postExchange(ctx, action, actionBytes, nonce)
	if err != nil {
		return nil, fmt.Errorf("下单失败: %w", err)
	}

	return c.parseOrderResponse(respData, coin, req.Side, req.Type, limitPx, wire.Sz, szDec)
}

func (c *Client) CancelFuturesOrder(ctx context.Context, symbol string, orderID string) error {
	if c.apiKey == "" {
		return fmt.Errorf("未配置私钥，无法取消订单")
	}

	coin := normalizeCoin(symbol)

	assetIndex, err := c.getAssetIndex(ctx, coin)
	if err != nil {
		return err
	}

	oid, err := strconv.ParseInt(orderID, 10, 64)
	if err != nil {
		return fmt.Errorf("无效的订单 ID: %s", orderID)
	}

	cancel := cancelWire{
		Asset:   assetIndex,
		OrderID: oid,
	}

	action := map[string]interface{}{
		"type": "cancel",
		"cancels": []interface{}{
			map[string]interface{}{"a": assetIndex, "o": oid},
		},
	}

	actionBytes := encodeCancelAction([]cancelWire{cancel})

	nonce := uint64(time.Now().UnixMilli())

	slog.Info("Hyperliquid canceling order", "coin", coin, "orderID", orderID)

	respData, err := c.postExchange(ctx, action, actionBytes, nonce)
	if err != nil {
		return fmt.Errorf("取消订单失败: %w", err)
	}

	return c.parseCancelResponse(respData)
}

func (c *Client) GetOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	rawOrders, err := c.fetchFrontendOpenOrders(ctx)
	if err != nil {
		return nil, err
	}

	var orders []models.OrderInfoData
	for _, o := range rawOrders {
		if o.IsTrigger {
			continue
		}
		if symbol != "" && o.Coin != symbol {
			continue
		}
		orders = append(orders, toNormalOrderInfo(o))
	}
	return orders, nil
}

func (c *Client) GetOrderHistory(ctx context.Context, market string, symbol string, startTime int64, endTime int64, limit int) ([]models.OrderInfoData, error) {
	_ = startTime
	_ = endTime
	if market == "spot" {
		return nil, fmt.Errorf("Hyperliquid 暂不支持现货历史订单查询")
	}

	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "userFills",
		"user": c.walletAddress,
	})
	if err != nil {
		return nil, fmt.Errorf("获取成交历史失败: %w", err)
	}

	var fills []hlFill
	if err := json.Unmarshal(data, &fills); err != nil {
		return nil, fmt.Errorf("解析成交历史失败: %w", err)
	}

	var result []models.OrderInfoData
	for _, f := range fills {
		if symbol != "" && f.Coin != symbol {
			continue
		}
		result = append(result, models.OrderInfoData{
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
		})

		if limit > 0 && len(result) >= limit {
			break
		}
	}
	return result, nil
}

func (c *Client) GetOrderDetail(ctx context.Context, symbol string, orderID string) (*models.OrderInfoData, error) {

	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "orderStatus",
		"user": c.walletAddress,
		"oid":  orderID,
	})
	if err != nil {
		slog.Warn("Failed to get order status, falling back to open orders", "error", err)

		orders, err2 := c.GetOpenOrders(ctx, symbol)
		if err2 != nil {
			return nil, fmt.Errorf("获取订单详情失败: %w", err)
		}
		for _, o := range orders {
			if o.OrderID == orderID {
				return &o, nil
			}
		}
		return nil, fmt.Errorf("订单不存在: %s", orderID)
	}

	var detail hlOrderStatus
	if err := json.Unmarshal(data, &detail); err != nil {
		return nil, fmt.Errorf("解析订单详情失败: %w", err)
	}

	order := detail.Order
	info := models.OrderInfoData{
		OrderID:     strconv.FormatInt(order.OID, 10),
		Symbol:      order.Coin,
		Side:        parseSide(order.Side),
		Type:        parseOrderType(order.OrderType),
		Price:       order.LimitPx,
		Quantity:    order.Sz,
		Status:      parseHLOrderStatus(detail.Status),
		ReduceOnly:  order.ReduceOnly,
		CreatedTime: order.Timestamp,
	}
	return &info, nil
}

func (c *Client) GetPrice(ctx context.Context, symbol string) (string, error) {
	prices, err := c.GetPrices(ctx)
	if err != nil {
		return "", err
	}

	coin := strings.TrimSuffix(strings.TrimSuffix(symbol, "-PERP"), "USDT")
	coin = strings.TrimSuffix(coin, "/USD")

	if price, ok := prices[coin]; ok {
		return price, nil
	}
	if price, ok := prices[symbol]; ok {
		return price, nil
	}
	return "", fmt.Errorf("找不到 %s 的价格", symbol)
}

func (c *Client) GetPrices(ctx context.Context) (map[string]string, error) {
	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "allMids",
	})
	if err != nil {
		return nil, fmt.Errorf("获取价格失败: %w", err)
	}

	var mids map[string]string
	if err := json.Unmarshal(data, &mids); err != nil {
		return nil, fmt.Errorf("解析价格失败: %w", err)
	}
	return mids, nil
}

func (c *Client) postInfo(ctx context.Context, payload map[string]interface{}) (result []byte, retErr error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, infoURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	started := time.Now()
	status := 0
	defer func() { c.logRequest(ctx, fmt.Sprintf("/info:%v", payload["type"]), status, started, retErr) }()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	status = resp.StatusCode

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}

	return respData, nil
}

func (c *Client) getClearinghouseState(ctx context.Context) (*hlClearinghouseState, error) {
	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "clearinghouseState",
		"user": c.walletAddress,
	})
	if err != nil {
		return nil, fmt.Errorf("获取账户状态失败: %w", err)
	}

	var state hlClearinghouseState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("解析账户状态失败: %w", err)
	}
	return &state, nil
}

func parseSide(s string) models.OrderSide {
	switch strings.ToUpper(s) {
	case "B", "BUY":
		return models.OrderSideBuy
	case "A", "S", "SELL":
		return models.OrderSideSell
	default:
		return models.OrderSide(strings.ToLower(s))
	}
}

func parseOrderType(s string) models.OrderType {
	switch strings.ToLower(s) {
	case "limit":
		return models.OrderTypeLimit
	case "market":
		return models.OrderTypeMarket
	case "stop_limit":
		return models.OrderTypeStopLimit
	case "stop_market":
		return models.OrderTypeStopMarket
	default:
		return models.OrderType(s)
	}
}

func parseHLOrderStatus(s string) models.OrderStatus {
	switch strings.ToLower(s) {
	case "open", "triggered":
		return models.OrderStatusNew
	case "filled":
		return models.OrderStatusFilled
	case "canceled", "cancelled":
		return models.OrderStatusCanceled
	case "rejected":
		return models.OrderStatusRejected
	default:
		return models.OrderStatus(s)
	}
}

func (c *Client) loadMeta(ctx context.Context) error {
	c.universeMu.Lock()
	defer c.universeMu.Unlock()

	if c.assetNameToIndex != nil {
		return nil
	}

	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "meta",
	})
	if err != nil {
		return fmt.Errorf("获取元数据失败: %w", err)
	}

	var meta struct {
		Universe []struct {
			Name       string `json:"name"`
			SzDecimals int    `json:"szDecimals"`
		} `json:"universe"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return fmt.Errorf("解析元数据失败: %w", err)
	}

	c.assetNameToIndex = make(map[string]int, len(meta.Universe))
	c.szDecimals = make(map[string]int, len(meta.Universe))
	for i, u := range meta.Universe {
		c.assetNameToIndex[u.Name] = i
		c.szDecimals[u.Name] = u.SzDecimals
	}

	slog.Info("Hyperliquid universe loaded", "assets", len(meta.Universe))
	return nil
}

func (c *Client) getAssetIndex(ctx context.Context, coin string) (int, error) {
	if err := c.loadMeta(ctx); err != nil {
		return 0, err
	}

	c.universeMu.Lock()
	defer c.universeMu.Unlock()

	idx, ok := c.assetNameToIndex[coin]
	if !ok {
		return 0, fmt.Errorf("未知的交易对: %s (不在 Hyperliquid 永续合约列表中)", coin)
	}
	return idx, nil
}

func (c *Client) getSzDecimals(ctx context.Context, coin string) (int, error) {
	if err := c.loadMeta(ctx); err != nil {
		return 0, err
	}

	c.universeMu.Lock()
	defer c.universeMu.Unlock()

	dec, ok := c.szDecimals[coin]
	if !ok {
		return 0, fmt.Errorf("未知的交易对: %s", coin)
	}
	return dec, nil
}

func (c *Client) postExchange(ctx context.Context, action map[string]interface{}, actionBytes []byte, nonce uint64) (result []byte, retErr error) {
	sig, err := c.signL1Action(actionBytes, nonce, nil)
	if err != nil {
		return nil, fmt.Errorf("签名失败: %w", err)
	}

	payload := map[string]interface{}{
		"action":       action,
		"nonce":        nonce,
		"signature":    sig,
		"vaultAddress": nil,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, exchangeURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	started := time.Now()
	status := 0
	defer func() { c.logRequest(ctx, fmt.Sprintf("/exchange:%v", action["type"]), status, started, retErr) }()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	status = resp.StatusCode

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}

	return respData, nil
}

func (c *Client) parseOrderResponse(
	respData []byte, coin string, side models.OrderSide, orderType models.OrderType,
	limitPx string, sz string, szDec int,
) (*models.OrderResponse, error) {
	var result hlExchangeResponse
	if err := json.Unmarshal(respData, &result); err != nil {
		return nil, fmt.Errorf("解析下单响应失败: %w (raw: %s)", err, string(respData))
	}

	if result.Status != "ok" {
		return nil, fmt.Errorf("下单被拒绝: %s", string(respData))
	}

	var orderData hlOrderResponseData
	if err := json.Unmarshal(result.Response.Data, &orderData); err != nil {
		return nil, fmt.Errorf("解析订单数据失败: %w", err)
	}

	orderResp := &models.OrderResponse{
		Symbol:      coin,
		Side:        side,
		Type:        orderType,
		Price:       limitPx,
		Quantity:    sz,
		Status:      models.OrderStatusNew,
		CreatedTime: time.Now().UnixMilli(),
	}

	if len(orderData.Statuses) > 0 {
		status := orderData.Statuses[0]

		if status.Error != "" {
			return nil, fmt.Errorf("下单错误: %s", status.Error)
		}

		if status.Resting != nil {
			orderResp.OrderID = strconv.FormatInt(status.Resting.OID, 10)
			orderResp.Status = models.OrderStatusNew
			slog.Info("Hyperliquid order resting", "oid", status.Resting.OID)
		} else if status.Filled != nil {
			orderResp.OrderID = strconv.FormatInt(status.Filled.OID, 10)
			orderResp.Status = models.OrderStatusFilled
			orderResp.FilledQty = status.Filled.TotalSz
			orderResp.AvgPrice = status.Filled.AvgPx
			slog.Info("Hyperliquid order filled", "oid", status.Filled.OID, "avgPx", status.Filled.AvgPx)
		}
	}

	return orderResp, nil
}

func (c *Client) parseCancelResponse(respData []byte) error {
	var result hlExchangeResponse
	if err := json.Unmarshal(respData, &result); err != nil {
		return fmt.Errorf("解析取消响应失败: %w (raw: %s)", err, string(respData))
	}

	if result.Status != "ok" {
		return fmt.Errorf("取消订单被拒绝: %s", string(respData))
	}

	var cancelData hlCancelResponseData
	if err := json.Unmarshal(result.Response.Data, &cancelData); err != nil {
		return fmt.Errorf("解析取消数据失败: %w", err)
	}

	for _, raw := range cancelData.Statuses {

		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if s == "success" {
				slog.Info("Hyperliquid order canceled successfully")
				continue
			}
		}

		var errObj struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &errObj); err == nil && errObj.Error != "" {
			return fmt.Errorf("取消订单错误: %s", errObj.Error)
		}
	}

	return nil
}

func orderWireToJSON(o *orderWire) map[string]interface{} {
	m := map[string]interface{}{
		"a": o.Asset,
		"b": o.IsBuy,
		"p": o.LimitPx,
		"s": o.Sz,
		"r": o.ReduceOnly,
		"t": orderTypeToJSON(&o.OrderType),
	}
	if o.Cloid != nil {
		m["c"] = *o.Cloid
	}
	return m
}

func orderTypeToJSON(ot *orderTypeWire) interface{} {
	if ot.Limit != nil {
		return map[string]interface{}{
			"limit": map[string]interface{}{
				"tif": ot.Limit.Tif,
			},
		}
	}
	if ot.Trigger != nil {
		return map[string]interface{}{
			"trigger": map[string]interface{}{
				"isMarket":  ot.Trigger.IsMarket,
				"triggerPx": ot.Trigger.TriggerPx,
				"tpsl":      ot.Trigger.TpSl,
			},
		}
	}
	return nil
}

func normalizeCoin(symbol string) string {
	coin := symbol
	coin = strings.TrimSuffix(coin, "-PERP")
	coin = strings.TrimSuffix(coin, "USDT")
	coin = strings.TrimSuffix(coin, "/USDT")
	coin = strings.TrimSuffix(coin, "/USD")
	coin = strings.TrimSuffix(coin, "-USD")
	coin = strings.TrimSuffix(coin, "USD")
	return coin
}

func floatToWire(x float64) string {

	s := strconv.FormatFloat(x, 'f', 8, 64)

	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		if strings.HasSuffix(s, ".") {
			s += "0"
		}
	}

	sigFigs := countSignificantFigures(s)
	if sigFigs > 5 {

		s = roundToSigFigs(x, 5)
	}

	return s
}

func formatSize(size float64, szDecimals int) string {
	return strconv.FormatFloat(size, 'f', szDecimals, 64)
}

func countSignificantFigures(s string) int {
	s = strings.TrimPrefix(s, "-")
	parts := strings.Split(s, ".")
	intPart := strings.TrimLeft(parts[0], "0")

	if intPart != "" {
		count := len(intPart)
		if len(parts) > 1 {
			count += len(parts[1])
		}
		return count
	}

	if len(parts) > 1 {
		decPart := strings.TrimLeft(parts[1], "0")
		return len(decPart)
	}
	return 1
}

func roundToSigFigs(x float64, n int) string {
	if x == 0 {
		return "0.0"
	}
	absX := x
	if absX < 0 {
		absX = -absX
	}

	d := math.Ceil(math.Log10(absX))
	power := float64(n) - d

	magnitude := math.Pow(10, power)
	rounded := math.Round(x*magnitude) / magnitude

	s := strconv.FormatFloat(rounded, 'f', 8, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		if strings.HasSuffix(s, ".") {
			s += "0"
		}
	}
	return s
}

func safeParseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

type hlClearinghouseState struct {
	AssetPositions []struct {
		Position hlPosition `json:"position"`
		Type     string     `json:"type"`
	} `json:"assetPositions"`
	CrossMarginSummary struct {
		AccountValue    string `json:"accountValue"`
		TotalNtlPos     string `json:"totalNtlPos"`
		TotalRawUsd     string `json:"totalRawUsd"`
		TotalMarginUsed string `json:"totalMarginUsed"`
	} `json:"crossMarginSummary"`
	Withdrawable string `json:"withdrawable"`
}

type hlPosition struct {
	Coin           string `json:"coin"`
	Szi            string `json:"szi"`
	EntryPx        string `json:"entryPx"`
	MarkPx         string `json:"markPx"`
	PositionValue  string `json:"positionValue"`
	UnrealizedPnl  string `json:"unrealizedPnl"`
	ReturnOnEquity string `json:"returnOnEquity"`
	LiquidationPx  string `json:"liquidationPx"`
	MarginUsed     string `json:"marginUsed"`
	Leverage       struct {
		Type  string `json:"type"`
		Value int    `json:"value"`
	} `json:"leverage"`
}

type hlOpenOrder struct {
	Coin       string `json:"coin"`
	Side       string `json:"side"`
	LimitPx    string `json:"limitPx"`
	Sz         string `json:"sz"`
	OID        int64  `json:"oid"`
	Timestamp  int64  `json:"timestamp"`
	OrderType  string `json:"orderType"`
	ReduceOnly bool   `json:"reduceOnly"`
}

type hlFill struct {
	Coin      string `json:"coin"`
	Px        string `json:"px"`
	Sz        string `json:"sz"`
	Side      string `json:"side"`
	Time      int64  `json:"time"`
	Fee       string `json:"fee"`
	ClosedPnl string `json:"closedPnl"`
	OID       int64  `json:"oid"`
}

type hlOrderStatus struct {
	Order  hlOpenOrder `json:"order"`
	Status string      `json:"status"`
}

type hlExchangeResponse struct {
	Status   string              `json:"status"`
	Response hlExchangeRespInner `json:"response"`
}

type hlExchangeRespInner struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type hlOrderResponseData struct {
	Statuses []hlOrderStatusResp `json:"statuses"`
}

type hlOrderStatusResp struct {
	Resting *hlRestingStatus `json:"resting,omitempty"`
	Filled  *hlFilledStatus  `json:"filled,omitempty"`
	Error   string           `json:"error,omitempty"`
}

type hlRestingStatus struct {
	OID int64 `json:"oid"`
}

type hlFilledStatus struct {
	OID     int64  `json:"oid"`
	TotalSz string `json:"totalSz"`
	AvgPx   string `json:"avgPx"`
}

type hlCancelResponseData struct {
	Statuses []json.RawMessage `json:"statuses"`
}

func (c *Client) logRequest(ctx context.Context, path string, status int, started time.Time, err error) {
	runtimelog.RecordRequest(ctx, runtimelog.Request{
		Exchange: string(models.ExchangeHyperliquid), Account: c.account, Method: http.MethodPost, Path: path,
		Status: status, Err: err, Elapsed: time.Since(started),
	})
}
