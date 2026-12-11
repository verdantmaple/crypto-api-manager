package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	subAPIRequestTimeout = 20 * time.Second

	subAPIMaxPerWindow = 50
	subAPIWindow       = time.Minute

	subAPIEndpointKeys = "keys"
	subAPIEndpointIP   = "ip"
	subAPIEndpointSet  = "ip-set"
	subAPIEndpointDel  = "ip-del"
	subAPIEndpointPerm = "perm"
	subAPIEndpointNew  = "create"
	subAPIEndpointDrop = "delete"

	ipLabelMaxLen = 50
)

type SubAccountAPIService struct {
	exchangeService *ExchangeService
	apiKeyService   *APIKeyService
	vaultService    *VaultService
	operationLog    *OperationLogService

	getClient func(apiKeyID uint) (exchanges.ExchangeClient, error)

	mu        sync.Mutex
	emails    map[uint]map[string]bool
	fullKeys  map[string]string
	callTimes map[string][]time.Time
	window    time.Duration

	localLimit bool

	writeMu    sync.Mutex
	pending    map[string]*pendingCreatedKey
	settleWait time.Duration
}

func NewSubAccountAPIService(exchangeService *ExchangeService, apiKeyService *APIKeyService, vaultService *VaultService, operationLog *OperationLogService) *SubAccountAPIService {
	return &SubAccountAPIService{
		exchangeService: exchangeService,
		apiKeyService:   apiKeyService,
		vaultService:    vaultService,
		operationLog:    operationLog,
		pending:         make(map[string]*pendingCreatedKey),
		getClient:       exchangeService.GetClient,
		emails:          make(map[uint]map[string]bool),
		fullKeys:        make(map[string]string),
		callTimes:       make(map[string][]time.Time),
		window:          subAPIWindow,
		settleWait:      1500 * time.Millisecond,
	}
}

func (s *SubAccountAPIService) ListMasters(userID uint) ([]models.SubAccountMaster, error) {
	groups, err := loadBinanceAccountGroups(userID)
	if err != nil {
		return nil, err
	}

	childCount := make(map[uint]int)
	for _, group := range groups {
		for _, rec := range group {
			if rec.ParentKeyID != nil && *rec.ParentKeyID != 0 {
				childCount[*rec.ParentKeyID]++
				break
			}
		}
	}

	masters := make([]models.SubAccountMaster, 0)
	for _, group := range groups {
		if isSubAccountGroup(group) {
			continue
		}
		best := pickPreferredRecord(group)
		if !best.IsActive {
			continue
		}
		m := models.SubAccountMaster{KeyID: best.ID, Name: accountDisplayName(best.AccountName, best.Label, best.ID)}
		for _, rec := range group {
			m.KeyIDs = append(m.KeyIDs, rec.ID)
			m.LocalSubCount += childCount[rec.ID]
		}
		masters = append(masters, m)
	}
	sort.SliceStable(masters, func(i, j int) bool {
		if (masters[i].LocalSubCount > 0) != (masters[j].LocalSubCount > 0) {
			return masters[i].LocalSubCount > 0
		}
		return masters[i].KeyID > masters[j].KeyID
	})
	return masters, nil
}

func (s *SubAccountAPIService) CheckMaster(masterKeyID uint) (*models.SubAccountMasterCheck, error) {
	master, client, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}

	proxyURL, err := s.exchangeService.resolveProxyURL(master)
	if err != nil {
		return nil, err
	}
	exitIPCh := make(chan string, 1)
	go func() {
		clients, err := newCredCheckClients(proxyURL)
		if err != nil {
			exitIPCh <- ""
			return
		}
		defer clients.close()
		exitIPCh <- fetchExitIP(clients.rest)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	restr, err := client.GetAPIRestrictions(ctx)
	if err != nil {
		return nil, subAPIError(err)
	}
	return &models.SubAccountMasterCheck{
		SpotMargin: restr.EnableSpotAndMargin,
		IPRestrict: restr.IPRestrict,
		Network:    describeNetwork(proxyURL),
		ExitIP:     <-exitIPCh,
	}, nil
}

