package binance

import (
	"context"
	"encoding/json"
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

func (c *Client) SubAccountTransfer(ctx context.Context, req models.SubAccountTransferRequest) (*models.TransferResponse, error) {

	fromIsSub := strings.TrimSpace(req.FromEmail) != ""
	toIsSub := strings.TrimSpace(req.ToEmail) != ""
	if fromIsSub == toIsSub {
		return nil, fmt.Errorf("子母划转必须一端是主账户、一端是子账户")
	}

	fromType, err := mapBinanceUniversalAccountType(req.From)
	if err != nil {
		return nil, err
	}
	toType, err := mapBinanceUniversalAccountType(req.To)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	if fromIsSub {
		params.Set("fromEmail", strings.TrimSpace(req.FromEmail))
	}
	if toIsSub {
		params.Set("toEmail", strings.TrimSpace(req.ToEmail))
	}
	params.Set("fromAccountType", fromType)
	params.Set("toAccountType", toType)
	params.Set("asset", strings.ToUpper(strings.TrimSpace(req.Coin)))
	params.Set("amount", strings.TrimSpace(req.Amount))
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	body, err := c.doSignedPostInQuery(ctx, c.spotURL, "/sapi/v1/sub-account/universalTransfer", params)
	if err != nil {
		return nil, fmt.Errorf("子母划转请求失败: %w", err)
	}

	var result struct {
		TranID       int64  `json:"tranId"`
		ClientTranID string `json:"clientTranId"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析子母划转响应失败: %w", err)
	}

	slog.Info("Binance sub-account transfer completed",
		"coin", req.Coin, "amount", req.Amount,
		"from_email", req.FromEmail, "to_email", req.ToEmail,
		"from_type", fromType, "to_type", toType, "tran_id", result.TranID)

	return &models.TransferResponse{
		TransferID: strconv.FormatInt(result.TranID, 10),
		Coin:       req.Coin,
		Amount:     req.Amount,
		From:       string(req.From),
		To:         string(req.To),
		Status:     "success",
	}, nil
}

func (c *Client) GetTransferableAmount(ctx context.Context, account models.AccountType, coin string) (string, error) {
	coin = strings.ToUpper(strings.TrimSpace(coin))
	if coin == "" {
		return "", fmt.Errorf("币种不能为空")
	}

	switch account {
	case models.AccountSpot:
		params := url.Values{}
		params.Set("omitZeroBalances", "true")
		data, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/account", params)
		if err != nil {
			return "", fmt.Errorf("查询现货余额失败: %w", err)
		}
		var resp binanceAccountResp
		if err := json.Unmarshal(data, &resp); err != nil {
			return "", fmt.Errorf("解析现货余额失败: %w", err)
		}
		for _, b := range resp.Balances {
			if strings.EqualFold(b.Asset, coin) {
				return b.Free, nil
			}
		}
		return "0", nil

	case models.AccountFutures:
		data, err := c.doSignedRequest(ctx, http.MethodGet, c.futuresURL, "/fapi/v2/balance", nil)
		if err != nil {
			return "", fmt.Errorf("查询U本位合约余额失败: %w", err)
		}
		var resp []struct {
			Asset             string `json:"asset"`
			AvailableBalance  string `json:"availableBalance"`
			MaxWithdrawAmount string `json:"maxWithdrawAmount"`
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return "", fmt.Errorf("解析U本位合约余额失败: %w", err)
		}
		for _, b := range resp {
			if !strings.EqualFold(b.Asset, coin) {
				continue
			}
			if strings.TrimSpace(b.MaxWithdrawAmount) != "" {
				return b.MaxWithdrawAmount, nil
			}
			return b.AvailableBalance, nil
		}
		return "0", nil

	default:
		return "", fmt.Errorf("暂不支持查询该账户类型的可划转余额: %s", account)
	}
}

func (c *Client) doSignedPostInQuery(ctx context.Context, baseURL, path string, params url.Values) (result []byte, retErr error) {
	signedQuery := c.sign(params)
	reqURL := fmt.Sprintf("%s%s?%s", baseURL, path, signedQuery)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("X-MBX-APIKEY", c.apiKey)

	if err := checkRateLimit(c.egress, req); err != nil {
		return nil, err
	}

	started := time.Now()
	var resp *http.Response
	defer func() { c.logRequest(ctx, http.MethodPost, path, resp, started, retErr) }()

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
			return nil, fmt.Errorf("Binance API 错误 [%d]: %s", apiErr.Code, apiErr.Msg)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}
	return respData, nil
}

func mapBinanceUniversalAccountType(account models.AccountType) (string, error) {
	switch account {
	case models.AccountSpot:
		return "SPOT", nil
	case models.AccountFutures:
		return "USDT_FUTURE", nil
	case models.AccountCoin:
		return "COIN_FUTURE", nil
	case models.AccountMargin:
		return "MARGIN", nil
	default:
		return "", fmt.Errorf("子母划转不支持该账户类型: %s", account)
	}
}
