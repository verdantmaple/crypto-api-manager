package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"gorm.io/gorm"
)

type ExchangeService struct {
	apiKeyService   *APIKeyService
	proxyService    *ProxyService
	settingsService *SettingsService
	mu              sync.RWMutex
	clients         map[uint]exchanges.ExchangeClient
	rulesMu         sync.RWMutex
	futuresRules    map[models.Exchange]map[string]futuresTradingRule
	rulesUpdated    map[models.Exchange]time.Time
	rulesTTL        time.Duration
}

func NewExchangeService(apiKeyService *APIKeyService, proxyService *ProxyService, settingsService *SettingsService) *ExchangeService {
	svc := &ExchangeService{
		apiKeyService:   apiKeyService,
		proxyService:    proxyService,
		settingsService: settingsService,
		clients:         make(map[uint]exchanges.ExchangeClient),
		futuresRules:    make(map[models.Exchange]map[string]futuresTradingRule),
		rulesUpdated:    make(map[models.Exchange]time.Time),
		rulesTTL:        defaultTradingRulesTTL,
	}
	svc.startTradingRulesAutoRefresh()
	return svc
}

func (s *ExchangeService) GetClient(apiKeyID uint) (exchanges.ExchangeClient, error) {
	s.mu.RLock()
	if client, ok := s.clients[apiKeyID]; ok {
		s.mu.RUnlock()
		return client, nil
	}
	s.mu.RUnlock()

	apiKey, plainAPIKey, plainSecret, plainPassphrase, plainWSKey, plainWSPrivateKey, err := s.apiKeyService.getDecryptedKey(apiKeyID)
	if err != nil {
		return nil, err
	}

	selectedAPIKey, selectedSecretKey, err := resolveRuntimeCredentials(
		apiKey.Exchange,
		apiKey.APIMode,
		plainAPIKey,
		plainSecret,
		plainWSKey,
		plainWSPrivateKey,
	)
	if err != nil {
		return nil, err
	}

	proxyURL, err := s.resolveProxyURL(apiKey)
	if err != nil {
		return nil, err
	}

	cfg := models.ExchangeConfig{
		Exchange:      apiKey.Exchange,
		APIKey:        selectedAPIKey,
		SecretKey:     selectedSecretKey,
		Passphrase:    plainPassphrase,
		WalletAddress: apiKey.WalletAddress,
		APIMode:       clientModeForRecord(apiKey),
		ProxyURL:      proxyURL,
		AccountLabel:  apiKey.AccountName,
	}
	if strings.TrimSpace(cfg.AccountLabel) == "" {
		cfg.AccountLabel = apiKey.Label
	}

	client, err := exchanges.NewClient(cfg)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.clients[apiKeyID] = client
	s.mu.Unlock()

	return client, nil
}

func (s *ExchangeService) resolveProxyURL(apiKey *models.APIKey) (string, error) {

	globalProxyOn := false
	if s.settingsService != nil {
		if st, err := s.settingsService.GetSettings(apiKey.UserID); err == nil && st != nil {
			globalProxyOn = st.ProxyEnabled
		}
	}

	if !globalProxyOn && !apiKey.UseProxy {
		return "", nil
	}

	proxies, err := s.proxyService.List(apiKey.UserID)
	if err != nil {
		return "", fmt.Errorf("读取代理列表失败: %w", err)
	}

	chosen, err := pickProxyForKey(proxies, apiKey.ProxyID, globalProxyOn, apiKey.UseProxy)
	if err != nil {
		return "", err
	}
	if chosen == nil {
		return "", nil
	}
	return buildProxyURL(chosen), nil
}

func (s *ExchangeService) publicHTTPClient(exchange models.Exchange) *http.Client {
	client := &http.Client{Timeout: defaultTradingRulesHTTPTimeout}

	var st models.AppSettings
	if err := database.GetDB().Where("proxy_enabled = ?", true).First(&st).Error; err != nil {

		return s.accountProxyHTTPClient(exchange, client)
	}

	proxies, err := s.proxyService.List(st.UserID)
	if err != nil {
		return client
	}

	var chosen *models.ProxyConfig
	for i := range proxies {
		if proxies[i].IsDefault && proxies[i].IsActive {
			chosen = &proxies[i]
			break
		}
	}
	if chosen == nil {
		for i := range proxies {
			if proxies[i].IsActive {
				chosen = &proxies[i]
				break
			}
		}
	}
	if chosen == nil {
		return client
	}

	proxyURL, err := url.Parse(buildProxyURL(chosen))
	if err != nil {
		return client
	}
	client.Transport = &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	return client
}

