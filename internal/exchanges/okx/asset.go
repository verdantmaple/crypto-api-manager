package okx

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/crypto-manager/internal/models"
)

func (c *Client) Withdraw(ctx context.Context, req models.WithdrawRequest) (*models.WithdrawResponse, error) {
	withdrawType := models.NormalizeWithdrawType(string(req.WithdrawType))
	dest := "4"
	fee := "0"
	if withdrawType == models.WithdrawTypeInternal {
		dest = "3"
	}
	if withdrawType == models.WithdrawTypeOnChain {
		fees, err := c.GetWithdrawFees(ctx, req.Coin)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch withdraw fee: %w", err)
		}

		for _, f := range fees {
			if f.Network == req.Network {
				fee = f.Fee
				break
			}
		}
		if fee == "" {
			return nil, fmt.Errorf("missing withdraw fee config for %s on %s", req.Coin, req.Network)
		}
	}

	payload := map[string]interface{}{
		"ccy":    req.Coin,
		"amt":    req.Amount,
		"dest":   dest,
		"toAddr": req.Address,
		"fee":    fee,
	}
	if withdrawType == models.WithdrawTypeOnChain && req.Network != "" {
		payload["chain"] = req.Network
	}
	if req.AddressTag != "" {
		payload["toAddr"] = req.Address + ":" + req.AddressTag
	}

	bodyBytes, _ := json.Marshal(payload)
	bodyStr := string(bodyBytes)

	respBody, err := c.doRequest(ctx, http.MethodPost, "/api/v5/asset/withdrawal", bodyStr, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("withdraw request failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse withdraw response: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX withdraw failed [%s]: %s", resp.Code, resp.Msg)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("empty withdraw response")
	}

	raw, _ := json.Marshal(resp.Data[0])
	var r struct {
		WdID  string `json:"wdId"`
		Amt   string `json:"amt"`
		Chain string `json:"chain"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("failed to parse withdraw result: %w", err)
	}
	slog.Info("OKX withdraw submitted", "coin", req.Coin, "amount", req.Amount, "withdraw_id", r.WdID)

	return &models.WithdrawResponse{
		WithdrawID: r.WdID,
		TxID:       "",
		Coin:       req.Coin,
		Amount:     r.Amt,
		Network:    r.Chain,
		Address:    req.Address,
		Status:     "submitted",
	}, nil
}

func (c *Client) CancelWithdraw(ctx context.Context, withdrawID string) error {
	if strings.TrimSpace(withdrawID) == "" {
		return fmt.Errorf("withdraw id is required")
	}

	payload := map[string]interface{}{
		"wdId": withdrawID,
	}
	bodyBytes, _ := json.Marshal(payload)
	respBody, err := c.doRequest(ctx, http.MethodPost, "/api/v5/asset/cancel-withdrawal", string(bodyBytes), bodyBytes)
	if err != nil {
		return fmt.Errorf("cancel withdraw request failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return fmt.Errorf("parse cancel withdraw response failed: %w", err)
	}
	if resp.Code != "0" {
		return fmt.Errorf("OKX cancel withdraw failed [%s]: %s", resp.Code, resp.Msg)
	}
	return nil
}

func (c *Client) GetWithdrawHistory(ctx context.Context, coin string, limit int) ([]models.WithdrawRecord, error) {
	path := "/api/v5/asset/withdrawal-history"
	queryParts := []string{}
	if coin != "" {
		queryParts = append(queryParts, "ccy="+coin)
	}
	if limit > 0 {
		queryParts = append(queryParts, "limit="+strconv.Itoa(limit))
	}
	if len(queryParts) > 0 {
		path += "?"
		for i, part := range queryParts {
			if i > 0 {
				path += "&"
			}
			path += part
		}
	}

	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query withdraw history failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse withdraw history failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX withdraw history failed [%s]: %s", resp.Code, resp.Msg)
	}

	result := make([]models.WithdrawRecord, 0, len(resp.Data))
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var r struct {
			WdID   string `json:"wdId"`
			TxID   string `json:"txId"`
			Ccy    string `json:"ccy"`
			Chain  string `json:"chain"`
			To     string `json:"to"`
			Tag    string `json:"tag"`
			Memo   string `json:"memo"`
			Amt    string `json:"amt"`
			Fee    string `json:"fee"`
			FeeCcy string `json:"feeCcy"`
			State  string `json:"state"`
			Ts     string `json:"ts"`
		}
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		ts, _ := strconv.ParseInt(r.Ts, 10, 64)
		statusInfo := normalizeOKXWithdrawStatusFull(r.State)
		tag := r.Tag
		if tag == "" {
			tag = r.Memo
		}
		wdType := "onchain"
		if r.TxID == "" && statusInfo.Status == "completed" {
			wdType = "internal"
		}
		result = append(result, models.WithdrawRecord{
			WithdrawID:   r.WdID,
			TxID:         r.TxID,
			Coin:         r.Ccy,
			Network:      r.Chain,
			Address:      r.To,
			AddressTag:   tag,
			Amount:       r.Amt,
			Fee:          r.Fee,
			FeeCcy:       r.FeeCcy,
			Status:       statusInfo.Status,
			StatusRaw:    r.State,
			Cancellable:  statusInfo.Cancellable,
			WithdrawType: wdType,
			CreatedAt:    ts,
		})
	}
	return result, nil
}

func (c *Client) GetWithdrawFees(ctx context.Context, coin string) ([]models.WithdrawFeeInfo, error) {
	path := "/api/v5/asset/currencies"
	if coin != "" {
		path += "?ccy=" + coin
	}

	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query currencies failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse currencies failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX currencies failed [%s]: %s", resp.Code, resp.Msg)
	}

	result := make([]models.WithdrawFeeInfo, 0, len(resp.Data))
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var cur struct {
			Ccy         string `json:"ccy"`
			Chain       string `json:"chain"`
			CanDep      bool   `json:"canDep"`
			CanWd       bool   `json:"canWd"`
			CanInternal bool   `json:"canInternal"`
			MinWd       string `json:"minWd"`
			MaxWd       string `json:"maxWd"`
			Fee         string `json:"fee"`
			MinInternal string `json:"minInternal"`
			WdTickSz    string `json:"wdTickSz"`
			NeedTag     bool   `json:"needTag"`
			CtAddr      string `json:"ctAddr"`
		}
		if json.Unmarshal(raw, &cur) != nil {
			continue
		}
		networkName := cur.Chain
		if idx := len(cur.Ccy) + 1; idx < len(cur.Chain) {
			networkName = cur.Chain[idx:]
		}
		result = append(result, models.WithdrawFeeInfo{
			Coin:            cur.Ccy,
			Network:         cur.Chain,
			NetworkName:     networkName,
			Fee:             cur.Fee,
			MinAmount:       cur.MinWd,
			MaxAmount:       cur.MaxWd,
			WithdrawAllow:   cur.CanWd,
			DepositAllow:    cur.CanDep,
			InternalAllow:   cur.CanInternal,
			NeedTag:         cur.NeedTag,
			WithdrawTickSz:  cur.WdTickSz,
			MinInternal:     cur.MinInternal,
			ContractAddress: cur.CtAddr,
		})
	}
	return result, nil
}

func (c *Client) Transfer(ctx context.Context, req models.TransferRequest) (*models.TransferResponse, error) {
	fromAcct, toAcct, err := mapOKXAccountType(req.From, req.To)
	if err != nil {
		return nil, err
	}

	payload := map[string]interface{}{
		"ccy":  req.Coin,
		"amt":  req.Amount,
		"from": fromAcct,
		"to":   toAcct,
	}
	if req.TransferType != "" {
		payload["type"] = req.TransferType
	}
	if req.SubAccount != "" {
		payload["subAcct"] = req.SubAccount
	}

	bodyBytes, _ := json.Marshal(payload)
	bodyStr := string(bodyBytes)

	respBody, err := c.doRequest(ctx, http.MethodPost, "/api/v5/asset/transfer", bodyStr, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("transfer request failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("parse transfer response failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX transfer failed [%s]: %s", resp.Code, resp.Msg)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("transfer response is empty")
	}

	raw, _ := json.Marshal(resp.Data[0])
	var r struct {
		TransID string `json:"transId"`
		Ccy     string `json:"ccy"`
		Amt     string `json:"amt"`
		From    string `json:"from"`
		To      string `json:"to"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("parse transfer result failed: %w", err)
	}
	slog.Info("OKX transfer completed", "coin", req.Coin, "amount", req.Amount,
		"from", req.From, "to", req.To, "trans_id", r.TransID)

	return &models.TransferResponse{
		TransferID: r.TransID,
		Coin:       r.Ccy,
		Amount:     r.Amt,
		From:       string(req.From),
		To:         string(req.To),
		Status:     "success",
	}, nil
}

