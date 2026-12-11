package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"gorm.io/gorm"
)

const (
	subKeyNameMaxLen = 20

	subKeyCreateIPMaxLen = 500
)

type pendingCreatedKey struct {
	target    *subWriteTarget
	name      string
	mode      models.APIMode
	apiKey    string
	secret    string
	canTrade  bool
	saveMode  string
	newName   string
	replaceID uint
	draftID   uint
}

func (s *SubAccountAPIService) GetCreateSaveOptions(masterKeyID uint, email string, remark string, keyType string) (*models.SubAccountSaveOptions, error) {
	master, _, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}
	mode, err := apiModeOfKeyType(keyType)
	if err != nil {
		return nil, err
	}
	groups, err := loadBinanceAccountGroups(master.UserID)
	if err != nil {
		return nil, err
	}
	group := activeGroupOf(groups, email)
	options := &models.SubAccountSaveOptions{}
	if len(group) == 0 {
		name := strings.TrimSpace(remark)
		if name == "" {
			name = strings.TrimSpace(email)
		}
		options.DefaultName = uniqueAccountName(groups, name)
		options.Modes = []string{models.SubKeySaveNew, models.SubKeySaveSpare}
		return options, nil
	}
	best := pickPreferredRecord(group)
	options.LocalName = accountDisplayName(best.AccountName, best.Label, best.ID)
	if len(recordsOfMode(group, mode)) == 0 {
		options.Modes = []string{models.SubKeySaveAttach, models.SubKeySaveSpare}
	} else {
		options.Modes = []string{models.SubKeySaveSpare, models.SubKeySaveReplace}
	}
	return options, nil
}

func (s *SubAccountAPIService) CreateSubAccountKey(req models.SubKeyCreateRequest) (*models.SubAccountWriteResult, error) {

	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > subKeyNameMaxLen {
		return nil, fmt.Errorf("名称必填,且不超过 %d 个字", subKeyNameMaxLen)
	}
	mode, err := apiModeOfKeyType(req.Type)
	if err != nil {
		return nil, err
	}
	perms := uniqueStrings(req.Permissions)
	if err := checkPermissions(perms); err != nil {
		return nil, err
	}
	ips := uniqueStrings(req.IPs)
	if len(ips) == 0 {
		return nil, errors.New("必须填写 IP 白名单")
	}
	for _, ip := range ips {
		if err := checkPublicIP(ip); err != nil {
			return nil, err
		}
	}
	if len(strings.Join(ips, ",")) > subKeyCreateIPMaxLen {
		return nil, fmt.Errorf("IP 太多,币安限制总长 %d 个字符", subKeyCreateIPMaxLen)
	}

	if status := s.vaultService.KeyCheck().Status; status != "ok" && status != "no_keys" {
		return nil, errors.New("软件未解锁,或启动密码与已有数据不匹配,不能创建")
	}

	master, client, err := s.masterClient(req.MasterKeyID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureSubEmail(master, client, req.Email); err != nil {
		return nil, err
	}
	t := &subWriteTarget{master: master, client: client, email: strings.TrimSpace(req.Email)}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	p := &pendingCreatedKey{target: t, name: name, mode: mode, canTrade: len(perms) > 0}
	if err := s.planSave(p, req); err != nil {
		return nil, err
	}

	existing, err := s.queryKeys(t)
	if err != nil {
		return failedResult("查询现有 Key 失败,没有创建: ", err), nil
	}
	for _, k := range existing {
		if strings.EqualFold(strings.TrimSpace(k.Name), name) {
			return nil, errors.New("这个子账户已有同名的 Key,请换个名称")
		}
	}

	create := models.RemoteCreateKeyRequest{Email: t.email, Name: name, IPs: ips, Permissions: perms}
	if mode == models.APIModeWebSocket {
		privatePEM, publicPEM, err := generateEd25519PEM()
		if err != nil {
			return nil, errors.New("生成密钥对失败")
		}
		p.secret = privatePEM
		create.PublicKeyPEM = publicPEM
		if err := s.saveDraft(p); err != nil {
			return nil, fmt.Errorf("保存私钥失败,没有创建: %s", redactForUser(err))
		}
	}

	var created *models.RemoteCreatedKey
	writeErr := s.callWrite(t, subAPIEndpointNew, func(ctx context.Context) error {
		var err error
		created, err = client.CreateSubAccountKey(ctx, create)
		return err
	})
	result := s.finishCreate(p, created, writeErr, existing, ips)
	s.writeLog(t, "创建 Key", result, fmt.Sprintf("名称: %s; 类型: %s; 权限: %s; IP: %s; 保存方式: %s",
		name, req.Type, strings.Join(perms, ","), strings.Join(ips, ", "), req.SaveMode))
	return result, nil
}

func (s *SubAccountAPIService) RetrySaveCreatedKey(pendingID string) (*models.SubAccountWriteResult, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	p := s.pending[pendingID]
	s.mu.Unlock()
	if p == nil {
		return nil, errors.New("没有待保存的 Key(软件重启后会丢失)")
	}
	p.saveMode = models.SubKeySaveSpare
	saved, err := s.saveCreated(p)
	if err != nil {
		return &models.SubAccountWriteResult{Status: models.SubWritePartial, Message: "仍然保存失败: " + redactForUser(err), PendingID: pendingID}, nil
	}
	s.mu.Lock()
	delete(s.pending, pendingID)
	s.mu.Unlock()
	result := &models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "已保存到停用的账户: " + saved, LocalChanged: true}
	s.writeLog(p.target, "重试保存 Key", result, "")
	return result, nil
}

