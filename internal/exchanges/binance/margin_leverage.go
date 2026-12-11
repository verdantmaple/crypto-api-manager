package binance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/crypto-manager/internal/runtimelog"
)

type FuturesSymbolConfig struct {
	Symbol string

	MarginType string
	Leverage   int
}

func (c *Client) GetUSDTPerpetualSymbols(ctx context.Context) ([]string, error) {
	data, err := c.doRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/exchangeInfo", nil, false)
	if err != nil {
		return nil, fmt.Errorf("查询合约交易对失败: %w", err)
	}

	var resp struct {
		Symbols []struct {
			Symbol       string `json:"symbol"`
			ContractType string `json:"contractType"`
			QuoteAsset   string `json:"quoteAsset"`
			Status       string `json:"status"`
		} `json:"symbols"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析合约交易对失败: %w", err)
	}

	var symbols []string
	for _, s := range resp.Symbols {
		if s.ContractType != "PERPETUAL" || s.QuoteAsset != "USDT" || s.Status != "TRADING" {
			continue
		}
		name := strings.ToUpper(strings.TrimSpace(s.Symbol))
		if name != "" {
			symbols = append(symbols, name)
		}
	}
	if len(symbols) == 0 {
		return nil, errors.New("币安没有返回任何可交易的 USDT 永续合约")
	}
	return symbols, nil
}

func (c *Client) GetMaxLeverages(ctx context.Context) (map[string]int, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/leverageBracket", nil)
	if err != nil {
		return nil, fmt.Errorf("查询杠杆档位失败: %w", err)
	}
	return parseMaxLeverages(data)
}

func parseMaxLeverages(data []byte) (map[string]int, error) {
	var resp []struct {
		Symbol   string `json:"symbol"`
		Brackets []struct {
			InitialLeverage int `json:"initialLeverage"`
		} `json:"brackets"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析杠杆档位失败: %w", err)
	}

	result := make(map[string]int, len(resp))
	for _, item := range resp {
		symbol := strings.ToUpper(strings.TrimSpace(item.Symbol))
		if symbol == "" {
			continue
		}
		maxLev := 0
		for _, b := range item.Brackets {
			if b.InitialLeverage > maxLev {
				maxLev = b.InitialLeverage
			}
		}
		if maxLev > 0 {
			result[symbol] = maxLev
		}
	}
	return result, nil
}

func (c *Client) GetSymbolConfigs(ctx context.Context) (map[string]FuturesSymbolConfig, error) {
	data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v1/symbolConfig", nil)
	if err != nil {
		return nil, fmt.Errorf("查询交易对当前设置失败: %w", err)
	}
	return parseSymbolConfigs(data)
}

func parseSymbolConfigs(data []byte) (map[string]FuturesSymbolConfig, error) {
	var resp []struct {
		Symbol     string `json:"symbol"`
		MarginType string `json:"marginType"`
		Leverage   int    `json:"leverage"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析交易对当前设置失败: %w", err)
	}

	result := make(map[string]FuturesSymbolConfig, len(resp))
	for _, item := range resp {
		symbol := strings.ToUpper(strings.TrimSpace(item.Symbol))
		if symbol == "" {
			continue
		}
		result[symbol] = FuturesSymbolConfig{
			Symbol:     symbol,
			MarginType: strings.ToUpper(strings.TrimSpace(item.MarginType)),
			Leverage:   item.Leverage,
		}
	}
	return result, nil
}

func (c *Client) ChangeMarginType(ctx context.Context, symbol string, marginType string) error {
	if marginType != "ISOLATED" && marginType != "CROSSED" {
		return fmt.Errorf("保证金模式只能是 ISOLATED 或 CROSSED,收到 %q", marginType)
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	params.Set("marginType", marginType)
	_, err := c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/marginType", params)
	return err
}

func (c *Client) ChangeLeverage(ctx context.Context, symbol string, leverage int) (int, error) {
	if leverage < 1 || leverage > 125 {
		return 0, fmt.Errorf("杠杆倍数必须在 1 ~ 125 之间,收到 %d", leverage)
	}
	params := url.Values{}
	params.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	params.Set("leverage", strconv.Itoa(leverage))
	data, err := c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/leverage", params)
	if err != nil {
		return 0, err
	}

	var resp struct {
		Leverage int `json:"leverage"`
	}
	if json.Unmarshal(data, &resp) == nil && resp.Leverage > 0 {
		return resp.Leverage, nil
	}
	return leverage, nil
}

func (c *Client) DisableMultiAssetsMode(ctx context.Context) error {
	params := url.Values{}
	params.Set("multiAssetsMargin", "false")
	_, err := c.doSignedRequest(ctx, http.MethodPost, c.futuresURL, "/fapi/v1/multiAssetsMargin", params)
	return err
}

func APIErrorCode(err error) (code int, msg string, ok bool) {
	var apiErr *binanceCodeError
	if errors.As(err, &apiErr) {
		return apiErr.Code, apiErr.Msg, true
	}
	return 0, "", false
}

func IsRateLimitError(err error) bool {
	var limitErr *RateLimitError
	return errors.As(err, &limitErr)
}

func NewAPIError(code int, msg string) error {
	return &binanceCodeError{Code: code, Msg: msg}
}

func (c *Client) EgressLabel() string {
	return runtimelog.EgressLabel(c.egress)
}
