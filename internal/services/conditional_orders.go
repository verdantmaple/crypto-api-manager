package services

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

const conditionalOrderTimeout = 30 * time.Second

const (
	trailingCallbackMin = 0.1
	trailingCallbackMax = 10.0
)

type conditionalOrderOps interface {
	exchanges.ConditionalOrderPlacer
	exchanges.ConditionalOrderClient
}

var (
	_ conditionalOrderOps = (*binance.Client)(nil)
	_ conditionalOrderOps = (*binance.WSClient)(nil)
)

func (s *ExchangeService) PlaceConditionalOrders(userID uint, reqs []models.ConditionalOrderRequest) []models.ConditionalOrderResult {
	results := make([]models.ConditionalOrderResult, 0, len(reqs))
	for _, req := range reqs {
		results = append(results, s.placeOneConditionalOrder(userID, req))
	}
	return results
}

func (s *ExchangeService) placeOneConditionalOrder(userID uint, req models.ConditionalOrderRequest) models.ConditionalOrderResult {
	result := models.ConditionalOrderResult{Kind: req.Kind, Status: "failed"}

	if req.APIKeyID == 0 || strings.TrimSpace(req.Symbol) == "" {
		result.Message = "参数不完整:缺少 API 记录或交易对"
		return result
	}
	apiKey, err := s.apiKeyService.GetByID(req.APIKeyID)
	if err != nil {
		result.Message = "API 密钥不存在"
		return result
	}
	if !apiKey.IsActive {
		result.Message = "该 API 密钥已禁用"
		return result
	}
	if apiKey.UserID != userID {
		result.Message = "无权使用此 API 密钥"
		return result
	}
	if apiKey.Exchange != models.ExchangeBinance {
		result.Message = "止盈止损委托暂只支持币安"
		return result
	}

	client, err := s.GetClient(req.APIKeyID)
	if err != nil {
		result.Message = "创建交易所客户端失败: " + err.Error()
		return result
	}
	ops, ok := client.(conditionalOrderOps)
	if !ok {
		result.Message = "该交易所客户端不支持下条件单"
		return result
	}

	normalized, err := s.normalizeConditionalOrder(apiKey.Exchange, req)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	result.TriggerPrice = normalized.TriggerPrice
	result.Quantity = normalized.Quantity

	ctx, cancel := context.WithTimeout(context.Background(), conditionalOrderTimeout)
	defer cancel()

	isCloseAll := normalized.Kind == models.ConditionalKindPositionTP || normalized.Kind == models.ConditionalKindPositionSL
	if isCloseAll && strings.TrimSpace(normalized.ReplaceOrderID) != "" {
		result.OrderID, result.Status, result.Message = replaceCloseAllOrder(ctx, ops, normalized)
	} else {
		orderID, err := ops.PlaceConditionalOrder(ctx, normalized)
		if err != nil {
			result.Message = err.Error()
			if isCloseAll && binance.IsCloseAllOrderExistsErr(err) {
				result.Message = "该方向已有仓位止盈 / 止损(同一方向只能一张),请刷新后在弹窗里修改: " + err.Error()
			}
		} else {
			result.OrderID, result.Status, result.Message = orderID, "success", "已提交"
		}
	}

	slog.Info("conditional order submitted", "key_id", req.APIKeyID, "symbol", normalized.Symbol,
		"kind", normalized.Kind, "status", result.Status, "order_id", result.OrderID)
	s.apiKeyService.UpdateLastUsed(req.APIKeyID)
	return result
}

func replaceCloseAllOrder(ctx context.Context, ops conditionalOrderOps, req models.ConditionalOrderRequest) (string, string, string) {
	oldID := strings.TrimSpace(req.ReplaceOrderID)
	name := "止损"
	if req.Kind == models.ConditionalKindPositionTP {
		name = "止盈"
	}

	newID, err := ops.PlaceConditionalOrder(ctx, req)
	if err == nil {
		open, queryErr := ops.GetOpenConditionalOrders(ctx, req.Symbol)
		if queryErr != nil {
			return newID, "warning", fmt.Sprintf("新%s已下(单号 %s),但查不到原单是否还在,请在\"当前委托\"里检查并撤销原单 %s: %v", name, newID, oldID, queryErr)
		}
		if !containsOrderID(open, oldID) {
			return newID, "success", fmt.Sprintf("已修改%s(币安已自动替换原单 %s)", name, oldID)
		}
		if cancelErr := ops.CancelConditionalOrder(ctx, req.Symbol, oldID); cancelErr != nil {
			return newID, "warning", fmt.Sprintf("新%s已下(单号 %s),但原单 %s 撤销失败,现在同方向有两张,请手动撤销原单: %v", name, newID, oldID, cancelErr)
		}
		return newID, "success", fmt.Sprintf("已修改%s(先下新单,再撤原单 %s)", name, oldID)
	}

	if !binance.IsCloseAllOrderExistsErr(err) {
		return "", "failed", fmt.Sprintf("新%s没下成,原%s未改动: %v", name, name, err)
	}

	if cancelErr := ops.CancelConditionalOrder(ctx, req.Symbol, oldID); cancelErr != nil {
		return "", "failed", fmt.Sprintf("币安不允许同方向两张%s,撤销原单 %s 失败,未修改: %v", name, oldID, cancelErr)
	}
	newID, err = ops.PlaceConditionalOrder(ctx, req)
	if err == nil {
		return newID, "success", fmt.Sprintf("已修改%s(币安不允许同方向两张,已先撤原单 %s 再下新单)", name, oldID)
	}

	restore := req
	restore.TriggerPrice = strings.TrimSpace(req.ReplaceTriggerPrice)
	restore.TriggerBy = req.ReplaceTriggerBy
	restore.ReplaceOrderID = ""
	if restore.TriggerPrice == "" {
		return "", "failed", fmt.Sprintf("原单 %s 已撤销,新%s没下成(%v),且不知道原触发价无法恢复——该仓位现在没有仓位%s,请立即处理", oldID, name, err, name)
	}
	restoredID, restoreErr := ops.PlaceConditionalOrder(ctx, restore)
	if restoreErr != nil {
		return "", "failed", fmt.Sprintf("原单 %s 已撤销,新%s没下成(%v),恢复原单也失败(%v)——该仓位现在没有仓位%s,请立即处理", oldID, name, err, restoreErr, name)
	}
	return restoredID, "warning", fmt.Sprintf("新%s没下成(%v),已按原触发价 %s 恢复原%s(新单号 %s)", name, err, restore.TriggerPrice, name, restoredID)
}

