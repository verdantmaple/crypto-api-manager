package okx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	baseURL        = "https://www.okx.com"
	testnetBaseURL = "https://www.okx.com"
	defaultTimeout = 15 * time.Second
)

type Client struct {
	apiKey     string
	secretKey  string
	passphrase string
	httpClient *http.Client
	baseURL    string
	isDemo     bool
	account    string
}

func NewClient(cfg models.ExchangeConfig) (*Client, error) {
	c := &Client{
		apiKey:     cfg.APIKey,
		secretKey:  cfg.SecretKey,
		passphrase: cfg.Passphrase,
		baseURL:    baseURL,
		isDemo:     cfg.Testnet,
		account:    cfg.AccountLabel,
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
	return models.ExchangeOKX
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.doRequest(ctx, http.MethodGet, "/api/v5/public/time", "", nil)
	return err
}

func (c *Client) Close() error {
	c.httpClient.CloseIdleConnections()
	return nil
}

func (c *Client) GetBalance(ctx context.Context) ([]models.SpotAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, "/api/v5/account/balance", nil)
	if err != nil {
		return nil, fmt.Errorf("获取余额失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析余额响应失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var assets []models.SpotAsset
	for _, item := range resp.Data {
		var acct okxAccountBalance
		raw, _ := json.Marshal(item)
		if json.Unmarshal(raw, &acct) != nil {
			continue
		}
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
	}
	return assets, nil
}

func (c *Client) GetFuturesBalance(ctx context.Context) ([]models.FuturesAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, "/api/v5/account/balance", nil)
	if err != nil {
		return nil, fmt.Errorf("获取合约余额失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析合约余额失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var assets []models.FuturesAsset
	for _, item := range resp.Data {
		var acct okxAccountBalance
		raw, _ := json.Marshal(item)
		if json.Unmarshal(raw, &acct) != nil {
			continue
		}
		for _, d := range acct.Details {
			balance := safeParseFloat(d.CashBal)
			if balance == 0 && safeParseFloat(d.Eq) == 0 {
				continue
			}
			assets = append(assets, models.FuturesAsset{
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
	}
	return assets, nil
}

func (c *Client) GetFundingBalance(ctx context.Context) ([]models.FundingAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, "/api/v5/asset/balances", nil)
	if err != nil {
		return nil, fmt.Errorf("获取资金账户余额失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析资金账户余额失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var assets []models.FundingAsset
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var fb okxFundingBalance
		if json.Unmarshal(raw, &fb) != nil {
			continue
		}
		bal := safeParseFloat(fb.Bal)
		frozen := safeParseFloat(fb.FrozenBal)
		if bal == 0 && frozen == 0 {
			continue
		}
		assets = append(assets, models.FundingAsset{
			Exchange: models.ExchangeOKX,
			Asset:    fb.Ccy,
			Balance:  fb.AvailBal,
			Frozen:   fb.FrozenBal,
			Total:    fb.Bal,
		})
	}
	return assets, nil
}

func (c *Client) GetPositions(ctx context.Context) ([]models.Position, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, "/api/v5/account/positions", nil)
	if err != nil {
		return nil, fmt.Errorf("获取持仓失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析持仓失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var positions []models.Position
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var p okxPosition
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
	return positions, nil
}

func (c *Client) SpotOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {
	return c.placeOrder(ctx, req, "SPOT")
}

func (c *Client) CancelSpotOrder(ctx context.Context, symbol string, orderID string) error {
	return c.cancelOrder(ctx, symbol, orderID)
}

func (c *Client) FuturesOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {
	return c.placeOrder(ctx, req, "SWAP")
}

func (c *Client) CancelFuturesOrder(ctx context.Context, symbol string, orderID string) error {
	return c.cancelOrder(ctx, symbol, orderID)
}

func (c *Client) placeOrder(ctx context.Context, req models.OrderRequest, instType string) (*models.OrderResponse, error) {
	body := map[string]interface{}{
		"instId":  req.Symbol,
		"tdMode":  "cross",
		"side":    mapOrderSide(req.Side),
		"ordType": mapOrderType(req.Type),
		"sz":      req.Quantity,
	}

	if instType == "SPOT" {
		body["tdMode"] = "cash"
	}

	if req.PositionSide != "" {
		body["posSide"] = strings.ToLower(string(req.PositionSide))
	}
	if req.ReduceOnly {
		body["reduceOnly"] = true
	}
	if req.Type == models.OrderTypeLimit {
		body["px"] = req.Price
	}
	if req.StopPrice != "" {
		body["slTriggerPx"] = req.StopPrice
	}

	bodyBytes, _ := json.Marshal(body)
	data, err := c.doSignedRequestWithBody(ctx, http.MethodPost, "/api/v5/trade/order", bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("下单失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析下单响应失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX 下单错误 [%s]: %s", resp.Code, resp.Msg)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("下单响应为空")
	}

	raw, _ := json.Marshal(resp.Data[0])
	var orderResp okxOrderResp
	json.Unmarshal(raw, &orderResp)

	if orderResp.SCode != "0" {
		return nil, fmt.Errorf("OKX 下单失败 [%s]: %s", orderResp.SCode, orderResp.SMsg)
	}

	return &models.OrderResponse{
		OrderID:     orderResp.OrdID,
		Symbol:      req.Symbol,
		Side:        req.Side,
		Type:        req.Type,
		Price:       req.Price,
		Quantity:    req.Quantity,
		Status:      models.OrderStatusNew,
		CreatedTime: time.Now().UnixMilli(),
	}, nil
}

func (c *Client) cancelOrder(ctx context.Context, symbol string, orderID string) error {
	body := map[string]interface{}{
		"instId": symbol,
		"ordId":  orderID,
	}

	bodyBytes, _ := json.Marshal(body)
	data, err := c.doSignedRequestWithBody(ctx, http.MethodPost, "/api/v5/trade/cancel-order", bodyBytes)
	if err != nil {
		return fmt.Errorf("取消订单失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("解析取消响应失败: %w", err)
	}
	if resp.Code != "0" {
		return fmt.Errorf("OKX 取消订单错误 [%s]: %s", resp.Code, resp.Msg)
	}
	return nil
}

func (c *Client) GetOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	path := "/api/v5/trade/orders-pending"
	if symbol != "" {
		path += "?instId=" + symbol
	}

	data, err := c.doSignedRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("获取挂单失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析挂单失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var orders []models.OrderInfoData
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var o okxOrderDetail
		if json.Unmarshal(raw, &o) != nil {
			continue
		}
		orders = append(orders, c.toOrderInfo(o))
	}
	return orders, nil
}

func (c *Client) GetOrderHistory(ctx context.Context, market string, symbol string, startTime int64, endTime int64, limit int) ([]models.OrderInfoData, error) {
	_ = startTime
	_ = endTime
	if market == "" {
		market = "futures"
	}
	if market == "spot" {
		return nil, fmt.Errorf("OKX 暂不支持现货历史订单查询")
	}

	path := "/api/v5/trade/orders-history-archive?instType=SWAP"
	if symbol != "" {
		path += "&instId=" + symbol
	}
	if limit > 0 {
		path += "&limit=" + strconv.Itoa(limit)
	}

	data, err := c.doSignedRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("获取订单历史失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析订单历史失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	var orders []models.OrderInfoData
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var o okxOrderDetail
		if json.Unmarshal(raw, &o) != nil {
			continue
		}
		orders = append(orders, c.toOrderInfo(o))
	}
	return orders, nil
}

func (c *Client) GetOrderDetail(ctx context.Context, symbol string, orderID string) (*models.OrderInfoData, error) {
	path := fmt.Sprintf("/api/v5/trade/order?instId=%s&ordId=%s", symbol, orderID)

	data, err := c.doSignedRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("获取订单详情失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析订单详情失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("订单不存在")
	}

	raw, _ := json.Marshal(resp.Data[0])
	var o okxOrderDetail
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, fmt.Errorf("解析订单详情失败: %w", err)
	}

	info := c.toOrderInfo(o)
	return &info, nil
}

func (c *Client) GetPrice(ctx context.Context, symbol string) (string, error) {
	path := fmt.Sprintf("/api/v5/market/ticker?instId=%s", symbol)
	data, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return "", fmt.Errorf("获取价格失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("解析价格失败: %w", err)
	}
	if resp.Code != "0" || len(resp.Data) == 0 {
		return "", fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	raw, _ := json.Marshal(resp.Data[0])
	var ticker struct {
		Last string `json:"last"`
	}
	json.Unmarshal(raw, &ticker)
	return ticker.Last, nil
}

func (c *Client) GetPrices(ctx context.Context) (map[string]string, error) {

	data, err := c.doRequest(ctx, http.MethodGet, "/api/v5/market/tickers?instType=SWAP", "", nil)
	if err != nil {
		return nil, fmt.Errorf("获取价格列表失败: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析价格列表失败: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX API 错误 [%s]: %s", resp.Code, resp.Msg)
	}

	prices := make(map[string]string)
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var ticker struct {
			InstID string `json:"instId"`
			Last   string `json:"last"`
		}
		if json.Unmarshal(raw, &ticker) == nil {
			prices[ticker.InstID] = ticker.Last
		}
	}
	return prices, nil
}

func (c *Client) signRequest(timestamp, method, requestPath, body string) string {
	preSign := timestamp + method + requestPath + body
	mac := hmac.New(sha256.New, []byte(c.secretKey))
	mac.Write([]byte(preSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (c *Client) doSignedRequest(ctx context.Context, method, path string, params url.Values) ([]byte, error) {
	queryPath := path
	if params != nil && len(params) > 0 {
		queryPath = path + "?" + params.Encode()
	}
	return c.doRequest(ctx, method, queryPath, "", nil)
}

func (c *Client) doSignedRequestWithBody(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	return c.doRequest(ctx, method, path, string(body), body)
}

func (c *Client) doRequest(ctx context.Context, method, path, bodyStr string, bodyBytes []byte) (result []byte, retErr error) {
	reqURL := c.baseURL + path

	var body io.Reader
	if bodyBytes != nil {
		body = strings.NewReader(string(bodyBytes))
	}

	req, err := http.NewRequestWithContext(ctx, method, reqURL, body)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	timestamp := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	signature := c.signRequest(timestamp, method, path, bodyStr)

	req.Header.Set("OK-ACCESS-KEY", c.apiKey)
	req.Header.Set("OK-ACCESS-SIGN", signature)
	req.Header.Set("OK-ACCESS-TIMESTAMP", timestamp)
	req.Header.Set("OK-ACCESS-PASSPHRASE", c.passphrase)
	req.Header.Set("Content-Type", "application/json")

	if c.isDemo {
		req.Header.Set("x-simulated-trading", "1")
	}

	started := time.Now()
	status := 0
	defer func() {
		logErr := retErr
		if logErr == nil {
			logErr = okxBusinessErr(result)
		}
		runtimelog.RecordRequest(ctx, runtimelog.Request{
			Exchange: string(models.ExchangeOKX), Account: c.account, Method: method, Path: path,
			Status: status, Err: logErr, Elapsed: time.Since(started),
		})
	}()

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
		slog.Warn("OKX API non-200 response", "status", resp.StatusCode, "body", string(respData))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}

	return respData, nil
}

func (c *Client) toOrderInfo(o okxOrderDetail) models.OrderInfoData {
	cTime, _ := strconv.ParseInt(o.CTime, 10, 64)
	uTime, _ := strconv.ParseInt(o.UTime, 10, 64)
	leverage, _ := strconv.Atoi(o.Lever)

	return models.OrderInfoData{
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

		Market:   okxInstTypeToMarket(o.InstType),
		Category: models.OrderCategoryNormal,
	}
}

func mapOrderSide(side models.OrderSide) string {
	switch side {
	case models.OrderSideBuy:
		return "buy"
	case models.OrderSideSell:
		return "sell"
	default:
		return string(side)
	}
}

func mapOrderType(t models.OrderType) string {
	switch t {
	case models.OrderTypeMarket:
		return "market"
	case models.OrderTypeLimit:
		return "limit"
	case models.OrderTypeStopLimit:
		return "trigger"
	case models.OrderTypeStopMarket:
		return "trigger"
	default:
		return string(t)
	}
}

func parseOrderSide(s string) models.OrderSide {
	switch strings.ToLower(s) {
	case "buy":
		return models.OrderSideBuy
	case "sell":
		return models.OrderSideSell
	default:
		return models.OrderSide(s)
	}
}

func parseOrderType(s string) models.OrderType {
	switch strings.ToLower(s) {
	case "market":
		return models.OrderTypeMarket
	case "limit":
		return models.OrderTypeLimit
	case "trigger":
		return models.OrderTypeStopLimit
	default:
		return models.OrderType(s)
	}
}

func parseOrderStatus(s string) models.OrderStatus {
	switch strings.ToLower(s) {
	case "live":
		return models.OrderStatusNew
	case "partially_filled":
		return models.OrderStatusPartiallyFilled
	case "filled":
		return models.OrderStatusFilled
	case "canceled":
		return models.OrderStatusCanceled
	default:
		return models.OrderStatus(s)
	}
}

func parsePositionSide(s string) models.PositionSide {
	switch strings.ToLower(s) {
	case "long":
		return models.PositionSideLong
	case "short":
		return models.PositionSideShort
	case "net":
		return models.PositionSideBoth
	default:
		return models.PositionSide(s)
	}
}

func safeParseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

type okxResponse struct {
	Code string                   `json:"code"`
	Msg  string                   `json:"msg"`
	Data []map[string]interface{} `json:"data"`
}

type okxAccountBalance struct {
	TotalEq string `json:"totalEq"`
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

type okxFundingBalance struct {
	Ccy       string `json:"ccy"`
	Bal       string `json:"bal"`
	AvailBal  string `json:"availBal"`
	FrozenBal string `json:"frozenBal"`
}

type okxPosition struct {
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

type okxOrderResp struct {
	OrdID string `json:"ordId"`
	SCode string `json:"sCode"`
	SMsg  string `json:"sMsg"`
}

type okxOrderDetail struct {
	InstType   string `json:"instType"`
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

func okxBusinessErr(data []byte) error {
	var head struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(data, &head); err != nil || head.Code == "" || head.Code == "0" {
		return nil
	}
	return fmt.Errorf("[%s] %s", head.Code, head.Msg)
}
