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

	"github.com/crypto-manager/internal/models"
)

type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(text, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			*f = ""
			return nil
		}
		*f = flexString(s)
		return nil
	}

	*f = flexString(text)
	return nil
}

type binanceAlgoOrderResp struct {
	AlgoID        int64      `json:"algoId"`
	ClientAlgoID  string     `json:"clientAlgoId"`
	AlgoType      string     `json:"algoType"`
	OrderType     string     `json:"orderType"`
	Symbol        string     `json:"symbol"`
	Side          string     `json:"side"`
	PositionSide  string     `json:"positionSide"`
	Quantity      flexString `json:"quantity"`
	AlgoStatus    string     `json:"algoStatus"`
	TriggerPrice  flexString `json:"triggerPrice"`
	Price         flexString `json:"price"`
	WorkingType   string     `json:"workingType"`
	ClosePosition bool       `json:"closePosition"`
	ReduceOnly    bool       `json:"reduceOnly"`
	ActivatePrice flexString `json:"activatePrice"`
	CallbackRate  flexString `json:"callbackRate"`
	CreateTime    int64      `json:"createTime"`
	UpdateTime    int64      `json:"updateTime"`
}

func (c *Client) GetOpenConditionalOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	rawOrders, err := c.fetchOpenAlgoOrdersRaw(ctx, symbol)
	if err != nil {
		return nil, err
	}

	orders := make([]models.OrderInfoData, 0, len(rawOrders))
	for _, o := range rawOrders {
		orders = append(orders, toAlgoOrderInfo(o))
	}
	return orders, nil
}

func (c *Client) fetchOpenAlgoOrdersRaw(ctx context.Context, symbol string) ([]binanceAlgoOrderResp, error) {
	params := url.Values{}
	if symbol != "" {
		params.Set("symbol", symbol)
	}

	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/openAlgoOrders", params)
	if err != nil {
		return nil, fmt.Errorf("查询合约条件单失败: %w", err)
	}

	var rawOrders []binanceAlgoOrderResp
	if err := json.Unmarshal(data, &rawOrders); err != nil {
		return nil, fmt.Errorf("解析合约条件单失败: %w", err)
	}
	return rawOrders, nil
}

func (c *Client) cancelAlgoOrderBy(ctx context.Context, paramName string, value string) error {
	params := url.Values{}
	params.Set(paramName, value)
	_, err := c.doSignedRequest(ctx, http.MethodDelete, c.futuresURL, "/fapi/v1/algoOrder", params)
	return err
}

func isBinanceUnknownOrderErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "[-2011]")
}

func (c *Client) CancelConditionalOrder(ctx context.Context, symbol string, orderID string) error {
	if _, err := strconv.ParseInt(orderID, 10, 64); err != nil {
		return fmt.Errorf("无效的条件单 ID: %s", orderID)
	}

	firstErr := c.cancelAlgoOrderBy(ctx, "algoId", orderID)
	if firstErr == nil {
		return nil
	}
	if !isBinanceUnknownOrderErr(firstErr) || symbol == "" {
		return fmt.Errorf("撤销合约条件单失败: %w", firstErr)
	}

	slog.Warn("Binance cancel algo order by algoId returned -2011, re-checking open algo orders",
		"symbol", symbol, "algoId", orderID)
	openOrders, queryErr := c.fetchOpenAlgoOrdersRaw(ctx, symbol)
	if queryErr != nil {
		return fmt.Errorf("撤销合约条件单失败: %w(复查条件单列表也失败: %v)", firstErr, queryErr)
	}

	for _, o := range openOrders {
		if strconv.FormatInt(o.AlgoID, 10) != orderID {
			continue
		}

		if o.ClientAlgoID == "" {
			slog.Warn("Binance algo order still open but has no clientAlgoId", "symbol", symbol, "algoId", orderID, "status", o.AlgoStatus)
			return fmt.Errorf("撤销合约条件单失败: %w(交易所仍显示这张单,状态 %s,且没有 clientAlgoId 可重试)", firstErr, o.AlgoStatus)
		}
		slog.Info("Retrying Binance cancel algo order by clientAlgoId", "symbol", symbol, "algoId", orderID,
			"clientAlgoId", o.ClientAlgoID, "status", o.AlgoStatus)
		if retryErr := c.cancelAlgoOrderBy(ctx, "clientAlgoId", o.ClientAlgoID); retryErr != nil {
			return fmt.Errorf("撤销合约条件单失败: 按 algoId 撤单 %v;按 clientAlgoId 重试 %v(交易所显示状态 %s)",
				firstErr, retryErr, o.AlgoStatus)
		}
		return nil
	}

	slog.Info("Binance algo order no longer open, treat cancel as done", "symbol", symbol, "algoId", orderID)
	return nil
}

