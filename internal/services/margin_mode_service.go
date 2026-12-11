package services

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	EventMarginModeProgress = "margin-mode:progress"

	marginDefaultRate = 10
	marginMaxRate     = 30

	marginMaxConcurrency = 20

	marginEmitInterval = 300 * time.Millisecond

	consecutiveNetErrLimit = 5

	marginJobTimeout = 2 * time.Hour

	marginFuturesHost = "fapi.binance.com"

	marginLogModule = "保证金"
)

const (
	marginTypeIsolated = "ISOLATED"
	marginTypeCrossed  = "CROSSED"
)

const (
	marginAccountWaiting   = "waiting"
	marginAccountRunning   = "running"
	marginAccountDone      = "done"
	marginAccountFailed    = "failed"
	marginAccountCancelled = "cancelled"
)

const (
	marginActionAccount  = "account"
	marginActionMargin   = "margin"
	marginActionLeverage = "leverage"

	marginActionMultiAssets = "multi_assets"
)

type MarginModeRequest struct {
	APIKeyIDs []uint `json:"api_key_ids"`

	MarginType string `json:"margin_type"`

	Leverage int `json:"leverage"`

	Symbols []string `json:"symbols"`

	DisableMultiAssets bool `json:"disable_multi_assets"`

	Concurrency int `json:"concurrency"`

	RatePerSecond int `json:"rate_per_second"`
}

type MarginModeAccountResult struct {
	APIKeyID    uint   `json:"api_key_id"`
	AccountName string `json:"account_name"`

	Egress string `json:"egress"`

	UsedWeight int `json:"used_weight"`

	Status string `json:"status"`

	SymbolCount int `json:"symbol_count"`

	MarginToChange int `json:"margin_to_change"`
	MarginChanged  int `json:"margin_changed"`
	MarginFailed   int `json:"margin_failed"`

	LeverageToChange int `json:"leverage_to_change"`
	LeverageChanged  int `json:"leverage_changed"`
	LeverageFailed   int `json:"leverage_failed"`

	Message string `json:"message"`

	MultiAssetsResult string `json:"multi_assets_result"`
}

type MarginModeFailure struct {
	APIKeyID    uint   `json:"api_key_id"`
	AccountName string `json:"account_name"`

	Symbol string `json:"symbol"`

	Action string `json:"action"`

	Code int `json:"code"`

	Message string `json:"message"`
}

type MarginModeJobState struct {
	JobID int64 `json:"job_id"`

	DryRun  bool `json:"dry_run"`
	Running bool `json:"running"`

	Cancelled bool `json:"cancelled"`

	StopReason string `json:"stop_reason"`
	MarginType string `json:"margin_type"`
	Leverage   int    `json:"leverage"`

	DisableMultiAssets bool `json:"disable_multi_assets"`

	Concurrency   int `json:"concurrency"`
	RatePerSecond int `json:"rate_per_second"`

	SymbolScope string `json:"symbol_scope"`

	InvalidSymbols []string                  `json:"invalid_symbols"`
	StartedAt      int64                     `json:"started_at"`
	FinishedAt     int64                     `json:"finished_at"`
	Accounts       []MarginModeAccountResult `json:"accounts"`
	Failures       []MarginModeFailure       `json:"failures"`

	RequestCount int `json:"request_count"`
}

type futuresMarginClient interface {
	GetUSDTPerpetualSymbols(ctx context.Context) ([]string, error)
	GetMaxLeverages(ctx context.Context) (map[string]int, error)
	GetSymbolConfigs(ctx context.Context) (map[string]binance.FuturesSymbolConfig, error)
	ChangeMarginType(ctx context.Context, symbol string, marginType string) error
	ChangeLeverage(ctx context.Context, symbol string, leverage int) (int, error)
	DisableMultiAssetsMode(ctx context.Context) error

	EgressLabel() string
}

type MarginModeService struct {
	exchangeService *ExchangeService
	apiKeyService   *APIKeyService
	app             *application.App

	mu        sync.Mutex
	state     *MarginModeJobState
	cancel    context.CancelFunc
	nextJobID int64
	lastEmit  time.Time

	interval  time.Duration
	loadKey   func(apiKeyID uint) (*models.APIKey, error)
	clientFor func(apiKeyID uint) (futuresMarginClient, error)
	emitFn    func(state MarginModeJobState)
}

