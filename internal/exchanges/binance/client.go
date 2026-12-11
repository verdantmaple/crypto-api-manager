package binance

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

const (
	spotBaseURL       = "https://api.binance.com"
	futuresBaseURL    = "https://fapi.binance.com"
	spotTestnetURL    = "https://testnet.binance.vision"
	futuresTestnetURL = "https://testnet.binancefuture.com"
	defaultRecvWindow = "5000"
	defaultTimeout    = 15 * time.Second
)

type Client struct {
	apiKey    string
	secretKey string

	edKey ed25519.PrivateKey

	httpClient *http.Client

	wsTransport *http.Transport
	spotURL     string
	futuresURL  string

	egress string

	account string
}

func NewClient(cfg models.ExchangeConfig) (*Client, error) {
	c := &Client{
		apiKey:     cfg.APIKey,
		secretKey:  cfg.SecretKey,
		spotURL:    spotBaseURL,
		futuresURL: futuresBaseURL,
		egress:     cfg.ProxyURL,
		account:    cfg.AccountLabel,
	}

	if cfg.Testnet {
		c.spotURL = spotTestnetURL
		c.futuresURL = futuresTestnetURL
	}

	if strings.Contains(cfg.SecretKey, "PRIVATE KEY") {
		edKey, err := ParseEd25519PrivateKeyPEM(cfg.SecretKey)
		if err != nil {
			return nil, fmt.Errorf("币安私钥无法用于签名: %w", err)
		}
		c.edKey = edKey
	}

	restTransport, err := sharedRESTTransport(cfg.ProxyURL)
	if err != nil {
		return nil, fmt.Errorf("无效的代理地址: %w", err)
	}
	wsTransport, err := newWSDialTransport(cfg.ProxyURL)
	if err != nil {
		return nil, fmt.Errorf("无效的代理地址: %w", err)
	}
	c.wsTransport = wsTransport

	c.httpClient = &http.Client{
		Transport: restTransport,
		Timeout:   defaultTimeout,
	}

	return c, nil
}

func (c *Client) GetName() models.Exchange {
	return models.ExchangeBinance
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/ping", nil, false)
	return err
}

func (c *Client) Close() error {
	if c.wsTransport != nil {
		c.wsTransport.CloseIdleConnections()
	}
	return nil
}

func (c *Client) wsDialHTTPClient() *http.Client {
	if c.wsTransport != nil {
		return &http.Client{Transport: c.wsTransport}
	}
	if c.httpClient != nil {
		if t, ok := c.httpClient.Transport.(*http.Transport); ok && t != nil {
			return &http.Client{Transport: t}
		}
	}
	return nil
}

func (c *Client) GetBalance(ctx context.Context) ([]models.SpotAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/account", nil)
	if err != nil {
		return nil, fmt.Errorf("获取现货余额失败: %w", err)
	}

	var resp binanceAccountResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析现货余额失败: %w", err)
	}

	prices, _ := c.GetPrices(ctx)

	toUSDT := func(asset string, amount float64) float64 {
		if amount <= 0 {
			return 0
		}
		upper := strings.ToUpper(asset)
		switch upper {
		case "USDT", "USDC", "BUSD", "FDUSD", "TUSD", "USDP", "USD":
			return amount
		}
		if p, ok := prices[upper+"USDT"]; ok {
			return amount * safeParseFloat(p)
		}
		if p, ok := prices["USDT"+upper]; ok {
			denom := safeParseFloat(p)
			if denom > 0 {
				return amount / denom
			}
		}
		return 0
	}

	var assets []models.SpotAsset
	for _, b := range resp.Balances {
		free := safeParseFloat(b.Free)
		locked := safeParseFloat(b.Locked)
		if free == 0 && locked == 0 {
			continue
		}
		assets = append(assets, models.SpotAsset{
			Exchange: models.ExchangeBinance,
			Asset:    b.Asset,
			Free:     b.Free,
			Locked:   b.Locked,
			Total:    formatFloat(free + locked),
			USDValue: formatFloat(toUSDT(b.Asset, free+locked)),
		})
	}
	return assets, nil
}

