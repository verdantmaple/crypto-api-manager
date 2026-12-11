package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/crypto-manager/internal/models"
)

func (c *Client) Withdraw(ctx context.Context, req models.WithdrawRequest) (*models.WithdrawResponse, error) {
	params := url.Values{}
	params.Set("coin", req.Coin)
	params.Set("address", req.Address)
	params.Set("amount", req.Amount)
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	if req.Network != "" {
		params.Set("network", req.Network)
	}
	if req.AddressTag != "" {
		params.Set("addressTag", req.AddressTag)
	}
	if req.WalletType > 0 {
		params.Set("walletType", strconv.Itoa(req.WalletType))
	}
	if req.WithdrawType == models.WithdrawTypeInternal {

		params.Set("transactionFeeFlag", "true")
	}

	body, err := c.doRequest(ctx, http.MethodPost, c.spotURL, "/sapi/v1/capital/withdraw/apply", params, true)
	if err != nil {
		return nil, fmt.Errorf("提币请求失败: %w", err)
	}

	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析提币响应失败: %w", err)
	}

	slog.Info("Binance withdraw submitted", "coin", req.Coin, "amount", req.Amount, "withdraw_id", result.ID)

	return &models.WithdrawResponse{
		WithdrawID: result.ID,
		TxID:       "",
		Coin:       req.Coin,
		Amount:     req.Amount,
		Network:    req.Network,
		Address:    req.Address,
		Status:     "submitted",
	}, nil
}

func (c *Client) CancelWithdraw(_ context.Context, _ string) error {
	return fmt.Errorf("binance withdraw does not support cancel via API")
}

func (c *Client) GetWithdrawHistory(ctx context.Context, coin string, limit int) ([]models.WithdrawRecord, error) {
	params := url.Values{}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	if coin != "" {
		params.Set("coin", coin)
	}
	if limit > 0 {
		params.Set("limit", strconv.Itoa(limit))
	}

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/withdraw/history", params, true)
	if err != nil {
		return nil, fmt.Errorf("查询提币记录失败: %w", err)
	}

	var records []struct {
		ID           string `json:"id"`
		TxID         string `json:"txId"`
		Coin         string `json:"coin"`
		Network      string `json:"network"`
		Address      string `json:"address"`
		AddressTag   string `json:"addressTag"`
		Amount       string `json:"amount"`
		Fee          string `json:"transactionFee"`
		Status       int    `json:"status"`
		TransferType int    `json:"transferType"`
		ApplyTime    string `json:"applyTime"`
	}
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("解析提币记录失败: %w", err)
	}

	result := make([]models.WithdrawRecord, 0, len(records))
	for _, r := range records {
		var ts int64
		if t, err := time.Parse("2006-01-02 15:04:05", r.ApplyTime); err == nil {
			ts = t.UnixMilli()
		}
		wdType := "onchain"
		if r.TransferType == 1 {
			wdType = "internal"
		}
		result = append(result, models.WithdrawRecord{
			WithdrawID:   r.ID,
			TxID:         r.TxID,
			Coin:         r.Coin,
			Network:      r.Network,
			Address:      r.Address,
			AddressTag:   r.AddressTag,
			Amount:       r.Amount,
			Fee:          r.Fee,
			FeeCcy:       r.Coin,
			Status:       normalizeBinanceWithdrawStatus(r.Status),
			StatusRaw:    strconv.Itoa(r.Status),
			Cancellable:  false,
			WithdrawType: wdType,
			CreatedAt:    ts,
		})
	}
	return result, nil
}