func NewMarginModeService(exchangeService *ExchangeService, apiKeyService *APIKeyService) *MarginModeService {
	s := &MarginModeService{
		exchangeService: exchangeService,
		apiKeyService:   apiKeyService,
	}
	s.loadKey = func(apiKeyID uint) (*models.APIKey, error) {
		return s.apiKeyService.GetByID(apiKeyID)
	}
	s.clientFor = s.defaultClientFor
	s.emitFn = func(state MarginModeJobState) {
		if s.app != nil {
			s.app.Event.Emit(EventMarginModeProgress, state)
		}
	}
	return s
}

func (s *MarginModeService) SetApp(app *application.App) { s.app = app }

func (s *MarginModeService) defaultClientFor(apiKeyID uint) (futuresMarginClient, error) {
	client, err := s.exchangeService.GetClient(apiKeyID)
	if err != nil {
		return nil, err
	}
	mc, ok := client.(futuresMarginClient)
	if !ok {
		return nil, errors.New("这个账户的客户端不支持设置保证金模式(只支持币安)")
	}
	return mc, nil
}

func (s *MarginModeService) StartMarginMode(userID uint, req MarginModeRequest, dryRun bool) (int64, error) {

	req.MarginType = strings.ToUpper(strings.TrimSpace(req.MarginType))
	if req.MarginType != "" && req.MarginType != marginTypeIsolated && req.MarginType != marginTypeCrossed {
		return 0, fmt.Errorf("保证金模式只能是逐仓或全仓,收到 %q", req.MarginType)
	}
	if req.Leverage < 0 || req.Leverage > 125 {
		return 0, fmt.Errorf("杠杆倍数必须在 1 ~ 125 之间,收到 %d", req.Leverage)
	}

	if req.MarginType != marginTypeIsolated {
		req.DisableMultiAssets = false
	}
	if req.MarginType == "" && req.Leverage == 0 {
		return 0, errors.New("保证金模式和杠杆倍数至少要改一项")
	}

	if req.Concurrency < 1 {
		req.Concurrency = 1
	}
	if req.Concurrency > marginMaxConcurrency {
		req.Concurrency = marginMaxConcurrency
	}
	if req.RatePerSecond < 1 {
		req.RatePerSecond = marginDefaultRate
	}
	if req.RatePerSecond > marginMaxRate {
		req.RatePerSecond = marginMaxRate
	}
	ids := uniqueUints(req.APIKeyIDs)
	if len(ids) == 0 {
		return 0, errors.New("请至少选择一个账户")
	}
	customSymbols := normalizeMarginSymbols(req.Symbols)
	if len(req.Symbols) > 0 && len(customSymbols) == 0 {
		return 0, errors.New("指定币种里没有有效的币种")
	}

	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return 0, errors.New("已有一个保证金模式任务在运行,请等它结束或先取消")
	}
	s.nextJobID++
	state := &MarginModeJobState{
		JobID:       s.nextJobID,
		DryRun:      dryRun,
		Running:     true,
		MarginType:  req.MarginType,
		Leverage:    req.Leverage,
		SymbolScope: "all",

		DisableMultiAssets: req.DisableMultiAssets,
		Concurrency:        req.Concurrency,
		RatePerSecond:      req.RatePerSecond,
		StartedAt:          time.Now().UnixMilli(),
	}
	if len(customSymbols) > 0 {
		state.SymbolScope = "custom"
	}

	for _, id := range ids {
		name := fmt.Sprintf("记录 %d", id)
		if key, err := s.loadKey(id); err == nil && key != nil {
			name = apiKeyDisplayName(key)
		}
		state.Accounts = append(state.Accounts, MarginModeAccountResult{APIKeyID: id, AccountName: name, Status: marginAccountWaiting})
	}
	ctx, cancel := context.WithTimeout(context.Background(), marginJobTimeout)
	s.state = state
	s.cancel = cancel
	s.mu.Unlock()

	go s.runJob(ctx, cancel, userID, req, customSymbols)
	return state.JobID, nil
}