func (c *Client) GetFuturesBalance(ctx context.Context) ([]models.FuturesAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v2/balance", nil)
	if err != nil {
		return nil, fmt.Errorf("获取合约余额失败: %w", err)
	}

	var resp []binanceFuturesBalanceResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析合约余额失败: %w", err)
	}

	var assets []models.FuturesAsset
	for _, b := range resp {
		balance := safeParseFloat(b.Balance)
		if balance == 0 {
			continue
		}
		assets = append(assets, models.FuturesAsset{
			Exchange:         models.ExchangeBinance,
			Asset:            b.Asset,
			WalletBalance:    b.Balance,
			UnrealizedProfit: b.CrossUnPnl,
			MarginBalance:    formatFloat(safeParseFloat(b.Balance) + safeParseFloat(b.CrossUnPnl)),
			AvailableBalance: b.AvailableBalance,
			UsedMargin:       formatFloat(safeParseFloat(b.Balance) - safeParseFloat(b.AvailableBalance)),
			TotalEquity:      formatFloat(safeParseFloat(b.Balance) + safeParseFloat(b.CrossUnPnl)),
		})
	}
	return assets, nil
}

func (c *Client) GetFundingBalance(ctx context.Context) ([]models.FundingAsset, error) {
	data, err := c.doSignedRequest(ctx, http.MethodPost, c.spotURL, "/sapi/v1/asset/get-funding-asset", nil)
	if err != nil {

		slog.Debug("failed to get funding account balance (permission may be missing)", "error", err)
		return nil, nil
	}

	var resp []binanceFundingAssetResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析资金账户余额失败: %w", err)
	}

	var assets []models.FundingAsset
	for _, b := range resp {
		free := safeParseFloat(b.Free)
		locked := safeParseFloat(b.Locked)
		frozen := safeParseFloat(b.Freeze)
		total := free + locked + frozen
		if total == 0 {
			continue
		}
		assets = append(assets, models.FundingAsset{
			Exchange: models.ExchangeBinance,
			Asset:    b.Asset,
			Balance:  formatFloat(free),
			Frozen:   formatFloat(locked + frozen),
			Total:    formatFloat(total),
			USDValue: b.BtcValuation,
		})
	}
	return assets, nil
}

func (c *Client) GetPositions(ctx context.Context) ([]models.Position, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v2/positionRisk", nil)
	if err != nil {
		return nil, fmt.Errorf("获取持仓信息失败: %w", err)
	}

	var resp []binancePositionResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析持仓信息失败: %w", err)
	}

	var positions []models.Position
	for _, p := range resp {
		posAmt := safeParseFloat(p.PositionAmt)
		if posAmt == 0 {
			continue
		}

		side := models.PositionSideLong
		if posAmt < 0 {
			side = models.PositionSideShort
		}

		leverage, _ := strconv.Atoi(p.Leverage)

		positions = append(positions, models.Position{
			Exchange:      models.ExchangeBinance,
			Symbol:        p.Symbol,
			Side:          side,
			Size:          p.PositionAmt,
			EntryPrice:    p.EntryPrice,
			MarkPrice:     p.MarkPrice,
			LiqPrice:      p.LiquidationPrice,
			UnrealizedPnL: p.UnRealizedProfit,
			Leverage:      leverage,
			MarginType:    strings.ToLower(p.MarginType),
			Notional:      p.Notional,
		})
	}
	return positions, nil
}

func (c *Client) SpotOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {
	params := url.Values{}
	params.Set("symbol", req.Symbol)
	params.Set("side", mapOrderSide(req.Side))
	params.Set("type", mapSpotOrderType(req.Type))
	params.Set("quantity", req.Quantity)

	if req.Type == models.OrderTypeLimit {
		params.Set("price", req.Price)
		tif := req.TimeInForce
		if tif == "" {
			tif = "GTC"
		}
		params.Set("timeInForce", tif)
	}

	data, err := c.doSignedRequest(ctx, http.MethodPost, c.spotURL, "/api/v3/order", params)
	if err != nil {
		return nil, fmt.Errorf("现货下单失败: %w", err)
	}

	var resp binanceOrderResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析下单响应失败: %w", err)
	}

	return &models.OrderResponse{
		OrderID:     strconv.FormatInt(resp.OrderID, 10),
		Symbol:      resp.Symbol,
		Side:        parseOrderSide(resp.Side),
		Type:        parseOrderType(resp.Type),
		Price:       resp.Price,
		Quantity:    resp.OrigQty,
		Status:      parseOrderStatus(resp.Status),
		FilledQty:   resp.ExecutedQty,
		AvgPrice:    resp.AvgPrice,
		CreatedTime: resp.TransactTime,
	}, nil
}