func (s *SubAccountAPIService) ListSubAccounts(masterKeyID uint) ([]models.SubAccountInfo, error) {
	master, client, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}
	remote, err := s.fetchSubAccounts(master, client)
	if err != nil {
		return nil, err
	}

	groups, err := loadBinanceAccountGroups(master.UserID)
	if err != nil {
		return nil, err
	}
	localByEmail := indexGroupsByEmail(groups)

	result := make([]models.SubAccountInfo, 0, len(remote))
	for _, r := range remote {
		info := models.SubAccountInfo{
			Email:             r.Email,
			Remark:            r.Remark,
			IsFrozen:          r.IsFrozen,
			IsManaged:         r.IsManaged,
			IsAssetManagement: r.IsAssetManagement,
			CreateTime:        r.CreateTime,
			LocalKeyIDs:       []uint{},
		}
		if group := localByEmail[normalizeEmail(r.Email)]; len(group) > 0 {
			best := pickPreferredRecord(group)
			info.LocalName = accountDisplayName(best.AccountName, best.Label, best.ID)
			for _, rec := range group {
				info.LocalKeyIDs = append(info.LocalKeyIDs, rec.ID)
			}
		}
		result = append(result, info)
	}
	return result, nil
}

func (s *SubAccountAPIService) ListSubAccountKeys(masterKeyID uint, email string) ([]models.SubAccountKeyInfo, error) {
	master, client, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureSubEmail(master, client, email); err != nil {
		return nil, err
	}

	s.waitTurn(master.ID, subAPIEndpointKeys)
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	remote, err := client.ListSubAccountKeys(ctx, email)
	if err != nil {
		return nil, subAPIError(err)
	}

	local, err := s.localKeyIndex(master.UserID)
	if err != nil {
		return nil, err
	}

	result := make([]models.SubAccountKeyInfo, 0, len(remote))
	for _, r := range remote {
		info := models.SubAccountKeyInfo{
			Ref:         subKeyRef(r.APIKey),
			Name:        r.Name,
			Permissions: r.Permissions,
			UpdateTime:  r.UpdateTime,
			Complete:    looksLikeFullKey(r.APIKey),
			LocalKeys:   []models.SubAccountLocalKey{},
		}
		if info.Complete {
			info.Masked = models.MaskKey(r.APIKey)
			if found := local[r.APIKey]; found != nil {
				info.LocalKeys = found
			}
			s.rememberFullKey(master.ID, email, info.Ref, r.APIKey)
		} else {

			info.Masked = r.APIKey
		}
		result = append(result, info)
	}
	return result, nil
}

func (s *SubAccountAPIService) GetSubAccountKeyIP(masterKeyID uint, email string, ref string) (*models.SubAccountKeyIPInfo, error) {
	master, client, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	fullKey := s.fullKeys[fullKeyIndex(master.ID, email, ref)]
	s.mu.Unlock()
	if fullKey == "" {
		return nil, errors.New("找不到这个 Key,请先刷新该子账户的 Key 列表")
	}

	s.waitTurn(master.ID, subAPIEndpointIP)
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	ip, err := client.GetSubAccountKeyIP(ctx, email, fullKey)
	if err != nil {
		return nil, subAPIError(err)
	}
	return &models.SubAccountKeyIPInfo{Ref: ref, Restrict: ip.Restrict, IPList: ip.IPList, UpdateTime: ip.UpdateTime}, nil
}

func (s *SubAccountAPIService) ListIPLabels(userID uint) ([]models.IPLabel, error) {
	labels := make([]models.IPLabel, 0)
	if err := database.GetDB().Where("user_id = ?", userID).Order("label ASC, ip ASC").Find(&labels).Error; err != nil {
		return nil, errors.New("读取 IP 名册失败")
	}
	return labels, nil
}

func (s *SubAccountAPIService) SaveIPLabel(userID uint, id uint, ip string, label string) (*models.IPLabel, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil || addr.Zone() != "" {
		return nil, errors.New("IP 格式不对")
	}
	ip = addr.Unmap().String()
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("名字不能为空")
	}
	if len([]rune(label)) > ipLabelMaxLen {
		return nil, fmt.Errorf("名字不能超过 %d 个字", ipLabelMaxLen)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	db := database.GetDB()
	var same int64
	if err := db.Model(&models.IPLabel{}).Where("user_id = ? AND ip = ? AND id <> ?", userID, ip, id).Count(&same).Error; err != nil {
		return nil, errors.New("读取 IP 名册失败")
	}
	if same > 0 {
		return nil, errors.New("这个 IP 已经在名册里")
	}

	entry := models.IPLabel{UserID: userID}
	if id != 0 {
		if err := db.Where("id = ? AND user_id = ?", id, userID).First(&entry).Error; err != nil {
			return nil, errors.New("这条记录不存在,可能已被删除")
		}
	}
	entry.IP = ip
	entry.Label = label
	if err := db.Save(&entry).Error; err != nil {
		return nil, errors.New("保存 IP 名册失败")
	}
	return &entry, nil
}