func containsOrderID(orders []models.OrderInfoData, orderID string) bool {
	for _, o := range orders {
		if o.OrderID == orderID {
			return true
		}
	}
	return false
}

func (s *ExchangeService) normalizeConditionalOrder(exchange models.Exchange, req models.ConditionalOrderRequest) (models.ConditionalOrderRequest, error) {
	out := req
	out.Symbol = strings.ToUpper(strings.TrimSpace(req.Symbol))
	if req.PositionSide != models.PositionSideLong && req.PositionSide != models.PositionSideShort {
		return out, fmt.Errorf("仓位方向必须是多或空")
	}

	needTrigger, needQty, needOrderPrice, marketLike := false, false, false, false
	switch req.Kind {
	case models.ConditionalKindPositionTP, models.ConditionalKindPositionSL:
		needTrigger, marketLike = true, true
		out.Quantity = ""
	case models.ConditionalKindTPMarket, models.ConditionalKindSLMarket:
		needTrigger, needQty, marketLike = true, true, true
	case models.ConditionalKindTPLimit, models.ConditionalKindSLLimit:
		needTrigger, needQty, needOrderPrice = true, true, true
	case models.ConditionalKindTrailing:
		needQty, marketLike = true, true
		rate, err := strconv.ParseFloat(strings.TrimSpace(req.CallbackRate), 64)
		if err != nil || rate < trailingCallbackMin || rate > trailingCallbackMax {
			return out, fmt.Errorf("回调比例要在 %.1f%% ~ %.0f%% 之间", trailingCallbackMin, trailingCallbackMax)
		}
		out.CallbackRate = strconv.FormatFloat(rate, 'f', -1, 64)
	default:
		return out, fmt.Errorf("不认识的委托种类 %q", req.Kind)
	}

	positive := func(value string, name string) (float64, error) {
		v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || v <= 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, fmt.Errorf("%s必须是大于 0 的数字", name)
		}
		return v, nil
	}

	rule, hasRule := s.getFuturesTradingRule(exchange, out.Symbol)
	roundPrice := func(value float64) string {
		if hasRule && rule.PriceTick > 0 {
			return formatFloatByDecimals(roundToStep(value, rule.PriceTick), rule.PriceDecimals)
		}
		return strconv.FormatFloat(value, 'f', -1, 64)
	}

	if needTrigger {
		v, err := positive(req.TriggerPrice, "触发价")
		if err != nil {
			return out, err
		}
		out.TriggerPrice = roundPrice(v)
	} else {
		out.TriggerPrice = ""
	}
	if needOrderPrice {
		v, err := positive(req.OrderPrice, "委托价")
		if err != nil {
			return out, err
		}
		out.OrderPrice = roundPrice(v)
	} else {
		out.OrderPrice = ""
	}
	if req.Kind == models.ConditionalKindTrailing && strings.TrimSpace(req.ActivatePrice) != "" {
		v, err := positive(req.ActivatePrice, "激活价")
		if err != nil {
			return out, err
		}
		out.ActivatePrice = roundPrice(v)
	}

	if needQty {
		qty, err := positive(req.Quantity, "数量")
		if err != nil {
			return out, err
		}
		if hasRule {
			step, decimals, minQty := rule.QtyStep, rule.QtyDecimals, rule.QtyMin
			if marketLike && rule.MarketQtyStep > 0 {
				step, decimals = rule.MarketQtyStep, rule.MarketQtyDecimals
			}
			if marketLike && rule.MarketQtyMin > 0 {
				minQty = rule.MarketQtyMin
			}
			if step > 0 {
				qty = floorToStep(qty, step)
			}
			if qty <= 0 {
				return out, fmt.Errorf("数量按交易所最小单位取整后为 0")
			}
			if minQty > 0 && qty+1e-12 < minQty {
				return out, fmt.Errorf("数量 %s 低于交易所最小数量 %s", formatFloatByDecimals(qty, decimals), strconv.FormatFloat(minQty, 'f', -1, 64))
			}
			out.Quantity = formatFloatByDecimals(qty, decimals)
		} else {
			out.Quantity = strconv.FormatFloat(qty, 'f', -1, 64)
		}
	}

	if !strings.EqualFold(out.TriggerBy, "last") {
		out.TriggerBy = "mark"
	}
	return out, nil
}