func (c *Client) CancelSpotOrder(ctx context.Context, symbol string, orderID string) error {
	params := url.Values{}
	params.Set("symbol", symbol)
	params.Set("orderId", orderID)

	_, err := c.doSignedRequest(ctx, http.MethodDelete, c.spotURL, "/api/v3/order", params)
	if err != nil {
		return fmt.Errorf("取消现货订单失败: %w", err)
	}
	return nil
}

func (c *Client) FuturesOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error) {
	params := buildFuturesOrderParams(req)
	reduceOnlyRemoved := false

	if params.Get("positionSide") != "" {
		dual, modeErr := c.getDualSidePosition(ctx)
		if modeErr != nil {
			slog.Warn("binance: query position mode failed, fall back to retry logic", "error", modeErr)
		} else if dual {

			if params.Get("reduceOnly") != "" {
				params.Del("reduceOnly")
				reduceOnlyRemoved = true
			}
		} else {

			params.Del("positionSide")
		}
	}

	data, err := c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/order", params)
	if err != nil && req.ReduceOnly && params.Get("reduceOnly") == "true" && isReduceOnlyNotRequiredErr(err) {

		params.Del("reduceOnly")
		reduceOnlyRemoved = true
		data, err = c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/order", params)
	}
	if err != nil && params.Get("positionSide") != "" && (isPositionSideMismatchErr(err) || isReduceOnlyRejectedErr(err)) {

		params.Del("positionSide")
		if req.ReduceOnly && !reduceOnlyRemoved {
			params.Set("reduceOnly", "true")
		}
		data, err = c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/order", params)
	}
	if err != nil {
		return nil, fmt.Errorf("合约下单失败: %w", err)
	}

	var resp binanceOrderResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析下单响应失败: %w", err)
	}

	return &models.OrderResponse{
		OrderID:     strconv.FormatInt(resp.OrderID, 10),
		Symbol:      resp.Symbol,
		Side:        parseOrderSide(resp.Side),
		Type:        parseOrderType(resp.Type),
		Price:       resp.Price,
		Quantity:    resp.OrigQty,
		Status:      parseOrderStatus(resp.Status),
		FilledQty:   resp.ExecutedQty,
		AvgPrice:    resp.AvgPrice,
		CreatedTime: resp.UpdateTime,
	}, nil
}

func buildFuturesOrderParams(req models.OrderRequest) url.Values {
	params := url.Values{}
	params.Set("symbol", req.Symbol)
	params.Set("side", mapOrderSide(req.Side))
	params.Set("type", mapFuturesOrderType(req.Type))
	params.Set("quantity", req.Quantity)

	if req.PositionSide != "" {
		params.Set("positionSide", strings.ToUpper(string(req.PositionSide)))
	}
	if req.ReduceOnly {
		params.Set("reduceOnly", "true")
	}
	if req.Type == models.OrderTypeLimit {
		params.Set("price", req.Price)
		tif := req.TimeInForce
		if tif == "" {
			tif = "GTC"
		}
		params.Set("timeInForce", tif)
	}
	if req.StopPrice != "" && (req.Type == models.OrderTypeStopLimit || req.Type == models.OrderTypeStopMarket) {
		params.Set("stopPrice", req.StopPrice)
	}

	return params
}

func isReduceOnlyNotRequiredErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "[-1106]") && strings.Contains(msg, "reduceonly") && strings.Contains(msg, "not required")
}

func isReduceOnlyRejectedErr(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "[-2022]")
}

