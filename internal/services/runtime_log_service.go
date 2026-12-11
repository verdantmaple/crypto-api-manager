package services

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const EventRuntimeLog = "log:runtime"

const (
	binanceFuturesHost        = "fapi.binance.com"
	binanceSpotHost           = "api.binance.com"
	binanceFuturesWeightLimit = 2400
	binanceSpotWeightLimit    = 6000
)

type RuntimeLogService struct {
	syncManager *DataSyncManager
}

func NewRuntimeLogService(syncManager *DataSyncManager) *RuntimeLogService {
	return &RuntimeLogService{syncManager: syncManager}
}

type RuntimeLogStatus struct {
	WSOnline      int    `json:"ws_online"`
	WSTotal       int    `json:"ws_total"`
	FuturesWeight int    `json:"futures_weight"`
	FuturesLimit  int    `json:"futures_limit"`
	SpotWeight    int    `json:"spot_weight"`
	SpotLimit     int    `json:"spot_limit"`
	RestDetail    bool   `json:"rest_detail"`
	LogFile       string `json:"log_file"`

	Egresses []EgressWeightStatus `json:"egresses"`
}

type EgressWeightStatus struct {
	Label         string `json:"label"`
	Name          string `json:"name"`
	FuturesWeight int    `json:"futures_weight"`
	SpotWeight    int    `json:"spot_weight"`
}

func (s *RuntimeLogService) List() []models.RuntimeLogEntry {
	return runtimelog.List()
}

func (s *RuntimeLogService) ClearDisplay() int64 {
	return runtimelog.ClearView()
}

func (s *RuntimeLogService) GetClearedSeq() int64 {
	return runtimelog.ClearedSeq()
}

func (s *RuntimeLogService) GetStatus() RuntimeLogStatus {
	status := RuntimeLogStatus{
		FuturesWeight: -1, FuturesLimit: binanceFuturesWeightLimit,
		SpotWeight: -1, SpotLimit: binanceSpotWeightLimit,
		RestDetail: runtimelog.RestDetail(), LogFile: runtimelog.FilePath(),
	}
	status.WSOnline, status.WSTotal = s.syncManager.wsOnlineCount()
	if w, ok := runtimelog.UsedWeight(binanceFuturesHost); ok {
		status.FuturesWeight = w
	}
	if w, ok := runtimelog.UsedWeight(binanceSpotHost); ok {
		status.SpotWeight = w
	}
	status.Egresses = egressWeightStatuses()
	return status
}

func egressWeightStatuses() []EgressWeightStatus {
	names := egressDisplayNames()
	byLabel := make(map[string]*EgressWeightStatus)
	var order []string
	for _, w := range runtimelog.UsedWeightsByEgress() {
		if w.Host != binanceFuturesHost && w.Host != binanceSpotHost {
			continue
		}
		row, ok := byLabel[w.Egress]
		if !ok {
			row = &EgressWeightStatus{Label: w.Egress, Name: names[w.Egress], FuturesWeight: -1, SpotWeight: -1}
			byLabel[w.Egress] = row
			order = append(order, w.Egress)
		}
		if w.Host == binanceFuturesHost {
			row.FuturesWeight = w.Value
		} else {
			row.SpotWeight = w.Value
		}
	}
	out := make([]EgressWeightStatus, 0, len(order))

	for _, label := range order {
		if label == runtimelog.EgressDirect {
			out = append(out, *byLabel[label])
		}
	}
	for _, label := range order {
		if label != runtimelog.EgressDirect {
			out = append(out, *byLabel[label])
		}
	}
	return out
}

func (s *RuntimeLogService) SetRestDetail(on bool) {
	if runtimelog.RestDetail() == on {
		return
	}
	runtimelog.SetRestDetail(on)
	state := "已关闭"
	if on {
		state = "已打开"
	}
	runtimelog.Add(runtimelog.Info, runtimelog.ModuleSystem, "", "", "REST 明细"+state)
}

func (s *RuntimeLogService) AddFromFrontend(level, message, detail string) {
	switch level {
	case runtimelog.Info, runtimelog.Success, runtimelog.Warning, runtimelog.Error:
	default:
		level = runtimelog.Info
	}
	if detail != "" {
		message += ":" + detail
	}
	runtimelog.Add(level, runtimelog.ModuleUI, "", "", message)
}

func (s *RuntimeLogService) OpenLogFolder() error {
	path := runtimelog.FilePath()
	if path == "" {
		return errors.New("没有写日志文件,请检查 config.yaml 的 logging.file")
	}
	dir := filepath.Dir(path)
	name := "xdg-open"
	switch runtime.GOOS {
	case "windows":
		name = "explorer"
	case "darwin":
		name = "open"
	}
	cmd := exec.Command(name, dir)
	if err := cmd.Start(); err != nil {
		return errors.New("打开文件夹失败: " + err.Error())
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (dm *DataSyncManager) wsOnlineCount() (online, total int) {
	dm.keyMu.RLock()
	defer dm.keyMu.RUnlock()
	for _, id := range wsPrimaryKeyIDs(dm.keyStates) {
		total++
		if isWSLive(dm.keyStates[id]) {
			online++
		}
	}
	return online, total
}