func (c *Client) GetTransferHistory(ctx context.Context, coin string, limit int) ([]models.TransferRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	transferTypes := []string{"130", "131"}
	var allRecords []models.TransferRecord

	for _, billType := range transferTypes {
		path := "/api/v5/asset/bills?"
		query := []string{"type=" + billType}
		if coin != "" {
			query = append(query, "ccy="+coin)
		}
		query = append(query, "limit="+strconv.Itoa(limit))
		path += strings.Join(query, "&")

		body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
		if err != nil {
			slog.Warn("query transfer bills failed", "type", billType, "error", err)
			continue
		}
		var resp okxResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			continue
		}
		if resp.Code != "0" {
			continue
		}

		for _, item := range resp.Data {
			raw, _ := json.Marshal(item)
			var r struct {
				BillID   string `json:"billId"`
				Ccy      string `json:"ccy"`
				BalChg   string `json:"balChg"`
				Bal      string `json:"bal"`
				Type     string `json:"type"`
				ClientID string `json:"clientId"`
				Ts       string `json:"ts"`
			}
			if json.Unmarshal(raw, &r) != nil {
				continue
			}
			ts, _ := strconv.ParseInt(r.Ts, 10, 64)
			from, to := "trading", "funding"
			if r.Type == "131" {
				from, to = "funding", "trading"
			}
			amt := r.BalChg
			if len(amt) > 0 && amt[0] == '-' {
				amt = amt[1:]
			}
			allRecords = append(allRecords, models.TransferRecord{
				TransferID:   r.BillID,
				Coin:         r.Ccy,
				Amount:       amt,
				From:         from,
				To:           to,
				TransferType: r.Type,
				Status:       "completed",
				CreatedAt:    ts,
			})
		}
	}

	for i := 0; i < len(allRecords); i++ {
		for j := i + 1; j < len(allRecords); j++ {
			if allRecords[j].CreatedAt > allRecords[i].CreatedAt {
				allRecords[i], allRecords[j] = allRecords[j], allRecords[i]
			}
		}
	}
	if len(allRecords) > limit {
		allRecords = allRecords[:limit]
	}
	return allRecords, nil
}

