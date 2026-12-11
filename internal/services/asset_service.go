package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

type AssetService struct {
	exchangeService *ExchangeService
	apiKeyService   *APIKeyService
}

func NewAssetService(exchangeService *ExchangeService, apiKeyService *APIKeyService) *AssetService {
	return &AssetService{
		exchangeService: exchangeService,
		apiKeyService:   apiKeyService,
	}
}

func (s *AssetService) Withdraw(req models.WithdrawOrderRequest) (*models.WithdrawResponse, error) {
	client, err := s.getAssetClient(req.APIKeyID)
	if err != nil {
		return nil, err
	}

	apiKey, err := s.apiKeyService.GetByID(req.APIKeyID)
	if err != nil {
		return nil, err
	}

	withdrawType := models.NormalizeWithdrawType(req.WithdrawType)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := client.Withdraw(ctx, models.WithdrawRequest{
		Coin:         req.Coin,
		Address:      req.Address,
		Amount:       req.Amount,
		Network:      req.Network,
		AddressTag:   req.AddressTag,
		WalletType:   req.WalletType,
		WithdrawType: withdrawType,
	})
	if err != nil {
		slog.Error("Withdraw failed", "api_key_id", req.APIKeyID, "coin", req.Coin, "error", err)
		s.persistLocalWithdrawRecord(apiKey, req, withdrawType, nil, err)
		return nil, err
	}

	s.persistLocalWithdrawRecord(apiKey, req, withdrawType, resp, nil)
	slog.Info("Withdraw submitted", "api_key_id", req.APIKeyID, "coin", req.Coin,
		"amount", req.Amount, "withdraw_id", resp.WithdrawID)
	return resp, nil
}

func (s *AssetService) BatchWithdraw(reqs []models.WithdrawOrderRequest) []models.BatchOperationResult {
	results := make([]models.BatchOperationResult, len(reqs))
	var wg sync.WaitGroup

	for i, req := range reqs {
		wg.Add(1)
		go func(idx int, r models.WithdrawOrderRequest) {
			defer wg.Done()

			label, exchange := s.getAPIKeyInfo(r.APIKeyID)
			result := models.BatchOperationResult{
				APIKeyID:    r.APIKeyID,
				APIKeyLabel: label,
				Exchange:    exchange,
			}

			resp, err := s.Withdraw(r)
			if err != nil {
				result.Success = false
				result.Message = err.Error()
			} else {
				result.Success = true
				result.Message = fmt.Sprintf("Withdraw submitted, ID: %s", resp.WithdrawID)
			}

			results[idx] = result
		}(i, req)
	}

	wg.Wait()
	return results
}

func (s *AssetService) GetWithdrawHistory(apiKeyID uint, coin string, limit int) ([]models.WithdrawRecord, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetWithdrawHistory(ctx, coin, limit)
}

func (s *AssetService) CancelWithdraw(apiKeyID uint, withdrawID string) error {
	if withdrawID == "" {
		return errors.New("withdraw id is required")
	}

	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.CancelWithdraw(ctx, withdrawID)
}

func (s *AssetService) GetWithdrawFees(apiKeyID uint, coin string) ([]models.WithdrawFeeInfo, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetWithdrawFees(ctx, coin)
}

func (s *AssetService) GetLocalWithdrawRecords(apiKeyID uint, limit int) ([]models.LocalWithdrawRecord, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}

	query := database.GetDB().Model(&models.LocalWithdrawRecord{})
	if apiKeyID > 0 {
		query = query.Where("api_key_id = ?", apiKeyID)
	}

	var records []models.LocalWithdrawRecord
	if err := query.Order("submitted_at DESC").Limit(limit).Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

func (s *AssetService) DeleteLocalWithdrawRecord(id uint) error {
	if id == 0 {
		return errors.New("invalid local record id")
	}
	return database.GetDB().Delete(&models.LocalWithdrawRecord{}, id).Error
}

func (s *AssetService) GetLocalTransferRecords(apiKeyID uint, limit int) ([]models.LocalTransferRecord, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}

	query := database.GetDB().Model(&models.LocalTransferRecord{})
	if apiKeyID > 0 {
		query = query.Where("api_key_id = ?", apiKeyID)
	}

	var records []models.LocalTransferRecord
	if err := query.Order("submitted_at DESC").Limit(limit).Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