func (s *SubAccountAPIService) finishCreate(p *pendingCreatedKey, created *models.RemoteCreatedKey, writeErr error,
	existing []models.RemoteSubAccountKey, ips []string) *models.SubAccountWriteResult {

	ipWarning := ""
	if writeErr == nil {
		p.apiKey = created.APIKey
		if p.mode == models.APIModeREST {
			p.secret = created.SecretKey
		}
		if created.Status != "2" || len(subtract(ips, created.IPList)) > 0 {
			ipWarning = ";注意:币安返回的 IP 限制与填写的不一致,请立即检查这个 Key 的白名单"
		}

		if p.mode == models.APIModeWebSocket && strings.TrimSpace(created.SecretKey) != "" {
			ipWarning += ";注意:币安为这把 Key 返回了 Secret,它可能是 HMAC 而不是 Ed25519,请在 API 管理里点「验证」确认"
		}
	} else {

		if isRateLimitedErr(writeErr) {
			s.dropDraft(p)
			return failedResult("", writeErr)
		}
		found, err := s.findCreatedByName(p, existing)
		if err != nil {
			result := unknownResult(writeErr, err)
			result.Message += s.draftHint(p)
			result.LocalChanged = p.draftID != 0
			return result
		}
		if found == "" {

			if isDefiniteRejection(writeErr) {
				s.dropDraft(p)
				return failedResult("", writeErr)
			}
			return &models.SubAccountWriteResult{
				Status: models.SubWriteUnknown, LocalChanged: p.draftID != 0,
				Message: "请求失败,暂时没有查到新 Key,请稍后刷新确认: " + safeErrText(writeErr) + s.draftHint(p),
			}
		}
		p.apiKey = found
		if p.mode == models.APIModeREST {
			p.target.fullKey = found
			return &models.SubAccountWriteResult{Status: models.SubWritePartial,
				Message: "币安已创建这个 Key,但没有收到 Secret(只返回一次),无法使用。请删除它后重新创建"}
		}
	}

	p.target.fullKey = p.apiKey
	s.rememberFullKey(p.target.master.ID, p.target.email, subKeyRef(p.apiKey), p.apiKey)
	if p.secret == "" {
		return &models.SubAccountWriteResult{Status: models.SubWritePartial,
			Message: "币安已创建这个 Key,但没有返回 Secret,无法使用。请删除它后重新创建" + ipWarning}
	}

	saved, err := s.saveCreated(p)
	if err != nil {
		id := s.rememberPending(p)
		return &models.SubAccountWriteResult{Status: models.SubWritePartial, PendingID: id, LocalChanged: p.draftID != 0,
			Message: "币安已创建,但保存到本软件失败: " + redactForUser(err) + "。请点重试保存,不要关闭软件" + ipWarning}
	}
	result := &models.SubAccountWriteResult{
		Status: models.SubWriteSuccess, Message: "已创建并保存到: " + saved + ipWarning,
		LocalChanged: true, SyncChanged: p.saveMode != models.SubKeySaveSpare,
	}
	if ipWarning != "" {
		result.Status = models.SubWritePartial
	}
	return result
}

