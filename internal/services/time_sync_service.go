package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	timeSyncSamples = 5

	timeSyncRequestTimeout = 10 * time.Second

	timeSyncMaxRTT = 3 * time.Second

	timeSyncAdjustThreshold = 100 * time.Millisecond

	timeSyncAutoFirstDelay = 10 * time.Second

	timeSyncAutoInterval = 30 * time.Minute
)

var errNeedAdmin = errors.New("修改系统时间需要管理员权限")

type serverTimeClient interface {
	ServerTime(ctx context.Context) (int64, error)
}

type timeSyncSample struct {
	sendAt   time.Time
	recvAt   time.Time
	serverMs int64
}

func (s timeSyncSample) rtt() time.Duration {
	return s.recvAt.Sub(s.sendAt)
}

func (s timeSyncSample) offset() time.Duration {
	localMid := s.sendAt.Add(s.rtt() / 2)
	serverAt := time.UnixMilli(s.serverMs)
	return serverAt.Sub(localMid)
}

func pickBestSample(samples []timeSyncSample) (best timeSyncSample, ok bool) {
	for i, s := range samples {
		if i == 0 || s.rtt() < best.rtt() {
			best = s
		}
	}
	return best, len(samples) > 0
}

type TimeSyncResult struct {
	Success bool `json:"success"`

	Measured bool `json:"measured"`

	OffsetMs int64 `json:"offset_ms"`

	RTTMs int64 `json:"rtt_ms"`

	Samples int `json:"samples"`

	Adjusted bool `json:"adjusted"`

	AfterMeasured bool  `json:"after_measured"`
	AfterOffsetMs int64 `json:"after_offset_ms"`

	NeedAdmin bool `json:"need_admin"`

	Message string `json:"message"`

	KeyLabel string `json:"key_label"`

	Auto bool `json:"auto"`

	FinishedAt string `json:"finished_at"`
}

type TimeSyncStatus struct {
	AutoEnabled bool            `json:"auto_enabled"`
	AutoRunning bool            `json:"auto_running"`
	IntervalMin int             `json:"interval_min"`
	Last        *TimeSyncResult `json:"last"`
}

type TimeSyncService struct {
	exchangeService *ExchangeService
	settingsService *SettingsService

	runMu sync.Mutex

	mu         sync.Mutex
	autoStop   chan struct{}
	autoUserID uint
	last       *TimeSyncResult
}

func NewTimeSyncService(exchangeService *ExchangeService, settingsService *SettingsService, dataSync *DataSyncManager) *TimeSyncService {
	s := &TimeSyncService{
		exchangeService: exchangeService,
		settingsService: settingsService,
	}
	if dataSync != nil {
		dataSync.timeSync = s
	}
	return s
}

func (s *TimeSyncService) SyncBinanceTime(userID uint) TimeSyncResult {
	return s.runSync(userID, false)
}

func (s *TimeSyncService) GetStatus(userID uint) TimeSyncStatus {
	enabled := false
	if st, err := s.settingsService.GetSettings(userID); err == nil && st != nil {
		enabled = st.AutoSyncBinanceTime
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	status := TimeSyncStatus{
		AutoEnabled: enabled,
		AutoRunning: s.autoStop != nil,
		IntervalMin: int(timeSyncAutoInterval / time.Minute),
	}
	if s.last != nil {
		copied := *s.last
		status.Last = &copied
	}
	return status
}

func (s *TimeSyncService) SetAutoSync(userID uint, enabled bool) error {
	if _, err := s.settingsService.UpdateSettings(userID, map[string]interface{}{
		"auto_sync_binance_time": enabled,
	}); err != nil {
		return fmt.Errorf("保存自动同步设置失败: %w", err)
	}
	s.applyAutoSync(userID, enabled)
	if enabled {
		runtimelog.Addf(runtimelog.Info, runtimelog.ModuleSystem, "binance", "",
			"已开启自动同步币安时间,每 %d 分钟一次", int(timeSyncAutoInterval/time.Minute))
	} else {
		runtimelog.Add(runtimelog.Info, runtimelog.ModuleSystem, "binance", "", "已关闭自动同步币安时间")
	}
	return nil
}

func (s *TimeSyncService) applyAutoSyncFromSettings(userID uint) {
	st, err := s.settingsService.GetSettings(userID)
	if err != nil || st == nil {
		return
	}
	s.applyAutoSync(userID, st.AutoSyncBinanceTime)
}

func (s *TimeSyncService) applyAutoSync(userID uint, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !enabled {
		if s.autoStop != nil {
			close(s.autoStop)
			s.autoStop = nil
		}
		return
	}

	if s.autoStop != nil && s.autoUserID == userID {
		return
	}
	if s.autoStop != nil {
		close(s.autoStop)
	}
	stop := make(chan struct{})
	s.autoStop = stop
	s.autoUserID = userID
	go s.autoLoop(userID, stop)
}

func (s *TimeSyncService) autoLoop(userID uint, stop chan struct{}) {
	first := time.NewTimer(timeSyncAutoFirstDelay)
	defer first.Stop()
	select {
	case <-first.C:
	case <-stop:
		return
	}
	s.runSync(userID, true)

	ticker := time.NewTicker(timeSyncAutoInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.runSync(userID, true)
		case <-stop:
			return
		}
	}
}