func (c *Client) GetAddressBook(ctx context.Context, coin string) ([]models.AddressBookEntry, error) {
	records, err := c.GetWithdrawHistory(ctx, coin, 200)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	result := make([]models.AddressBookEntry, 0, len(records))
	for _, row := range records {
		key := row.Coin + "|" + row.Network + "|" + row.Address + "|" + row.AddressTag
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, models.AddressBookEntry{
			Name:        "",
			Coin:        row.Coin,
			Network:     row.Network,
			Address:     row.Address,
			AddressTag:  row.AddressTag,
			OriginType:  "history",
			Whitelisted: false,
		})
	}
	return result, nil
}

func (c *Client) GetDepositHistory(ctx context.Context, coin string, limit int) ([]models.DepositRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	path := "/api/v5/asset/deposit-history"
	query := make([]string, 0, 3)
	if coin != "" {
		query = append(query, "ccy="+coin)
	}
	query = append(query, "limit="+strconv.Itoa(limit))
	path += "?" + strings.Join(query, "&")

	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query deposit history failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse deposit history failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX deposit history failed [%s]: %s", resp.Code, resp.Msg)
	}

	result := make([]models.DepositRecord, 0, len(resp.Data))
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var r struct {
			DepID      string `json:"depId"`
			TxID       string `json:"txId"`
			Ccy        string `json:"ccy"`
			Chain      string `json:"chain"`
			Amt        string `json:"amt"`
			From       string `json:"from"`
			To         string `json:"to"`
			State      string `json:"state"`
			Ts         string `json:"ts"`
			FromWdID   string `json:"fromWdId"`
			ActualConf string `json:"actualDepBlkConfirm"`
		}
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		ts, _ := strconv.ParseInt(r.Ts, 10, 64)
		depType := "onchain"
		if r.FromWdID != "" {
			depType = "internal"
		}
		result = append(result, models.DepositRecord{
			DepositID:  r.DepID,
			TxID:       r.TxID,
			Coin:       r.Ccy,
			Chain:      r.Chain,
			Amount:     r.Amt,
			From:       r.From,
			To:         r.To,
			Status:     normalizeOKXDepositStatus(r.State),
			StatusText: okxDepositStatusText(r.State),
			DepType:    depType,
			Confirm:    r.ActualConf,
			CreatedAt:  ts,
		})
	}
	return result, nil
}