func (s *MarginModeService) CancelMarginMode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel == nil {
		return false
	}
	if s.state != nil {
		s.state.Cancelled = true
	}
	s.cancel()
	return true
}

func (s *MarginModeService) GetMarginModeState() *MarginModeJobState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == nil {
		return nil
	}
	snap := s.snapshotLocked()
	return &snap
}

type marginPacer struct {
	mu       sync.Mutex
	interval time.Duration
	last     time.Time
}

func (p *marginPacer) wait(ctx context.Context) error {
	p.mu.Lock()
	now := time.Now()
	slot := now
	if !p.last.IsZero() {
		next := p.last.Add(p.interval)
		if next.After(now) {
			slot = next
		}
	}
	p.last = slot
	p.mu.Unlock()

	if delay := time.Until(slot); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

type marginPacerSet struct {
	mu       sync.Mutex
	interval time.Duration
	byEgress map[string]*marginPacer
}

func (ps *marginPacerSet) get(egress string) *marginPacer {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p, ok := ps.byEgress[egress]
	if !ok {
		p = &marginPacer{interval: ps.interval}
		ps.byEgress[egress] = p
	}
	return p
}

type marginSymbolCache struct {
	mu   sync.Mutex
	list []string
}

func (s *MarginModeService) runJob(ctx context.Context, cancel context.CancelFunc, userID uint, req MarginModeRequest, customSymbols []string) {
	defer cancel()

	interval := time.Second / time.Duration(req.RatePerSecond)
	if s.interval > 0 {
		interval = s.interval
	}
	pacers := &marginPacerSet{interval: interval, byEgress: map[string]*marginPacer{}}

	modeText := "预览"
	s.mu.Lock()
	dryRun := s.state.DryRun
	accountCount := len(s.state.Accounts)
	s.mu.Unlock()
	if !dryRun {
		modeText = "执行"
	}
	runtimelog.Addf(runtimelog.Info, marginLogModule, string(models.ExchangeBinance), "",
		"保证金模式批量%s开始:%d 个账户,目标 %s,范围 %s,并发 %d 个账户,每个出口每秒最多 %d 次",
		modeText, accountCount, marginTargetText(req), marginScopeText(customSymbols), req.Concurrency, req.RatePerSecond)

	symCache := &marginSymbolCache{}

	jobCtx, stopAllAccounts := context.WithCancel(ctx)
	defer stopAllAccounts()
	indexCh := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < req.Concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range indexCh {
				if jobCtx.Err() != nil {
					continue
				}
				if s.runAccount(jobCtx, pacers, i, userID, req, customSymbols, symCache) {
					stopAllAccounts()
				}
			}
		}()
	}
	for i := 0; i < accountCount; i++ {
		indexCh <- i
	}
	close(indexCh)
	wg.Wait()

	s.mu.Lock()
	for i := range s.state.Accounts {
		a := &s.state.Accounts[i]

		if a.Status == marginAccountRunning {
			a.Status = marginAccountCancelled
			if a.Message == "" {
				a.Message = "做到一半,任务已停止"
			}
		}
		if a.Status == marginAccountWaiting {
			a.Status = marginAccountCancelled
			if a.Message == "" {
				a.Message = "未执行(任务已停止)"
			}
		}
	}
	if ctx.Err() == context.DeadlineExceeded && s.state.StopReason == "" {
		s.state.StopReason = "任务超过最长时间,已停止"
	}
	s.state.Running = false
	s.state.FinishedAt = time.Now().UnixMilli()
	s.cancel = nil
	summary := marginJobSummary(s.state)
	finalSnap := s.snapshotLocked()
	s.mu.Unlock()

	level := runtimelog.Success
	if len(finalSnap.Failures) > 0 || finalSnap.StopReason != "" || finalSnap.Cancelled {
		level = runtimelog.Warning
	}
	runtimelog.Addf(level, marginLogModule, string(models.ExchangeBinance), "", "保证金模式批量%s结束:%s", modeText, summary)
	s.emitFn(finalSnap)
}