func (c *Client) getDualSidePosition(ctx context.Context) (bool, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/positionSide/dual", nil)
	if err != nil {
		return false, fmt.Errorf("查询持仓模式失败: %w", err)
	}
	var resp struct {
		DualSidePosition bool `json:"dualSidePosition"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return false, fmt.Errorf("解析持仓模式失败: %w", err)
	}
	return resp.DualSidePosition, nil
}

func isPositionSideMismatchErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "[-4061]") ||
		(strings.Contains(msg, "position side") && strings.Contains(msg, "does not match"))
}
func (c *Client) CancelFuturesOrder(ctx context.Context, symbol string, orderID string) error {
	params := url.Values{}
	params.Set("symbol", symbol)
	params.Set("orderId", orderID)

	_, err := c.doSignedRequest(ctx, http.MethodDelete, c.futuresURL, "/fapi/v1/order", params)
	if err != nil {
		return fmt.Errorf("取消合约订单失败: %w", err)
	}
	return nil
}

func (c *Client) GetOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	var allOrders []models.OrderInfoData

	fOrders, err := c.GetFuturesOpenOrders(ctx, symbol)
	if err != nil {
		if !isBinancePermissionErr(err) {
			return nil, err
		}
		slog.Warn("Failed to get futures open orders", "error", err)
	} else {
		allOrders = append(allOrders, fOrders...)
	}

	sOrders, err := c.getSpotOpenOrders(ctx, symbol)
	if err != nil {
		if !isBinancePermissionErr(err) {
			return nil, err
		}
		slog.Warn("Failed to get spot open orders", "error", err)
	} else {
		allOrders = append(allOrders, sOrders...)
	}

	return allOrders, nil
}

func (c *Client) GetFuturesOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	params := url.Values{}
	if symbol != "" {
		params.Set("symbol", symbol)
	}
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/openOrders", params)
	if err != nil {
		return nil, fmt.Errorf("查询合约挂单失败: %w", err)
	}
	var rawOrders []binanceOrderDetailResp
	if err := json.Unmarshal(data, &rawOrders); err != nil {
		return nil, fmt.Errorf("解析合约挂单失败: %w", err)
	}
	orders := make([]models.OrderInfoData, 0, len(rawOrders))
	for _, o := range rawOrders {
		info := c.toOrderInfo(o)

		markOpenOrderCategory(&info, o, "futures")
		orders = append(orders, info)
	}
	return orders, nil
}

func (c *Client) getSpotOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	params := url.Values{}
	if symbol != "" {
		params.Set("symbol", symbol)
	}
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/openOrders", params)
	if err != nil {
		return nil, fmt.Errorf("查询现货挂单失败: %w", err)
	}
	var rawOrders []binanceOrderDetailResp
	if err := json.Unmarshal(data, &rawOrders); err != nil {
		return nil, fmt.Errorf("解析现货挂单失败: %w", err)
	}
	orders := make([]models.OrderInfoData, 0, len(rawOrders))
	for _, o := range rawOrders {
		info := c.toOrderInfo(o)

		markOpenOrderCategory(&info, o, "spot")
		orders = append(orders, info)
	}
	return orders, nil
}

func isBinancePermissionErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "[-2015]") || strings.Contains(err.Error(), "[-1121]")
}

func markOpenOrderCategory(info *models.OrderInfoData, o binanceOrderDetailResp, market string) {
	info.Market = market
	info.Category = classifyBinanceOrder(o.Type, o.Side, o.PositionSide, o.ReduceOnly, false)
	if info.Category != models.OrderCategoryNormal && o.StopPrice != "" && !isZeroNumberText(o.StopPrice) {
		info.TriggerPrice = o.StopPrice
		fillTpSlPrice(info)
	}
}

func (c *Client) GetOrderHistory(ctx context.Context, market string, symbol string, startTime int64, endTime int64, limit int) ([]models.OrderInfoData, error) {
	if symbol == "" {
		return nil, fmt.Errorf("查询订单历史需要指定交易对")
	}

	if market == "" {
		market = "futures"
	}

	params := url.Values{}
	params.Set("symbol", symbol)
	if startTime > 0 {
		params.Set("startTime", strconv.FormatInt(startTime, 10))
	}
	if endTime > 0 {
		params.Set("endTime", strconv.FormatInt(endTime, 10))
	}
	if limit > 0 {
		params.Set("limit", strconv.Itoa(limit))
	} else {
		params.Set("limit", "200")
	}

	var (
		baseURL string
		path    string
	)
	switch strings.ToLower(market) {
	case "spot":
		baseURL = c.spotURL
		path = "/api/v3/allOrders"
	case "futures":
		baseURL = c.futuresURL
		path = "/fapi/v1/allOrders"
	default:
		return nil, fmt.Errorf("不支持的市场类型: %s", market)
	}

	data, err := c.doSignedRequest(ctx, http.MethodGet, baseURL, path, params)
	if err != nil {
		return nil, fmt.Errorf("查询订单历史失败: %w", err)
	}

	var orders []binanceOrderDetailResp
	if err := json.Unmarshal(data, &orders); err != nil {
		return nil, fmt.Errorf("解析订单历史失败: %w", err)
	}

	var result []models.OrderInfoData
	for _, o := range orders {
		result = append(result, c.toOrderInfo(o))
	}
	return result, nil
}

func (c *Client) GetOrderDetail(ctx context.Context, symbol string, orderID string) (*models.OrderInfoData, error) {
	if symbol == "" {
		return nil, fmt.Errorf("查询订单详情需要指定交易对")
	}

	params := url.Values{}
	params.Set("symbol", symbol)
	params.Set("orderId", orderID)

	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/order", params)
	if err != nil {

		data, err = c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/order", params)
		if err != nil {
			return nil, fmt.Errorf("查询订单详情失败: %w", err)
		}
	}

	var order binanceOrderDetailResp
	if err := json.Unmarshal(data, &order); err != nil {
		return nil, fmt.Errorf("解析订单详情失败: %w", err)
	}

	info := c.toOrderInfo(order)
	return &info, nil
}

func (c *Client) GetPrice(ctx context.Context, symbol string) (string, error) {
	params := url.Values{}
	params.Set("symbol", symbol)

	data, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/ticker/price", params, false)
	if err != nil {

		data, err = c.doRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/ticker/price", params, false)
		if err != nil {
			return "", fmt.Errorf("获取价格失败: %w", err)
		}
	}

	var resp struct {
		Symbol string `json:"symbol"`
		Price  string `json:"price"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("解析价格失败: %w", err)
	}
	return resp.Price, nil
}