func (s *ExchangeService) accountProxyHTTPClient(exchange models.Exchange, fallback *http.Client) *http.Client {
	var keys []models.APIKey
	err := database.GetDB().
		Where("exchange = ? AND is_active = ? AND use_proxy = ?", exchange, true, true).
		Order("id ASC").Find(&keys).Error
	if err != nil {
		return fallback
	}
	for i := range keys {
		proxyText, err := s.resolveProxyURL(&keys[i])
		if err != nil || proxyText == "" {
			continue
		}
		proxyURL, err := url.Parse(proxyText)
		if err != nil {
			continue
		}
		return &http.Client{Timeout: fallback.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	}
	return fallback
}

func buildProxyURL(p *models.ProxyConfig) string {
	scheme := "http"
	if p.Type == models.ProxyTypeSOCKS5 {
		scheme = "socks5"
	}
	if p.Username != "" {
		return fmt.Sprintf("%s://%s:%s@%s:%d", scheme, p.Username, p.Password, p.Host, p.Port)
	}
	return fmt.Sprintf("%s://%s:%d", scheme, p.Host, p.Port)
}

func clientModeForRecord(apiKey *models.APIKey) models.APIMode {
	if apiKey.Exchange == models.ExchangeBinance && apiKey.APIMode == models.APIModeREST {
		return models.APIModeWebSocket
	}
	return apiKey.APIMode
}

func (s *ExchangeService) RemoveAllClients() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, client := range s.clients {
		client.Close()
		delete(s.clients, id)
	}
}

func (s *ExchangeService) RemoveClient(apiKeyID uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if client, ok := s.clients[apiKeyID]; ok {
		client.Close()
		delete(s.clients, apiKeyID)
	}
}

type APIKeyValidationResult struct {
	Valid       bool   `json:"valid"`
	Message     string `json:"message"`
	ErrorCode   string `json:"error_code"`
	Suggestion  string `json:"suggestion"`
	Exchange    string `json:"exchange"`
	Permissions string `json:"permissions"`
}

func (s *ExchangeService) ValidateAPIKey(apiKeyID uint) (*APIKeyValidationResult, error) {
	started := time.Now()
	result, err := s.validateAPIKeyInner(apiKeyID)
	s.logValidation(apiKeyID, result, err, time.Since(started))
	return result, err
}

func (s *ExchangeService) logValidation(apiKeyID uint, result *APIKeyValidationResult, err error, cost time.Duration) {
	exchange, account, kind := "", fmt.Sprintf("记录 %d", apiKeyID), ""
	if rec, recErr := s.apiKeyService.GetByID(apiKeyID); recErr == nil && rec != nil {
		exchange = string(rec.Exchange)
		account = accountDisplayName(rec.AccountName, rec.Label, rec.ID)
		mode := "REST"
		if rec.APIMode == models.APIModeWebSocket {
			mode = "WS"
		}
		if rec.Exchange == models.ExchangeBinance {

			mode = "HMAC"
			if rec.APIMode == models.APIModeWebSocket {
				mode = "Ed25519"
			}
		}
		kind = fmt.Sprintf("%s(ID %d)", mode, rec.ID)
	}
	seconds := cost.Seconds()
	switch {
	case err != nil:
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleUI, exchange, account, "验证 %s 出错: %v,耗时 %.1f 秒", kind, err, seconds)
	case result == nil:
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleUI, exchange, account, "验证 %s 没有结果,耗时 %.1f 秒", kind, seconds)
	case result.Valid:
		runtimelog.Addf(runtimelog.Success, runtimelog.ModuleUI, exchange, account, "验证 %s 通过: %s,耗时 %.1f 秒", kind, result.Message, seconds)
	default:
		text := result.Message
		if result.Suggestion != "" {
			text += ";建议: " + result.Suggestion
		}
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleUI, exchange, account, "验证 %s 未通过: %s,耗时 %.1f 秒", kind, text, seconds)
	}
}

func (s *ExchangeService) validateAPIKeyInner(apiKeyID uint) (*APIKeyValidationResult, error) {

	if rec, recErr := s.apiKeyService.GetByID(apiKeyID); recErr == nil && rec.Exchange == models.ExchangeBinance {
		return s.validateBinanceSavedKey(apiKeyID), nil
	}

	s.RemoveClient(apiKeyID)

	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return &APIKeyValidationResult{
			Valid:      false,
			Message:    fmt.Sprintf("创建交易所客户端失败: %v", err),
			Suggestion: "请检查 API Key 和 Secret Key 是否正确填写",
		}, nil
	}

	apiKey, _ := s.apiKeyService.GetByID(apiKeyID)
	exchangeName := ""
	if apiKey != nil {
		exchangeName = string(apiKey.Exchange)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, err = client.GetBalance(ctx)
	if err == nil {
		return &APIKeyValidationResult{
			Valid:    true,
			Message:  "API Key 验证通过，连接正常",
			Exchange: exchangeName,
		}, nil
	}

	errStr := err.Error()
	result := &APIKeyValidationResult{
		Valid:     false,
		Exchange:  exchangeName,
		ErrorCode: errStr,
	}

	result.Message, result.Suggestion = classifyExchangeError(exchangeName, errStr)

	return result, nil
}