func (s *MarginModeService) runAccount(ctx context.Context, pacers *marginPacerSet, index int, userID uint,
	req MarginModeRequest, customSymbols []string, symCache *marginSymbolCache) bool {

	apiKeyID := s.accountID(index)
	accountName := fmt.Sprintf("记录 %d", apiKeyID)
	key, err := s.loadKey(apiKeyID)
	if err == nil && key != nil {
		accountName = apiKeyDisplayName(key)
	}
	s.updateAccount(index, func(a *MarginModeAccountResult) {
		a.AccountName = accountName
		a.Status = marginAccountRunning
	}, true)

	if err != nil || key == nil {
		s.failAccount(index, 0, "找不到这条 API 记录", err)
		return false
	}
	if key.UserID != userID {
		s.failAccount(index, 0, "这条 API 记录不属于当前用户", nil)
		return false
	}
	if key.Exchange != models.ExchangeBinance {
		s.failAccount(index, 0, "只支持币安账户", nil)
		return false
	}
	client, err := s.clientFor(apiKeyID)
	if err != nil {
		s.failAccount(index, 0, "无法创建客户端", err)
		return false
	}

	egress := client.EgressLabel()
	pacer := pacers.get(egress)
	s.updateAccount(index, func(a *MarginModeAccountResult) { a.Egress = egress }, true)

	symCache.mu.Lock()
	if symCache.list == nil {
		if err := pacer.wait(ctx); err != nil {
			symCache.mu.Unlock()
			return true
		}
		s.countRequest()
		list, err := client.GetUSDTPerpetualSymbols(ctx)
		if err != nil {
			symCache.mu.Unlock()
			return s.handleAccountQueryError(ctx, index, "查询合约交易对失败", err)
		}
		symCache.list = list

		if len(customSymbols) > 0 {
			valid := make(map[string]bool, len(list))
			for _, sym := range list {
				valid[sym] = true
			}
			var invalid []string
			for _, sym := range customSymbols {
				if !valid[sym] {
					invalid = append(invalid, sym)
				}
			}
			s.mu.Lock()
			s.state.InvalidSymbols = invalid
			s.mu.Unlock()
		}
	}
	allSymbols := symCache.list
	symCache.mu.Unlock()
	symbols := marginScopeSymbols(allSymbols, customSymbols)

	var maxLeverages map[string]int
	if req.Leverage > 0 {
		if err := pacer.wait(ctx); err != nil {
			return true
		}
		s.countRequest()
		maxLeverages, err = client.GetMaxLeverages(ctx)
		if err != nil {
			return s.handleAccountQueryError(ctx, index, "查询杠杆档位失败", err)
		}
	}

	if err := pacer.wait(ctx); err != nil {
		return true
	}
	s.countRequest()
	configs, err := client.GetSymbolConfigs(ctx)
	if err != nil {
		return s.handleAccountQueryError(ctx, index, "查询当前设置失败", err)
	}

	plans := buildMarginPlans(symbols, configs, maxLeverages, req)
	marginCount, leverageCount := 0, 0
	for _, p := range plans {
		if p.changeMargin {
			marginCount++
		}
		if p.changeLeverage {
			leverageCount++
		}
	}
	s.mu.Lock()
	dryRun := s.state.DryRun
	s.mu.Unlock()
	s.updateAccount(index, func(a *MarginModeAccountResult) {
		a.SymbolCount = len(symbols)
		a.MarginToChange = marginCount
		a.LeverageToChange = leverageCount
	}, true)

	if dryRun {
		s.updateAccount(index, func(a *MarginModeAccountResult) { a.Status = marginAccountDone }, true)
		return false
	}

	if req.DisableMultiAssets && marginCount > 0 {
		if err := pacer.wait(ctx); err != nil {
			return true
		}
		s.countRequest()
		err := client.DisableMultiAssetsMode(ctx)
		switch s.handleMultiAssetsResult(ctx, index, accountName, err) {
		case changeStopAll:
			return true
		case changeStopAccount:
			return false
		}
	}

	marginBlocked := false
	netErrors := 0

	leverageCap := 0
	for _, p := range plans {

		if p.changeMargin {
			if marginBlocked {
				s.updateAccount(index, func(a *MarginModeAccountResult) { a.MarginFailed++ }, false)
			} else {
				if err := pacer.wait(ctx); err != nil {
					return true
				}
				s.countRequest()
				err := client.ChangeMarginType(ctx, p.symbol, req.MarginType)
				outcome := s.handleChangeResult(ctx, index, accountName, p.symbol, marginActionMargin, err, &netErrors)
				switch outcome {
				case changeStopAll:
					return true
				case changeStopAccount:
					return false
				case changeBlockMargin:
					marginBlocked = true
				}
			}
		}

		if p.changeLeverage {

			target := p.targetLeverage
			if leverageCap > 0 && target > leverageCap {
				target = leverageCap
			}
			if leverageCap > 0 && p.hasConfig && p.currentLeverage == target {
				s.updateAccount(index, func(a *MarginModeAccountResult) { a.LeverageChanged++ }, false)
				continue
			}

			if err := pacer.wait(ctx); err != nil {
				return true
			}
			s.countRequest()
			_, err := client.ChangeLeverage(ctx, p.symbol, target)

			if limit, ok := subAccountLeverageLimit(err); ok && target > limit {
				leverageCap = limit
				capNote := fmt.Sprintf("子账户杠杆最高 %dx,本账户按 %dx 设置", limit, limit)
				s.updateAccount(index, func(a *MarginModeAccountResult) {
					if a.Message == "" {
						a.Message = capNote
					} else if !strings.Contains(a.Message, capNote) {
						a.Message += ";" + capNote
					}
				}, true)
				runtimelog.Addf(runtimelog.Info, marginLogModule, string(models.ExchangeBinance), accountName,
					"币安限制这个子账户杠杆最高 %dx(-4421),本账户其余币按 %dx 设置", limit, limit)

				target = limit
				if p.hasConfig && p.currentLeverage == target {

					s.updateAccount(index, func(a *MarginModeAccountResult) { a.LeverageChanged++ }, false)
					continue
				}
				if err := pacer.wait(ctx); err != nil {
					return true
				}
				s.countRequest()
				_, err = client.ChangeLeverage(ctx, p.symbol, target)
			}

			outcome := s.handleChangeResult(ctx, index, accountName, p.symbol, marginActionLeverage, err, &netErrors)
			switch outcome {
			case changeStopAll:
				return true
			case changeStopAccount:
				return false
			}
		}
	}

	s.updateAccount(index, func(a *MarginModeAccountResult) { a.Status = marginAccountDone }, true)
	return false
}