func (c *Client) GetPrices(ctx context.Context) (map[string]string, error) {
	data, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/ticker/price", nil, false)
	if err != nil {
		return nil, fmt.Errorf("failed to get all prices: %w", err)
	}

	var resp []struct {
		Symbol string `json:"symbol"`
		Price  string `json:"price"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析价格列表失败: %w", err)
	}

	prices := make(map[string]string, len(resp))
	for _, p := range resp {
		prices[p.Symbol] = p.Price
	}
	return prices, nil
}

func (c *Client) sign(params url.Values) string {
	if params == nil {
		params = url.Values{}
	}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))

	if params.Get("recvWindow") == "" {
		params.Set("recvWindow", defaultRecvWindow)
	}

	queryString := params.Encode()
	if c.edKey != nil {
		return queryString + "&signature=" + url.QueryEscape(SignEd25519Base64(c.edKey, queryString))
	}

	mac := hmac.New(sha256.New, []byte(c.secretKey))
	mac.Write([]byte(queryString))
	signature := hex.EncodeToString(mac.Sum(nil))

	return queryString + "&signature=" + signature
}

func (c *Client) doSignedRequest(ctx context.Context, method, baseURL, path string, params url.Values) ([]byte, error) {
	return c.doRequest(ctx, method, baseURL, path, params, true)
}

func (c *Client) doRequest(ctx context.Context, method, baseURL, path string, params url.Values, signed bool) ([]byte, error) {
	readOnly := signed && isReadOnlyRequest(method, path)
	if readOnly {
		if params == nil {
			params = url.Values{}
		}
		params.Set("recvWindow", queryRecvWindow)
	}

	data, err := c.doRequestOnce(ctx, method, baseURL, path, params, signed)
	if err != nil && readOnly && isRecvWindowExpired(err) && ctx.Err() == nil {

		data, err = c.doRequestOnce(ctx, method, baseURL, path, params, signed)
	}
	return data, err
}

const queryRecvWindow = "15000"

var readOnlyPOSTPaths = map[string]bool{
	"/sapi/v1/asset/get-funding-asset": true,
	"/sapi/v3/asset/getUserAsset":      true,
}

func isReadOnlyRequest(method, path string) bool {
	if method == http.MethodGet {
		return true
	}
	return method == http.MethodPost && readOnlyPOSTPaths[path]
}

func isRecvWindowExpired(err error) bool {
	var apiErr *binanceCodeError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Code == -1021 && strings.Contains(apiErr.Msg, "outside of the recvWindow")
}

type binanceCodeError struct {
	Code int
	Msg  string
}

func (e *binanceCodeError) Error() string {
	return fmt.Sprintf("Binance API 错误 [%d]: %s", e.Code, e.Msg)
}

func (c *Client) doRequestOnce(ctx context.Context, method, baseURL, path string, params url.Values, signed bool) (result []byte, retErr error) {

	if method == http.MethodGet {
		host := hostOf(baseURL)
		if weight := heavyRequestWeight(method, path, params); weight > 0 {
			if err := waitWeightBudget(ctx, c.egress, host, path, weight); err != nil {
				return nil, err
			}
		}
		release, err := acquireGETSlot(ctx, c.egress, host)
		if err != nil {
			return nil, fmt.Errorf("等待请求名额时取消: %w", err)
		}
		defer release()
	}

	var reqURL string
	var body io.Reader

	if signed {
		signedQuery := c.sign(params)
		if method == http.MethodGet || method == http.MethodDelete {
			reqURL = fmt.Sprintf("%s%s?%s", baseURL, path, signedQuery)
		} else {
			reqURL = fmt.Sprintf("%s%s", baseURL, path)
			body = strings.NewReader(signedQuery)
		}
	} else {
		if params != nil && len(params) > 0 {
			reqURL = fmt.Sprintf("%s%s?%s", baseURL, path, params.Encode())
		} else {
			reqURL = fmt.Sprintf("%s%s", baseURL, path)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, reqURL, body)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	req.Header.Set("X-MBX-APIKEY", c.apiKey)
	if method == http.MethodPost || method == http.MethodPut {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	if err := checkRateLimit(c.egress, req); err != nil {
		return nil, err
	}

	started := time.Now()
	var resp *http.Response
	defer func() { c.logRequest(ctx, method, path, resp, started, retErr) }()

	resp, err = c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr binanceAPIError
		parsed := json.Unmarshal(respData, &apiErr) == nil

		if limitErr := recordRateLimit(c.egress, req, resp, apiErr.Code, apiErr.Msg); limitErr != nil {
			return nil, limitErr
		}
		if parsed && apiErr.Code != 0 {
			return nil, &binanceCodeError{Code: apiErr.Code, Msg: apiErr.Msg}
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}

	return respData, nil
}

func (c *Client) toOrderInfo(o binanceOrderDetailResp) models.OrderInfoData {
	leverage := 0
	if o.Leverage != "" {
		leverage, _ = strconv.Atoi(o.Leverage)
	}

	return models.OrderInfoData{
		OrderID:      strconv.FormatInt(o.OrderID, 10),
		Symbol:       o.Symbol,
		Side:         parseOrderSide(o.Side),
		Type:         parseOrderType(o.Type),
		PositionSide: parsePositionSide(o.PositionSide),
		Price:        o.Price,
		Quantity:     o.OrigQty,
		FilledQty:    o.ExecutedQty,
		AvgPrice:     o.AvgPrice,
		Status:       parseOrderStatus(o.Status),
		StopPrice:    o.StopPrice,
		ReduceOnly:   o.ReduceOnly,
		Leverage:     leverage,
		CreatedTime:  o.Time,
		UpdatedTime:  o.UpdateTime,
	}
}

func mapOrderSide(side models.OrderSide) string {
	switch side {
	case models.OrderSideBuy:
		return "BUY"
	case models.OrderSideSell:
		return "SELL"
	default:
		return strings.ToUpper(string(side))
	}
}

func mapSpotOrderType(t models.OrderType) string {
	switch t {
	case models.OrderTypeMarket:
		return "MARKET"
	case models.OrderTypeLimit:
		return "LIMIT"
	case models.OrderTypeStopLimit:
		return "STOP_LOSS_LIMIT"
	case models.OrderTypeStopMarket:
		return "STOP_LOSS"
	default:
		return strings.ToUpper(string(t))
	}
}

func mapFuturesOrderType(t models.OrderType) string {
	switch t {
	case models.OrderTypeMarket:
		return "MARKET"
	case models.OrderTypeLimit:
		return "LIMIT"
	case models.OrderTypeStopLimit:
		return "STOP"
	case models.OrderTypeStopMarket:
		return "STOP_MARKET"
	default:
		return strings.ToUpper(string(t))
	}
}

func parseOrderSide(s string) models.OrderSide {
	switch strings.ToUpper(s) {
	case "BUY":
		return models.OrderSideBuy
	case "SELL":
		return models.OrderSideSell
	default:
		return models.OrderSide(strings.ToLower(s))
	}
}

func parseOrderType(s string) models.OrderType {
	switch strings.ToUpper(s) {
	case "MARKET":
		return models.OrderTypeMarket
	case "LIMIT":
		return models.OrderTypeLimit
	case "STOP", "STOP_LOSS_LIMIT":
		return models.OrderTypeStopLimit
	case "STOP_MARKET", "STOP_LOSS":
		return models.OrderTypeStopMarket
	default:
		return models.OrderType(strings.ToLower(s))
	}
}

func parseOrderStatus(s string) models.OrderStatus {
	switch strings.ToUpper(s) {
	case "NEW":
		return models.OrderStatusNew
	case "PARTIALLY_FILLED":
		return models.OrderStatusPartiallyFilled
	case "FILLED":
		return models.OrderStatusFilled
	case "CANCELED":
		return models.OrderStatusCanceled
	case "REJECTED":
		return models.OrderStatusRejected
	case "EXPIRED":
		return models.OrderStatusExpired
	default:
		return models.OrderStatus(strings.ToLower(s))
	}
}

func parsePositionSide(s string) models.PositionSide {
	switch strings.ToUpper(s) {
	case "LONG":
		return models.PositionSideLong
	case "SHORT":
		return models.PositionSideShort
	case "BOTH":
		return models.PositionSideBoth
	default:
		return models.PositionSide(strings.ToLower(s))
	}
}

func safeParseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

type binanceAPIError struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

type binanceAccountResp struct {
	Balances []struct {
		Asset  string `json:"asset"`
		Free   string `json:"free"`
		Locked string `json:"locked"`
	} `json:"balances"`
}

type binanceFuturesBalanceResp struct {
	Asset            string `json:"asset"`
	Balance          string `json:"balance"`
	CrossUnPnl       string `json:"crossUnPnl"`
	AvailableBalance string `json:"availableBalance"`
}

type binanceFundingAssetResp struct {
	Asset        string `json:"asset"`
	Free         string `json:"free"`
	Locked       string `json:"locked"`
	Freeze       string `json:"freeze"`
	Withdrawing  string `json:"withdrawing"`
	BtcValuation string `json:"btcValuation"`
}

type binancePositionResp struct {
	Symbol           string `json:"symbol"`
	PositionAmt      string `json:"positionAmt"`
	EntryPrice       string `json:"entryPrice"`
	MarkPrice        string `json:"markPrice"`
	UnRealizedProfit string `json:"unRealizedProfit"`
	LiquidationPrice string `json:"liquidationPrice"`
	Leverage         string `json:"leverage"`
	MarginType       string `json:"marginType"`
	PositionSide     string `json:"positionSide"`
	Notional         string `json:"notional"`
}

type binanceOrderResp struct {
	OrderID      int64  `json:"orderId"`
	Symbol       string `json:"symbol"`
	Side         string `json:"side"`
	Type         string `json:"type"`
	Price        string `json:"price"`
	OrigQty      string `json:"origQty"`
	ExecutedQty  string `json:"executedQty"`
	AvgPrice     string `json:"avgPrice"`
	Status       string `json:"status"`
	TransactTime int64  `json:"transactTime"`
	UpdateTime   int64  `json:"updateTime"`
}

type binanceOrderDetailResp struct {
	OrderID      int64  `json:"orderId"`
	Symbol       string `json:"symbol"`
	Side         string `json:"side"`
	Type         string `json:"type"`
	PositionSide string `json:"positionSide"`
	Price        string `json:"price"`
	OrigQty      string `json:"origQty"`
	ExecutedQty  string `json:"executedQty"`
	AvgPrice     string `json:"avgPrice"`
	Status       string `json:"status"`
	StopPrice    string `json:"stopPrice"`
	ReduceOnly   bool   `json:"reduceOnly"`
	Leverage     string `json:"leverage"`
	Time         int64  `json:"time"`
	UpdateTime   int64  `json:"updateTime"`
}
