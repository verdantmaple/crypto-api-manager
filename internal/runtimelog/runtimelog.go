package runtimelog

import (
	"fmt"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/crypto-manager/internal/models"
)

const (
	Info    = "info"
	Success = "success"
	Warning = "warning"
	Error   = "error"
)

const (
	ModuleSystem = "系统"
	ModuleWS     = "WS"
	ModuleREST   = "REST"
	ModulePush   = "推送"
	ModuleLimit  = "限频"
	ModuleUI     = "界面"
)

const (
	maxEntries    = 2000
	mergeWindow   = 60 * time.Second
	flushInterval = 300 * time.Millisecond
)

var levelNames = map[string]string{Info: "信息", Success: "成功", Warning: "警告", Error: "错误"}
var exchangeNames = map[string]string{"binance": "币安", "okx": "OKX", "hyperliquid": "Hyperliquid"}

type mergeState struct {
	seq     int64
	started time.Time
	entry   models.RuntimeLogEntry
}

type recorder struct {
	mu      sync.Mutex
	entries []models.RuntimeLogEntry
	nextSeq int64
	pending map[int64]models.RuntimeLogEntry
	merging map[string]*mergeState
	emit    func([]models.RuntimeLogEntry)
	file    *rotatingFile
	now     func() time.Time

	clearedSeq int64
}

func newRecorder() *recorder {
	return &recorder{
		pending: make(map[int64]models.RuntimeLogEntry),
		merging: make(map[string]*mergeState),
		now:     time.Now,
	}
}

var std = newRecorder()
var flushOnce sync.Once

var beijing = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("UTC+8", 8*3600)
	}
	return loc
}()

func Add(level, module, exchange, account, message string) {
	std.add(level, module, exchange, account, message)
}

func Addf(level, module, exchange, account, format string, args ...any) {
	std.add(level, module, exchange, account, fmt.Sprintf(format, args...))
}

func List() []models.RuntimeLogEntry {
	std.mu.Lock()
	defer std.mu.Unlock()
	result := make([]models.RuntimeLogEntry, 0, len(std.entries))
	for _, e := range std.entries {
		if e.Seq <= std.clearedSeq {
			continue
		}
		result = append(result, e)
	}
	return result
}

func ClearView() int64 {
	std.mu.Lock()
	defer std.mu.Unlock()

	if n := len(std.entries); n > 0 && std.entries[n-1].Seq > std.clearedSeq {
		std.clearedSeq = std.entries[n-1].Seq
	}
	return std.clearedSeq
}

func ClearedSeq() int64 {
	std.mu.Lock()
	defer std.mu.Unlock()
	return std.clearedSeq
}

func SetEmitter(emit func([]models.RuntimeLogEntry)) {
	std.mu.Lock()
	std.emit = emit
	std.mu.Unlock()
	flushOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(flushInterval)
			defer ticker.Stop()
			for range ticker.C {
				std.flush()
			}
		}()
	})
}

func (r *recorder) add(level, module, exchange, account, message string) {

	message = strings.Join(strings.Fields(Redact(message)), " ")
	now := r.now()

	r.mu.Lock()
	defer r.mu.Unlock()

	mergeable := level == Warning || level == Error
	key := strings.Join([]string{level, module, exchange, account, message}, "\x00")
	if mergeable {
		if m, ok := r.merging[key]; ok && now.Sub(m.started) < mergeWindow {
			m.entry.Repeat++
			r.updateRepeat(m.seq, m.entry.Repeat)
			return
		}
		r.closeMerge(key)
	}

	r.nextSeq++
	entry := models.RuntimeLogEntry{
		Seq: r.nextSeq, Time: now.UnixMilli(), Level: level, Module: module,
		Exchange: exchange, Account: account, Message: message, Repeat: 1,
	}
	r.entries = append(r.entries, entry)
	if len(r.entries) > maxEntries {

		kept := make([]models.RuntimeLogEntry, maxEntries)
		copy(kept, r.entries[len(r.entries)-maxEntries:])
		r.entries = kept
	}
	r.queue(entry)
	if mergeable {
		r.merging[key] = &mergeState{seq: entry.Seq, started: now, entry: entry}
	}
	r.writeFile(FormatLine(entry))
}

func (r *recorder) queue(entry models.RuntimeLogEntry) {
	if r.emit != nil {
		r.pending[entry.Seq] = entry
	}
}

func (r *recorder) updateRepeat(seq int64, repeat int) {
	for i := len(r.entries) - 1; i >= 0; i-- {
		if r.entries[i].Seq == seq {
			r.entries[i].Repeat = repeat
			r.queue(r.entries[i])
			return
		}
		if r.entries[i].Seq < seq {
			return
		}
	}
}

func (r *recorder) closeMerge(key string) {
	m, ok := r.merging[key]
	if !ok {
		return
	}
	delete(r.merging, key)
	if m.entry.Repeat > 1 {
		summary := m.entry
		summary.Time = r.now().UnixMilli()
		summary.Message = fmt.Sprintf("(上一条 1 分钟内共出现 %d 次)%s", m.entry.Repeat, m.entry.Message)
		r.writeFile(FormatLine(summary))
	}
}

func (r *recorder) flush() {
	now := r.now()
	r.mu.Lock()
	for key, m := range r.merging {
		if now.Sub(m.started) >= mergeWindow {
			r.closeMerge(key)
		}
	}
	emit := r.emit
	batch := make([]models.RuntimeLogEntry, 0, len(r.pending))
	for _, e := range r.pending {
		batch = append(batch, e)
	}
	r.pending = make(map[int64]models.RuntimeLogEntry)
	r.mu.Unlock()

	if emit == nil || len(batch) == 0 {
		return
	}
	sortBySeq(batch)
	emit(batch)
}

func sortBySeq(batch []models.RuntimeLogEntry) {
	for i := 1; i < len(batch); i++ {
		for j := i; j > 0 && batch[j].Seq < batch[j-1].Seq; j-- {
			batch[j], batch[j-1] = batch[j-1], batch[j]
		}
	}
}

func (r *recorder) writeFile(line string) {
	if r.file != nil {
		_, _ = r.file.Write([]byte(line + "\n"))
	}
}

func FormatLine(e models.RuntimeLogEntry) string {
	line := fmt.Sprintf("%s [%s] [%s]", time.UnixMilli(e.Time).In(beijing).Format("2006-01-02 15:04:05.000 -07:00"),
		levelNames[e.Level], e.Module)
	if e.Exchange != "" {
		name := exchangeNames[e.Exchange]
		if name == "" {
			name = e.Exchange
		}
		line += " " + name
	}
	if e.Account != "" {
		line += " " + e.Account
	}
	return line + " " + e.Message
}