type changeOutcome int

const (
	changeContinue changeOutcome = iota
	changeBlockMargin
	changeStopAccount
	changeStopAll
)

func (s *MarginModeService) handleChangeResult(ctx context.Context, index int, accountName, symbol, action string,
	err error, netErrors *int) changeOutcome {

	code, msg, isAPIErr := binance.APIErrorCode(err)
	if err == nil || (action == marginActionMargin && isAPIErr && code == -4046) {
		*netErrors = 0
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			if action == marginActionMargin {
				a.MarginChanged++
			} else {
				a.LeverageChanged++
			}
		}, false)
		return changeContinue
	}

	if ctx.Err() != nil {
		return changeStopAll
	}

	if binance.IsRateLimitError(err) {
		s.mu.Lock()
		s.state.StopReason = "被币安限频,已停止整批任务:" + err.Error()
		s.mu.Unlock()
		s.addFailure(index, accountName, symbol, action, 0, "被限频,整批已停止:"+err.Error())
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			a.Status = marginAccountCancelled
			a.Message = "被限频,整批已停止"
		}, true)
		return changeStopAll
	}

	s.updateAccount(index, func(a *MarginModeAccountResult) {
		if action == marginActionMargin {
			a.MarginFailed++
		} else {
			a.LeverageFailed++
		}
	}, false)

	if !isAPIErr {

		*netErrors++
		s.addFailure(index, accountName, symbol, action, 0, "请求失败:"+err.Error())
		if *netErrors >= consecutiveNetErrLimit {
			s.updateAccount(index, func(a *MarginModeAccountResult) {
				a.Status = marginAccountFailed
				a.Message = fmt.Sprintf("连续 %d 次网络错误,已停止这个账户(检查代理 / 网络)", consecutiveNetErrLimit)
			}, true)
			return changeStopAccount
		}
		return changeContinue
	}

	*netErrors = 0
	explain := marginErrorExplain(code)
	text := fmt.Sprintf("%s([%d] %s)", explain, code, msg)

	if isMarginAuthError(code) {
		s.addFailure(index, accountName, "", marginActionAccount, code, text)
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			a.Status = marginAccountFailed
			a.Message = explain
		}, true)
		return changeStopAccount
	}

	if action == marginActionMargin && code == -4168 {
		s.addFailure(index, accountName, "", marginActionMargin, code, text)
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			a.Message = "账户开着联合保证金模式,不能改逐仓;可勾选「执行前关闭联合保证金」再执行,或到币安关闭"
		}, true)
		return changeBlockMargin
	}

	s.addFailure(index, accountName, symbol, action, code, text)
	return changeContinue
}

