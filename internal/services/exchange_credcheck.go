package services

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

const (
	credStatusPass  = "pass"
	credStatusFail  = "fail"
	credStatusWarn  = "warn"
	credStatusAlert = "alert"
	credStatusInfo  = "info"
)

const credTestOverallTimeout = 15 * time.Second

const credTestRequestTimeout = 8 * time.Second

const ipBoundHint = "若此 Key 已绑定其它 IP（如服务器出口 IP），本机测不了：打开'使用代理'选出口为该 IP 的代理，或先测后绑 IP"

type CredentialCheckItem struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Fix    string `json:"fix"`

	switchOn *bool
}

type CredentialCheckSection struct {
	Mode   models.APIMode        `json:"mode"`
	Title  string                `json:"title"`
	Passed bool                  `json:"passed"`
	Items  []CredentialCheckItem `json:"items"`

	pushListenKey string
}

type CredentialTestReport struct {
	Exchange  string `json:"exchange"`
	Supported bool   `json:"supported"`
	Notice    string `json:"notice"`
	Network   string `json:"network"`

	ExitIP   string                   `json:"exit_ip"`
	Sections []CredentialCheckSection `json:"sections"`

	PushCompare string `json:"push_compare"`
}

type TestCredentialsRequest struct {
	Form        CreateAPIKeyRequest `json:"form"`
	Modes       []models.APIMode    `json:"modes"`
	SavedRESTID uint                `json:"saved_rest_id"`
	SavedWSID   uint                `json:"saved_ws_id"`
}

type binanceCredEndpoints struct {
	SpotURL    string
	FuturesURL string
	WSFAPIURL  string

	PrivateStreamURL string
}

var defaultBinanceCredEndpoints = binanceCredEndpoints{
	SpotURL:          binance.CredCheckSpotURL,
	FuturesURL:       binance.CredCheckFuturesURL,
	WSFAPIURL:        binance.CredCheckWSFAPIURL,
	PrivateStreamURL: binance.CredCheckPrivateStreamURL,
}

type credCheckClients struct {
	rest *http.Client
	ws   *http.Client
}

func newCredCheckClients(proxyURL string) (*credCheckClients, error) {
	transport := &http.Transport{
		MaxIdleConns:    4,
		IdleConnTimeout: 10 * time.Second,
	}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("代理地址格式不对，请在 设置-代理设置 里检查")
		}
		transport.Proxy = http.ProxyURL(u)
	}
	return &credCheckClients{
		rest: &http.Client{Transport: transport, Timeout: credTestRequestTimeout},
		ws:   &http.Client{Transport: transport},
	}, nil
}

func (c *credCheckClients) close() {
	c.rest.CloseIdleConnections()
}

func describeNetwork(proxyURL string) string {
	if proxyURL == "" {
		return "直连（用本机出口 IP）"
	}
	u, err := url.Parse(proxyURL)
	if err != nil || u.Host == "" {
		return "代理（地址无法解析）"
	}
	return fmt.Sprintf("代理 %s://%s", u.Scheme, u.Host)
}

func isMaskedOrEmpty(v string) bool {
	t := strings.TrimSpace(v)
	return t == "" || strings.HasPrefix(t, "****")
}