func (c *Client) GetWithdrawFees(ctx context.Context, coin string) ([]models.WithdrawFeeInfo, error) {
	params := url.Values{}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/config/getall", params, true)
	if err != nil {
		return nil, fmt.Errorf("查询币种配置失败: %w", err)
	}

	var configs []struct {
		Coin        string `json:"coin"`
		NetworkList []struct {
			Network         string `json:"network"`
			Name            string `json:"name"`
			WithdrawFee     string `json:"withdrawFee"`
			WithdrawMin     string `json:"withdrawMin"`
			WithdrawMax     string `json:"withdrawMax"`
			WithdrawEnable  bool   `json:"withdrawEnable"`
			DepositEnable   bool   `json:"depositEnable"`
			WithdrawTag     bool   `json:"withdrawTag"`
			ContractAddress string `json:"contractAddress"`
		} `json:"networkList"`
	}
	if err := json.Unmarshal(body, &configs); err != nil {
		return nil, fmt.Errorf("解析币种配置失败: %w", err)
	}

	var result []models.WithdrawFeeInfo
	for _, cfg := range configs {
		if coin != "" && cfg.Coin != coin {
			continue
		}
		for _, net := range cfg.NetworkList {
			result = append(result, models.WithdrawFeeInfo{
				Coin:            cfg.Coin,
				Network:         net.Network,
				NetworkName:     net.Name,
				Fee:             net.WithdrawFee,
				MinAmount:       net.WithdrawMin,
				MaxAmount:       net.WithdrawMax,
				WithdrawAllow:   net.WithdrawEnable,
				DepositAllow:    net.DepositEnable,
				NeedTag:         net.WithdrawTag,
				ContractAddress: net.ContractAddress,
			})
		}
	}
	return result, nil
}

func (c *Client) Transfer(ctx context.Context, req models.TransferRequest) (*models.TransferResponse, error) {
	transferType, err := mapBinanceTransferType(req.From, req.To)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	params.Set("type", transferType)
	params.Set("asset", req.Coin)
	params.Set("amount", req.Amount)
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	body, err := c.doRequest(ctx, http.MethodPost, c.spotURL, "/sapi/v1/asset/transfer", params, true)
	if err != nil {
		return nil, fmt.Errorf("划转请求失败: %w", err)
	}

	var result struct {
		TranID int64 `json:"tranId"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析划转响应失败: %w", err)
	}

	slog.Info("Binance transfer completed", "coin", req.Coin, "amount", req.Amount,
		"from", req.From, "to", req.To, "tran_id", result.TranID)

	return &models.TransferResponse{
		TransferID: strconv.FormatInt(result.TranID, 10),
		Coin:       req.Coin,
		Amount:     req.Amount,
		From:       string(req.From),
		To:         string(req.To),
		Status:     "success",
	}, nil
}

func (c *Client) GetTransferHistory(ctx context.Context, coin string, limit int) ([]models.TransferRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	records := make([]models.TransferRecord, 0, limit*len(binanceTransferTypeList))
	for _, transferType := range binanceTransferTypeList {
		params := url.Values{}
		params.Set("type", transferType)
		params.Set("current", "1")
		params.Set("size", strconv.Itoa(limit))
		params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
		params.Set("recvWindow", defaultRecvWindow)

		body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/asset/transfer", params, true)
		if err != nil {

			continue
		}

		var payload struct {
			Rows []struct {
				TranID          int64  `json:"tranId"`
				Asset           string `json:"asset"`
				Amount          string `json:"amount"`
				Timestamp       int64  `json:"timestamp"`
				Status          string `json:"status"`
				FromAccountType string `json:"fromAccountType"`
				ToAccountType   string `json:"toAccountType"`
			} `json:"rows"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			continue
		}

		for _, row := range payload.Rows {
			if coin != "" && row.Asset != coin {
				continue
			}
			records = append(records, models.TransferRecord{
				TransferID:   strconv.FormatInt(row.TranID, 10),
				Coin:         row.Asset,
				Amount:       row.Amount,
				From:         normalizeBinanceAccountType(row.FromAccountType),
				To:           normalizeBinanceAccountType(row.ToAccountType),
				TransferType: transferType,
				Status:       normalizeBinanceTransferStatus(row.Status),
				CreatedAt:    row.Timestamp,
			})
		}
	}

	sort.Slice(records, func(i, j int) bool {
		return records[i].CreatedAt > records[j].CreatedAt
	})
	if len(records) > limit {
		records = records[:limit]
	}
	return records, nil
}

