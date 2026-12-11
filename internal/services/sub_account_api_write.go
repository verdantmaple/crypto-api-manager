package services

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sort"
	"strings"
	"time"

	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

type subWriteTarget struct {
	master  *models.APIKey
	client  exchanges.SubAccountAPIClient
	email   string
	fullKey string
}

func (s *SubAccountAPIService) UpdateSubAccountKeyIP(req models.SubKeyIPUpdateRequest) (*models.SubAccountWriteResult, error) {
	target := uniqueStrings(req.IPs)
	if req.Restrict && len(target) == 0 {
		return nil, errors.New("IP 白名单不能为空")
	}
	if !req.Restrict {
		if err := s.verifyPassword(req.Password); err != nil {
			return nil, err
		}
	}
	t, err := s.writeTarget(req.MasterKeyID, req.Email, req.Ref)
	if err != nil {
		return nil, err
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if result := s.checkIPWriteBudget(t.master.ID); result != nil {
		return result, nil
	}

	before, err := s.queryIP(t)
	if err != nil {
		return failedResult("查询现状失败,没有修改: ", err), nil
	}
	if before.Restrict != req.ExpectedRestrict || (before.Restrict && !sameStrings(before.IPList, req.ExpectedIPs)) {
		return &models.SubAccountWriteResult{
			Status: models.SubWriteFailed, Message: "币安上的白名单已经变了,没有修改,请按最新内容重新确认", IP: ipInfo(req.Ref, before),
		}, nil
	}

	for _, ip := range subtract(target, before.IPList) {
		if err := checkPublicIP(ip); err != nil {
			return nil, err
		}
	}

	var result *models.SubAccountWriteResult
	switch {
	case !req.Restrict && !before.Restrict, req.Restrict && before.Restrict && sameStrings(before.IPList, target):
		return &models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "没有变化", IP: ipInfo(req.Ref, before)}, nil
	case !req.Restrict:
		result = s.applyUnrestrict(t, before)
	default:
		result = s.applyWhitelist(t, before, target)
	}
	if result.IP != nil {
		result.IP.Ref = req.Ref
	}

	after := "未知"
	if result.IP != nil {
		after = describeIP(result.IP.Restrict, result.IP.IPList)
	}
	s.writeLog(t, "改 IP 白名单", result, fmt.Sprintf("改前: %s; 目标: %s; 改后: %s",
		describeIP(before.Restrict, before.IPList), describeIP(req.Restrict, target), after))
	return result, nil
}

func (s *SubAccountAPIService) applyUnrestrict(t *subWriteTarget, before *models.RemoteKeyIP) *models.SubAccountWriteResult {
	writeErr := s.callWrite(t, subAPIEndpointSet, func(ctx context.Context) error {
		return t.client.SetSubAccountKeyIP(ctx, t.email, t.fullKey, false, nil)
	})
	if isRateLimitedErr(writeErr) {
		return withIP(failedResult("", writeErr), before)
	}
	now, err := s.queryIPUntil(t, writeErr, func(ip *models.RemoteKeyIP) bool { return !ip.Restrict })
	if err != nil {
		return unknownResult(writeErr, err)
	}
	if now.Restrict {
		return withIP(notAppliedResult(writeErr), now)
	}
	return withIP(&models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "已改为不限 IP"}, now)
}