func (s *AssetService) DeleteLocalTransferRecord(id uint) error {
	if id == 0 {
		return errors.New("invalid local transfer record id")
	}
	return database.GetDB().Delete(&models.LocalTransferRecord{}, id).Error
}

func (s *AssetService) GetDepositHistory(apiKeyID uint, coin string, limit int) ([]models.DepositRecord, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetDepositHistory(ctx, coin, limit)
}

func (s *AssetService) GetDepositAddress(apiKeyID uint, coin string, network string) ([]models.DepositAddress, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetDepositAddress(ctx, coin, network)
}

func (s *AssetService) GetWithdrawDetailStatus(apiKeyID uint, withdrawID string) (*models.WithdrawDetailStatus, error) {
	if withdrawID == "" {
		return nil, errors.New("withdraw id is required")
	}

	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetWithdrawDetailStatus(ctx, withdrawID)
}

func (s *AssetService) GetCurrencies(apiKeyID uint, coin string) ([]models.CurrencyInfo, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetCurrencies(ctx, coin)
}

func (s *AssetService) Transfer(req models.TransferOrderRequest) (*models.TransferResponse, error) {
	client, err := s.getAssetClient(req.APIKeyID)
	if err != nil {
		return nil, err
	}

	apiKey, err := s.apiKeyService.GetByID(req.APIKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := client.Transfer(ctx, models.TransferRequest{
		Coin:         req.Coin,
		Amount:       req.Amount,
		From:         req.From,
		To:           req.To,
		TransferType: req.TransferType,
		SubAccount:   req.SubAccount,
	})
	if err != nil {
		slog.Error("Transfer failed", "api_key_id", req.APIKeyID, "coin", req.Coin, "error", err)
		s.persistLocalTransferRecord(apiKey, req, nil, err)
		return nil, err
	}

	s.persistLocalTransferRecord(apiKey, req, resp, nil)
	slog.Info("Transfer completed", "api_key_id", req.APIKeyID, "coin", req.Coin,
		"amount", req.Amount, "from", req.From, "to", req.To, "transfer_id", resp.TransferID)
	return resp, nil
}

func (s *AssetService) GetTransferHistory(apiKeyID uint, coin string, limit int) ([]models.TransferRecord, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetTransferHistory(ctx, coin, limit)
}

func (s *AssetService) GetAddressBook(apiKeyID uint, coin string) ([]models.AddressBookEntry, error) {
	client, err := s.getAssetClient(apiKeyID)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	return client.GetAddressBook(ctx, coin)
}

func (s *AssetService) BatchTransfer(reqs []models.TransferOrderRequest) []models.BatchOperationResult {
	results := make([]models.BatchOperationResult, len(reqs))
	var wg sync.WaitGroup

	for i, req := range reqs {
		wg.Add(1)
		go func(idx int, r models.TransferOrderRequest) {
			defer wg.Done()

			label, exchange := s.getAPIKeyInfo(r.APIKeyID)
			result := models.BatchOperationResult{
				APIKeyID:    r.APIKeyID,
				APIKeyLabel: label,
				Exchange:    exchange,
			}

			resp, err := s.Transfer(r)
			if err != nil {
				result.Success = false
				result.Message = err.Error()
			} else {
				result.Success = true
				result.Message = fmt.Sprintf("Transfer success, ID: %s", resp.TransferID)
			}

			results[idx] = result
		}(i, req)
	}

	wg.Wait()
	return results
}

func (s *AssetService) GetSupportedAccountTypes(exchange string) []models.AccountType {
	switch models.Exchange(exchange) {
	case models.ExchangeBinance:
		return []models.AccountType{
			models.AccountSpot,
			models.AccountFutures,
			models.AccountFunding,
			models.AccountCoin,
			models.AccountMargin,
		}
	case models.ExchangeOKX:
		return []models.AccountType{
			models.AccountSpot,
			models.AccountFunding,
		}
	default:
		return []models.AccountType{
			models.AccountSpot,
			models.AccountFutures,
		}
	}
}

func (s *AssetService) getAssetClient(apiKeyID uint) (exchanges.AssetClient, error) {
	client, err := s.exchangeService.GetClient(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("failed to get exchange client: %w", err)
	}

	assetClient, ok := client.(exchanges.AssetClient)
	if !ok {
		return nil, fmt.Errorf("this exchange does not support withdraw/transfer yet")
	}

	return assetClient, nil
}

func (s *AssetService) getAPIKeyInfo(apiKeyID uint) (string, string) {
	key, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return fmt.Sprintf("Key#%d", apiKeyID), "unknown"
	}
	return key.Label, string(key.Exchange)
}