func (c *Client) GetAddressBook(ctx context.Context, coin string) ([]models.AddressBookEntry, error) {
	params := url.Values{}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)
	if coin != "" {
		params.Set("coin", coin)
	}

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/withdraw/address/list", params, true)
	if err != nil {
		return nil, fmt.Errorf("query withdraw address list failed: %w", err)
	}

	var rows []struct {
		Address     string `json:"address"`
		AddressTag  string `json:"addressTag"`
		Coin        string `json:"coin"`
		Name        string `json:"name"`
		Network     string `json:"network"`
		OriginType  string `json:"originType"`
		WhiteStatus bool   `json:"whiteStatus"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("parse withdraw address list failed: %w", err)
	}

	result := make([]models.AddressBookEntry, 0, len(rows))
	for _, row := range rows {
		if coin != "" && row.Coin != coin {
			continue
		}
		result = append(result, models.AddressBookEntry{
			Name:        row.Name,
			Coin:        row.Coin,
			Network:     row.Network,
			Address:     row.Address,
			AddressTag:  row.AddressTag,
			OriginType:  row.OriginType,
			Whitelisted: row.WhiteStatus,
		})
	}
	return result, nil
}

func (c *Client) GetDepositHistory(ctx context.Context, coin string, limit int) ([]models.DepositRecord, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}

	params := url.Values{}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)
	params.Set("limit", strconv.Itoa(limit))
	if coin != "" {
		params.Set("coin", coin)
	}

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/deposit/hisrec", params, true)
	if err != nil {
		return nil, fmt.Errorf("查询充值记录失败: %w", err)
	}

	var records []struct {
		ID           string `json:"id"`
		TxID         string `json:"txId"`
		Coin         string `json:"coin"`
		Network      string `json:"network"`
		Amount       string `json:"amount"`
		Address      string `json:"address"`
		AddressTag   string `json:"addressTag"`
		Status       int    `json:"status"`
		TransferType int    `json:"transferType"`
		InsertTime   int64  `json:"insertTime"`
		ConfirmTimes string `json:"confirmTimes"`
	}
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("解析充值记录失败: %w", err)
	}

	result := make([]models.DepositRecord, 0, len(records))
	for _, r := range records {
		depType := "onchain"
		if r.TransferType == 1 {
			depType = "internal"
		}
		result = append(result, models.DepositRecord{
			DepositID:  r.ID,
			TxID:       r.TxID,
			Coin:       r.Coin,
			Chain:      r.Network,
			Amount:     r.Amount,
			From:       "",
			To:         r.Address,
			Status:     normalizeBinanceDepositStatus(r.Status),
			StatusText: binanceDepositStatusText(r.Status),
			DepType:    depType,
			Confirm:    r.ConfirmTimes,
			CreatedAt:  r.InsertTime,
		})
	}
	return result, nil
}

func (c *Client) GetDepositAddress(ctx context.Context, coin string, network string) ([]models.DepositAddress, error) {
	if coin == "" {
		return nil, fmt.Errorf("coin is required for deposit address query")
	}

	if network != "" {
		params := url.Values{}
		params.Set("coin", coin)
		params.Set("network", network)
		params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
		params.Set("recvWindow", defaultRecvWindow)

		body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/deposit/address", params, true)
		if err != nil {
			return nil, fmt.Errorf("查询充值地址失败: %w", err)
		}

		var row struct {
			Coin    string `json:"coin"`
			Address string `json:"address"`
			Tag     string `json:"tag"`
		}
		if err := json.Unmarshal(body, &row); err != nil {
			return nil, fmt.Errorf("解析充值地址失败: %w", err)
		}
		if row.Address == "" {
			return nil, fmt.Errorf("币安没有返回 %s 在 %s 网络上的充值地址", coin, network)
		}
		return []models.DepositAddress{{
			Coin:     row.Coin,
			Chain:    network,
			Address:  row.Address,
			Tag:      row.Tag,
			Selected: true,
		}}, nil
	}

	params := url.Values{}
	params.Set("coin", coin)
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/deposit/address/list", params, true)
	if err != nil {
		return nil, fmt.Errorf("查询充值地址失败: %w", err)
	}

	var rows []struct {
		Coin      string `json:"coin"`
		Address   string `json:"address"`
		Tag       string `json:"tag"`
		IsDefault int    `json:"isDefault"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("解析充值地址失败: %w", err)
	}

	result := make([]models.DepositAddress, 0, len(rows))
	for _, r := range rows {
		result = append(result, models.DepositAddress{
			Coin:     r.Coin,
			Chain:    "",
			Address:  r.Address,
			Tag:      r.Tag,
			Selected: r.IsDefault == 1,
		})
	}
	return result, nil
}

func (c *Client) GetWithdrawDetailStatus(_ context.Context, _ string) (*models.WithdrawDetailStatus, error) {
	return nil, nil
}