func classifyExchangeError(exchange string, errStr string) (message string, suggestion string) {
	errLower := fmt.Sprintf("%s", errStr)

	if containsAny(errLower, "ip", "whitelist", "white list", "banned", "restricted",
		"-2015", "-1003", "50111", "WAF Limit") {
		return "IP 地址未在白名单中",
			"请登录交易所后台，在 API 管理中将当前 IP 添加到白名单。如使用代理，请添加代理服务器的出口 IP。"
	}

	if containsAny(errLower, "invalid api", "api-key", "apikey", "invalid key",
		"-2014", "-2008", "50100", "50101", "invalid credentials") {
		return "API Key 无效",
			"请检查 API Key 是否正确复制，确认没有多余的空格或换行。"
	}

	if containsAny(errLower, "signature", "secret", "hmac", "sign",
		"-1022", "50102", "50103", "invalid sign") {
		return "签名验证失败 (Secret Key 不正确)",
			"请检查 Secret Key 是否正确。如果交易所更换了密钥，请更新此处的 Secret Key。"
	}

	if containsAny(errLower, "passphrase", "50104") {
		return "Passphrase 不正确",
			"OKX 的 API 需要 Passphrase，请确认创建 API Key 时设置的口令。"
	}

	if containsAny(errLower, "permission", "not authorized", "unauthorized",
		"-2015", "-2016", "50110", "403") {
		return "API Key 权限不足",
			"请确认 API Key 已开启「读取」权限。如需交易，还需开启「交易」权限。"
	}

	if containsAny(errLower, "expired", "过期") {
		return "API Key 已过期",
			"请登录交易所后台重新生成 API Key。"
	}

	if containsAny(errLower, "rate limit", "too many", "429", "-1015") {
		return "请求频率过高",
			"请稍后再试。如果频繁出现，建议增大 REST API 轮询间隔。"
	}

	if containsAny(errLower, "timeout", "connection refused", "no such host",
		"dial tcp", "EOF", "TLS", "network") {
		return "网络连接失败",
			"请检查网络连接。如果交易所被屏蔽，请配置代理。"
	}

	return fmt.Sprintf("验证失败: %s", errStr),
		"请检查 API Key 配置是否正确，或联系交易所客服确认账号状态。"
}

func containsAny(s string, subs ...string) bool {
	lower := strings.ToLower(s)
	for _, sub := range subs {
		if strings.Contains(lower, strings.ToLower(sub)) {
			return true
		}
	}
	return false
}

func resolveRuntimeCredentials(
	exchange models.Exchange,
	apiMode models.APIMode,
	restAPIKey string,
	restSecret string,
	wsKey string,
	wsSecret string,
) (string, string, error) {
	restAPIKey = strings.TrimSpace(restAPIKey)
	restSecret = strings.TrimSpace(restSecret)
	wsKey = strings.TrimSpace(wsKey)
	wsSecret = strings.TrimSpace(wsSecret)

	selectedAPIKey := restAPIKey
	selectedSecret := restSecret

	if apiMode == models.APIModeWebSocket {
		if wsKey != "" {
			selectedAPIKey = wsKey
		}
		if wsSecret != "" {
			selectedSecret = wsSecret
		}
	}

	if exchange == models.ExchangeBinance || exchange == models.ExchangeOKX {
		selectedAPIKey = firstNonEmpty(selectedAPIKey, restAPIKey, wsKey)
		selectedSecret = firstNonPEM(selectedSecret, restSecret, wsSecret)

		if selectedSecret == "" && exchange == models.ExchangeBinance {
			pemSecret := firstNonEmpty(wsSecret, restSecret)
			if _, pemErr := binance.ParseEd25519PrivateKeyPEM(pemSecret); pemErr == nil {
				return firstNonEmpty(wsKey, restAPIKey), pemSecret, nil
			}
		}

		if selectedSecret == "" && (restSecret != "" || wsSecret != "") {
			return "", "", fmt.Errorf("%s 当前仅支持 HMAC Secret（非 PEM 私钥）", exchange)
		}
	}

	return selectedAPIKey, selectedSecret, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		t := strings.TrimSpace(v)
		if t != "" {
			return t
		}
	}
	return ""
}

func firstNonPEM(values ...string) string {
	for _, v := range values {
		t := strings.TrimSpace(v)
		if t == "" {
			continue
		}
		if !isPEMPrivateKey(t) {
			return t
		}
	}
	return ""
}

func isPEMPrivateKey(v string) bool {
	upper := strings.ToUpper(strings.TrimSpace(v))
	return strings.Contains(upper, "BEGIN PRIVATE KEY") ||
		strings.Contains(upper, "BEGIN RSA PRIVATE KEY") ||
		strings.Contains(upper, "BEGIN EC PRIVATE KEY")
}