func (s *SubAccountAPIService) applyWhitelist(t *subWriteTarget, before *models.RemoteKeyIP, target []string) *models.SubAccountWriteResult {
	current := before

	overwriteNote := ""

	if !before.Restrict || len(subtract(target, before.IPList)) > 0 {
		adding := subtract(target, before.IPList)
		if len(adding) == 0 {
			adding = target
		}
		writeErr := s.callWrite(t, subAPIEndpointSet, func(ctx context.Context) error {
			return t.client.SetSubAccountKeyIP(ctx, t.email, t.fullKey, true, adding)
		})
		if isRateLimitedErr(writeErr) {
			return withIP(failedResult("", writeErr), before)
		}
		now, err := s.queryIPUntil(t, writeErr, func(ip *models.RemoteKeyIP) bool {
			return ip.Restrict && len(subtract(target, ip.IPList)) == 0
		})
		if err != nil {
			return unknownResult(writeErr, err)
		}

		if before.Restrict {
			if lostKept := subtract(intersect(before.IPList, target), now.IPList); len(lostKept) > 0 {
				restored, note, failed := s.restoreWhitelist(t, target, lostKept)
				if failed != nil {
					return failed
				}
				now = restored
				overwriteNote = note
			}
		}

		if !now.Restrict || len(subtract(target, now.IPList)) > 0 {
			result := withIP(notAppliedResult(writeErr), now)
			if lost := subtract(before.IPList, now.IPList); before.Restrict && len(lost) > 0 {
				result.Status = models.SubWritePartial
				result.Message += ";注意:原有 IP " + strings.Join(lost, "、") + " 不见了,请立即检查"
			}
			return result
		}
		current = now
	}

	removing := intersect(subtract(before.IPList, target), current.IPList)
	var writeErr error
	if len(removing) > 0 {
		writeErr = s.callWrite(t, subAPIEndpointDel, func(ctx context.Context) error {
			return t.client.DeleteSubAccountKeyIPs(ctx, t.email, t.fullKey, removing)
		})
		if isRateLimitedErr(writeErr) {
			result := withIP(failedResult("新 IP 已生效,旧 IP 还没删: ", writeErr), current)
			if sameStrings(current.IPList, before.IPList) && before.Restrict {
				result.Message = "旧 IP 没有删除: " + writeErr.Error()
			} else {
				result.Status = models.SubWritePartial
			}
			return result
		}
		now, err := s.queryIPUntil(t, writeErr, func(ip *models.RemoteKeyIP) bool {
			return len(intersect(removing, ip.IPList)) == 0
		})
		if err != nil {
			return unknownResult(writeErr, err)
		}
		current = now
	}

	if current.Restrict && sameStrings(current.IPList, target) {
		return withIP(&models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "已生效" + overwriteNote}, current)
	}
	result := withIP(&models.SubAccountWriteResult{Status: models.SubWritePartial}, current)
	if before.Restrict && sameStrings(current.IPList, before.IPList) {
		result.Status = models.SubWriteFailed
	}
	parts := make([]string, 0, 3)
	if extra := subtract(current.IPList, target); len(extra) > 0 {
		parts = append(parts, "还有 "+strings.Join(extra, "、")+" 没有删掉")
	}
	if missing := subtract(target, current.IPList); len(missing) > 0 {
		parts = append(parts, "缺少 "+strings.Join(missing, "、"))
	}
	if writeErr != nil {
		parts = append(parts, safeErrText(writeErr))
	}
	result.Message = "与目标不一致: " + strings.Join(parts, ";") + overwriteNote
	return result
}

var ipWriteBudget = []struct {
	endpoint string
	need     int
	name     string
}{
	{subAPIEndpointIP, 5, "查询 IP 白名单"},
	{subAPIEndpointSet, 2, "添加 IP"},
	{subAPIEndpointDel, 1, "删除 IP"},
}

func (s *SubAccountAPIService) checkIPWriteBudget(masterKeyID uint) *models.SubAccountWriteResult {

	if !s.localLimit {
		return nil
	}
	for _, b := range ipWriteBudget {
		free, wait := s.freeSlots(masterKeyID, b.endpoint, b.need)
		if free >= b.need {
			continue
		}
		seconds := int(wait.Seconds()) + 1
		return &models.SubAccountWriteResult{
			Status: models.SubWriteFailed,
			Message: fmt.Sprintf("本软件限速:「%s」1 分钟内最多 %d 次,现在只剩 %d 次,约 %d 秒后再试。没有修改",
				b.name, subAPIMaxPerWindow, free, seconds),
			Limited: true,
		}
	}
	return nil
}

func (s *SubAccountAPIService) restoreWhitelist(t *subWriteTarget, target []string, lostKept []string) (restored *models.RemoteKeyIP, note string, failed *models.SubAccountWriteResult) {
	lostText := strings.Join(lostKept, "、")
	writeErr := s.callWrite(t, subAPIEndpointSet, func(ctx context.Context) error {
		return t.client.SetSubAccountKeyIP(ctx, t.email, t.fullKey, true, target)
	})

	if isRateLimitedErr(writeErr) {
		result := failedResult("原有 IP "+lostText+" 被币安移除,补回时被限频: ", writeErr)
		result.Status = models.SubWritePartial
		return nil, "", result
	}
	now, err := s.queryIPUntil(t, writeErr, func(ip *models.RemoteKeyIP) bool {
		return ip.Restrict && len(subtract(target, ip.IPList)) == 0
	})
	if err != nil {
		result := unknownResult(writeErr, err)
		result.Message = "原有 IP " + lostText + " 被币安移除,已尝试补回;" + result.Message
		return nil, "", result
	}

	if stillLost := subtract(lostKept, now.IPList); len(stillLost) > 0 {
		message := "原有 IP " + strings.Join(stillLost, "、") + " 被币安移除且补回失败,请立即检查"
		if writeErr != nil {
			message += ": " + safeErrText(writeErr)
		}
		return nil, "", withIP(&models.SubAccountWriteResult{Status: models.SubWritePartial, Message: message}, now)
	}
	return now, ";注意:币安把只提交新 IP 当成了覆盖,原有 IP " + lostText + " 曾被短暂移除,已补回(请把这条结果发给开发)", nil
}