func (s *ExchangeService) TestCredentials(req TestCredentialsRequest) (*CredentialTestReport, error) {
	report := &CredentialTestReport{Exchange: string(req.Form.Exchange)}

	if req.Form.Exchange != models.ExchangeBinance {
		report.Supported = false
		report.Notice = "目前只支持测试币安的 Key；其它交易所请保存后用列表里的'验证'"
		return report, nil
	}
	report.Supported = true

	wantREST, wantWS := false, false
	for _, m := range req.Modes {
		switch m {
		case models.APIModeREST:
			wantREST = true
		case models.APIModeWebSocket:
			wantWS = true
		}
	}
	if !wantREST && !wantWS {
		report.Notice = "请至少勾选一个 API 模式再测试"
		return report, nil
	}

	restKey := strings.TrimSpace(req.Form.APIKey)
	restSecret := strings.TrimSpace(req.Form.SecretKey)
	wsKey := strings.TrimSpace(req.Form.WSKey)
	wsPEM := strings.TrimSpace(req.Form.WSPrivateKey)
	if wantREST && req.SavedRESTID > 0 && (isMaskedOrEmpty(restKey) || isMaskedOrEmpty(restSecret)) {
		_, creds, err := s.apiKeyService.getPlainCredentials(req.SavedRESTID)
		if err != nil {
			report.Notice = "读取已保存的 REST 记录失败（保险库可能未解锁），请重新填写 Key 后再测"
			return report, nil
		}
		if isMaskedOrEmpty(restKey) {
			restKey = strings.TrimSpace(creds.APIKey)
		}
		if isMaskedOrEmpty(restSecret) {
			restSecret = strings.TrimSpace(creds.SecretKey)
		}
	}
	if wantWS && req.SavedWSID > 0 && (isMaskedOrEmpty(wsKey) || isMaskedOrEmpty(wsPEM)) {
		_, creds, err := s.apiKeyService.getPlainCredentials(req.SavedWSID)
		if err != nil {
			report.Notice = "读取已保存的 WebSocket 记录失败（保险库可能未解锁），请重新填写 Key 后再测"
			return report, nil
		}
		if isMaskedOrEmpty(wsKey) {
			wsKey = strings.TrimSpace(creds.WSKey)
		}
		if isMaskedOrEmpty(wsPEM) {
			wsPEM = strings.TrimSpace(creds.WSPrivateKey)
		}
	}

	if isMaskedOrEmpty(restKey) {
		restKey = ""
	}
	if isMaskedOrEmpty(restSecret) {
		restSecret = ""
	}
	if isMaskedOrEmpty(wsKey) {
		wsKey = ""
	}
	if isMaskedOrEmpty(wsPEM) {
		wsPEM = ""
	}

	tempKey := &models.APIKey{
		UserID:   req.Form.UserID,
		Exchange: req.Form.Exchange,
		UseProxy: req.Form.UseProxy,
		ProxyID:  req.Form.ProxyID,
	}
	proxyURL, err := s.resolveProxyURL(tempKey)
	if err != nil {

		report.Notice = "代理配置有问题：" + err.Error()
		return report, nil
	}
	report.Network = describeNetwork(proxyURL)

	clients, err := newCredCheckClients(proxyURL)
	if err != nil {
		report.Notice = err.Error()
		return report, nil
	}
	defer clients.close()

	isSub := strings.TrimSpace(req.Form.SubAccountEmail) != "" || (req.Form.ParentKeyID != nil && *req.Form.ParentKeyID != 0)

	exitIPCh := make(chan string, 1)
	go func() {
		exitIPCh <- fetchExitIP(clients.rest)
	}()

	report.Sections = runBinanceCredChecks(clients, defaultBinanceCredEndpoints, wantREST, wantWS,
		restKey, restSecret, wsKey, wsPEM, isSub)

	if wantREST && wantWS {
		report.PushCompare = comparePushListenKeys(report.Sections)
	}

	report.ExitIP = <-exitIPCh
	return report, nil
}

func comparePushListenKeys(sections []CredentialCheckSection) string {
	if len(sections) != 2 {
		return ""
	}
	restKey := sections[0].pushListenKey
	wsKey := sections[1].pushListenKey
	if restKey == "" || wsKey == "" {
		return "listenKey 对比：没法比较，至少有一把 Key 没申请到 listenKey（看上面\"WS 账户推送\"一项的原因）"
	}
	if restKey == wsKey {
		return "listenKey 对比：两把 Key 拿到的是同一个 listenKey——币安按账户发放，同一账户的多把 Key 共用一个推送凭证。" +
			"关闭推送时不能删除 listenKey，否则会断掉同账户其它程序的推送"
	}
	return "listenKey 对比：两把 Key 拿到的 listenKey 不同——币安按 Key 分开发放，各自的推送互不影响"
}

