package services

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

const (
	defaultTradingRulesTTL         = 6 * time.Hour
	defaultTradingRulesHTTPTimeout = 12 * time.Second

	binanceFuturesExchangeInfoURL = "https://fapi.binance.com/fapi/v1/exchangeInfo"
	okxSwapInstrumentsURL         = "https://www.okx.com/api/v5/public/instruments?instType=SWAP"
)

type futuresTradingRule struct {
	QtyMin      float64
	QtyMax      float64
	QtyStep     float64
	QtyDecimals int

	MarketQtyMin      float64
	MarketQtyMax      float64
	MarketQtyStep     float64
	MarketQtyDecimals int

	PriceMin      float64
	PriceMax      float64
	PriceTick     float64
	PriceDecimals int
}

func (s *ExchangeService) startTradingRulesAutoRefresh() {
	go func() {
		s.refreshTradingRulesIfNeeded(models.ExchangeBinance, true)
		s.refreshTradingRulesIfNeeded(models.ExchangeOKX, true)

		ticker := time.NewTicker(s.rulesTTL)
		defer ticker.Stop()
		for range ticker.C {
			s.refreshTradingRulesIfNeeded(models.ExchangeBinance, true)
			s.refreshTradingRulesIfNeeded(models.ExchangeOKX, true)
		}
	}()
}

func (s *ExchangeService) normalizePlaceOrderRequest(
	exchange models.Exchange,
	req models.PlaceOrderRequest,
) (models.PlaceOrderRequest, error) {
	normalized := req
	if strings.ToLower(req.Market) != "futures" || strings.TrimSpace(req.Symbol) == "" {
		return normalized, nil
	}

	rule, ok := s.getFuturesTradingRule(exchange, req.Symbol)
	if !ok {
		return normalized, nil
	}

	isMarketLike := req.Type == models.OrderTypeMarket || req.Type == models.OrderTypeStopMarket
	qtyMin := rule.QtyMin
	qtyMax := rule.QtyMax
	qtyStep := rule.QtyStep
	qtyDecimals := rule.QtyDecimals

	if isMarketLike {
		if rule.MarketQtyMin > 0 {
			qtyMin = rule.MarketQtyMin
		}
		if rule.MarketQtyMax > 0 {
			qtyMax = rule.MarketQtyMax
		}
		if rule.MarketQtyStep > 0 {
			qtyStep = rule.MarketQtyStep
			qtyDecimals = rule.MarketQtyDecimals
		}
	}

	qtyRaw := strings.TrimSpace(req.Quantity)
	qty, err := strconv.ParseFloat(qtyRaw, 64)
	if err == nil {
		qty = math.Abs(qty)
		if qtyStep > 0 {
			qty = floorToStep(qty, qtyStep)
		}
		if qty <= 0 {
			return normalized, fmt.Errorf("quantity is too small after applying exchange step size")
		}
		if qtyMin > 0 && qty+1e-12 < qtyMin {
			return normalized, fmt.Errorf("quantity %.12g is below exchange minimum %.12g", qty, qtyMin)
		}
		if qtyMax > 0 && qty-1e-12 > qtyMax {
			return normalized, fmt.Errorf("quantity %.12g exceeds exchange maximum %.12g", qty, qtyMax)
		}
		normalized.Quantity = formatFloatByDecimals(qty, qtyDecimals)
	}

	normalizePrice := func(raw string, fieldName string) (string, error) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", nil
		}
		price, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return trimmed, nil
		}
		if price <= 0 {
			return "", fmt.Errorf("%s must be greater than zero", fieldName)
		}
		if rule.PriceTick > 0 {
			price = roundToStep(price, rule.PriceTick)
		}
		if rule.PriceMin > 0 && price+1e-12 < rule.PriceMin {
			return "", fmt.Errorf("%s %.12g is below exchange minimum %.12g", fieldName, price, rule.PriceMin)
		}
		if rule.PriceMax > 0 && price-1e-12 > rule.PriceMax {
			return "", fmt.Errorf("%s %.12g exceeds exchange maximum %.12g", fieldName, price, rule.PriceMax)
		}
		return formatFloatByDecimals(price, rule.PriceDecimals), nil
	}

	if req.Type == models.OrderTypeLimit || req.Type == models.OrderTypeStopLimit {
		nextPrice, err := normalizePrice(req.Price, "price")
		if err != nil {
			return normalized, err
		}
		normalized.Price = nextPrice
	}

	if req.StopPrice != "" && (req.Type == models.OrderTypeStopLimit || req.Type == models.OrderTypeStopMarket) {
		nextStopPrice, err := normalizePrice(req.StopPrice, "stop_price")
		if err != nil {
			return normalized, err
		}
		normalized.StopPrice = nextStopPrice
	}

	return normalized, nil
}