func (s *SubAccountAPIService) GetLocalExitIP(keyID uint) (string, error) {
	key, err := s.apiKeyService.GetByID(keyID)
	if err != nil {
		return "", errors.New("找不到这条 API 记录")
	}
	proxyURL, err := s.exchangeService.resolveProxyURL(key)
	if err != nil {
		return "", err
	}
	clients, err := newCredCheckClients(proxyURL)
	if err != nil {
		return "", err
	}
	defer clients.close()
	return fetchExitIP(clients.rest), nil
}

func (s *SubAccountAPIService) UpdateSubAccountKeyPermissions(req models.SubKeyPermUpdateRequest) (*models.SubAccountWriteResult, error) {
	target := uniqueStrings(req.Permissions)
	if err := checkPermissions(target); err != nil {
		return nil, err
	}
	t, err := s.writeTarget(req.MasterKeyID, req.Email, req.Ref)
	if err != nil {
		return nil, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	before, err := s.findRemoteKey(t)
	if err != nil {
		return failedResult("查询现状失败,没有修改: ", err), nil
	}
	if before == nil {
		return &models.SubAccountWriteResult{Status: models.SubWriteFailed, Message: "这个 Key 在币安上已经不存在,请刷新"}, nil
	}
	if !sameStrings(withoutFIX(before.Permissions), withoutFIX(req.ExpectedPerms)) {
		return &models.SubAccountWriteResult{Status: models.SubWriteFailed, Message: "币安上的权限已经变了,没有修改,请刷新后重新确认"}, nil
	}
	if sameStrings(withoutFIX(before.Permissions), target) {
		return &models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "没有变化"}, nil
	}

	writeErr := s.callWrite(t, subAPIEndpointPerm, func(ctx context.Context) error {
		return t.client.SetSubAccountKeyPermissions(ctx, t.email, t.fullKey, target)
	})
	var result *models.SubAccountWriteResult
	if isRateLimitedErr(writeErr) {
		result = failedResult("", writeErr)
	} else if after, err := s.findRemoteKeyUntil(t, writeErr, func(k *models.RemoteSubAccountKey) bool {
		return k != nil && sameStrings(withoutFIX(k.Permissions), target)
	}); err != nil {
		result = unknownResult(writeErr, err)
	} else if after != nil && sameStrings(withoutFIX(after.Permissions), target) {
		result = &models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "已生效"}
	} else {
		result = notAppliedResult(writeErr)
		if after != nil && !sameStrings(withoutFIX(after.Permissions), withoutFIX(before.Permissions)) {
			result.Status = models.SubWritePartial
			result.Message += ";现在的权限: " + strings.Join(after.Permissions, ",")
		}
	}
	s.writeLog(t, "改权限", result, fmt.Sprintf("改前: %s; 目标: %s", strings.Join(before.Permissions, ","), strings.Join(target, ",")))
	return result, nil
}