func toAlgoOrderInfo(o binanceAlgoOrderResp) models.OrderInfoData {
	category := classifyBinanceOrder(o.OrderType, o.Side, o.PositionSide, o.ReduceOnly, o.ClosePosition)

	price := string(o.Price)
	if strings.HasSuffix(strings.ToUpper(o.OrderType), "_MARKET") {
		price = ""
	}

	info := models.OrderInfoData{
		OrderID:       strconv.FormatInt(o.AlgoID, 10),
		Symbol:        o.Symbol,
		Side:          parseOrderSide(o.Side),
		Type:          parseOrderType(o.OrderType),
		PositionSide:  parsePositionSide(o.PositionSide),
		Price:         price,
		Quantity:      string(o.Quantity),
		FilledQty:     "0",
		Status:        parseOrderStatus(o.AlgoStatus),
		StopPrice:     string(o.TriggerPrice),
		ReduceOnly:    o.ReduceOnly,
		CreatedTime:   o.CreateTime,
		UpdatedTime:   o.UpdateTime,
		Market:        "futures",
		Category:      category,
		IsAlgo:        true,
		TriggerPrice:  string(o.TriggerPrice),
		TriggerBy:     binanceWorkingTypeToTriggerBy(o.WorkingType),
		ClosePosition: o.ClosePosition,
		ActivatePrice: string(o.ActivatePrice),
		CallbackRate:  string(o.CallbackRate),
	}
	fillTpSlPrice(&info)
	return info
}

func classifyBinanceOrder(orderType, side, positionSide string, reduceOnly, closePosition bool) models.OrderCategory {
	t := strings.ToUpper(orderType)

	var category models.OrderCategory
	switch {
	case strings.HasPrefix(t, "TRAILING"):
		return models.OrderCategoryTrailingStop
	case strings.HasPrefix(t, "TAKE_PROFIT"):
		category = models.OrderCategoryTakeProfit
	case strings.HasPrefix(t, "STOP"):
		category = models.OrderCategoryStopLoss
	default:
		return models.OrderCategoryNormal
	}

	if !reduceOnly && !closePosition && isBinanceOpeningDirection(side, positionSide) {
		return models.OrderCategoryTrigger
	}
	return category
}

func isBinanceOpeningDirection(side, positionSide string) bool {
	s := strings.ToUpper(side)
	ps := strings.ToUpper(positionSide)
	if ps == "LONG" && s == "BUY" {
		return true
	}
	if ps == "SHORT" && s == "SELL" {
		return true
	}
	return false
}

func binanceWorkingTypeToTriggerBy(workingType string) string {
	switch strings.ToUpper(workingType) {
	case "MARK_PRICE":
		return "mark"
	case "CONTRACT_PRICE":
		return "last"
	default:
		return ""
	}
}

func fillTpSlPrice(info *models.OrderInfoData) {
	if info.TriggerPrice == "" || isZeroNumberText(info.TriggerPrice) {
		return
	}
	switch info.Category {
	case models.OrderCategoryTakeProfit:
		info.TpTriggerPrice = info.TriggerPrice
	case models.OrderCategoryStopLoss:
		info.SlTriggerPrice = info.TriggerPrice
	}
}

func isZeroNumberText(s string) bool {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return false
	}
	return f == 0
}
