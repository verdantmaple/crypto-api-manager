package okx

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/crypto-manager/internal/models"
)

const okxAlgoPageLimit = 100

const okxAlgoMaxPages = 5

var okxAlgoOrderTypeGroups = []string{"conditional,oco", "trigger", "move_order_stop"}

type okxAlgoOrder struct {
	AlgoID          string `json:"algoId"`
	InstType        string `json:"instType"`
	InstID          string `json:"instId"`
	OrdType         string `json:"ordType"`
	Side            string `json:"side"`
	PosSide         string `json:"posSide"`
	Sz              string `json:"sz"`
	CloseFraction   string `json:"closeFraction"`
	State           string `json:"state"`
	Lever           string `json:"lever"`
	ReduceOnly      string `json:"reduceOnly"`
	TpTriggerPx     string `json:"tpTriggerPx"`
	TpTriggerPxType string `json:"tpTriggerPxType"`
	TpOrdPx         string `json:"tpOrdPx"`
	SlTriggerPx     string `json:"slTriggerPx"`
	SlTriggerPxType string `json:"slTriggerPxType"`
	SlOrdPx         string `json:"slOrdPx"`
	TriggerPx       string `json:"triggerPx"`
	TriggerPxType   string `json:"triggerPxType"`
	OrdPx           string `json:"ordPx"`
	CallbackRatio   string `json:"callbackRatio"`
	CallbackSpread  string `json:"callbackSpread"`
	ActivePx        string `json:"activePx"`
	MoveTriggerPx   string `json:"moveTriggerPx"`
	CTime           string `json:"cTime"`
	UTime           string `json:"uTime"`
}

type okxAlgoPendingResp struct {
	Code string         `json:"code"`
	Msg  string         `json:"msg"`
	Data []okxAlgoOrder `json:"data"`
}

func (c *Client) GetOpenConditionalOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error) {
	var all []models.OrderInfoData
	for _, ordType := range okxAlgoOrderTypeGroups {
		orders, err := c.getAlgoPendingByType(ctx, ordType, symbol)
		if err != nil {
			return nil, err
		}
		all = append(all, orders...)
	}
	return all, nil
}

func (c *Client) getAlgoPendingByType(ctx context.Context, ordType string, symbol string) ([]models.OrderInfoData, error) {
	var result []models.OrderInfoData
	after := ""

	for page := 0; page < okxAlgoMaxPages; page++ {
		path := "/api/v5/trade/orders-algo-pending?ordType=" + ordType + "&limit=" + strconv.Itoa(okxAlgoPageLimit)
		if symbol != "" {
			path += "&instId=" + url.QueryEscape(symbol)
		}
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}

		data, err := c.doSignedRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, fmt.Errorf("查询策略委托(%s)失败: %w", ordType, err)
		}

		var resp okxAlgoPendingResp
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("解析策略委托(%s)失败: %w", ordType, err)
		}
		if resp.Code != "0" {
			return nil, fmt.Errorf("OKX 查询策略委托错误 [%s]: %s", resp.Code, resp.Msg)
		}

		for _, o := range resp.Data {
			result = append(result, toAlgoOrderInfo(o))
		}

		if len(resp.Data) < okxAlgoPageLimit {
			break
		}
		after = resp.Data[len(resp.Data)-1].AlgoID
		if after == "" {
			break
		}
	}
	return result, nil
}