func (s *ExchangeService) GetAllPositions(userID uint) ([]models.Position, error) {
	apiKeys, err := s.apiKeyService.List(userID)
	if err != nil {
		return nil, err
	}

	var allPositions []models.Position
	var mu sync.Mutex
	var wg sync.WaitGroup
	ctx := context.Background()

	for _, key := range apiKeys {

		if !key.IsActive {
			continue
		}
		wg.Add(1)
		go func(k models.APIKeyDecrypted) {
			defer wg.Done()
			client, err := s.GetClient(k.ID)
			if err != nil {
				return
			}
			positions, err := client.GetPositions(ctx)
			if err != nil {
				return
			}
			for i := range positions {
				positions[i].Exchange = k.Exchange
				positions[i].APIKeyID = k.ID
				positions[i].APIKeyLabel = k.Label
			}
			mu.Lock()
			allPositions = append(allPositions, positions...)
			mu.Unlock()
		}(key)
	}

	wg.Wait()
	return allPositions, nil
}

func (s *ExchangeService) GetAllBalances(userID uint) ([]models.SpotAsset, error) {
	apiKeys, err := s.apiKeyService.List(userID)
	if err != nil {
		return nil, err
	}

	var allAssets []models.SpotAsset
	var mu sync.Mutex
	var wg sync.WaitGroup
	ctx := context.Background()

	for _, key := range apiKeys {

		if !key.IsActive {
			continue
		}
		wg.Add(1)
		go func(k models.APIKeyDecrypted) {
			defer wg.Done()
			client, err := s.GetClient(k.ID)
			if err != nil {
				return
			}
			assets, err := client.GetBalance(ctx)
			if err != nil {
				return
			}
			for i := range assets {
				assets[i].Exchange = k.Exchange
				assets[i].APIKeyID = k.ID
				assets[i].APIKeyLabel = k.Label
			}
			mu.Lock()
			allAssets = append(allAssets, assets...)
			mu.Unlock()
		}(key)
	}

	wg.Wait()
	return allAssets, nil
}

func (s *ExchangeService) GetBalanceByAPIKey(apiKeyID uint) ([]models.SpotAsset, error) {
	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("获取交易所客户端失败: %w", err)
	}

	apiKey, _, _, _, _, _, err := s.apiKeyService.getDecryptedKey(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("获取 API Key 信息失败: %w", err)
	}

	ctx := context.Background()
	assets, err := client.GetBalance(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取余额失败: %w", err)
	}

	for i := range assets {
		assets[i].Exchange = apiKey.Exchange
		assets[i].APIKeyID = apiKey.ID
		assets[i].APIKeyLabel = apiKey.Label
	}

	return assets, nil
}

func (s *ExchangeService) GetFundingBalanceByAPIKey(apiKeyID uint) ([]models.FundingAsset, error) {
	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("获取交易所客户端失败: %w", err)
	}

	apiKey, _, _, _, _, _, err := s.apiKeyService.getDecryptedKey(apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("获取 API Key 信息失败: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	assets, err := client.GetFundingBalance(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取资金账户余额失败: %w", err)
	}

	for i := range assets {
		assets[i].Exchange = apiKey.Exchange
		assets[i].APIKeyID = apiKey.ID
		assets[i].APIKeyLabel = apiKey.Label
	}

	return assets, nil
}

func (s *ExchangeService) GetSupportedExchanges() []exchanges.ExchangeInfo {
	return exchanges.SupportedExchanges()
}

func (s *ExchangeService) CloseAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, client := range s.clients {
		client.Close()
		delete(s.clients, id)
	}
}