func (s *SubAccountAPIService) DeleteIPLabel(userID uint, id uint) error {
	result := database.GetDB().Where("id = ? AND user_id = ?", id, userID).Delete(&models.IPLabel{})
	if result.Error != nil {
		return errors.New("删除失败")
	}
	if result.RowsAffected == 0 {
		return errors.New("这条记录不存在,可能已被删除")
	}
	return nil
}

func (s *SubAccountAPIService) masterClient(masterKeyID uint) (*models.APIKey, exchanges.SubAccountAPIClient, error) {
	key, err := s.apiKeyService.GetByID(masterKeyID)
	if err != nil {
		return nil, nil, errors.New("找不到这个主账户记录,可能已被删除")
	}
	if key.Exchange != models.ExchangeBinance {
		return nil, nil, errors.New("目前只支持币安")
	}
	group, err := loadAccountGroupRecords(key)
	if err != nil {
		return nil, nil, err
	}
	if isSubAccountGroup(group) {
		return nil, nil, errors.New("这个账户是子账户,不能管理其它子账户的 API")
	}
	master := pickPreferredRecord(group)
	if !master.IsActive {
		return nil, nil, errors.New("这个主账户已停用")
	}

	client, err := s.getClient(master.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("创建交易所客户端失败: %s", runtimelog.Redact(err.Error()))
	}
	subClient, ok := client.(exchanges.SubAccountAPIClient)
	if !ok {
		return nil, nil, errors.New("该交易所暂不支持子账户 API 管理")
	}
	return master, subClient, nil
}

func (s *SubAccountAPIService) fetchSubAccounts(master *models.APIKey, client exchanges.SubAccountAPIClient) ([]models.RemoteSubAccount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	remote, err := client.ListSubAccounts(ctx)
	if err != nil {
		return nil, subAPIError(err)
	}
	emails := make(map[string]bool, len(remote))
	for _, r := range remote {
		emails[normalizeEmail(r.Email)] = true
	}
	s.mu.Lock()
	s.emails[master.ID] = emails
	s.mu.Unlock()
	return remote, nil
}

func (s *SubAccountAPIService) ensureSubEmail(master *models.APIKey, client exchanges.SubAccountAPIClient, email string) error {
	s.mu.Lock()
	emails, loaded := s.emails[master.ID]
	s.mu.Unlock()
	if !loaded {
		if _, err := s.fetchSubAccounts(master, client); err != nil {
			return err
		}
		s.mu.Lock()
		emails = s.emails[master.ID]
		s.mu.Unlock()
	}

	if !emails[normalizeEmail(email)] {
		return errors.New("这个邮箱不在该主账户的子账户列表里,请刷新后重试")
	}
	return nil
}

func (s *SubAccountAPIService) waitTurn(masterKeyID uint, endpoint string) {
	if !s.localLimit {
		return
	}
	name := fmt.Sprintf("%d|%s", masterKeyID, endpoint)
	for {
		s.mu.Lock()
		now := time.Now()
		recent := make([]time.Time, 0, subAPIMaxPerWindow)
		for _, t := range s.callTimes[name] {
			if now.Sub(t) < s.window {
				recent = append(recent, t)
			}
		}
		if len(recent) < subAPIMaxPerWindow {
			s.callTimes[name] = append(recent, now)
			s.mu.Unlock()
			return
		}
		s.callTimes[name] = recent
		wait := s.window - now.Sub(recent[0])
		s.mu.Unlock()
		time.Sleep(wait)
	}
}