func (c *Client) CancelConditionalOrder(ctx context.Context, symbol string, orderID string) error {
	if symbol == "" || orderID == "" {
		return fmt.Errorf("撤销策略委托需要交易对和委托 ID")
	}

	body := []map[string]string{
		{"algoId": orderID, "instId": symbol},
	}
	bodyBytes, _ := json.Marshal(body)

	data, err := c.doSignedRequestWithBody(ctx, http.MethodPost, "/api/v5/trade/cancel-algos", bodyBytes)
	if err != nil {
		return fmt.Errorf("撤销策略委托失败: %w", err)
	}

	var resp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			AlgoID string `json:"algoId"`
			SCode  string `json:"sCode"`
			SMsg   string `json:"sMsg"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("解析撤销策略委托响应失败: %w", err)
	}

	if len(resp.Data) > 0 && resp.Data[0].SCode != "" && resp.Data[0].SCode != "0" {
		return fmt.Errorf("OKX 撤销策略委托失败 [%s]: %s", resp.Data[0].SCode, resp.Data[0].SMsg)
	}
	if resp.Code != "0" {
		return fmt.Errorf("OKX 撤销策略委托错误 [%s]: %s", resp.Code, resp.Msg)
	}
	return nil
}

func toAlgoOrderInfo(o okxAlgoOrder) models.OrderInfoData {
	cTime, _ := strconv.ParseInt(o.CTime, 10, 64)
	uTime, _ := strconv.ParseInt(o.UTime, 10, 64)
	leverage, _ := strconv.Atoi(o.Lever)

	category := classifyOKXAlgo(o.OrdType, o.TpTriggerPx, o.SlTriggerPx)

	info := models.OrderInfoData{
		OrderID:        o.AlgoID,
		Symbol:         o.InstID,
		Side:           parseOrderSide(o.Side),
		Type:           models.OrderType(strings.ToLower(o.OrdType)),
		PositionSide:   parsePositionSide(o.PosSide),
		Quantity:       o.Sz,
		FilledQty:      "0",
		Status:         parseOrderStatus(o.State),
		Leverage:       leverage,
		ReduceOnly:     o.ReduceOnly == "true",
		CreatedTime:    cTime,
		UpdatedTime:    uTime,
		Market:         okxInstTypeToMarket(o.InstType),
		Category:       category,
		IsAlgo:         true,
		TpTriggerPrice: o.TpTriggerPx,
		SlTriggerPrice: o.SlTriggerPx,
		ClosePosition:  o.CloseFraction == "1",
	}

	switch category {
	case models.OrderCategoryTakeProfit:
		info.TriggerPrice = o.TpTriggerPx
		info.TriggerBy = o.TpTriggerPxType
		info.Price = okxOrdPxToPrice(o.TpOrdPx)
	case models.OrderCategoryStopLoss:
		info.TriggerPrice = o.SlTriggerPx
		info.TriggerBy = o.SlTriggerPxType
		info.Price = okxOrdPxToPrice(o.SlOrdPx)
	case models.OrderCategoryTpSl:

		info.TriggerBy = o.SlTriggerPxType
		if info.TriggerBy == "" {
			info.TriggerBy = o.TpTriggerPxType
		}
	case models.OrderCategoryTrigger:
		info.TriggerPrice = o.TriggerPx
		info.TriggerBy = o.TriggerPxType
		info.Price = okxOrdPxToPrice(o.OrdPx)
	case models.OrderCategoryTrailingStop:
		info.TriggerPrice = o.MoveTriggerPx
		info.ActivatePrice = o.ActivePx
		info.CallbackRate = okxRatioToPercent(o.CallbackRatio)
		info.CallbackSpread = o.CallbackSpread
	}
	info.StopPrice = info.TriggerPrice
	return info
}

func classifyOKXAlgo(ordType, tpTriggerPx, slTriggerPx string) models.OrderCategory {
	hasTp := tpTriggerPx != ""
	hasSl := slTriggerPx != ""

	switch strings.ToLower(ordType) {
	case "conditional":
		if hasTp && hasSl {
			return models.OrderCategoryTpSl
		}
		if hasTp {
			return models.OrderCategoryTakeProfit
		}
		return models.OrderCategoryStopLoss
	case "oco":
		return models.OrderCategoryTpSl
	case "move_order_stop":
		return models.OrderCategoryTrailingStop
	default:
		return models.OrderCategoryTrigger
	}
}

func okxInstTypeToMarket(instType string) string {
	switch strings.ToUpper(instType) {
	case "SPOT", "MARGIN":
		return "spot"
	case "SWAP", "FUTURES", "OPTION":
		return "futures"
	default:
		return ""
	}
}

func okxOrdPxToPrice(px string) string {
	if px == "-1" {
		return ""
	}
	return px
}

func okxRatioToPercent(ratio string) string {
	if ratio == "" {
		return ""
	}
	f, err := strconv.ParseFloat(ratio, 64)
	if err != nil {
		return ""
	}

	percent := math.Round(f*100*1e6) / 1e6
	return strconv.FormatFloat(percent, 'f', -1, 64)
}