func (s *ExchangeService) PlaceOrder(userID uint, req models.PlaceOrderRequest) (*models.OrderResponse, error) {

	if req.APIKeyID == 0 {
		return nil, fmt.Errorf("请选择 API 密钥")
	}
	if req.Symbol == "" {
		return nil, fmt.Errorf("请输入交易对")
	}
	if req.Quantity == "" {
		return nil, fmt.Errorf("请输入数量")
	}
	if req.Market == "" {
		return nil, fmt.Errorf("请选择交易市场（现货/合约）")
	}
	if req.Type == models.OrderTypeLimit && req.Price == "" {
		return nil, fmt.Errorf("限价单必须输入价格")
	}
	if (req.Type == models.OrderTypeStopLimit || req.Type == models.OrderTypeStopMarket) && req.StopPrice == "" {
		return nil, fmt.Errorf("止损单必须输入触发价格")
	}

	apiKey, err := s.apiKeyService.GetByID(req.APIKeyID)
	if err != nil {
		return nil, fmt.Errorf("API 密钥不存在")
	}
	if !apiKey.IsActive {
		return nil, fmt.Errorf("该 API 密钥已禁用")
	}
	if apiKey.UserID != userID {
		return nil, fmt.Errorf("无权使用此 API 密钥")
	}

	normalizedReq, err := s.normalizePlaceOrderRequest(apiKey.Exchange, req)
	if err != nil {
		return nil, err
	}
	req = normalizedReq

	orderReq := models.OrderRequest{
		Symbol:       req.Symbol,
		Side:         req.Side,
		Type:         req.Type,
		PositionSide: req.PositionSide,
		Price:        req.Price,
		Quantity:     req.Quantity,
		StopPrice:    req.StopPrice,
		Leverage:     req.Leverage,
		ReduceOnly:   req.ReduceOnly,
		TimeInForce:  req.TimeInForce,
	}

	client, err := s.GetClient(req.APIKeyID)
	if err != nil {
		return nil, fmt.Errorf("创建交易所客户端失败: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var resp *models.OrderResponse
	if req.Market == "spot" {
		resp, err = client.SpotOrder(ctx, orderReq)
	} else {
		resp, err = client.FuturesOrder(ctx, orderReq)
	}
	if err != nil {
		return nil, fmt.Errorf("下单失败: %w", err)
	}

	s.apiKeyService.UpdateLastUsed(req.APIKeyID)

	rawJSON, _ := json.Marshal(resp)
	order := models.Order{
		UserID:          userID,
		APIKeyID:        req.APIKeyID,
		Exchange:        apiKey.Exchange,
		Market:          req.Market,
		ExchangeOrderID: resp.OrderID,
		Symbol:          resp.Symbol,
		Side:            resp.Side,
		Type:            resp.Type,
		PositionSide:    req.PositionSide,
		Price:           resp.Price,
		Quantity:        resp.Quantity,
		FilledQty:       resp.FilledQty,
		AvgPrice:        resp.AvgPrice,
		Status:          resp.Status,
		StopPrice:       req.StopPrice,
		Leverage:        req.Leverage,
		ReduceOnly:      req.ReduceOnly,
		RawData:         string(rawJSON),
		OrderTime:       time.UnixMilli(resp.CreatedTime),
		UpdateTime:      time.UnixMilli(resp.CreatedTime),
	}
	if err := database.GetDB().Create(&order).Error; err != nil {
		slog.Error("failed to persist order record", "err", err)

	}

	slog.Info("order placed", "exchange", apiKey.Exchange, "symbol", resp.Symbol,
		"side", resp.Side, "type", resp.Type, "orderId", resp.OrderID)

	return resp, nil
}

func (s *ExchangeService) CancelOrder(userID uint, apiKeyID uint, symbol string, orderID string, market string) error {
	if apiKeyID == 0 || symbol == "" || orderID == "" {
		return fmt.Errorf("参数不完整")
	}

	apiKey, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return fmt.Errorf("API 密钥不存在")
	}
	if apiKey.UserID != userID {
		return fmt.Errorf("无权使用此 API 密钥")
	}

	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return fmt.Errorf("创建交易所客户端失败: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if market == "spot" {
		err = client.CancelSpotOrder(ctx, symbol, orderID)
	} else {
		err = client.CancelFuturesOrder(ctx, symbol, orderID)
	}
	if err != nil {
		return fmt.Errorf("撤单失败: %w", err)
	}

	database.GetDB().Model(&models.Order{}).
		Where("exchange_order_id = ? AND api_key_id = ?", orderID, apiKeyID).
		Update("status", models.OrderStatusCanceled)

	slog.Info("order canceled", "exchange", apiKey.Exchange, "symbol", symbol, "orderId", orderID)
	return nil
}

func (s *ExchangeService) CancelConditionalOrder(userID uint, apiKeyID uint, symbol string, orderID string) error {
	if apiKeyID == 0 || symbol == "" || orderID == "" {
		return fmt.Errorf("参数不完整")
	}

	apiKey, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return fmt.Errorf("API 密钥不存在")
	}
	if apiKey.UserID != userID {
		return fmt.Errorf("无权使用此 API 密钥")
	}

	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return fmt.Errorf("创建交易所客户端失败: %w", err)
	}

	condClient, ok := client.(exchanges.ConditionalOrderClient)
	if !ok {
		return fmt.Errorf("%s 暂不支持撤销条件单", apiKey.Exchange)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := condClient.CancelConditionalOrder(ctx, symbol, orderID); err != nil {
		return fmt.Errorf("撤单失败: %w", err)
	}

	slog.Info("conditional order canceled", "exchange", apiKey.Exchange, "symbol", symbol, "algoId", orderID)
	return nil
}

