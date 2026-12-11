package services

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const rateLimitQueryTimeout = 20 * time.Second

type RateLimitStatusReport struct {
	KeyID       uint   `json:"key_id"`
	AccountName string `json:"account_name"`
	Supported   bool   `json:"supported"`
	Notice      string `json:"notice"`

	Network            string   `json:"network"`
	EgressName         string   `json:"egress_name"`
	EgressLabel        string   `json:"egress_label"`
	ExitIP             string   `json:"exit_ip"`
	SameEgressAccounts []string `json:"same_egress_accounts"`

	Status *models.BinanceRateLimitStatus `json:"status"`
}

var rateLimitExitIPFetcher = func(proxyURL string) string {
	clients, err := newCredCheckClients(proxyURL)
	if err != nil {
		return ""
	}
	defer clients.close()
	return fetchExitIP(clients.rest)
}

func (s *ExchangeService) QueryRateLimitStatus(apiKeyID uint, includeSpotOrders bool) (*RateLimitStatusReport, error) {
	report := &RateLimitStatusReport{KeyID: apiKeyID}

	rec, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil {
		return report, err
	}
	report.AccountName = rateLimitAccountName(rec)
	if rec.Exchange != models.ExchangeBinance {
		report.Notice = "目前只支持查询币安的限频"
		return report, nil
	}

	proxyURL, err := s.resolveProxyURL(rec)
	if err != nil {

		report.Notice = "代理配置有问题：" + err.Error()
		return report, nil
	}
	report.Network = describeNetwork(proxyURL)
	report.EgressLabel = runtimelog.EgressLabel(proxyURL)
	report.EgressName = egressDisplayNames()[report.EgressLabel]

	client, err := s.GetClient(apiKeyID)
	if err != nil {
		report.Notice = "建立交易所客户端失败：" + err.Error()
		return report, nil
	}
	limitClient, ok := client.(exchanges.RateLimitStatusClient)
	if !ok {
		report.Notice = "这个客户端不支持限频查询"
		return report, nil
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		report.ExitIP = rateLimitExitIPFetcher(proxyURL)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), rateLimitQueryTimeout)
	defer cancel()
	status, qerr := limitClient.QueryRateLimitStatus(ctx, includeSpotOrders)

	report.SameEgressAccounts = s.sameEgressAccounts(rec, proxyURL)

	wg.Wait()
	if qerr != nil {
		report.Notice = "查询失败：" + qerr.Error()
		return report, nil
	}
	report.Supported = true
	report.Status = status
	return report, nil
}

func rateLimitAccountName(rec *models.APIKey) string {
	if name := strings.TrimSpace(rec.AccountName); name != "" {
		return name
	}
	if label := strings.TrimSpace(rec.Label); label != "" {
		return label
	}
	return fmt.Sprintf("#%d", rec.ID)
}

func (s *ExchangeService) sameEgressAccounts(self *models.APIKey, selfProxyURL string) []string {
	var recs []models.APIKey
	if database.GetDB() == nil {
		return nil
	}
	if err := database.GetDB().Where("user_id = ? AND exchange = ? AND is_active = ?", self.UserID, models.ExchangeBinance, true).Find(&recs).Error; err != nil {
		return nil
	}
	selfName := rateLimitAccountName(self)
	seen := make(map[string]bool)
	var names []string
	for i := range recs {
		name := rateLimitAccountName(&recs[i])
		if name == selfName || seen[name] {
			continue
		}
		proxyURL, err := s.resolveProxyURL(&recs[i])
		if err != nil || proxyURL != selfProxyURL {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func egressDisplayNames() map[string]string {
	names := map[string]string{runtimelog.EgressDirect: runtimelog.EgressDirect}

	db := database.GetDB()
	if db == nil {
		return names
	}
	var proxies []models.ProxyConfig
	if err := db.Find(&proxies).Error; err != nil {
		return names
	}
	for _, p := range proxies {
		bare := models.ProxyConfig{Type: p.Type, Host: p.Host, Port: p.Port}
		label := runtimelog.EgressLabel(buildProxyURL(&bare))
		if _, exists := names[label]; !exists && strings.TrimSpace(p.Label) != "" {
			names[label] = strings.TrimSpace(p.Label)
		}
	}
	return names
}