func (s *ExchangeService) getFuturesTradingRule(exchange models.Exchange, symbol string) (futuresTradingRule, bool) {
	s.refreshTradingRulesIfNeeded(exchange, false)

	symbolKey := normalizeRuleSymbol(exchange, symbol)

	s.rulesMu.RLock()
	rulesByExchange := s.futuresRules[exchange]
	rule, ok := rulesByExchange[symbolKey]
	s.rulesMu.RUnlock()
	if ok {
		return rule, true
	}

	if err := s.refreshTradingRules(exchange); err != nil {
		return futuresTradingRule{}, false
	}

	s.rulesMu.RLock()
	rulesByExchange = s.futuresRules[exchange]
	rule, ok = rulesByExchange[symbolKey]
	s.rulesMu.RUnlock()
	return rule, ok
}

func (s *ExchangeService) refreshTradingRulesIfNeeded(exchange models.Exchange, force bool) {
	if !force {
		s.rulesMu.RLock()
		last, ok := s.rulesUpdated[exchange]
		ttl := s.rulesTTL
		s.rulesMu.RUnlock()
		if ok && ttl > 0 && time.Since(last) < ttl {
			return
		}
	}
	if err := s.refreshTradingRules(exchange); err != nil {
		slog.Warn("failed to refresh trading rules", "exchange", exchange, "error", err)
	}
}

func (s *ExchangeService) refreshTradingRules(exchange models.Exchange) error {
	var (
		rules map[string]futuresTradingRule
		err   error
	)

	client := s.publicHTTPClient(exchange)

	switch exchange {
	case models.ExchangeBinance:
		rules, err = fetchBinanceFuturesTradingRules(client)
	case models.ExchangeOKX:
		rules, err = fetchOKXFuturesTradingRules(client)
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return fmt.Errorf("no rules returned")
	}

	s.rulesMu.Lock()
	s.futuresRules[exchange] = rules
	s.rulesUpdated[exchange] = time.Now()
	s.rulesMu.Unlock()

	slog.Debug("trading rules refreshed", "exchange", exchange, "count", len(rules))
	return nil
}

func fetchBinanceFuturesTradingRules(client *http.Client) (map[string]futuresTradingRule, error) {
	var resp binanceFuturesExchangeInfoResp
	if err := doPublicGetJSON(client, binanceFuturesExchangeInfoURL, &resp); err != nil {
		return nil, err
	}

	rules := make(map[string]futuresTradingRule)
	for _, symbol := range resp.Symbols {
		symbolName := strings.ToUpper(strings.TrimSpace(symbol.Symbol))
		if symbolName == "" {
			continue
		}

		rule := futuresTradingRule{}
		for _, filter := range symbol.Filters {
			switch filter.FilterType {
			case "LOT_SIZE":
				rule.QtyMin = parseFloatPositive(filter.MinQty)
				rule.QtyMax = parseFloatPositive(filter.MaxQty)
				rule.QtyStep = parseFloatPositive(filter.StepSize)
				rule.QtyDecimals = decimalsFromStepText(filter.StepSize)
			case "MARKET_LOT_SIZE":
				rule.MarketQtyMin = parseFloatPositive(filter.MinQty)
				rule.MarketQtyMax = parseFloatPositive(filter.MaxQty)
				rule.MarketQtyStep = parseFloatPositive(filter.StepSize)
				rule.MarketQtyDecimals = decimalsFromStepText(filter.StepSize)
			case "PRICE_FILTER":
				rule.PriceMin = parseFloatPositive(filter.MinPrice)
				rule.PriceMax = parseFloatPositive(filter.MaxPrice)
				rule.PriceTick = parseFloatPositive(filter.TickSize)
				rule.PriceDecimals = decimalsFromStepText(filter.TickSize)
			}
		}

		if rule.QtyStep == 0 && rule.MarketQtyStep > 0 {
			rule.QtyStep = rule.MarketQtyStep
			rule.QtyDecimals = rule.MarketQtyDecimals
		}
		if rule.QtyMin == 0 && rule.MarketQtyMin > 0 {
			rule.QtyMin = rule.MarketQtyMin
		}
		if rule.QtyMax == 0 && rule.MarketQtyMax > 0 {
			rule.QtyMax = rule.MarketQtyMax
		}

		if rule.QtyStep > 0 || rule.MarketQtyStep > 0 {
			rules[symbolName] = rule
		}
	}

	if len(rules) == 0 {
		return nil, fmt.Errorf("binance futures rules are empty")
	}
	return rules, nil
}