func (s *TimeSyncService) runSync(userID uint, auto bool) TimeSyncResult {
	result := TimeSyncResult{Auto: auto}

	if !s.runMu.TryLock() {
		result.Message = "上一次同步还没完成,请稍候再试"
		return result
	}
	defer s.runMu.Unlock()

	defer func() {
		result.FinishedAt = formatBeijingTime(time.Now())
		copied := result
		s.mu.Lock()
		s.last = &copied
		s.mu.Unlock()
		s.logResult(result)
	}()

	client, label, err := s.pickClient(userID)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	result.KeyLabel = label

	best, count, err := s.measure(client)
	result.Samples = count
	if err != nil {
		result.Message = err.Error()
		return result
	}
	result.Measured = true
	result.OffsetMs = best.offset().Milliseconds()
	result.RTTMs = best.rtt().Milliseconds()

	if best.rtt() > timeSyncMaxRTT {
		result.Message = fmt.Sprintf("网络往返 %d 毫秒,太慢测不准,没有修改系统时间(本次估算%s)",
			result.RTTMs, describeOffset(best.offset()))
		return result
	}

	if absDuration(best.offset()) < timeSyncAdjustThreshold {
		result.Success = true
		result.Message = fmt.Sprintf("本机时间准确(%s,网络往返 %d 毫秒),不需要修改", describeOffset(best.offset()), result.RTTMs)
		return result
	}

	if err := setSystemClock(time.Now().Add(best.offset())); err != nil {
		if errors.Is(err, errNeedAdmin) {
			result.NeedAdmin = true
			result.Message = fmt.Sprintf("%s,但没有修改成功:修改系统时间需要管理员权限。请关闭软件后右键 crypto-manager.exe →「以管理员身份运行」再同步",
				capitalizeOffset(best.offset()))
		} else {
			result.Message = fmt.Sprintf("%s,但没有修改成功:%v", capitalizeOffset(best.offset()), err)
		}
		return result
	}
	result.Adjusted = true

	after, _, afterErr := s.measure(client)
	if afterErr == nil {
		result.AfterMeasured = true
		result.AfterOffsetMs = after.offset().Milliseconds()
	}
	result.Success = true
	if result.AfterMeasured {
		result.Message = fmt.Sprintf("已修改系统时间:原来%s;修改后剩余偏差 %d 毫秒", describeOffset(best.offset()), result.AfterOffsetMs)
	} else {
		result.Message = fmt.Sprintf("已修改系统时间:原来%s(复测失败,未得到修改后的偏差)", describeOffset(best.offset()))
	}
	return result
}

func (s *TimeSyncService) pickClient(userID uint) (serverTimeClient, string, error) {
	var keys []models.APIKey
	err := database.GetDB().
		Where("user_id = ? AND exchange = ? AND is_active = ?", userID, models.ExchangeBinance, true).
		Order("id ASC").Find(&keys).Error
	if err != nil {
		return nil, "", fmt.Errorf("读取币安 Key 失败: %w", err)
	}

	var lastErr error
	for i := range keys {
		client, err := s.exchangeService.GetClient(keys[i].ID)
		if err != nil {
			lastErr = err
			continue
		}
		stc, ok := client.(serverTimeClient)
		if !ok {
			continue
		}
		label := keys[i].Label
		if keys[i].AccountName != "" {
			label = keys[i].AccountName
		}
		return stc, fmt.Sprintf("%s(ID %d)", label, keys[i].ID), nil
	}
	if lastErr != nil {
		return nil, "", fmt.Errorf("没有可用的币安 Key 客户端: %v", lastErr)
	}
	return nil, "", errors.New("没有启用中的币安 Key,同步时间要借用它的代理访问币安")
}

func (s *TimeSyncService) measure(client serverTimeClient) (timeSyncSample, int, error) {
	samples := make([]timeSyncSample, 0, timeSyncSamples)
	var lastErr error
	for i := 0; i < timeSyncSamples; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeSyncRequestTimeout)
		sendAt := time.Now()
		serverMs, err := client.ServerTime(ctx)
		recvAt := time.Now()
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		samples = append(samples, timeSyncSample{sendAt: sendAt, recvAt: recvAt, serverMs: serverMs})
	}

	best, ok := pickBestSample(samples)
	if !ok {
		if lastErr == nil {
			lastErr = errors.New("没有测量结果")
		}
		return timeSyncSample{}, 0, fmt.Errorf("查询币安服务器时间失败: %v", lastErr)
	}
	return best, len(samples), nil
}

func (s *TimeSyncService) logResult(r TimeSyncResult) {
	prefix := "同步币安时间"
	if r.Auto {
		prefix = "自动同步币安时间"
	}
	level := runtimelog.Warning
	if r.Success && r.Adjusted {
		level = runtimelog.Success
	} else if r.Success {
		level = runtimelog.Info
	}
	runtimelog.Addf(level, runtimelog.ModuleSystem, "binance", "", "%s:%s", prefix, r.Message)
	slog.Info("binance time sync", "auto", r.Auto, "success", r.Success, "measured", r.Measured,
		"offset_ms", r.OffsetMs, "rtt_ms", r.RTTMs, "adjusted", r.Adjusted, "need_admin", r.NeedAdmin)
}

func describeOffset(d time.Duration) string {
	ms := d.Milliseconds()
	if ms >= 0 {
		return fmt.Sprintf("本机慢 %d 毫秒", ms)
	}
	return fmt.Sprintf("本机快 %d 毫秒", -ms)
}

func capitalizeOffset(d time.Duration) string {
	return "测得" + describeOffset(d)
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