func runBinanceCredChecks(
	clients *credCheckClients,
	ep binanceCredEndpoints,
	wantREST, wantWS bool,
	restKey, restSecret, wsKey, wsPEM string,
	isSub bool,
) []CredentialCheckSection {
	ctx, cancel := context.WithTimeout(context.Background(), credTestOverallTimeout)
	defer cancel()

	var restSection, wsSection CredentialCheckSection
	var wg sync.WaitGroup
	if wantREST {
		wg.Add(1)
		go func() {
			defer wg.Done()
			restSection = checkBinanceREST(ctx, clients, ep, restKey, restSecret, isSub)
		}()
	}
	if wantWS {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wsSection = checkBinanceWS(ctx, clients, ep, wsKey, wsPEM, isSub)
		}()
	}
	wg.Wait()

	sections := make([]CredentialCheckSection, 0, 2)
	if wantREST {
		sections = append(sections, restSection)
	}
	if wantWS {
		sections = append(sections, wsSection)
	}
	return sections
}

func checkBinanceREST(ctx context.Context, clients *credCheckClients, ep binanceCredEndpoints, apiKey, secret string, isSub bool) CredentialCheckSection {
	sec := CredentialCheckSection{Mode: models.APIModeREST, Title: "REST（HMAC）"}

	if apiKey == "" || secret == "" {
		sec.Items = append(sec.Items, CredentialCheckItem{
			Key: "filled", Name: "填写", Status: credStatusFail,
			Reason: "API Key 或 Secret Key 没填",
			Fix:    "把币安 API 管理里这把 HMAC Key 的 API Key 和 Secret Key 都粘贴进来",
		})
		return finishSection(sec)
	}

	signer := binance.HMACQuerySigner(secret)

	restr, perr := binance.QueryAPIRestrictions(ctx, clients.rest, ep.SpotURL, apiKey, signer)
	if perr != nil {
		sec.Items = append(sec.Items, probeErrorItem("key_valid", "Key 有效 / 签名正确", perr, "rest"))
	} else {
		sec.Items = append(sec.Items, restrictionItems(restr, isSub)...)
	}

	if perr != nil && isAuthProbeError(perr) {
		sec.Items = append(sec.Items, skippedItem("futures_balance", "合约可用 USDT", "上一步 Key 校验没通过"))
	} else {
		sec.Items = append(sec.Items, futuresBalanceItem(ctx, clients, ep, apiKey, signer))
	}

	if perr != nil && isAuthProbeError(perr) {
		sec.Items = append(sec.Items, skippedItem("ws_push", pushItemName, "上一步 Key 校验没通过"))
	} else {
		item, listenKey := userDataStreamItem(ctx, clients, ep, apiKey, signer, "rest")
		sec.Items = append(sec.Items, item)
		sec.pushListenKey = listenKey
	}
	return finishSection(sec)
}

const pushItemName = "WS 账户推送（listenKey 订阅）"

func userDataStreamItem(ctx context.Context, clients *credCheckClients, ep binanceCredEndpoints, apiKey string, signer binance.QuerySigner, keyKind string) (CredentialCheckItem, string) {
	probe, perr := binance.ProbeUserDataStream(ctx, clients.rest, clients.ws, ep.FuturesURL, ep.PrivateStreamURL, apiKey, signer)
	if perr == nil {
		return CredentialCheckItem{
			Key: "ws_push", Name: pushItemName, Status: credStatusPass,
			Reason: "订阅成功：已申请 listenKey、连上 /private/stream 并收到币安确认（随即断开，未关闭 listenKey，不影响正在运行的推送）",
		}, probe.ListenKey
	}

	item := CredentialCheckItem{Key: "ws_push", Name: pushItemName, Status: credStatusFail}
	switch probe.Stage {
	case binance.PushStageListenKey:
		reason, fix := translateBinanceProbeError(perr, keyKind)
		item.Reason = "申请 listenKey 失败：" + reason
		item.Fix = fix
	case binance.PushStageConnect:
		reason, fix := translateBinanceProbeError(perr, keyKind)
		item.Reason = "连接推送地址 /private/stream 失败：" + reason
		item.Fix = fix
	default:

		item.Reason = "订阅没成功：" + perr.Msg
		item.Fix = "稍后再测一次；仍失败请把这段文字发给开发"
	}
	return item, probe.ListenKey
}