func (s *ExchangeService) GetPrice(apiKeyID uint, symbol string) (string, error) {
	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return "", fmt.Errorf("创建交易所客户端失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.GetPrice(ctx, symbol)
}

func (s *ExchangeService) QuickClosePosition(userID uint, apiKeyID uint, symbol string, side models.PositionSide, quantity string, market string) (*models.OrderResponse, error) {

	var orderSide models.OrderSide
	if side == models.PositionSideLong {
		orderSide = models.OrderSideSell
	} else {
		orderSide = models.OrderSideBuy
	}

	normalizedQty := normalizePositiveQuantity(quantity)
	if normalizedQty == "" {
		return nil, fmt.Errorf("无效的平仓数量")
	}

	req := models.PlaceOrderRequest{
		APIKeyID:     apiKeyID,
		Market:       market,
		Symbol:       symbol,
		Side:         orderSide,
		Type:         models.OrderTypeMarket,
		PositionSide: side,
		Quantity:     normalizedQty,
		ReduceOnly:   true,
	}
	return s.PlaceOrder(userID, req)
}

func normalizePositiveQuantity(quantity string) string {
	trimmed := strings.TrimSpace(quantity)
	if trimmed == "" {
		return ""
	}

	value, err := strconv.ParseFloat(trimmed, 64)
	if err == nil {
		if value < 0 {
			value = -value
		}
		if value == 0 {
			return ""
		}
		return strconv.FormatFloat(value, 'f', -1, 64)
	}

	trimmed = strings.TrimPrefix(trimmed, "-")
	if trimmed == "0" || trimmed == "0.0" || trimmed == "" {
		return ""
	}
	return trimmed
}

type BatchCloseRequest struct {
	APIKeyID uint                `json:"api_key_id"`
	Symbol   string              `json:"symbol"`
	Side     models.PositionSide `json:"side"`
	Quantity string              `json:"quantity"`
	Market   string              `json:"market"`
}

func (s *ExchangeService) BatchClosePositions(userID uint, positions []BatchCloseRequest) []models.BatchOperationResult {
	results := make([]models.BatchOperationResult, len(positions))
	var wg sync.WaitGroup

	for i, pos := range positions {
		wg.Add(1)
		go func(idx int, p BatchCloseRequest) {
			defer wg.Done()

			result := models.BatchOperationResult{
				APIKeyID: p.APIKeyID,
			}

			keys, _ := s.apiKeyService.List(userID)
			for _, k := range keys {
				if k.ID == p.APIKeyID {
					result.APIKeyLabel = k.Label
					result.Exchange = string(k.Exchange)
					break
				}
			}

			resp, err := s.QuickClosePosition(userID, p.APIKeyID, p.Symbol, p.Side, p.Quantity, p.Market)
			if err != nil {
				result.Success = false
				result.Message = err.Error()
			} else {
				result.Success = true
				result.Message = fmt.Sprintf("平仓成功，订单号: %s", resp.OrderID)
			}

			results[idx] = result
		}(i, pos)
	}

	wg.Wait()
	return results
}

func (s *ExchangeService) GetOrderHistory(
	userID uint,
	exchange string,
	apiKeyID uint,
	market string,
	symbol string,
	startTime int64,
	endTime int64,
	page int,
	pageSize int,
) ([]models.Order, int64, error) {
	var orders []models.Order
	var total int64

	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var syncErr error
	if page == 1 && apiKeyID > 0 && market != "" {
		syncErr = s.syncOrderHistoryFromExchange(userID, apiKeyID, market, symbol, startTime, endTime, 1000)
		if syncErr != nil {
			slog.Warn("sync order history from exchange failed",
				"userID", userID,
				"apiKeyID", apiKeyID,
				"market", market,
				"symbol", symbol,
				"err", syncErr)
		}
	}

	query := database.GetDB().Where("user_id = ?", userID)
	if exchange != "" {
		query = query.Where("exchange = ?", exchange)
	}
	if apiKeyID > 0 {
		query = query.Where("api_key_id = ?", apiKeyID)
	}
	if market == "spot" {
		query = query.Where(
			"(market = ? OR (COALESCE(market, '') = '' AND leverage = 0 AND reduce_only = ? AND COALESCE(position_side, '') IN ?))",
			"spot",
			false,
			[]string{"", string(models.PositionSideBoth)},
		)
	} else if market == "futures" {
		query = query.Where(
			"(market = ? OR (COALESCE(market, '') = '' AND (leverage > 0 OR reduce_only = ? OR COALESCE(position_side, '') IN ?)))",
			"futures",
			true,
			[]string{string(models.PositionSideLong), string(models.PositionSideShort)},
		)
	}
	if symbol != "" {
		query = query.Where("symbol LIKE ?", "%"+symbol+"%")
	}
	if startTime > 0 {
		query = query.Where("order_time >= ?", time.UnixMilli(startTime))
	}
	if endTime > 0 {
		query = query.Where("order_time <= ?", time.UnixMilli(endTime))
	}

	query.Model(&models.Order{}).Count(&total)
	if total == 0 && syncErr != nil {
		return nil, 0, syncErr
	}

	err := query.Order("order_time DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&orders).Error
	return orders, total, err
}

func (s *ExchangeService) syncOrderHistoryFromExchange(
	userID uint,
	apiKeyID uint,
	market string,
	symbol string,
	startTime int64,
	endTime int64,
	limit int,
) error {
	if apiKeyID == 0 || market == "" {
		return nil
	}
	if limit <= 0 {
		limit = 200
	}

	apiKey, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return fmt.Errorf("api key not found: %w", err)
	}
	if apiKey.UserID != userID {
		return fmt.Errorf("no permission to use this api key")
	}

	client, err := s.GetClient(apiKeyID)
	if err != nil {
		return fmt.Errorf("get exchange client failed: %w", err)
	}

	var symbols []string
	if strings.TrimSpace(symbol) != "" {
		symbols = []string{strings.TrimSpace(symbol)}
	} else {
		resolvedSymbols, resolveErr := s.resolveOrderHistorySymbols(userID, apiKeyID, market, client)
		if resolveErr != nil {
			return resolveErr
		}
		if len(resolvedSymbols) == 0 {
			return fmt.Errorf("未找到可同步的交易对，请填写交易对后重试")
		}
		symbols = resolvedSymbols
	}

	var firstErr error
	successCount := 0
	for _, sym := range symbols {
		if sym == "" {
			continue
		}
		if err := s.syncOrderHistoryBySymbol(apiKey, client, userID, apiKeyID, market, sym, startTime, endTime, limit); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", sym, err)
			}
			slog.Warn("sync order history for symbol failed",
				"apiKeyID", apiKeyID,
				"exchange", apiKey.Exchange,
				"market", market,
				"symbol", sym,
				"err", err)
			continue
		}
		successCount++
	}
	if successCount == 0 && firstErr != nil {
		return firstErr
	}
	return nil
}