func (s *MarginModeService) handleMultiAssetsResult(ctx context.Context, index int, accountName string, err error) changeOutcome {
	code, msg, isAPIErr := binance.APIErrorCode(err)
	if err == nil {
		s.updateAccount(index, func(a *MarginModeAccountResult) { a.MultiAssetsResult = "已关闭联合保证金" }, true)
		runtimelog.Addf(runtimelog.Info, marginLogModule, string(models.ExchangeBinance), accountName, "已关闭联合保证金模式(改为单币种保证金)")
		return changeContinue
	}
	if isAPIErr && code == -4171 {
		s.updateAccount(index, func(a *MarginModeAccountResult) { a.MultiAssetsResult = "本来就是单币种保证金模式" }, true)
		return changeContinue
	}
	if ctx.Err() != nil {
		return changeStopAll
	}
	if binance.IsRateLimitError(err) {
		s.mu.Lock()
		s.state.StopReason = "被币安限频,已停止整批任务:" + err.Error()
		s.mu.Unlock()
		s.addFailure(index, accountName, "", marginActionMultiAssets, 0, "被限频,整批已停止:"+err.Error())
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			a.Status = marginAccountCancelled
			a.Message = "被限频,整批已停止"
		}, true)
		return changeStopAll
	}

	text := "请求失败:" + err.Error()
	explain := "请求失败"
	if isAPIErr {
		explain = marginErrorExplain(code)
		text = fmt.Sprintf("%s([%d] %s)", explain, code, msg)
	}
	if isAPIErr && isMarginAuthError(code) {
		s.addFailure(index, accountName, "", marginActionAccount, code, text)
		s.updateAccount(index, func(a *MarginModeAccountResult) {
			a.Status = marginAccountFailed
			a.Message = explain
		}, true)
		return changeStopAccount
	}
	s.addFailure(index, accountName, "", marginActionMultiAssets, code, text)
	s.updateAccount(index, func(a *MarginModeAccountResult) { a.MultiAssetsResult = "关闭联合保证金失败:" + explain }, true)
	return changeContinue
}

func (s *MarginModeService) handleAccountQueryError(ctx context.Context, index int, prefix string, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	if binance.IsRateLimitError(err) {
		s.mu.Lock()
		s.state.StopReason = "被币安限频,已停止整批任务:" + err.Error()
		s.mu.Unlock()
		s.failAccount(index, 0, prefix+",被限频,整批已停止", err)
		return true
	}
	code, _, _ := binance.APIErrorCode(err)
	explain := prefix
	if code != 0 {
		explain = prefix + ":" + marginErrorExplain(code)
	}
	s.failAccount(index, code, explain, err)
	return false
}

var subAccountLeverageLimitPattern = regexp.MustCompile(`greater than (\d+)x`)

func subAccountLeverageLimit(err error) (limit int, ok bool) {
	code, msg, isAPIErr := binance.APIErrorCode(err)
	if !isAPIErr || code != -4421 {
		return 0, false
	}
	if m := subAccountLeverageLimitPattern.FindStringSubmatch(msg); len(m) == 2 {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil && n >= 1 && n <= 125 {
			return n, true
		}
	}
	return 5, true
}