func futuresBalanceItem(ctx context.Context, clients *credCheckClients, ep binanceCredEndpoints, apiKey string, signer binance.QuerySigner) CredentialCheckItem {
	bal, perr := binance.QueryFuturesUSDTBalance(ctx, clients.rest, ep.FuturesURL, apiKey, signer)
	if perr != nil {
		return probeErrorItem("futures_balance", "合约可用 USDT", perr, "rest")
	}
	if !bal.Found || isZeroDecimal(bal.AvailableBalance) {
		return CredentialCheckItem{
			Key: "futures_balance", Name: "合约可用 USDT", Status: credStatusWarn,
			Reason: "合约账户可用 USDT 为 0",
			Fix:    "需要合约交易时，先把 USDT 划入 U 本位合约账户",
		}
	}
	return CredentialCheckItem{
		Key: "futures_balance", Name: "合约可用 USDT", Status: credStatusPass,
		Reason: fmt.Sprintf("可用 %s（钱包余额 %s）", bal.AvailableBalance, bal.Balance),
	}
}

func isZeroDecimal(s string) bool {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return true
	}
	return v == 0
}

func checkBinanceWS(ctx context.Context, clients *credCheckClients, ep binanceCredEndpoints, wsKey, pemText string, isSub bool) CredentialCheckSection {
	sec := CredentialCheckSection{Mode: models.APIModeWebSocket, Title: "WebSocket（Ed25519）"}

	keyOK := wsKey != ""
	if !keyOK {
		sec.Items = append(sec.Items, CredentialCheckItem{
			Key: "filled", Name: "填写", Status: credStatusFail,
			Reason: "Key 没填",
			Fix:    "粘贴币安 API 管理里这把 Ed25519 Key 的 API Key",
		})
	}

	edKey, pemErr := binance.ParseEd25519PrivateKeyPEM(pemText)
	if pemErr != nil {
		sec.Items = append(sec.Items, pemFailItem(pemErr))
	} else {
		sec.Items = append(sec.Items, CredentialCheckItem{
			Key: "pem", Name: "私钥格式", Status: credStatusPass,
			Reason: "未加密的 PKCS#8 Ed25519 私钥",
		})
	}

	if !keyOK || pemErr != nil {
		why := "Key 或私钥不对"
		sec.Items = append(sec.Items,
			skippedItem("key_valid", "Key 有效 / 签名正确（REST）", why),
			skippedItem("ws_logon", "ws-fapi 登录（session.logon）", why),
			skippedItem("ws_push", pushItemName, why),
		)
		return finishSection(sec)
	}

	restr, perr := binance.QueryAPIRestrictions(ctx, clients.rest, ep.SpotURL, wsKey, binance.Ed25519QuerySigner(edKey))
	if perr != nil {
		sec.Items = append(sec.Items, probeErrorItem("key_valid", "Key 有效 / 签名正确（REST）", perr, "ws"))
	} else {
		sec.Items = append(sec.Items, restrictionItems(restr, isSub)...)
	}

	if lerr := binance.ProbeWSFAPILogon(ctx, clients.ws, ep.WSFAPIURL, wsKey, edKey); lerr != nil {
		sec.Items = append(sec.Items, probeErrorItem("ws_logon", "ws-fapi 登录（session.logon）", lerr, "ws"))
	} else {
		sec.Items = append(sec.Items, CredentialCheckItem{
			Key: "ws_logon", Name: "ws-fapi 登录（session.logon）", Status: credStatusPass,
			Reason: "登录成功（已立即断开，未下单）",
		})
	}

	item, listenKey := userDataStreamItem(ctx, clients, ep, wsKey, nil, "ws")
	sec.Items = append(sec.Items, item)
	sec.pushListenKey = listenKey
	return finishSection(sec)
}

