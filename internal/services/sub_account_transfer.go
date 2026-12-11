package services

import (
	"context"
	"fmt"
	"log/slog"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

var subTransferAllowedAccounts = map[models.AccountType]bool{
	models.AccountSpot:    true,
	models.AccountFutures: true,
}

type subTransferPrepared struct {
	index     int
	req       models.SubAccountTransferOrderRequest
	subKey    *models.APIKey
	masterKey *models.APIKey
	subEmail  string
	amount    *big.Rat
	sourceKey *models.APIKey
}

func (s *AssetService) GetTransferableAmount(apiKeyID uint, coin string, account models.AccountType) (string, error) {
	subClient, err := s.getSubAccountClient(apiKeyID)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return subClient.GetTransferableAmount(ctx, account, coin)
}

func (s *AssetService) BatchSubAccountTransfer(reqs []models.SubAccountTransferOrderRequest) []models.BatchOperationResult {
	results := make([]models.BatchOperationResult, len(reqs))
	prepared := make([]*subTransferPrepared, 0, len(reqs))

	for i, req := range reqs {
		results[i] = models.BatchOperationResult{APIKeyID: req.SubKeyID}

		p, err := s.prepareSubTransfer(i, req)
		if err != nil {
			results[i].Success = false
			results[i].Message = err.Error()

			if key, getErr := s.apiKeyService.GetByID(req.SubKeyID); getErr == nil {
				results[i].APIKeyLabel = key.Label
				results[i].Exchange = string(key.Exchange)
			}
			continue
		}

		results[i].APIKeyLabel = buildSubTransferLabel(p)
		results[i].Exchange = string(p.masterKey.Exchange)
		prepared = append(prepared, p)
	}

	type balanceGroup struct {
		sourceKey *models.APIKey
		account   models.AccountType
		coin      string
		total     *big.Rat
		members   []*subTransferPrepared
	}
	groups := make(map[string]*balanceGroup)
	groupOrder := make([]string, 0)
	for _, p := range prepared {
		groupKey := fmt.Sprintf("%d|%s|%s", p.sourceKey.ID, p.req.From, p.req.Coin)
		g, ok := groups[groupKey]
		if !ok {
			g = &balanceGroup{
				sourceKey: p.sourceKey,
				account:   p.req.From,
				coin:      p.req.Coin,
				total:     new(big.Rat),
			}
			groups[groupKey] = g
			groupOrder = append(groupOrder, groupKey)
		}
		g.total.Add(g.total, p.amount)
		g.members = append(g.members, p)
	}

	passed := make(map[int]bool)
	for _, groupKey := range groupOrder {
		g := groups[groupKey]
		available, err := s.GetTransferableAmount(g.sourceKey.ID, g.coin, g.account)
		failMessage := ""
		if err != nil {
			failMessage = fmt.Sprintf("查询源账户余额失败,已取消划转: %v", err)
		} else {
			availableRat, ok := new(big.Rat).SetString(strings.TrimSpace(available))
			if !ok {
				failMessage = fmt.Sprintf("源账户余额格式无法识别(%s),已取消划转", available)
			} else if g.total.Cmp(availableRat) > 0 {
				failMessage = fmt.Sprintf("源账户可用余额不足: 可划转 %s %s,本批合计 %s %s",
					available, g.coin, formatRat(g.total), g.coin)
			}
		}

		for _, p := range g.members {
			if failMessage != "" {
				results[p.index].Success = false
				results[p.index].Message = failMessage
			} else {
				passed[p.index] = true
			}
		}
	}

	for _, p := range prepared {
		if !passed[p.index] {
			continue
		}
		resp, err := s.executeSubTransfer(p)
		if err != nil {
			results[p.index].Success = false
			results[p.index].Message = err.Error()
			continue
		}
		results[p.index].Success = true
		results[p.index].Message = fmt.Sprintf("划转成功, ID: %s", resp.TransferID)
	}

	return results
}

func (s *AssetService) prepareSubTransfer(index int, req models.SubAccountTransferOrderRequest) (*subTransferPrepared, error) {

	req.Coin = strings.ToUpper(strings.TrimSpace(req.Coin))
	if req.Coin == "" {
		return nil, fmt.Errorf("请选择币种")
	}
	amount, ok := new(big.Rat).SetString(strings.TrimSpace(req.Amount))
	if !ok || amount.Sign() <= 0 {
		return nil, fmt.Errorf("划转数量无效: %s", req.Amount)
	}
	req.Amount = strings.TrimSpace(req.Amount)
	if req.Direction != models.SubTransferSubToMaster && req.Direction != models.SubTransferMasterToSub {
		return nil, fmt.Errorf("划转方向无效: %s", req.Direction)
	}
	if !subTransferAllowedAccounts[req.From] || !subTransferAllowedAccounts[req.To] {
		return nil, fmt.Errorf("子母划转只支持现货 / U本位合约账户")
	}

	subRecord, err := s.apiKeyService.GetByID(req.SubKeyID)
	if err != nil {
		return nil, fmt.Errorf("找不到子账户记录 #%d", req.SubKeyID)
	}
	subGroup, err := loadAccountGroupRecords(subRecord)
	if err != nil {
		return nil, err
	}

	subEmail := ""
	var parentID *uint
	for i := range subGroup {
		if subEmail == "" && strings.TrimSpace(subGroup[i].SubAccountEmail) != "" {
			subEmail = strings.TrimSpace(subGroup[i].SubAccountEmail)
		}
		if parentID == nil && subGroup[i].ParentKeyID != nil && *subGroup[i].ParentKeyID != 0 {
			parentID = subGroup[i].ParentKeyID
		}
	}
	if parentID == nil {
		return nil, fmt.Errorf("「%s」未关联主账户,无法子母划转", subRecord.Label)
	}
	if subEmail == "" {
		return nil, fmt.Errorf("「%s」未填写子账户邮箱,无法子母划转(请在编辑里补填)", subRecord.Label)
	}

	parentRecord, err := s.apiKeyService.GetByID(*parentID)
	if err != nil {
		return nil, fmt.Errorf("「%s」登记的主账户已不存在", subRecord.Label)
	}
	if parentRecord.UserID != subRecord.UserID || parentRecord.Exchange != subRecord.Exchange {
		return nil, fmt.Errorf("「%s」与主账户不属于同一用户或同一交易所", subRecord.Label)
	}
	if parentRecord.ParentKeyID != nil && *parentRecord.ParentKeyID != 0 {
		return nil, fmt.Errorf("「%s」的主账户本身也是子账户,不支持多层划转", subRecord.Label)
	}
	masterGroup, err := loadAccountGroupRecords(parentRecord)
	if err != nil {
		return nil, err
	}
	if accountGroupName(parentRecord) == accountGroupName(subRecord) {
		return nil, fmt.Errorf("「%s」的主账户就是它自己,无法划转", subRecord.Label)
	}

	subKey := pickPreferredRecord(subGroup)
	masterKey := pickPreferredRecord(masterGroup)

	p := &subTransferPrepared{
		index:     index,
		req:       req,
		subKey:    subKey,
		masterKey: masterKey,
		subEmail:  subEmail,
		amount:    amount,
	}
	if req.Direction == models.SubTransferSubToMaster {
		p.sourceKey = subKey
	} else {
		p.sourceKey = masterKey
	}
	return p, nil
}

func (s *AssetService) executeSubTransfer(p *subTransferPrepared) (*models.TransferResponse, error) {
	subClient, err := s.getSubAccountClient(p.masterKey.ID)
	if err != nil {
		return nil, err
	}

	adapterReq := models.SubAccountTransferRequest{
		Coin:   p.req.Coin,
		Amount: p.req.Amount,
		From:   p.req.From,
		To:     p.req.To,
	}
	if p.req.Direction == models.SubTransferSubToMaster {
		adapterReq.FromEmail = p.subEmail
	} else {
		adapterReq.ToEmail = p.subEmail
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := subClient.SubAccountTransfer(ctx, adapterReq)

	record := models.TransferOrderRequest{
		APIKeyID:     p.masterKey.ID,
		Coin:         p.req.Coin,
		Amount:       p.req.Amount,
		From:         p.req.From,
		To:           p.req.To,
		TransferType: string(p.req.Direction),
		SubAccount:   p.subEmail,
	}
	s.persistLocalTransferRecord(p.masterKey, record, resp, err)

	if err != nil {
		slog.Error("Sub-account transfer failed", "master_key_id", p.masterKey.ID, "sub_key_id", p.subKey.ID,
			"direction", p.req.Direction, "coin", p.req.Coin, "error", err)
		return nil, err
	}
	slog.Info("Sub-account transfer completed", "master_key_id", p.masterKey.ID, "sub_key_id", p.subKey.ID,
		"direction", p.req.Direction, "coin", p.req.Coin, "amount", p.req.Amount, "transfer_id", resp.TransferID)
	return resp, nil
}

func (s *AssetService) getSubAccountClient(apiKeyID uint) (exchanges.SubAccountClient, error) {
	client, err := s.exchangeService.GetClient(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("创建交易所客户端失败: %w", err)
	}
	subClient, ok := client.(exchanges.SubAccountClient)
	if !ok {
		return nil, fmt.Errorf("该交易所暂不支持子母账户划转")
	}
	return subClient, nil
}

func accountGroupName(key *models.APIKey) string {
	name := key.AccountName
	if name == "" {
		name = key.Label
	}
	if name == "" {
		name = strconv.FormatUint(uint64(key.ID), 10)
	}
	return strings.ToLower(strings.TrimSpace(name))
}

func loadAccountGroupRecords(key *models.APIKey) ([]models.APIKey, error) {
	var candidates []models.APIKey
	err := database.GetDB().
		Where("user_id = ? AND exchange = ?", key.UserID, key.Exchange).
		Find(&candidates).Error
	if err != nil {
		return nil, fmt.Errorf("读取账户记录失败: %w", err)
	}

	target := accountGroupName(key)
	group := make([]models.APIKey, 0, 2)
	for i := range candidates {
		if accountGroupName(&candidates[i]) == target {
			group = append(group, candidates[i])
		}
	}
	if len(group) == 0 {

		group = append(group, *key)
	}
	return group, nil
}

func pickPreferredRecord(group []models.APIKey) *models.APIKey {
	best := &group[0]
	for i := 1; i < len(group); i++ {
		candidate := &group[i]
		if candidate.IsActive != best.IsActive {
			if candidate.IsActive {
				best = candidate
			}
			continue
		}
		candidateIsREST := candidate.APIMode == models.APIModeREST
		bestIsREST := best.APIMode == models.APIModeREST
		if candidateIsREST != bestIsREST {
			if candidateIsREST {
				best = candidate
			}
			continue
		}
		if candidate.ID < best.ID {
			best = candidate
		}
	}
	return best
}

func buildSubTransferLabel(p *subTransferPrepared) string {
	if p.req.Direction == models.SubTransferSubToMaster {
		return fmt.Sprintf("%s → %s", p.subKey.Label, p.masterKey.Label)
	}
	return fmt.Sprintf("%s → %s", p.masterKey.Label, p.subKey.Label)
}

func formatRat(value *big.Rat) string {
	text := value.FloatString(8)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(text, "0")
		text = strings.TrimSuffix(text, ".")
	}
	return text
}