func (s *SubAccountAPIService) freeSlots(masterKeyID uint, endpoint string, need int) (free int, wait time.Duration) {
	name := fmt.Sprintf("%d|%s", masterKeyID, endpoint)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	recent := make([]time.Time, 0, subAPIMaxPerWindow)
	for _, t := range s.callTimes[name] {
		if now.Sub(t) < s.window {
			recent = append(recent, t)
		}
	}
	free = subAPIMaxPerWindow - len(recent)
	if free < 0 {
		free = 0
	}
	if free >= need {
		return free, 0
	}

	expireIndex := need - free - 1
	if expireIndex >= len(recent) {
		expireIndex = len(recent) - 1
	}
	wait = s.window - now.Sub(recent[expireIndex])
	if wait < 0 {
		wait = 0
	}
	return free, wait
}

func (s *SubAccountAPIService) rememberFullKey(masterKeyID uint, email, ref, fullKey string) {
	s.mu.Lock()
	s.fullKeys[fullKeyIndex(masterKeyID, email, ref)] = fullKey
	s.mu.Unlock()
}

func (s *SubAccountAPIService) localKeyIndex(userID uint) (map[string][]models.SubAccountLocalKey, error) {
	var records []models.APIKey
	err := database.GetDB().Where("user_id = ? AND exchange = ?", userID, models.ExchangeBinance).Order("id ASC").Find(&records).Error
	if err != nil {
		return nil, errors.New("读取本地 API 记录失败")
	}
	index := make(map[string][]models.SubAccountLocalKey)
	for i := range records {
		rec := &records[i]
		_, plain, err := s.apiKeyService.getPlainCredentials(rec.ID)
		if err != nil {
			continue
		}

		seen := make(map[string]bool)
		for _, k := range []string{strings.TrimSpace(plain.APIKey), strings.TrimSpace(plain.WSKey)} {
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			index[k] = append(index[k], models.SubAccountLocalKey{
				KeyID: rec.ID, Account: accountDisplayName(rec.AccountName, rec.Label, rec.ID), Mode: rec.APIMode, IsActive: rec.IsActive,
			})
		}
	}
	return index, nil
}

func loadBinanceAccountGroups(userID uint) ([][]models.APIKey, error) {
	var records []models.APIKey
	err := database.GetDB().Where("user_id = ? AND exchange = ?", userID, models.ExchangeBinance).Order("id ASC").Find(&records).Error
	if err != nil {
		return nil, errors.New("读取本地 API 记录失败")
	}
	position := make(map[string]int)
	groups := make([][]models.APIKey, 0)
	for i := range records {
		name := accountGroupName(&records[i])
		at, ok := position[name]
		if !ok {
			at = len(groups)
			position[name] = at
			groups = append(groups, nil)
		}
		groups[at] = append(groups[at], records[i])
	}
	return groups, nil
}

func indexGroupsByEmail(groups [][]models.APIKey) map[string][]models.APIKey {
	index := make(map[string][]models.APIKey)
	for _, group := range groups {
		for _, rec := range group {
			email := normalizeEmail(rec.SubAccountEmail)
			if email == "" {
				continue
			}
			old := index[email]
			if len(old) == 0 || (!pickPreferredRecord(old).IsActive && pickPreferredRecord(group).IsActive) {
				index[email] = group
			}
			break
		}
	}
	return index
}

func isSubAccountGroup(group []models.APIKey) bool {
	for i := range group {
		if group[i].ParentKeyID != nil && *group[i].ParentKeyID != 0 {
			return true
		}
		if strings.TrimSpace(group[i].SubAccountEmail) != "" {
			return true
		}
	}
	return false
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func subKeyRef(apiKey string) string {
	sum := sha256.Sum256([]byte(apiKey))
	return hex.EncodeToString(sum[:])[:16]
}

func fullKeyIndex(masterKeyID uint, email, ref string) string {
	return fmt.Sprintf("%d|%s|%s", masterKeyID, normalizeEmail(email), ref)
}

func looksLikeFullKey(apiKey string) bool {
	if len(apiKey) < 32 {
		return false
	}
	for _, c := range apiKey {
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func subAPIError(err error) error {
	text := runtimelog.Redact(err.Error())
	switch {
	case strings.Contains(text, "[-2015]"):
		text += "。请检查:主账户 Key 是否有效、出口 IP 是否在主账户 Key 的白名单里、该账户是否是主账户"
	case strings.Contains(text, "[-1021]"):
		text += "。本机时间不准,请校准系统时间"
	case strings.Contains(text, "[-1022]"):
		text += "。签名不对,请检查主账户的 Secret 或私钥"
	}
	return errors.New(text)
}