func pemFailItem(err error) CredentialCheckItem {
	item := CredentialCheckItem{Key: "pem", Name: "私钥格式", Status: credStatusFail, Reason: err.Error()}
	genHint := "币安 ws-fapi 下单登录只支持 Ed25519：用币安密钥生成工具，或 openssl genpkey -algorithm ed25519 -out private.pem 生成，把公钥登记到币安得到 Key，再把 private.pem 全文粘贴进来"

	pe, ok := err.(*binance.PEMCheckError)
	if !ok {
		item.Fix = genHint
		return item
	}
	switch pe.Kind {
	case binance.PEMFailEmpty:
		item.Reason = "私钥没填"
		item.Fix = "粘贴 Ed25519 私钥 PEM 全文（含 -----BEGIN PRIVATE KEY----- 和 -----END PRIVATE KEY----- 两行）"
	case binance.PEMFailNotPEM:
		item.Fix = "粘贴完整 PEM，包括 BEGIN/END 两行，不要只粘中间那段"
	case binance.PEMFailEncrypted:
		item.Reason = "私钥带口令（ENCRYPTED PRIVATE KEY），本软件解不开"
		item.Fix = "先去掉口令：openssl pkey -in old.pem -out plain.pem，再粘贴 plain.pem 的内容"
	case binance.PEMFailWrongType, binance.PEMFailNotEd25519, binance.PEMFailNotPKCS8:
		item.Fix = genHint
	}
	return item
}

func restrictionItems(r *binance.APIRestrictions, isSub bool) []CredentialCheckItem {
	items := []CredentialCheckItem{{
		Key: "key_valid", Name: "Key 有效 / 签名正确", Status: credStatusPass,
		Reason: "币安已接受签名（Key 存在、签名正确、当前出口 IP 被允许）",
	}}

	if r.EnableFutures {
		items = append(items, CredentialCheckItem{Key: "futures", Name: "合约权限", Status: credStatusPass, Reason: "已开启"})
	} else {
		items = append(items, CredentialCheckItem{
			Key: "futures", Name: "合约权限", Status: credStatusFail,
			Reason: "未开启合约权限，合约持仓查询和下单会失败",
			Fix:    "币安 API 管理 → 编辑此 Key → 勾选'允许合约'",
		})
	}

	switch {
	case isSub:
		state := "未开启"
		if r.EnableInternalTransfer {
			state = "已开启"
		}
		items = append(items, CredentialCheckItem{
			Key: "internal_transfer", Name: "内部划转", Status: credStatusInfo,
			Reason: "子账号不要求（当前" + state + "）",
		})
	case r.EnableInternalTransfer:
		items = append(items, CredentialCheckItem{Key: "internal_transfer", Name: "内部划转", Status: credStatusPass, Reason: "已开启"})
	default:
		items = append(items, CredentialCheckItem{
			Key: "internal_transfer", Name: "内部划转", Status: credStatusFail,
			Reason: "按主账号判定（没填子账号邮箱、也没选附属主账户）：未开启'允许内部划转'，主账号给子账号划资金会失败",
			Fix: "若这是子账号的 Key：填写子账号邮箱或选择附属主账户后重测（子账号不要求此项）；" +
				"若是主账号：币安 API 管理 → 编辑此 Key → 勾选'允许内部划转'（注意不是'允许万向划转'，两者是不同开关）",
		})
	}

	universalText := "未开启"
	if r.PermitsUniversalTransfer {
		universalText = "已开启"
	}
	items = append(items, CredentialCheckItem{
		Key: "universal_transfer", Name: "万向划转", Status: credStatusInfo,
		Reason: universalText + "（只显示：与'允许内部划转'是不同开关）",
	})

	withdrawOn := r.EnableWithdrawals
	switch {
	case withdrawOn:
		items = append(items, CredentialCheckItem{
			Key: "withdrawals", Name: "提币权限", Status: credStatusPass,
			Reason:   "已开启（本软件提现需要；建议同时绑定 IP 白名单）",
			switchOn: &withdrawOn,
		})
	default:
		items = append(items, CredentialCheckItem{
			Key: "withdrawals", Name: "提币权限", Status: credStatusInfo,
			Reason:   "未开启（只显示：本软件里提现会失败，查询、划转等其它功能不受影响）",
			switchOn: &withdrawOn,
		})
	}

	ipText := "未绑定 IP 白名单"
	if r.IPRestrict {
		ipText = "已绑定 IP 白名单"
	}
	items = append(items, CredentialCheckItem{Key: "ip_restrict", Name: "IP 白名单", Status: credStatusInfo, Reason: ipText})
	return items
}