type marginPlan struct {
	symbol         string
	changeMargin   bool
	changeLeverage bool
	targetLeverage int

	hasConfig       bool
	currentLeverage int
}

func buildMarginPlans(symbols []string, configs map[string]binance.FuturesSymbolConfig, maxLeverages map[string]int, req MarginModeRequest) []marginPlan {
	var plans []marginPlan
	for _, sym := range symbols {
		cfg, hasCfg := configs[sym]
		p := marginPlan{symbol: sym, hasConfig: hasCfg, currentLeverage: cfg.Leverage}

		if req.MarginType != "" {
			p.changeMargin = !hasCfg || cfg.MarginType != req.MarginType
		}

		if req.Leverage > 0 {
			target := req.Leverage
			if maxLev, ok := maxLeverages[sym]; ok && maxLev > 0 && target > maxLev {
				target = maxLev
			}
			p.targetLeverage = target
			p.changeLeverage = !hasCfg || cfg.Leverage != target
		}

		if p.changeMargin || p.changeLeverage {
			plans = append(plans, p)
		}
	}
	return plans
}

func marginScopeSymbols(all []string, custom []string) []string {
	if len(custom) == 0 {
		out := append([]string(nil), all...)
		sort.Strings(out)
		return out
	}
	valid := make(map[string]bool, len(all))
	for _, sym := range all {
		valid[sym] = true
	}
	var out []string
	for _, sym := range custom {
		if valid[sym] {
			out = append(out, sym)
		}
	}
	return out
}

func normalizeMarginSymbols(raw []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		parts := strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || r == '，' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == ';' || r == '、'
		})
		for _, p := range parts {
			sym := strings.ToUpper(strings.TrimSpace(p))
			if sym == "" {
				continue
			}
			if !strings.HasSuffix(sym, "USDT") {
				sym += "USDT"
			}
			if !seen[sym] {
				seen[sym] = true
				out = append(out, sym)
			}
		}
	}
	return out
}

var marginErrorExplains = map[int]string{
	-4046: "已经是这个保证金模式",
	-4047: "有挂单,不能改保证金模式",
	-4048: "有持仓,不能改保证金模式",
	-4168: "联合保证金模式下不能改逐仓",
	-4028: "倍数无效",
	-4209: "超过这个币的最高倍数",
	-4161: "逐仓且有持仓时不能降低倍数",
	-2027: "降低倍数后持仓超过新倍数允许的最大持仓",
	-4202: "账户限制:不能设这么高的倍数",
	-4203: "账户限制:不能设这么高的倍数",
	-4204: "账户限制:不能设这么高的倍数",
	-4205: "账户限制:不能设这么高的倍数",
	-4206: "账户限制:不能设这么高的倍数",
	-4403: "账户限制:不能设这么高的倍数",
	-2015: "Key 无效、IP 不在白名单或没有合约权限",
	-2014: "Key 格式不对",
	-1022: "签名不对(Secret 错误)",
	-2008: "Key 不存在",
	-1121: "交易对不存在",

	-4421: "子账户限制杠杆倍数",

	-4169: "合约账户保证金余额不足,不能切换资产模式",
	-4170: "有挂单,不能切换资产模式",
	-4171: "已经是这个资产模式",
	-4172: "有保证金资产钱包余额为负,不能切换资产模式",
}

func marginErrorExplain(code int) string {
	if text, ok := marginErrorExplains[code]; ok {
		return text
	}
	return "币安拒绝"
}

func isMarginAuthError(code int) bool {
	return code == -2015 || code == -2014 || code == -1022 || code == -2008
}

func (s *MarginModeService) accountID(index int) uint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Accounts[index].APIKeyID
}

func (s *MarginModeService) countRequest() {
	s.mu.Lock()
	s.state.RequestCount++
	s.mu.Unlock()
}

func (s *MarginModeService) updateAccount(index int, change func(a *MarginModeAccountResult), force bool) {
	s.mu.Lock()
	change(&s.state.Accounts[index])
	if !force && time.Since(s.lastEmit) < marginEmitInterval {
		s.mu.Unlock()
		return
	}
	s.lastEmit = time.Now()
	snap := s.snapshotLocked()
	s.mu.Unlock()
	s.emitFn(snap)
}