func (c *Client) GetDepositAddress(ctx context.Context, coin string, network string) ([]models.DepositAddress, error) {
	if coin == "" {
		return nil, fmt.Errorf("coin is required for deposit address query")
	}

	path := "/api/v5/asset/deposit-address?ccy=" + coin
	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query deposit address failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse deposit address failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX deposit address failed [%s]: %s", resp.Code, resp.Msg)
	}

	result := make([]models.DepositAddress, 0, len(resp.Data))
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var r struct {
			Ccy      string `json:"ccy"`
			Chain    string `json:"chain"`
			Addr     string `json:"addr"`
			Tag      string `json:"tag"`
			Memo     string `json:"memo"`
			PmtId    string `json:"pmtId"`
			Selected bool   `json:"selected"`
		}
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		tag := r.Tag
		if tag == "" {
			tag = r.Memo
		}
		if tag == "" {
			tag = r.PmtId
		}

		if network != "" && r.Chain != network {
			continue
		}
		result = append(result, models.DepositAddress{
			Coin:     r.Ccy,
			Chain:    r.Chain,
			Address:  r.Addr,
			Tag:      tag,
			Memo:     r.Memo,
			Selected: r.Selected,
		})
	}
	return result, nil
}

func (c *Client) GetWithdrawDetailStatus(ctx context.Context, withdrawID string) (*models.WithdrawDetailStatus, error) {
	if withdrawID == "" {
		return nil, fmt.Errorf("withdraw id is required")
	}

	path := "/api/v5/asset/deposit-withdraw-status?wdId=" + withdrawID
	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query withdraw detail status failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse withdraw detail status failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX withdraw detail status failed [%s]: %s", resp.Code, resp.Msg)
	}

	if len(resp.Data) == 0 {
		return nil, nil
	}

	raw, _ := json.Marshal(resp.Data[0])
	var r struct {
		WdID            string `json:"wdId"`
		TxID            string `json:"txId"`
		State           string `json:"state"`
		EstCompleteTime string `json:"estCompleteTime"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("parse withdraw detail result failed: %w", err)
	}

	return &models.WithdrawDetailStatus{
		WdID:            r.WdID,
		TxID:            r.TxID,
		State:           r.State,
		EstCompleteTime: r.EstCompleteTime,
	}, nil
}

func (c *Client) GetCurrencies(ctx context.Context, coin string) ([]models.CurrencyInfo, error) {
	path := "/api/v5/asset/currencies"
	if coin != "" {
		path += "?ccy=" + coin
	}

	body, err := c.doRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, fmt.Errorf("query currencies failed: %w", err)
	}

	var resp okxResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parse currencies failed: %w", err)
	}
	if resp.Code != "0" {
		return nil, fmt.Errorf("OKX currencies failed [%s]: %s", resp.Code, resp.Msg)
	}

	result := make([]models.CurrencyInfo, 0, len(resp.Data))
	for _, item := range resp.Data {
		raw, _ := json.Marshal(item)
		var cur struct {
			Ccy         string `json:"ccy"`
			Name        string `json:"name"`
			Chain       string `json:"chain"`
			CanDep      bool   `json:"canDep"`
			CanWd       bool   `json:"canWd"`
			CanInternal bool   `json:"canInternal"`
			MinDep      string `json:"minDep"`
			MinWd       string `json:"minWd"`
			MaxWd       string `json:"maxWd"`
			Fee         string `json:"fee"`
			WdTickSz    string `json:"wdTickSz"`
			WdQuota     string `json:"wdQuota"`
			UsedWdQuota string `json:"usedWdQuota"`
			NeedTag     bool   `json:"needTag"`
			MainNet     bool   `json:"mainNet"`
		}
		if json.Unmarshal(raw, &cur) != nil {
			continue
		}
		result = append(result, models.CurrencyInfo{
			Coin:              cur.Ccy,
			Name:              cur.Name,
			Chain:             cur.Chain,
			CanDeposit:        cur.CanDep,
			CanWithdraw:       cur.CanWd,
			CanInternal:       cur.CanInternal,
			MinDeposit:        cur.MinDep,
			MinWithdraw:       cur.MinWd,
			MaxWithdraw:       cur.MaxWd,
			WithdrawFee:       cur.Fee,
			WithdrawTickSize:  cur.WdTickSz,
			WithdrawQuota:     cur.WdQuota,
			UsedWithdrawQuota: cur.UsedWdQuota,
			NeedTag:           cur.NeedTag,
			MainNet:           cur.MainNet,
		})
	}
	return result, nil
}

func normalizeOKXDepositStatus(state string) string {
	switch state {
	case "0":
		return "pending"
	case "1":
		return "confirming"
	case "2":
		return "completed"
	case "8":
		return "suspended"
	case "11":
		return "blacklisted"
	case "12":
		return "frozen"
	case "13":
		return "intercepted"
	case "14":
		return "kyc_limit"
	case "17":
		return "travel_rule"
	default:
		return "unknown"
	}
}

func okxDepositStatusText(state string) string {
	switch state {
	case "0":
		return "等待确认"
	case "1":
		return "确认到账"
	case "2":
		return "充值成功"
	case "8":
		return "暂停充值，恢复后自动到账"
	case "11":
		return "命中地址黑名单"
	case "12":
		return "账户或充值被冻结"
	case "13":
		return "子账户充值拦截"
	case "14":
		return "KYC限额"
	case "17":
		return "等待国际转账规则认证"
	default:
		return "未知状态"
	}
}

type okxWithdrawStatusInfo struct {
	Status      string
	Cancellable bool
}

func normalizeOKXWithdrawStatusFull(state string) okxWithdrawStatusInfo {
	switch state {
	case "0", "19", "17", "10":
		return okxWithdrawStatusInfo{Status: "pending", Cancellable: state == "0" || state == "17" || state == "19"}
	case "4", "5", "6", "8", "9", "12":
		return okxWithdrawStatusInfo{Status: "pending", Cancellable: false}
	case "7":
		return okxWithdrawStatusInfo{Status: "pending", Cancellable: false}
	case "1", "15", "16":
		return okxWithdrawStatusInfo{Status: "processing", Cancellable: false}
	case "-3":
		return okxWithdrawStatusInfo{Status: "cancelling", Cancellable: false}
	case "2":
		return okxWithdrawStatusInfo{Status: "completed", Cancellable: false}
	case "-1":
		return okxWithdrawStatusInfo{Status: "failed", Cancellable: false}
	case "-2":
		return okxWithdrawStatusInfo{Status: "cancelled", Cancellable: false}
	default:
		return okxWithdrawStatusInfo{Status: "unknown", Cancellable: false}
	}
}

func normalizeOKXWithdrawStatus(state string) string {
	return normalizeOKXWithdrawStatusFull(state).Status
}

func normalizeOKXTransferStatus(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success", "2":
		return "completed"
	case "failed", "-1":
		return "failed"
	case "pending", "0", "1":
		return "pending"
	default:
		return "submitted"
	}
}

func mapOKXAccountType(from, to models.AccountType) (string, string, error) {
	mapping := map[models.AccountType]string{
		models.AccountSpot:    "18",
		models.AccountFutures: "18",
		models.AccountFunding: "6",
		models.AccountMargin:  "5",
	}

	fromCode, ok1 := mapping[from]
	toCode, ok2 := mapping[to]

	if !ok1 || !ok2 {
		return "", "", fmt.Errorf("unsupported OKX account type: %s -> %s", from, to)
	}
	if fromCode == toCode {
		return "", "", fmt.Errorf("source and target account cannot be same: %s", from)
	}

	return fromCode, toCode, nil
}