func isAuthProbeError(perr *binance.ProbeError) bool {
	if perr == nil || perr.Network {
		return false
	}
	switch perr.Code {
	case -2015, -2014, -2008, -1022, -1021, -4056:
		return true
	}
	return perr.HTTPStatus == http.StatusUnauthorized
}

func probeErrorItem(key, name string, perr *binance.ProbeError, keyKind string) CredentialCheckItem {
	reason, fix := translateBinanceProbeError(perr, keyKind)
	return CredentialCheckItem{Key: key, Name: name, Status: credStatusFail, Reason: reason, Fix: fix}
}

func translateBinanceProbeError(perr *binance.ProbeError, keyKind string) (reason string, fix string) {
	if perr == nil {
		return "", ""
	}
	if perr.Network {
		return "连不上币安：" + perr.Detail,
			"检查本机网络；国内网络需打开'使用代理'并选可用代理（代理是否可用可在 设置-代理设置 里测试）"
	}

	secretWord := "Secret Key"
	wrongModeHint := "若这把 Key 是 Ed25519 类型，应勾 WebSocket 模式并填 PEM 私钥"
	if keyKind == "ws" {
		secretWord = "私钥"
		wrongModeHint = "若这把 Key 是 HMAC 类型，应放在 REST 模式（填 Secret Key）"
	}

	raw := ""
	if perr.Msg != "" {
		raw = "（币安原文：" + perr.Msg + "）"
	}

	switch perr.Code {
	case -2015:
		return "币安拒绝（-2015）：Key 无效、IP 不在白名单、或没有该权限，三者币安不区分" + raw,
			"① " + ipBoundHint + "；② 核对 Key 是否复制完整；③ 确认 Key 已开启读取/合约权限"
	case -2014, -2008:
		return fmt.Sprintf("Key 格式不对或不存在（%d）%s", perr.Code, raw),
			"检查 Key 是否完整复制、没有多余空格换行；确认这把 Key 在币安没被删除；" + wrongModeHint
	case -1022:
		return "签名错（-1022）：" + secretWord + " 不对，或 Key 类型与模式不匹配" + raw,
			"核对 " + secretWord + " 与 Key 是否同一对；" + wrongModeHint
	case -1021:
		return "本机时间偏差太大（-1021），请求时间戳超出币安允许的窗口" + raw,
			"Windows 设置 → 时间和语言 → 立即同步时间，再测"
	case -4056:
		return "此 Key 不是 Ed25519 类型（-4056），ws-fapi 登录只支持 Ed25519" + raw,
			"在币安 API 管理创建'自行生成密钥（Ed25519）'类型的 Key"
	case -1003:
		return "请求太频繁（-1003）" + raw, "稍等一分钟再测"
	}

	switch perr.HTTPStatus {
	case http.StatusUnauthorized:
		return "未授权（401）" + raw, "核对 Key 与 " + secretWord + "；" + ipBoundHint
	case http.StatusForbidden:
		return "被币安拒绝（403）：当前出口 IP 所在地区可能受限，或被防火墙拦截" + raw,
			"换一个出口在币安允许地区的代理再测；" + ipBoundHint
	case http.StatusUnavailableForLegalReasons:
		return "当前出口 IP 所在地区不允许访问币安（451）" + raw, "打开'使用代理'，选出口在允许地区的代理"
	case http.StatusTeapot, http.StatusTooManyRequests:
		return fmt.Sprintf("请求太频繁，被币安限流/临时封禁（%d）%s", perr.HTTPStatus, raw), "等几分钟再测"
	}

	return "币安返回错误：" + perr.Error(), ""
}

func skippedItem(key, name, why string) CredentialCheckItem {
	return CredentialCheckItem{Key: key, Name: name, Status: credStatusInfo, Reason: "未执行：" + why}
}