func (c *Client) GetCurrencies(ctx context.Context, coin string) ([]models.CurrencyInfo, error) {
	params := url.Values{}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)

	body, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/capital/config/getall", params, true)
	if err != nil {
		return nil, fmt.Errorf("查询币种配置失败: %w", err)
	}

	var configs []struct {
		Coin        string `json:"coin"`
		Name        string `json:"name"`
		NetworkList []struct {
			Network        string `json:"network"`
			Name           string `json:"name"`
			DepositEnable  bool   `json:"depositEnable"`
			WithdrawEnable bool   `json:"withdrawEnable"`
			WithdrawFee    string `json:"withdrawFee"`
			WithdrawMin    string `json:"withdrawMin"`
			WithdrawMax    string `json:"withdrawMax"`
			IsDefault      bool   `json:"isDefault"`
			WithdrawTag    bool   `json:"withdrawTag"`
		} `json:"networkList"`
	}
	if err := json.Unmarshal(body, &configs); err != nil {
		return nil, fmt.Errorf("解析币种配置失败: %w", err)
	}

	var result []models.CurrencyInfo
	for _, cfg := range configs {
		if coin != "" && cfg.Coin != coin {
			continue
		}
		for _, net := range cfg.NetworkList {
			result = append(result, models.CurrencyInfo{
				Coin:        cfg.Coin,
				Name:        cfg.Name,
				Chain:       net.Network,
				CanDeposit:  net.DepositEnable,
				CanWithdraw: net.WithdrawEnable,
				MinWithdraw: net.WithdrawMin,
				MaxWithdraw: net.WithdrawMax,
				WithdrawFee: net.WithdrawFee,
				NeedTag:     net.WithdrawTag,
				MainNet:     net.IsDefault,
			})
		}
	}
	return result, nil
}

func normalizeBinanceDepositStatus(status int) string {
	switch status {
	case 0:
		return "pending"
	case 6:
		return "credited"
	case 1:
		return "completed"
	case 7:
		return "wrong_deposit"
	case 8:
		return "waiting_confirm"
	default:
		return "unknown"
	}
}

func binanceDepositStatusText(status int) string {
	switch status {
	case 0:
		return "待确认"
	case 6:
		return "已到账待解锁"
	case 1:
		return "充值成功"
	case 7:
		return "错误充值"
	case 8:
		return "待用户确认"
	default:
		return "未知状态"
	}
}

func normalizeBinanceWithdrawStatus(status int) string {
	switch status {
	case 0:
		return "pending"
	case 2:
		return "pending"
	case 4:
		return "submitted"
	case 6:
		return "completed"
	case 1:
		return "cancelled"
	case 3, 5:
		return "failed"
	default:
		return "unknown"
	}
}

func mapBinanceTransferType(from, to models.AccountType) (string, error) {
	key := string(from) + "_" + string(to)
	mapping := map[string]string{
		"spot_futures":      "MAIN_UMFUTURE",
		"futures_spot":      "UMFUTURE_MAIN",
		"spot_funding":      "MAIN_FUNDING",
		"funding_spot":      "FUNDING_MAIN",
		"funding_futures":   "FUNDING_UMFUTURE",
		"futures_funding":   "UMFUTURE_FUNDING",
		"spot_coin_futures": "MAIN_CMFUTURE",
		"coin_futures_spot": "CMFUTURE_MAIN",
		"spot_margin":       "MAIN_MARGIN",
		"margin_spot":       "MARGIN_MAIN",
	}
	if t, ok := mapping[key]; ok {
		return t, nil
	}
	return "", fmt.Errorf("不支持的划转方向: %s → %s", from, to)
}

var binanceTransferTypeList = []string{
	"MAIN_UMFUTURE",
	"UMFUTURE_MAIN",
	"MAIN_FUNDING",
	"FUNDING_MAIN",
	"FUNDING_UMFUTURE",
	"UMFUTURE_FUNDING",
	"MAIN_CMFUTURE",
	"CMFUTURE_MAIN",
	"MAIN_MARGIN",
	"MARGIN_MAIN",
}

func normalizeBinanceAccountType(raw string) string {
	switch raw {
	case "MAIN":
		return "spot"
	case "FUNDING":
		return "funding"
	case "UMFUTURE":
		return "futures"
	case "CMFUTURE":
		return "coin_futures"
	case "MARGIN":
		return "margin"
	default:
		return raw
	}
}

func normalizeBinanceTransferStatus(raw string) string {
	switch raw {
	case "CONFIRMED", "SUCCESS":
		return "completed"
	case "PENDING":
		return "pending"
	case "FAILED":
		return "failed"
	default:
		return "submitted"
	}
}
