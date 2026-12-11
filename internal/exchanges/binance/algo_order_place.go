package binance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

func (c *Client) PlaceConditionalOrder(ctx context.Context, req models.ConditionalOrderRequest) (string, error) {
	params, err := buildAlgoOrderParams(req)
	if err != nil {
		return "", err
	}

	dual, err := c.getDualSidePosition(ctx)
	if err != nil {
		return "", err
	}
	applyAlgoPositionMode(params, req, dual)
	params.Set("clientAlgoId", newClientAlgoID())

	data, err := c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/algoOrder", params)
	if err != nil {
		return "", fmt.Errorf("下条件单失败: %w", err)
	}
	var resp struct {
		AlgoID int64 `json:"algoId"`
	}
	if err := json.Unmarshal(data, &resp); err != nil || resp.AlgoID == 0 {
		return "", fmt.Errorf("解析下单结果失败(单可能已下,请刷新委托确认): %s", strings.TrimSpace(string(data)))
	}
	return strconv.FormatInt(resp.AlgoID, 10), nil
}

func buildAlgoOrderParams(req models.ConditionalOrderRequest) (url.Values, error) {
	params := url.Values{}
	params.Set("algoType", "CONDITIONAL")
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(req.Symbol)))

	switch req.PositionSide {
	case models.PositionSideLong:
		params.Set("side", "SELL")
	case models.PositionSideShort:
		params.Set("side", "BUY")
	default:
		return nil, fmt.Errorf("仓位方向必须是 long 或 short,收到 %q", req.PositionSide)
	}

	workingType := "MARK_PRICE"
	if strings.EqualFold(req.TriggerBy, "last") {
		workingType = "CONTRACT_PRICE"
	}
	params.Set("workingType", workingType)

	need := func(value string, name string) error {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s不能为空", name)
		}
		return nil
	}
	setProtect := func() {
		if req.PriceProtect {
			params.Set("priceProtect", "true")
		}
	}

	switch req.Kind {
	case models.ConditionalKindPositionTP, models.ConditionalKindPositionSL:
		if err := need(req.TriggerPrice, "触发价"); err != nil {
			return nil, err
		}
		orderType := "TAKE_PROFIT_MARKET"
		if req.Kind == models.ConditionalKindPositionSL {
			orderType = "STOP_MARKET"
		}
		params.Set("type", orderType)
		params.Set("triggerPrice", req.TriggerPrice)
		params.Set("closePosition", "true")
		setProtect()
	case models.ConditionalKindTPMarket, models.ConditionalKindSLMarket:
		if err := need(req.TriggerPrice, "触发价"); err != nil {
			return nil, err
		}
		if err := need(req.Quantity, "数量"); err != nil {
			return nil, err
		}
		orderType := "TAKE_PROFIT_MARKET"
		if req.Kind == models.ConditionalKindSLMarket {
			orderType = "STOP_MARKET"
		}
		params.Set("type", orderType)
		params.Set("triggerPrice", req.TriggerPrice)
		params.Set("quantity", req.Quantity)
		setProtect()
	case models.ConditionalKindTPLimit, models.ConditionalKindSLLimit:
		if err := need(req.TriggerPrice, "触发价"); err != nil {
			return nil, err
		}
		if err := need(req.Quantity, "数量"); err != nil {
			return nil, err
		}
		if err := need(req.OrderPrice, "委托价"); err != nil {
			return nil, err
		}
		orderType := "TAKE_PROFIT"
		if req.Kind == models.ConditionalKindSLLimit {
			orderType = "STOP"
		}
		params.Set("type", orderType)
		params.Set("triggerPrice", req.TriggerPrice)
		params.Set("price", req.OrderPrice)
		params.Set("quantity", req.Quantity)
		params.Set("timeInForce", "GTC")
	case models.ConditionalKindTrailing:
		if err := need(req.CallbackRate, "回调比例"); err != nil {
			return nil, err
		}
		if err := need(req.Quantity, "数量"); err != nil {
			return nil, err
		}
		params.Set("type", "TRAILING_STOP_MARKET")
		params.Set("callbackRate", req.CallbackRate)
		params.Set("quantity", req.Quantity)
		if strings.TrimSpace(req.ActivatePrice) != "" {
			params.Set("activatePrice", req.ActivatePrice)
		}
	default:
		return nil, fmt.Errorf("不认识的委托种类 %q", req.Kind)
	}
	return params, nil
}

func applyAlgoPositionMode(params url.Values, req models.ConditionalOrderRequest, dual bool) {
	closeAll := params.Get("closePosition") == "true"
	if dual {
		params.Set("positionSide", strings.ToUpper(string(req.PositionSide)))
		params.Del("reduceOnly")
		return
	}
	params.Set("positionSide", "BOTH")
	if !closeAll {
		params.Set("reduceOnly", "true")
	} else {
		params.Del("reduceOnly")
	}
}

func newClientAlgoID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("cm-%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("cm-%d-%s", time.Now().Unix(), hex.EncodeToString(buf))
}

func IsCloseAllOrderExistsErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "[-4130]") || strings.Contains(msg, "closeposition in the direction is existing")
}