func (s *MarginModeService) failAccount(index int, code int, explain string, err error) {
	text := explain
	if err != nil {
		text = explain + ":" + err.Error()
	}
	s.mu.Lock()
	name := s.state.Accounts[index].AccountName
	s.mu.Unlock()
	s.addFailure(index, name, "", marginActionAccount, code, text)
	s.updateAccount(index, func(a *MarginModeAccountResult) {
		a.Status = marginAccountFailed
		a.Message = explain
	}, true)
}

func (s *MarginModeService) addFailure(index int, accountName, symbol, action string, code int, message string) {
	s.mu.Lock()
	s.state.Failures = append(s.state.Failures, MarginModeFailure{
		APIKeyID:    s.state.Accounts[index].APIKeyID,
		AccountName: accountName,
		Symbol:      symbol,
		Action:      action,
		Code:        code,
		Message:     message,
	})
	s.mu.Unlock()

	actionText := map[string]string{
		marginActionAccount:     "账户",
		marginActionMargin:      "改保证金模式",
		marginActionLeverage:    "改杠杆倍数",
		marginActionMultiAssets: "关闭联合保证金",
	}[action]
	if symbol != "" {
		runtimelog.Addf(runtimelog.Warning, marginLogModule, string(models.ExchangeBinance), accountName, "%s %s失败:%s", symbol, actionText, message)
	} else {
		runtimelog.Addf(runtimelog.Warning, marginLogModule, string(models.ExchangeBinance), accountName, "%s失败:%s", actionText, message)
	}
}

func (s *MarginModeService) snapshotLocked() MarginModeJobState {
	snap := *s.state
	snap.Accounts = append([]MarginModeAccountResult(nil), s.state.Accounts...)

	for i := range snap.Accounts {
		if snap.Accounts[i].Egress != "" {
			snap.Accounts[i].UsedWeight = runtimelog.EgressUsedWeightNow(snap.Accounts[i].Egress, marginFuturesHost)
		}
	}
	snap.Failures = append([]MarginModeFailure(nil), s.state.Failures...)
	snap.InvalidSymbols = append([]string(nil), s.state.InvalidSymbols...)
	return snap
}

func marginTargetText(req MarginModeRequest) string {
	mode := "模式不改"
	switch req.MarginType {
	case marginTypeIsolated:
		mode = "逐仓"
	case marginTypeCrossed:
		mode = "全仓"
	}
	if req.DisableMultiAssets {
		mode += "(先关闭联合保证金)"
	}
	if req.Leverage > 0 {
		return fmt.Sprintf("%s %dx", mode, req.Leverage)
	}
	return mode + "、倍数不改"
}

func marginScopeText(custom []string) string {
	if len(custom) == 0 {
		return "全部 USDT 永续"
	}
	if len(custom) <= 5 {
		return "指定 " + strings.Join(custom, ",")
	}
	return fmt.Sprintf("指定 %d 个币种", len(custom))
}

func marginJobSummary(state *MarginModeJobState) string {
	done, failed, cancelled := 0, 0, 0
	marginChanged, leverageChanged, marginFailed, leverageFailed := 0, 0, 0, 0
	for _, a := range state.Accounts {
		switch a.Status {
		case marginAccountDone:
			done++
		case marginAccountFailed:
			failed++
		default:
			cancelled++
		}
		marginChanged += a.MarginChanged
		leverageChanged += a.LeverageChanged
		marginFailed += a.MarginFailed
		leverageFailed += a.LeverageFailed
	}
	text := fmt.Sprintf("账户完成 %d、失败 %d、未完成 %d;改模式成功 %d、失败 %d;改倍数成功 %d、失败 %d;共 %d 次请求",
		done, failed, cancelled, marginChanged, marginFailed, leverageChanged, leverageFailed, state.RequestCount)
	if state.Cancelled {
		text += ";用户取消"
	}
	if state.StopReason != "" {
		text += ";" + state.StopReason
	}
	return text
}

func uniqueUints(ids []uint) []uint {
	seen := map[uint]bool{}
	var out []uint
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