func (s *AssetService) persistLocalWithdrawRecord(
	apiKey *models.APIKey,
	req models.WithdrawOrderRequest,
	withdrawType models.WithdrawType,
	resp *models.WithdrawResponse,
	opErr error,
) {
	if apiKey == nil {
		return
	}

	record := models.LocalWithdrawRecord{
		LocalOrderID: buildLocalWithdrawOrderID(),
		UserID:       apiKey.UserID,
		APIKeyID:     req.APIKeyID,
		Exchange:     apiKey.Exchange,
		APIKeyLabel:  apiKey.Label,
		WithdrawType: string(withdrawType),
		Coin:         req.Coin,
		Network:      req.Network,
		Amount:       req.Amount,
		Address:      req.Address,
		AddressTag:   req.AddressTag,
		WalletType:   req.WalletType,
		SubmittedAt:  time.Now(),
	}

	if opErr != nil {
		record.LocalStatus = "failed"
		record.ExchangeStatus = "failed"
		record.ErrorMessage = opErr.Error()
	} else {
		record.LocalStatus = "submitted"
		record.ExchangeStatus = "submitted"
		if resp != nil {
			record.ExchangeWithdrawID = resp.WithdrawID
			record.TxID = resp.TxID
			if resp.Network != "" {
				record.Network = resp.Network
			}
			if resp.Status != "" {
				record.ExchangeStatus = resp.Status
			}
		}
	}

	if err := database.GetDB().Create(&record).Error; err != nil {
		slog.Warn("persist local withdraw record failed", "api_key_id", req.APIKeyID, "error", err)
	}
}

func buildLocalWithdrawOrderID() string {
	return fmt.Sprintf("LWD-%s-%06d", time.Now().Format("20060102150405"), time.Now().UnixNano()%1_000_000)
}

func (s *AssetService) persistLocalTransferRecord(
	apiKey *models.APIKey,
	req models.TransferOrderRequest,
	resp *models.TransferResponse,
	opErr error,
) {
	if apiKey == nil {
		return
	}

	record := models.LocalTransferRecord{
		LocalOrderID: buildLocalTransferOrderID(),
		UserID:       apiKey.UserID,
		APIKeyID:     req.APIKeyID,
		Exchange:     apiKey.Exchange,
		APIKeyLabel:  apiKey.Label,
		Coin:         req.Coin,
		Amount:       req.Amount,
		FromAccount:  string(req.From),
		ToAccount:    string(req.To),
		TransferType: req.TransferType,
		SubAccount:   req.SubAccount,
		SubmittedAt:  time.Now(),
	}

	if opErr != nil {
		record.LocalStatus = "failed"
		record.ExchangeStatus = "failed"
		record.ErrorMessage = opErr.Error()
	} else {
		record.LocalStatus = "submitted"
		record.ExchangeStatus = "submitted"
		if resp != nil {
			record.ExchangeTransferID = resp.TransferID
			if resp.Status != "" {
				record.ExchangeStatus = resp.Status
			}
		}
	}

	if err := database.GetDB().Create(&record).Error; err != nil {
		slog.Warn("persist local transfer record failed", "api_key_id", req.APIKeyID, "error", err)
	}
}

func buildLocalTransferOrderID() string {
	return fmt.Sprintf("LTR-%s-%06d", time.Now().Format("20060102150405"), time.Now().UnixNano()%1_000_000)
}