func (s *ExchangeService) resolveOrderHistorySymbols(
	userID uint,
	apiKeyID uint,
	market string,
	client exchanges.ExchangeClient,
) ([]string, error) {
	seen := make(map[string]struct{})
	result := make([]string, 0, 32)
	addSymbol := func(raw string) {
		sym := strings.TrimSpace(strings.ToUpper(raw))
		if sym == "" {
			return
		}
		if _, ok := seen[sym]; ok {
			return
		}
		seen[sym] = struct{}{}
		result = append(result, sym)
	}

	var localSymbols []string
	if err := database.GetDB().
		Model(&models.Order{}).
		Where("user_id = ? AND api_key_id = ?", userID, apiKeyID).
		Where("symbol <> ''").
		Distinct().
		Pluck("symbol", &localSymbols).Error; err != nil {
		return nil, err
	}
	for _, sym := range localSymbols {
		addSymbol(sym)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if openOrders, err := client.GetOpenOrders(ctx, ""); err == nil {
		for _, o := range openOrders {
			if market == "futures" {
				if o.ReduceOnly || o.Leverage > 0 ||
					o.PositionSide == models.PositionSideLong ||
					o.PositionSide == models.PositionSideShort ||
					o.PositionSide == models.PositionSideBoth {
					addSymbol(o.Symbol)
				}
				continue
			}
			if market == "spot" && o.PositionSide == "" {
				addSymbol(o.Symbol)
			}
		}
	}

	if market == "futures" {
		if positions, err := client.GetPositions(ctx); err == nil {
			for _, p := range positions {
				addSymbol(p.Symbol)
			}
		}
	}

	const maxSymbols = 40
	if len(result) > maxSymbols {
		result = result[:maxSymbols]
	}
	return result, nil
}

func (s *ExchangeService) syncOrderHistoryBySymbol(
	apiKey *models.APIKey,
	client exchanges.ExchangeClient,
	userID uint,
	apiKeyID uint,
	market string,
	symbol string,
	startTime int64,
	endTime int64,
	limit int,
) error {
	windowSize := orderHistoryWindowSize(apiKey.Exchange, market)
	if windowSize <= 0 || startTime <= 0 || endTime <= 0 || endTime <= startTime || (endTime-startTime+1) <= windowSize {
		return s.fetchAndPersistOrderHistoryWindow(apiKey, client, userID, apiKeyID, market, symbol, startTime, endTime, limit)
	}

	for winStart := startTime; winStart <= endTime; {
		winEnd := winStart + windowSize - 1
		if winEnd > endTime {
			winEnd = endTime
		}
		if err := s.fetchAndPersistOrderHistoryWindow(apiKey, client, userID, apiKeyID, market, symbol, winStart, winEnd, limit); err != nil {
			return err
		}
		if winEnd >= endTime {
			break
		}
		winStart = winEnd + 1
	}
	return nil
}

func orderHistoryWindowSize(exchange models.Exchange, market string) int64 {
	switch exchange {
	case models.ExchangeBinance:
		if market == "spot" {
			return int64((24 * time.Hour) / time.Millisecond)
		}
		if market == "futures" {
			return int64((7 * 24 * time.Hour) / time.Millisecond)
		}
	}
	return 0
}

func (s *ExchangeService) fetchAndPersistOrderHistoryWindow(
	apiKey *models.APIKey,
	client exchanges.ExchangeClient,
	userID uint,
	apiKeyID uint,
	market string,
	symbol string,
	startTime int64,
	endTime int64,
	limit int,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	history, err := client.GetOrderHistory(ctx, market, symbol, startTime, endTime, limit)
	if err != nil {
		return err
	}
	if len(history) == 0 {
		return nil
	}

	return s.persistOrderHistoryBatch(apiKey, userID, apiKeyID, market, symbol, startTime, endTime, history)
}

func (s *ExchangeService) persistOrderHistoryBatch(
	apiKey *models.APIKey,
	userID uint,
	apiKeyID uint,
	market string,
	symbol string,
	startTime int64,
	endTime int64,
	history []models.OrderInfoData,
) error {
	db := database.GetDB()
	for _, item := range history {
		orderID := strings.TrimSpace(item.OrderID)
		if orderID == "" {
			continue
		}
		if item.Side == "" {
			continue
		}

		createdMs := item.CreatedTime
		if createdMs <= 0 {
			createdMs = item.UpdatedTime
		}
		if createdMs > 0 {
			if startTime > 0 && createdMs < startTime {
				continue
			}
			if endTime > 0 && createdMs > endTime {
				continue
			}
		}

		orderTime := time.Now()
		if createdMs > 0 {
			orderTime = time.UnixMilli(createdMs)
		}
		updateMs := item.UpdatedTime
		if updateMs <= 0 {
			updateMs = createdMs
		}
		updateTime := orderTime
		if updateMs > 0 {
			updateTime = time.UnixMilli(updateMs)
		}

		orderType := item.Type
		if orderType == "" {
			orderType = models.OrderTypeMarket
		}
		status := item.Status
		if status == "" {
			status = models.OrderStatusNew
		}
		positionSide := item.PositionSide
		if positionSide == "" && market == "spot" {
			positionSide = models.PositionSideBoth
		}
		orderSymbol := strings.TrimSpace(item.Symbol)
		if orderSymbol == "" {
			orderSymbol = symbol
		}
		quantity := strings.TrimSpace(item.Quantity)
		if quantity == "" {
			quantity = strings.TrimSpace(item.FilledQty)
		}
		if quantity == "" {
			quantity = "0"
		}
		rawJSON, _ := json.Marshal(item)

		existing := models.Order{}
		err := db.Where(
			"user_id = ? AND api_key_id = ? AND exchange_order_id = ?",
			userID,
			apiKeyID,
			orderID,
		).First(&existing).Error
		if err == nil {
			updateMap := map[string]interface{}{
				"market":        market,
				"symbol":        orderSymbol,
				"side":          item.Side,
				"type":          orderType,
				"position_side": positionSide,
				"price":         item.Price,
				"quantity":      quantity,
				"filled_qty":    item.FilledQty,
				"avg_price":     item.AvgPrice,
				"status":        status,
				"stop_price":    item.StopPrice,
				"pnl":           item.PnL,
				"fee":           item.Fee,
				"fee_asset":     item.FeeAsset,
				"leverage":      item.Leverage,
				"reduce_only":   item.ReduceOnly,
				"raw_data":      string(rawJSON),
				"order_time":    orderTime,
				"update_time":   updateTime,
			}
			if updateErr := db.Model(&existing).Updates(updateMap).Error; updateErr != nil {
				slog.Warn("update order history record failed", "orderID", orderID, "err", updateErr)
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		record := models.Order{
			UserID:          userID,
			APIKeyID:        apiKeyID,
			Exchange:        apiKey.Exchange,
			Market:          market,
			ExchangeOrderID: orderID,
			Symbol:          orderSymbol,
			Side:            item.Side,
			Type:            orderType,
			PositionSide:    positionSide,
			Price:           item.Price,
			Quantity:        quantity,
			FilledQty:       item.FilledQty,
			AvgPrice:        item.AvgPrice,
			Status:          status,
			StopPrice:       item.StopPrice,
			PnL:             item.PnL,
			Fee:             item.Fee,
			FeeAsset:        item.FeeAsset,
			Leverage:        item.Leverage,
			ReduceOnly:      item.ReduceOnly,
			RawData:         string(rawJSON),
			OrderTime:       orderTime,
			UpdateTime:      updateTime,
		}
		if createErr := db.Create(&record).Error; createErr != nil {
			slog.Warn("persist order history record failed", "orderID", orderID, "err", createErr)
		}
	}

	return nil
}