func fetchOKXFuturesTradingRules(client *http.Client) (map[string]futuresTradingRule, error) {
	var resp okxInstrumentsResp
	if err := doPublicGetJSON(client, okxSwapInstrumentsURL, &resp); err != nil {
		return nil, err
	}
	if resp.Code != "" && resp.Code != "0" {
		return nil, fmt.Errorf("okx public instruments error [%s]: %s", resp.Code, resp.Msg)
	}

	rules := make(map[string]futuresTradingRule)
	for _, inst := range resp.Data {
		instID := strings.TrimSpace(inst.InstID)
		if instID == "" {
			continue
		}

		rule := futuresTradingRule{
			QtyMin:            parseFloatPositive(inst.MinSz),
			QtyMax:            parseFloatPositive(inst.MaxLmtSz),
			QtyStep:           parseFloatPositive(inst.LotSz),
			QtyDecimals:       decimalsFromStepText(inst.LotSz),
			MarketQtyMin:      parseFloatPositive(inst.MinSz),
			MarketQtyMax:      parseFloatPositive(inst.MaxMktSz),
			MarketQtyStep:     parseFloatPositive(inst.LotSz),
			MarketQtyDecimals: decimalsFromStepText(inst.LotSz),
			PriceTick:         parseFloatPositive(inst.TickSz),
			PriceDecimals:     decimalsFromStepText(inst.TickSz),
		}

		if rule.QtyStep > 0 || rule.PriceTick > 0 {
			rules[instID] = rule
		}
	}

	if len(rules) == 0 {
		return nil, fmt.Errorf("okx futures rules are empty")
	}
	return rules, nil
}

func doPublicGetJSON(client *http.Client, url string, target any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "crypto-api-manager/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return nil
}

func normalizeRuleSymbol(exchange models.Exchange, symbol string) string {
	trimmed := strings.TrimSpace(symbol)
	if exchange == models.ExchangeBinance {
		return strings.ToUpper(trimmed)
	}
	return trimmed
}

func parseFloatPositive(value string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func floorToStep(value float64, step float64) float64 {
	if step <= 0 || value <= 0 {
		return value
	}
	return math.Floor((value/step)+1e-12) * step
}

func roundToStep(value float64, step float64) float64 {
	if step <= 0 || value <= 0 {
		return value
	}
	return math.Round(value/step) * step
}

func formatFloatByDecimals(value float64, decimals int) string {
	if decimals < 0 {
		decimals = 8
	}
	s := strconv.FormatFloat(value, 'f', decimals, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" {
		return "0"
	}
	return s
}

func decimalsFromStepText(step string) int {
	trimmed := strings.TrimSpace(step)
	if trimmed == "" {
		return 8
	}

	if strings.ContainsAny(trimmed, "eE") {
		v, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return 8
		}
		trimmed = strconv.FormatFloat(v, 'f', -1, 64)
	}

	dot := strings.IndexByte(trimmed, '.')
	if dot < 0 {
		return 0
	}
	fraction := strings.TrimRight(trimmed[dot+1:], "0")
	return len(fraction)
}

type binanceFuturesExchangeInfoResp struct {
	Symbols []struct {
		Symbol  string `json:"symbol"`
		Filters []struct {
			FilterType string `json:"filterType"`
			MinPrice   string `json:"minPrice"`
			MaxPrice   string `json:"maxPrice"`
			TickSize   string `json:"tickSize"`
			MinQty     string `json:"minQty"`
			MaxQty     string `json:"maxQty"`
			StepSize   string `json:"stepSize"`
		} `json:"filters"`
	} `json:"symbols"`
}

type okxInstrumentsResp struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
	Data []struct {
		InstID   string `json:"instId"`
		TickSz   string `json:"tickSz"`
		LotSz    string `json:"lotSz"`
		MinSz    string `json:"minSz"`
		MaxLmtSz string `json:"maxLmtSz"`
		MaxMktSz string `json:"maxMktSz"`
	} `json:"data"`
}
