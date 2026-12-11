package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/crypto-manager/internal/models"
)

type binanceUserTradeResp struct {
	ID              int64  `json:"id"`
	OrderID         int64  `json:"orderId"`
	Symbol          string `json:"symbol"`
	Side            string `json:"side"`
	PositionSide    string `json:"positionSide"`
	Price           string `json:"price"`
	Qty             string `json:"qty"`
	QuoteQty        string `json:"quoteQty"`
	RealizedPnl     string `json:"realizedPnl"`
	Commission      string `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	Maker           bool   `json:"maker"`
	Time            int64  `json:"time"`
}

type binanceIncomeResp struct {
	Symbol     string          `json:"symbol"`
	IncomeType string          `json:"incomeType"`
	Income     string          `json:"income"`
	Asset      string          `json:"asset"`
	Info       string          `json:"info"`
	Time       int64           `json:"time"`
	TranID     json.RawMessage `json:"tranId"`
	TradeID    json.RawMessage `json:"tradeId"`
}

func normalizeHistoryLimit(limit int) int {
	if limit <= 0 || limit > 1000 {
		return 1000
	}
	return limit
}

func (c *Client) GetFuturesUserTrades(ctx context.Context, symbol string, startTime int64, endTime int64, limit int) ([]models.FuturesUserTradeData, error) {
	if strings.TrimSpace(symbol) == "" {
		return nil, fmt.Errorf("查询合约成交需要指定交易对")
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	if startTime > 0 {
		params.Set("startTime", strconv.FormatInt(startTime, 10))
	}
	if endTime > 0 {
		params.Set("endTime", strconv.FormatInt(endTime, 10))
	}
	params.Set("limit", strconv.Itoa(normalizeHistoryLimit(limit)))
	return c.fetchUserTrades(ctx, params)
}

func (c *Client) GetFuturesUserTradesFromID(ctx context.Context, symbol string, fromID int64, limit int) ([]models.FuturesUserTradeData, error) {
	if strings.TrimSpace(symbol) == "" {
		return nil, fmt.Errorf("查询合约成交需要指定交易对")
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	params.Set("fromId", strconv.FormatInt(fromID, 10))
	params.Set("limit", strconv.Itoa(normalizeHistoryLimit(limit)))
	return c.fetchUserTrades(ctx, params)
}

func (c *Client) fetchUserTrades(ctx context.Context, params url.Values) ([]models.FuturesUserTradeData, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/userTrades", params)
	if err != nil {
		return nil, fmt.Errorf("查询合约成交失败: %w", err)
	}
	var resp []binanceUserTradeResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析合约成交失败: %w", err)
	}
	result := make([]models.FuturesUserTradeData, 0, len(resp))
	for _, t := range resp {
		result = append(result, models.FuturesUserTradeData{
			Symbol:          t.Symbol,
			TradeID:         t.ID,
			OrderID:         strconv.FormatInt(t.OrderID, 10),
			Side:            strings.ToUpper(t.Side),
			PositionSide:    strings.ToUpper(t.PositionSide),
			Price:           t.Price,
			Qty:             t.Qty,
			QuoteQty:        t.QuoteQty,
			RealizedPnl:     t.RealizedPnl,
			Commission:      t.Commission,
			CommissionAsset: t.CommissionAsset,
			Maker:           t.Maker,
			Time:            t.Time,
		})
	}
	return result, nil
}

func (c *Client) GetFuturesIncomeHistory(ctx context.Context, startTime int64, endTime int64, limit int) ([]models.FuturesIncomeData, error) {
	params := url.Values{}
	if startTime > 0 {
		params.Set("startTime", strconv.FormatInt(startTime, 10))
	}
	if endTime > 0 {
		params.Set("endTime", strconv.FormatInt(endTime, 10))
	}
	params.Set("limit", strconv.Itoa(normalizeHistoryLimit(limit)))

	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/income", params)
	if err != nil {
		return nil, fmt.Errorf("查询合约资金流水失败: %w", err)
	}
	var resp []binanceIncomeResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析合约资金流水失败: %w", err)
	}
	result := make([]models.FuturesIncomeData, 0, len(resp))
	for _, r := range resp {
		result = append(result, models.FuturesIncomeData{
			Symbol:     r.Symbol,
			IncomeType: strings.ToUpper(r.IncomeType),
			Income:     r.Income,
			Asset:      r.Asset,
			Info:       r.Info,
			TranID:     rawIDText(r.TranID),
			TradeID:    rawIDText(r.TradeID),
			Time:       r.Time,
		})
	}
	return result, nil
}

func rawIDText(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}

	if strings.HasPrefix(text, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return ""
		}
		return strings.TrimSpace(s)
	}

	return text
}

type binanceFuturesOrderResp struct {
	OrderID                 int64  `json:"orderId"`
	ClientOrderID           string `json:"clientOrderId"`
	Symbol                  string `json:"symbol"`
	Side                    string `json:"side"`
	PositionSide            string `json:"positionSide"`
	Type                    string `json:"type"`
	OrigType                string `json:"origType"`
	Status                  string `json:"status"`
	TimeInForce             string `json:"timeInForce"`
	Price                   string `json:"price"`
	AvgPrice                string `json:"avgPrice"`
	OrigQty                 string `json:"origQty"`
	ExecutedQty             string `json:"executedQty"`
	CumQuote                string `json:"cumQuote"`
	StopPrice               string `json:"stopPrice"`
	ReduceOnly              bool   `json:"reduceOnly"`
	ClosePosition           bool   `json:"closePosition"`
	WorkingType             string `json:"workingType"`
	PriceProtect            bool   `json:"priceProtect"`
	ActivatePrice           string `json:"activatePrice"`
	PriceRate               string `json:"priceRate"`
	PriceMatch              string `json:"priceMatch"`
	SelfTradePreventionMode string `json:"selfTradePreventionMode"`
	GoodTillDate            int64  `json:"goodTillDate"`
	Time                    int64  `json:"time"`
	UpdateTime              int64  `json:"updateTime"`
}

func (c *Client) GetFuturesOrderDetail(ctx context.Context, symbol string, orderID string) (*models.FuturesOrderDetail, error) {
	if strings.TrimSpace(symbol) == "" || strings.TrimSpace(orderID) == "" {
		return nil, fmt.Errorf("查询订单需要交易对和订单号")
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	params.Set("orderId", strings.TrimSpace(orderID))

	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/order", params)
	if err != nil {
		return nil, fmt.Errorf("查询合约订单失败: %w", err)
	}
	var o binanceFuturesOrderResp
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("解析合约订单失败: %w", err)
	}
	return &models.FuturesOrderDetail{
		Symbol:                  o.Symbol,
		OrderID:                 strconv.FormatInt(o.OrderID, 10),
		ClientOrderID:           o.ClientOrderID,
		Side:                    strings.ToUpper(o.Side),
		PositionSide:            strings.ToUpper(o.PositionSide),
		Type:                    o.Type,
		OrigType:                o.OrigType,
		Status:                  o.Status,
		TimeInForce:             o.TimeInForce,
		Price:                   o.Price,
		AvgPrice:                o.AvgPrice,
		OrigQty:                 o.OrigQty,
		ExecutedQty:             o.ExecutedQty,
		CumQuote:                o.CumQuote,
		StopPrice:               o.StopPrice,
		ReduceOnly:              o.ReduceOnly,
		ClosePosition:           o.ClosePosition,
		WorkingType:             o.WorkingType,
		PriceProtect:            o.PriceProtect,
		ActivatePrice:           o.ActivatePrice,
		PriceRate:               o.PriceRate,
		PriceMatch:              o.PriceMatch,
		SelfTradePreventionMode: o.SelfTradePreventionMode,
		GoodTillDate:            o.GoodTillDate,
		Time:                    o.Time,
		UpdateTime:              o.UpdateTime,
	}, nil
}

func (c *Client) GetFuturesOrderTrades(ctx context.Context, symbol string, orderID string) ([]models.FuturesUserTradeData, error) {
	if strings.TrimSpace(symbol) == "" || strings.TrimSpace(orderID) == "" {
		return nil, fmt.Errorf("查询订单成交需要交易对和订单号")
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	params.Set("orderId", strings.TrimSpace(orderID))
	params.Set("limit", "1000")
	return c.fetchUserTrades(ctx, params)
}

func (c *Client) GetFuturesPositionSnapshots(ctx context.Context) ([]models.HistoryPositionSnapshot, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v2/positionRisk", nil)
	if err != nil {
		return nil, fmt.Errorf("获取持仓信息失败: %w", err)
	}
	var resp []binancePositionResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析持仓信息失败: %w", err)
	}
	result := make([]models.HistoryPositionSnapshot, 0, 8)
	for _, p := range resp {

		if safeParseFloat(p.PositionAmt) == 0 {
			continue
		}
		result = append(result, models.HistoryPositionSnapshot{
			Symbol:       p.Symbol,
			PositionSide: strings.ToUpper(p.PositionSide),
			PositionAmt:  p.PositionAmt,
		})
	}
	return result, nil
}