func finishSection(sec CredentialCheckSection) CredentialCheckSection {
	sec.Passed = true
	for _, it := range sec.Items {
		if it.Status == credStatusFail {
			sec.Passed = false
			break
		}
	}
	return sec
}

func (s *ExchangeService) validateBinanceSavedKey(apiKeyID uint) *APIKeyValidationResult {
	result := &APIKeyValidationResult{Exchange: string(models.ExchangeBinance)}

	rec, creds, err := s.apiKeyService.getPlainCredentials(apiKeyID)
	if err != nil {
		result.Message = "读取已保存的 Key 失败"
		result.Suggestion = "保险库可能未解锁或密码不匹配，请重新打开软件"
		return result
	}

	proxyURL, err := s.resolveProxyURL(rec)
	if err != nil {
		result.Message = "代理配置有问题：" + err.Error()
		result.Suggestion = "请在 设置-代理设置 里检查代理"
		return result
	}
	clients, err := newCredCheckClients(proxyURL)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	defer clients.close()

	isSub := strings.TrimSpace(rec.SubAccountEmail) != "" || rec.ParentKeyID != nil
	isWS := rec.APIMode == models.APIModeWebSocket
	sections := runBinanceCredChecks(clients, defaultBinanceCredEndpoints, !isWS, isWS,
		strings.TrimSpace(creds.APIKey), strings.TrimSpace(creds.SecretKey),
		strings.TrimSpace(creds.WSKey), strings.TrimSpace(creds.WSPrivateKey), isSub)
	if len(sections) == 0 {
		result.Message = "没有可测的模式"
		return result
	}
	return sectionToValidationResult(sections[0], describeNetwork(proxyURL))
}

func sectionToValidationResult(sec CredentialCheckSection, network string) *APIKeyValidationResult {
	result := &APIKeyValidationResult{Exchange: string(models.ExchangeBinance), Valid: sec.Passed}

	var fails, notes, perms []string
	firstFix := ""
	pushOK := false
	for _, it := range sec.Items {
		if it.Key == "ws_push" && it.Status == credStatusPass {
			pushOK = true
		}
		switch it.Status {
		case credStatusFail:
			fails = append(fails, it.Name+"："+it.Reason)
			if firstFix == "" && it.Fix != "" {
				firstFix = it.Fix
			}
			result.ErrorCode = it.Key
		case credStatusAlert, credStatusWarn:
			notes = append(notes, it.Name+"："+it.Reason)
		}

		switch it.Key {
		case "futures":

			if it.Status == credStatusPass {
				perms = append(perms, "合约✓")
			} else if it.Status == credStatusFail {
				perms = append(perms, "合约✗")
			}
		case "internal_transfer":

			if it.Status == credStatusPass || strings.Contains(it.Reason, "当前已开启") {
				perms = append(perms, "划转✓")
			} else if it.Status == credStatusFail || strings.Contains(it.Reason, "当前未开启") {
				perms = append(perms, "划转✗")
			}
		case "withdrawals":

			if it.switchOn != nil && *it.switchOn {
				perms = append(perms, "提币✓")
			} else if it.switchOn != nil {
				perms = append(perms, "提币✗")
			}
		case "ip_restrict":
			if it.Reason == "已绑定 IP 白名单" {
				perms = append(perms, "IP绑定✓")
			} else if it.Reason == "未绑定 IP 白名单" {
				perms = append(perms, "IP绑定✗")
			}
		}
	}
	result.Permissions = strings.Join(perms, " ")

	if sec.Passed {
		result.Message = "验证通过（" + sec.Title + "）"
		if pushOK {
			result.Message += "，WS 账户推送订阅成功"
		}
	} else {
		result.Message = strings.Join(fails, "；")
	}

	var sugg []string
	if firstFix != "" {
		sugg = append(sugg, firstFix)
	}
	if len(notes) > 0 {
		sugg = append(sugg, "提醒："+strings.Join(notes, "；"))
	}
	if network != "" {
		sugg = append(sugg, "本次出口："+network)
	}
	result.Suggestion = strings.Join(sugg, "。")
	return result
}