func (s *SubAccountAPIService) DeleteSubAccountKey(req models.SubKeyDeleteRequest) (*models.SubAccountWriteResult, error) {
	if err := s.verifyPassword(req.Password); err != nil {
		return nil, err
	}
	t, err := s.writeTarget(req.MasterKeyID, req.Email, req.Ref)
	if err != nil {
		return nil, err
	}
	if tail := strings.TrimSpace(req.Tail); len(tail) != 4 || !strings.HasSuffix(t.fullKey, tail) {
		return nil, errors.New("Key 最后 4 位不对,没有删除")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	writeErr := s.callWrite(t, subAPIEndpointDrop, func(ctx context.Context) error {
		return t.client.DeleteSubAccountKey(ctx, t.email, t.fullKey)
	})
	var result *models.SubAccountWriteResult
	if isRateLimitedErr(writeErr) {
		result = failedResult("", writeErr)
	} else if after, err := s.findRemoteKeyUntil(t, writeErr, func(k *models.RemoteSubAccountKey) bool {
		return k == nil
	}); err != nil {
		result = unknownResult(writeErr, err)
	} else if after != nil {
		result = notAppliedResult(writeErr)
	} else {
		result = &models.SubAccountWriteResult{Status: models.SubWriteSuccess, Message: "已删除"}
		s.afterDelete(t, req, result)
	}
	s.writeLog(t, "删除 Key", result, "")
	return result, nil
}

func (s *SubAccountAPIService) afterDelete(t *subWriteTarget, req models.SubKeyDeleteRequest, result *models.SubAccountWriteResult) {
	s.mu.Lock()
	delete(s.fullKeys, fullKeyIndex(t.master.ID, t.email, req.Ref))
	for id, p := range s.pending {
		if p.apiKey == t.fullKey {
			delete(s.pending, id)
		}
	}
	s.mu.Unlock()

	index, err := s.localKeyIndex(t.master.UserID)
	if err != nil {
		result.Message += ";但读取本软件记录失败,请在 API 管理里手动删除对应记录"
		return
	}
	names := make([]string, 0)
	for _, rec := range index[t.fullKey] {
		s.exchangeService.RemoveClient(rec.KeyID)
		if err := s.apiKeyService.Delete(rec.KeyID); err != nil {
			result.Message += ";删除本软件记录失败: " + rec.Account
			continue
		}
		names = append(names, rec.Account)
		result.LocalChanged = true
		result.SyncChanged = true
	}
	if len(names) > 0 {
		result.Message += ";已删除本软件记录: " + strings.Join(names, "、")
	}
}

func (s *SubAccountAPIService) verifyPassword(password string) error {
	want := s.vaultService.unlockPassword()
	if want == "" {
		return errors.New("软件已锁定,请重新解锁")
	}
	if subtle.ConstantTimeCompare([]byte(password), []byte(want)) != 1 {
		return errors.New("启动密码不对")
	}
	return nil
}

func (s *SubAccountAPIService) writeTarget(masterKeyID uint, email, ref string) (*subWriteTarget, error) {
	master, client, err := s.masterClient(masterKeyID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureSubEmail(master, client, email); err != nil {
		return nil, err
	}
	s.mu.Lock()
	fullKey := s.fullKeys[fullKeyIndex(master.ID, email, ref)]
	s.mu.Unlock()
	if fullKey == "" {
		return nil, errors.New("找不到这个 Key,请先刷新该子账户的 Key 列表")
	}
	return &subWriteTarget{master: master, client: client, email: email, fullKey: fullKey}, nil
}

func (s *SubAccountAPIService) callWrite(t *subWriteTarget, endpoint string, call func(ctx context.Context) error) error {
	s.waitTurn(t.master.ID, endpoint)
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	return call(ctx)
}

func (s *SubAccountAPIService) queryIP(t *subWriteTarget) (*models.RemoteKeyIP, error) {
	s.waitTurn(t.master.ID, subAPIEndpointIP)
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	return t.client.GetSubAccountKeyIP(ctx, t.email, t.fullKey)
}

func (s *SubAccountAPIService) queryIPUntil(t *subWriteTarget, writeErr error, ok func(*models.RemoteKeyIP) bool) (*models.RemoteKeyIP, error) {
	ip, err := s.queryIP(t)
	if err != nil || writeErr != nil || ok(ip) {
		return ip, err
	}
	time.Sleep(s.settleWait)
	return s.queryIP(t)
}

func (s *SubAccountAPIService) findRemoteKeyUntil(t *subWriteTarget, writeErr error, ok func(*models.RemoteSubAccountKey) bool) (*models.RemoteSubAccountKey, error) {
	key, err := s.findRemoteKey(t)
	if err != nil || writeErr != nil || ok(key) {
		return key, err
	}
	time.Sleep(s.settleWait)
	return s.findRemoteKey(t)
}

func (s *SubAccountAPIService) queryKeys(t *subWriteTarget) ([]models.RemoteSubAccountKey, error) {
	s.waitTurn(t.master.ID, subAPIEndpointKeys)
	ctx, cancel := context.WithTimeout(context.Background(), subAPIRequestTimeout)
	defer cancel()
	return t.client.ListSubAccountKeys(ctx, t.email)
}

func (s *SubAccountAPIService) findRemoteKey(t *subWriteTarget) (*models.RemoteSubAccountKey, error) {
	keys, err := s.queryKeys(t)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		if keys[i].APIKey == t.fullKey {
			return &keys[i], nil
		}
	}
	return nil, nil
}

func (s *SubAccountAPIService) writeLog(t *subWriteTarget, action string, result *models.SubAccountWriteResult, detail string) {
	level := map[string]string{
		models.SubWriteSuccess: "success",
		models.SubWritePartial: "warning",
		models.SubWriteUnknown: "warning",
		models.SubWriteFailed:  "error",
	}[result.Status]
	masterName := accountDisplayName(t.master.AccountName, t.master.Label, t.master.ID)
	message := fmt.Sprintf("子账户 API · %s(%s): Binance %s / %s", action, result.Status, masterName, t.email)
	if t.fullKey != "" {
		message += " / " + models.MaskKey(t.fullKey)
	}
	text := result.Message
	if detail != "" {
		text += "\n" + detail
	}
	if _, err := s.operationLog.Add(t.master.UserID, level, "api", message, text, "backend"); err != nil {
		slog.Error("write operation log failed", "action", action, "error", err)
	}
}

func isRateLimitedErr(err error) bool {
	var limitErr *binance.RateLimitError
	return errors.As(err, &limitErr)
}

func safeErrText(err error) string {
	return subAPIError(err).Error()
}

func failedResult(prefix string, err error) *models.SubAccountWriteResult {
	return &models.SubAccountWriteResult{Status: models.SubWriteFailed, Message: prefix + safeErrText(err), Limited: isRateLimitedErr(err)}
}

func notAppliedResult(writeErr error) *models.SubAccountWriteResult {
	message := "币安返回成功,但复查没有生效"
	if writeErr != nil {
		message = safeErrText(writeErr)
	}
	return &models.SubAccountWriteResult{Status: models.SubWriteFailed, Message: message}
}

func unknownResult(writeErr, queryErr error) *models.SubAccountWriteResult {
	message := "请求已发出,但复查失败,结果未知,请稍后刷新查看: " + safeErrText(queryErr)
	if writeErr != nil {
		message += ";请求返回: " + safeErrText(writeErr)
	}
	return &models.SubAccountWriteResult{Status: models.SubWriteUnknown, Message: message, Limited: isRateLimitedErr(queryErr)}
}

func withIP(result *models.SubAccountWriteResult, ip *models.RemoteKeyIP) *models.SubAccountWriteResult {
	result.IP = ipInfo("", ip)
	return result
}

func ipInfo(ref string, ip *models.RemoteKeyIP) *models.SubAccountKeyIPInfo {
	return &models.SubAccountKeyIPInfo{Ref: ref, Restrict: ip.Restrict, IPList: ip.IPList, UpdateTime: ip.UpdateTime}
}

func describeIP(restrict bool, ips []string) string {
	if !restrict {
		return "不限 IP"
	}
	return "仅白名单 [" + strings.Join(ips, ", ") + "]"
}

func checkPublicIP(ip string) error {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Zone() != "" {
		return fmt.Errorf("IP 格式不对: %s", ip)
	}
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return fmt.Errorf("不是公网 IP: %s", ip)
	}
	return nil
}

func checkPermissions(perms []string) error {
	allowed := map[string]bool{
		models.SubKeyPermSpotMargin: true, models.SubKeyPermMarginLoan: true, models.SubKeyPermFutures: true,
		models.SubKeyPermUniversalTransfer: true, models.SubKeyPermOptions: true,
	}
	for _, p := range perms {
		if !allowed[p] {
			return fmt.Errorf("不支持的权限: %s", p)
		}
	}
	return nil
}

func withoutFIX(perms []string) []string {
	return subtract(perms, []string{models.SubKeyPermFIXTrading, models.SubKeyPermFIXReading})
}

func uniqueStrings(list []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(list))
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func subtract(a, b []string) []string {
	inB := make(map[string]bool, len(b))
	for _, v := range b {
		inB[v] = true
	}
	out := make([]string, 0)
	for _, v := range a {
		if !inB[v] {
			out = append(out, v)
		}
	}
	return out
}

func intersect(a, b []string) []string {
	return subtract(a, subtract(a, b))
}

func sameStrings(a, b []string) bool {
	x := uniqueStrings(a)
	y := uniqueStrings(b)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, "\n") == strings.Join(y, "\n")
}

func redactForUser(err error) string {
	return runtimelog.Redact(err.Error())
}
