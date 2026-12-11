package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

const frontendOpenOrdersReuseWindow = 2 * time.Second

type hlFrontendOrder struct {
	Coin             string `json:"coin"`
	Side             string `json:"side"`
	LimitPx          string `json:"limitPx"`
	Sz               string `json:"sz"`
	OrigSz           string `json:"origSz"`
	OID              int64  `json:"oid"`
	Timestamp        int64  `json:"timestamp"`
	OrderType        string `json:"orderType"`
	ReduceOnly       bool   `json:"reduceOnly"`
	IsTrigger        bool   `json:"isTrigger"`
	TriggerPx        string `json:"triggerPx"`
	TriggerCondition string `json:"triggerCondition"`
	IsPositionTpsl   bool   `json:"isPositionTpsl"`
}

func (c *Client) fetchFrontendOpenOrders(ctx context.Context) ([]hlFrontendOrder, error) {
	c.frontendOrdersMu.Lock()
	defer c.frontendOrdersMu.Unlock()

	if c.frontendOrdersCache != nil && time.Since(c.frontendOrdersAt) < frontendOpenOrdersReuseWindow {
		copied := make([]hlFrontendOrder, len(c.frontendOrdersCache))
		copy(copied, c.frontendOrdersCache)
		return copied, nil
	}

	data, err := c.postInfo(ctx, map[string]interface{}{
		"type": "frontendOpenOrders",
		"user": c.walletAddress,
	})
	if err != nil {
		return nil, fmt.Errorf("获取挂单失败: %w", err)
	}

	var rawOrders []hlFrontendOrder
	if err := json.Unmarshal(data, &rawOrders); err != nil {
		return nil, fmt.Errorf("解析挂单失败: %w", err)
	}
	if rawOrders == nil {

		rawOrders = []hlFrontendOrder{}
	}

	c.frontendOrdersCache = rawOrders
	c.frontendOrdersAt = time.Now()

	copied := make([]hlFrontendOrder, len(rawOrders))
	copy(copied, rawOrders)
	return copied, nil
}

func (c *Client) GetOpenConditionalOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	rawOrders, err := c.fetchFrontendOpenOrders(ctx)
	if err != nil {
		return nil, err
	}

	var orders []models.OrderInfoData
	for _, o := range rawOrders {
		if !o.IsTrigger {
			continue
		}
		if symbol != "" && o.Coin != symbol {
			continue
		}
		orders = append(orders, toTriggerOrderInfo(o))
	}
	return orders, nil
}

func (c *Client) CancelConditionalOrder(ctx context.Context, symbol string, orderID string) error {
	return c.CancelFuturesOrder(ctx, symbol, orderID)
}

func toNormalOrderInfo(o hlFrontendOrder) models.OrderInfoData {
	return models.OrderInfoData{
		OrderID:     strconv.FormatInt(o.OID, 10),
		Symbol:      o.Coin,
		Side:        parseSide(o.Side),
		Type:        parseOrderType(o.OrderType),
		Price:       o.LimitPx,
		Quantity:    o.Sz,
		FilledQty:   "0",
		Status:      models.OrderStatusNew,
		ReduceOnly:  o.ReduceOnly,
		CreatedTime: o.Timestamp,
		Market:      hlCoinToMarket(o.Coin),
		Category:    models.OrderCategoryNormal,
	}
}

func toTriggerOrderInfo(o hlFrontendOrder) models.OrderInfoData {
	category := classifyHLTrigger(o.OrderType)

	price := o.LimitPx
	if strings.Contains(strings.ToLower(o.OrderType), "market") {
		price = ""
	}

	info := models.OrderInfoData{
		OrderID:       strconv.FormatInt(o.OID, 10),
		Symbol:        o.Coin,
		Side:          parseSide(o.Side),
		Type:          parseOrderType(o.OrderType),
		Price:         price,
		Quantity:      o.Sz,
		FilledQty:     "0",
		Status:        models.OrderStatusNew,
		StopPrice:     o.TriggerPx,
		ReduceOnly:    o.ReduceOnly,
		CreatedTime:   o.Timestamp,
		Market:        hlCoinToMarket(o.Coin),
		Category:      category,
		IsAlgo:        true,
		TriggerPrice:  o.TriggerPx,
		TriggerBy:     "mark",
		ClosePosition: o.IsPositionTpsl,
	}
	switch category {
	case models.OrderCategoryTakeProfit:
		info.TpTriggerPrice = o.TriggerPx
	case models.OrderCategoryStopLoss:
		info.SlTriggerPrice = o.TriggerPx
	}
	return info
}

func classifyHLTrigger(orderType string) models.OrderCategory {
	t := strings.ToLower(orderType)
	if strings.Contains(t, "take profit") {
		return models.OrderCategoryTakeProfit
	}
	if strings.Contains(t, "stop") {
		return models.OrderCategoryStopLoss
	}
	return models.OrderCategoryTrigger
}

func hlCoinToMarket(coin string) string {
	if strings.HasPrefix(coin, "@") || strings.Contains(coin, "/") {
		return "spot"
	}
	return "futures"
}
