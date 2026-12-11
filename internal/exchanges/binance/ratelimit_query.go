package binance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/models"
)

var rateLimitHeaderPrefixes = []string{"x-mbx-used-weight", "x-mbx-order-count", "x-sapi-used"}

var (
	exchangeInfoRulesMu    sync.Mutex
	exchangeInfoRulesCache = make(map[string][]models.RateLimitRule)
)

type binanceRateLimitRuleResp struct {
	RateLimitType string `json:"rateLimitType"`
	Interval      string `json:"interval"`
	IntervalNum   int    `json:"intervalNum"`
	Limit         int64  `json:"limit"`
	Count         *int64 `json:"count"`
}

func toRateLimitRules(in []binanceRateLimitRuleResp) []models.RateLimitRule {
	out := make([]models.RateLimitRule, 0, len(in))
	for _, r := range in {
		rule := models.RateLimitRule{
			RateLimitType: r.RateLimitType,
			Interval:      r.Interval,
			IntervalNum:   r.IntervalNum,
			Limit:         r.Limit,
		}
		if r.Count != nil {
			rule.HasCount = true
			rule.Count = *r.Count
		}
		out = append(out, rule)
	}
	return out
}

func extractRateLimitHeaders(h http.Header) []models.RateLimitHeader {
	var out []models.RateLimitHeader
	for name, values := range h {
		lower := strings.ToLower(name)
		matched := false
		for _, p := range rateLimitHeaderPrefixes {
			if strings.HasPrefix(lower, p) {
				matched = true
				break
			}
		}
		if !matched || len(values) == 0 {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(values[0]), 10, 64)
		if err != nil {
			continue
		}
		out = append(out, models.RateLimitHeader{Name: name, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Client) rateLimitGET(ctx context.Context, baseURL, path string, params url.Values, signed bool) (body []byte, header http.Header, retErr error) {

	var reqURL string
	if signed {
		reqURL = fmt.Sprintf("%s%s?%s", baseURL, path, c.sign(params))
	} else if len(params) > 0 {
		reqURL = fmt.Sprintf("%s%s?%s", baseURL, path, params.Encode())
	} else {
		reqURL = baseURL + path
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("创建请求失败（地址不合法）")
	}
	req.Header.Set("X-MBX-APIKEY", c.apiKey)

	if err := checkRateLimit(c.egress, req); err != nil {
		return nil, nil, err
	}

	started := time.Now()
	var resp *http.Response
	defer func() { c.logRequest(ctx, http.MethodGet, path, resp, started, retErr) }()

	resp, err = c.httpClient.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, nil, fmt.Errorf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, resp.Header, fmt.Errorf("读取响应失败: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr binanceAPIError
		parsed := json.Unmarshal(data, &apiErr) == nil
		if limitErr := recordRateLimit(c.egress, req, resp, apiErr.Code, apiErr.Msg); limitErr != nil {
			return nil, resp.Header, limitErr
		}
		if parsed && apiErr.Code != 0 {
			return nil, resp.Header, fmt.Errorf("Binance API 错误 [%d]: %s", apiErr.Code, apiErr.Msg)
		}
		text := strings.TrimSpace(string(data))
		if len(text) > 120 {
			text = text[:120] + "..."
		}
		return nil, resp.Header, fmt.Errorf("HTTP %d: %s", resp.StatusCode, text)
	}
	return data, resp.Header, nil
}

type rateLimitTask struct {
	key, name, path string
	baseURL         string
	params          url.Values
	signed          bool
	parseRules      string
	cacheRules      bool
	skipReason      string
}

func (c *Client) runRateLimitTask(ctx context.Context, t rateLimitTask) models.RateLimitProbe {
	probe := models.RateLimitProbe{Key: t.key, Name: t.name, Path: t.path}

	if t.skipReason != "" {
		probe.Skipped = true
		probe.Error = t.skipReason
		return probe
	}

	if t.cacheRules {
		exchangeInfoRulesMu.Lock()
		cached, ok := exchangeInfoRulesCache[t.baseURL+t.path]
		exchangeInfoRulesMu.Unlock()
		if ok {
			probe.OK = true
			probe.Cached = true
			probe.Rules = cached
			return probe
		}
	}

	body, header, err := c.rateLimitGET(ctx, t.baseURL, t.path, t.params, t.signed)
	probe.Headers = extractRateLimitHeaders(header)
	if err != nil {
		var limitErr *RateLimitError
		if errors.As(err, &limitErr) {

			probe.Skipped = true
		}
		probe.Error = err.Error()
		return probe
	}

	switch t.parseRules {
	case "array":
		var rules []binanceRateLimitRuleResp
		if json.Unmarshal(body, &rules) != nil {
			probe.Error = "返回内容无法解析"
			return probe
		}
		probe.Rules = toRateLimitRules(rules)
	case "exchange_info":
		var info struct {
			RateLimits []binanceRateLimitRuleResp `json:"rateLimits"`
		}
		if json.Unmarshal(body, &info) != nil {
			probe.Error = "返回内容无法解析"
			return probe
		}
		probe.Rules = toRateLimitRules(info.RateLimits)
	}
	if t.cacheRules {
		exchangeInfoRulesMu.Lock()
		exchangeInfoRulesCache[t.baseURL+t.path] = probe.Rules
		exchangeInfoRulesMu.Unlock()
	}
	probe.OK = true
	return probe
}

func (c *Client) QueryRateLimitStatus(ctx context.Context, includeSpotOrders bool) (*models.BinanceRateLimitStatus, error) {
	status := &models.BinanceRateLimitStatus{}

	if until, reason, limited := c.RateLimitedUntil(); limited {
		status.GateBlocked = true
		status.GateReason = reason
		status.GateUntil = until.UnixMilli()
		status.QueriedAt = time.Now().UnixMilli()
		return status, nil
	}

	spotOrderSkip := ""
	if !includeSpotOrders {
		spotOrderSkip = "未勾选（现货下单计数权重较高，默认不查）"
	}
	tasks := []rateLimitTask{
		{key: "futures_ping", name: "合约 IP 已用权重", baseURL: c.futuresURL, path: "/fapi/v1/ping"},
		{key: "spot_ping", name: "现货 IP 已用权重", baseURL: c.spotURL, path: "/api/v3/ping"},
		{key: "futures_order_limit", name: "合约下单上限", baseURL: c.futuresURL, path: "/fapi/v1/rateLimit/order", signed: true, parseRules: "array"},
		{key: "sapi", name: "/sapi/ 已用权重", baseURL: c.spotURL, path: "/sapi/v1/account/apiRestrictions", signed: true},
		{key: "futures_exchange_info", name: "合约 IP 权重上限", baseURL: c.futuresURL, path: "/fapi/v1/exchangeInfo", parseRules: "exchange_info", cacheRules: true},
		{key: "spot_exchange_info", name: "现货 IP 权重上限", baseURL: c.spotURL, path: "/api/v3/exchangeInfo",
			params: url.Values{"symbol": []string{"BTCUSDT"}}, parseRules: "exchange_info", cacheRules: true},
		{key: "spot_order_count", name: "现货下单计数", baseURL: c.spotURL, path: "/api/v3/rateLimit/order", signed: true, parseRules: "array", skipReason: spotOrderSkip},
	}

	probes := make([]models.RateLimitProbe, len(tasks))
	var wg sync.WaitGroup
	for i := range tasks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			probes[i] = c.runRateLimitTask(ctx, tasks[i])
		}(i)
	}
	wg.Wait()
	status.Probes = probes

	byKey := make(map[string]models.RateLimitProbe, len(probes))
	for _, p := range probes {
		byKey[p.Key] = p
	}
	status.FuturesIPWeight = usedWeightFrom(byKey, []string{"futures_ping", "futures_order_limit", "futures_exchange_info"}, "x-mbx-used-weight")
	status.SpotIPWeight = usedWeightFrom(byKey, []string{"spot_ping", "spot_exchange_info", "spot_order_count"}, "x-mbx-used-weight")
	status.SapiIPWeight = usedWeightFrom(byKey, []string{"sapi"}, "x-sapi-used-ip-weight")
	status.SapiUIDWeight = usedWeightFrom(byKey, []string{"sapi"}, "x-sapi-used-uid-weight")
	fillWeightLimit(&status.FuturesIPWeight, byKey["futures_exchange_info"].Rules)
	fillWeightLimit(&status.SpotIPWeight, byKey["spot_exchange_info"].Rules)
	status.FuturesOrderLimits = byKey["futures_order_limit"].Rules
	status.SpotOrderCounts = byKey["spot_order_count"].Rules

	status.QueriedAt = time.Now().UnixMilli()
	return status, nil
}

func usedWeightFrom(byKey map[string]models.RateLimitProbe, keys []string, prefix string) models.WeightUsage {
	for _, k := range keys {
		p, ok := byKey[k]
		if !ok {
			continue
		}
		var candidates []models.RateLimitHeader
		for _, h := range p.Headers {
			if strings.HasPrefix(strings.ToLower(h.Name), prefix) {
				candidates = append(candidates, h)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		chosen := candidates[0]
		for _, h := range candidates {
			if strings.HasSuffix(strings.ToLower(h.Name), "-1m") {
				chosen = h
				break
			}
		}
		return models.WeightUsage{Known: true, Used: chosen.Value, Header: chosen.Name}
	}
	return models.WeightUsage{}
}

func fillWeightLimit(w *models.WeightUsage, rules []models.RateLimitRule) {
	var chosen *models.RateLimitRule
	for i := range rules {
		if rules[i].RateLimitType != "REQUEST_WEIGHT" {
			continue
		}
		if chosen == nil {
			chosen = &rules[i]
		}
		if rules[i].Interval == "MINUTE" && rules[i].IntervalNum == 1 {
			chosen = &rules[i]
			break
		}
	}
	if chosen == nil {
		return
	}
	w.LimitKnown = true
	w.Limit = chosen.Limit
	w.Window = RateLimitWindowText(chosen.Interval, chosen.IntervalNum)
}

func RateLimitWindowText(interval string, num int) string {
	unit := interval
	switch interval {
	case "SECOND":
		unit = "秒"
	case "MINUTE":
		unit = "分钟"
	case "HOUR":
		unit = "小时"
	case "DAY":
		unit = "天"
	}
	return fmt.Sprintf("%d %s", num, unit)
}