func (s *SubAccountAPIService) findCreatedByName(p *pendingCreatedKey, existing []models.RemoteSubAccountKey) (string, error) {
	keys, err := s.queryKeys(p.target)
	if err != nil {
		return "", err
	}
	old := make(map[string]bool)
	for _, k := range existing {
		old[k.APIKey] = true
	}
	for _, k := range keys {
		if !old[k.APIKey] && strings.TrimSpace(k.Name) == p.name && looksLikeFullKey(k.APIKey) {
			return k.APIKey, nil
		}
	}
	return "", nil
}

func isDefiniteRejection(err error) bool {
	text := err.Error()
	return strings.Contains(text, "Binance API 错误 [") && !strings.Contains(text, "[-1006]") &&
		!strings.Contains(text, "[-1007]") && !strings.Contains(text, "[-1000]") && !strings.Contains(text, "[-1001]")
}

func (s *SubAccountAPIService) planSave(p *pendingCreatedKey, req models.SubKeyCreateRequest) error {
	groups, err := loadBinanceAccountGroups(p.target.master.UserID)
	if err != nil {
		return err
	}
	group := activeGroupOf(groups, p.target.email)
	same := recordsOfMode(group, p.mode)
	p.saveMode = req.SaveMode
	switch req.SaveMode {
	case models.SubKeySaveNew:
		p.newName = strings.TrimSpace(req.AccountName)
		if len(group) > 0 {
			return errors.New("本软件已有这个子账户,请换一种保存方式")
		}
		if p.newName == "" {
			return errors.New("请填写新账户名")
		}
		if accountNameTaken(groups, p.newName) {
			return errors.New("账户名已被使用,请换一个(同名会被当成同一个账户)")
		}
	case models.SubKeySaveAttach:
		if len(group) == 0 || len(same) > 0 {
			return errors.New("该账户已有同类记录或不存在,请换一种保存方式")
		}
	case models.SubKeySaveReplace:
		if len(same) == 0 {
			return errors.New("该账户没有同类记录可替换,请换一种保存方式")
		}
		p.replaceID = pickPreferredRecord(same).ID
	case models.SubKeySaveSpare:
	default:
		return errors.New("请选择保存方式")
	}
	return nil
}

func (s *SubAccountAPIService) saveCreated(p *pendingCreatedKey) (string, error) {
	groups, err := loadBinanceAccountGroups(p.target.master.UserID)
	if err != nil {
		return "", err
	}
	group := activeGroupOf(groups, p.target.email)
	savedName := ""
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		switch p.saveMode {
		case models.SubKeySaveReplace:
			var old models.APIKey
			if err := tx.First(&old, p.replaceID).Error; err != nil {
				return errors.New("要替换的记录不存在")
			}

			backup := old
			backup.ID = 0
			backup.AccountName = uniqueAccountName(groups, accountDisplayName(old.AccountName, old.Label, old.ID)+" 旧密钥 "+time.Now().In(beijingLoc()).Format("0102-1504"))
			backup.Label = backup.AccountName
			backup.Notes = "创建新 Key 时被替换下来的旧密钥"
			if err := createInactive(tx, &backup); err != nil {
				return err
			}
			updates, err := s.replaceFields(&old, p)
			if err != nil {
				return err
			}
			if err := tx.Model(&models.APIKey{}).Where("id = ?", old.ID).Updates(updates).Error; err != nil {
				return errors.New("替换密钥失败")
			}
			savedName = accountDisplayName(old.AccountName, old.Label, old.ID)

		default:
			record, err := s.newRecord(p, group)
			if err != nil {
				return err
			}
			switch p.saveMode {
			case models.SubKeySaveNew:
				record.AccountName = p.newName
				record.Label = p.newName
			case models.SubKeySaveAttach:
				best := pickPreferredRecord(group)
				record.AccountName = best.AccountName
				record.Label = best.Label
			default:
				base := p.target.email
				if len(group) > 0 {
					best := pickPreferredRecord(group)
					base = accountDisplayName(best.AccountName, best.Label, best.ID)
				}
				record.AccountName = uniqueAccountName(groups, base+" 备用 "+p.name)
				record.Label = record.AccountName
			}
			if p.saveMode == models.SubKeySaveSpare {
				err = createInactive(tx, record)
			} else {
				err = tx.Create(record).Error
			}
			if err != nil {
				return errors.New("写入记录失败")
			}
			savedName = accountDisplayName(record.AccountName, record.Label, record.ID)
		}
		if p.draftID != 0 {
			if err := tx.Unscoped().Delete(&models.APIKey{}, p.draftID).Error; err != nil {
				return errors.New("清理创建中记录失败")
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if p.replaceID != 0 && p.saveMode == models.SubKeySaveReplace {
		s.exchangeService.RemoveClient(p.replaceID)
	}
	return savedName, nil
}

func (s *SubAccountAPIService) newRecord(p *pendingCreatedKey, group []models.APIKey) (*models.APIKey, error) {
	encKey, err := s.apiKeyService.encryptOptional(p.apiKey)
	if err != nil {
		return nil, errors.New("加密 Key 失败")
	}
	encSecret, err := s.apiKeyService.encryptOptional(p.secret)
	if err != nil {
		return nil, errors.New("加密密钥失败")
	}
	template := p.target.master
	parentID := p.target.master.ID
	if len(group) > 0 {
		template = pickPreferredRecord(group)
		for i := range group {
			if group[i].ParentKeyID != nil && *group[i].ParentKeyID != 0 {
				parentID = *group[i].ParentKeyID
				break
			}
		}
	}
	permissions := "read"
	if p.canTrade {
		permissions = "read,trade"
	}
	return &models.APIKey{
		UserID: p.target.master.UserID, Exchange: models.ExchangeBinance, APIMode: p.mode,
		APIKey: encKey, SecretKey: encSecret, WSKey: encKey, WSPrivateKey: encSecret,

		Permissions: permissions, IsActive: true, SyncEnabled: true,
		UseProxy: template.UseProxy, ProxyID: template.ProxyID,
		Notes:           "在子账户 API 页创建,Key 名称: " + p.name,
		SubAccountEmail: p.target.email, ParentKeyID: &parentID,
	}, nil
}

func (s *SubAccountAPIService) replaceFields(old *models.APIKey, p *pendingCreatedKey) (map[string]interface{}, error) {
	encKey, err := s.apiKeyService.encryptOptional(p.apiKey)
	if err != nil {
		return nil, errors.New("加密 Key 失败")
	}
	encSecret, err := s.apiKeyService.encryptOptional(p.secret)
	if err != nil {
		return nil, errors.New("加密密钥失败")
	}
	_, plain, err := s.apiKeyService.getPlainCredentials(old.ID)
	if err != nil {
		return nil, errors.New("读取旧密钥失败")
	}
	rest := map[string]interface{}{"api_key": encKey, "secret_key": encSecret}
	ws := map[string]interface{}{"ws_key": encKey, "ws_private_key": encSecret}
	updates := make(map[string]interface{})
	mainPart, otherPart := rest, ws
	if p.mode == models.APIModeWebSocket {
		mainPart, otherPart = ws, rest
	}
	for k, v := range mainPart {
		updates[k] = v
	}
	if plain.APIKey == plain.WSKey && plain.SecretKey == plain.WSPrivateKey {
		for k, v := range otherPart {
			updates[k] = v
		}
	}
	return updates, nil
}

func (s *SubAccountAPIService) saveDraft(p *pendingCreatedKey) error {
	record, err := s.newRecord(p, nil)
	if err != nil {
		return err
	}
	groups, err := loadBinanceAccountGroups(p.target.master.UserID)
	if err != nil {
		return err
	}
	record.AccountName = uniqueAccountName(groups, "创建中 "+p.target.email+" "+p.name)
	record.Label = record.AccountName
	record.SubAccountEmail = ""
	record.Notes = "创建 Key 时自动保存的 Ed25519 私钥。如果币安上已有同名 Key,把它的 API Key 填进这条记录即可使用;没有则可删除"
	if err := createInactive(database.GetDB(), record); err != nil {
		return err
	}
	p.draftID = record.ID
	return nil
}

func (s *SubAccountAPIService) dropDraft(p *pendingCreatedKey) {
	if p.draftID == 0 {
		return
	}
	database.GetDB().Unscoped().Delete(&models.APIKey{}, p.draftID)
	p.draftID = 0
}

func (s *SubAccountAPIService) draftHint(p *pendingCreatedKey) string {
	if p.draftID == 0 {
		return ""
	}
	return "。私钥已保存在 API 管理里停用的「创建中」记录,确认结果前不要删除"
}

func (s *SubAccountAPIService) rememberPending(p *pendingCreatedKey) string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	id := hex.EncodeToString(raw)
	s.mu.Lock()
	s.pending[id] = p
	s.mu.Unlock()
	return id
}

func createInactive(tx *gorm.DB, record *models.APIKey) error {
	return tx.Transaction(func(inner *gorm.DB) error {
		if err := inner.Create(record).Error; err != nil {
			return errors.New("写入记录失败")
		}
		err := inner.Model(&models.APIKey{}).Where("id = ?", record.ID).
			Updates(map[string]interface{}{"is_active": false, "sync_enabled": false}).Error
		if err != nil {
			return errors.New("停用记录失败")
		}
		record.IsActive = false
		record.SyncEnabled = false
		return nil
	})
}

func apiModeOfKeyType(keyType string) (models.APIMode, error) {
	switch keyType {
	case models.SubKeyTypeEd25519:
		return models.APIModeWebSocket, nil
	case models.SubKeyTypeHMAC:
		return models.APIModeREST, nil
	}
	return "", errors.New("请选择 Key 类型")
}

func activeGroupOf(groups [][]models.APIKey, email string) []models.APIKey {
	group := indexGroupsByEmail(groups)[normalizeEmail(email)]
	if len(group) == 0 || !pickPreferredRecord(group).IsActive {
		return nil
	}
	return group
}

func recordsOfMode(group []models.APIKey, mode models.APIMode) []models.APIKey {
	out := make([]models.APIKey, 0)
	for _, rec := range group {
		if rec.APIMode == mode {
			out = append(out, rec)
		}
	}
	return out
}

func accountNameTaken(groups [][]models.APIKey, name string) bool {
	want := strings.ToLower(strings.TrimSpace(name))
	for _, group := range groups {
		if accountGroupName(&group[0]) == want {
			return true
		}
	}
	return false
}

func uniqueAccountName(groups [][]models.APIKey, name string) string {
	runes := []rune(strings.TrimSpace(name))
	if len(runes) > 90 {
		runes = runes[:90]
	}
	base := string(runes)
	result := base
	for i := 2; accountNameTaken(groups, result); i++ {
		result = fmt.Sprintf("%s %d", base, i)
	}
	return result
}

const ed25519KeyGenMaxTries = 200

func generateEd25519PEM() (privatePEM string, publicPEM string, err error) {
	for i := 0; i < ed25519KeyGenMaxTries; i++ {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", "", err
		}
		pubDER, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return "", "", err
		}
		publicPEM = strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})))
		if strings.ContainsAny(publicPEM, "+/") {
			continue
		}
		privDER, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return "", "", err
		}
		privatePEM = strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})))
		return privatePEM, publicPEM, nil
	}
	return "", "", errors.New("生成不含 + 和 / 的公钥失败")
}
