package runtimelog

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type rotatingFile struct {
	mu         sync.Mutex
	path       string
	dir        string
	prefix     string
	ext        string
	maxBytes   int64
	maxBackups int
	maxAgeDays int
	now        func() time.Time

	day     string
	part    int
	curPath string
	f       *os.File
	size    int64
}

func openRotatingFile(path string, maxBytes int64, maxBackups int, maxAgeDays int) (*rotatingFile, error) {
	if maxBytes <= 0 {
		maxBytes = 50 << 20
	}
	if maxBackups <= 0 {
		maxBackups = 3
	}
	if maxAgeDays <= 0 {
		maxAgeDays = 30
	}
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	prefix := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".log"
	}
	if prefix == "" {
		prefix = "app"
	}
	r := &rotatingFile{
		path: path, dir: filepath.Dir(path), prefix: prefix, ext: ext,
		maxBytes: maxBytes, maxBackups: maxBackups, maxAgeDays: maxAgeDays, now: time.Now,
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.switchDay(r.today()); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *rotatingFile) today() string {
	return r.now().In(beijing).Format("2006-01-02")
}

func (r *rotatingFile) fileName(day string, part int) string {
	if part == 0 {
		return filepath.Join(r.dir, fmt.Sprintf("%s-%s%s", r.prefix, day, r.ext))
	}
	return filepath.Join(r.dir, fmt.Sprintf("%s-%s.%d%s", r.prefix, day, part, r.ext))
}

func (r *rotatingFile) parseName(name string) (day time.Time, part int, ok bool) {
	head := r.prefix + "-"
	if !strings.HasPrefix(name, head) || !strings.HasSuffix(name, r.ext) {
		return time.Time{}, 0, false
	}
	middle := strings.TrimSuffix(strings.TrimPrefix(name, head), r.ext)
	if len(middle) < 10 {
		return time.Time{}, 0, false
	}
	d, err := time.ParseInLocation("2006-01-02", middle[:10], beijing)
	if err != nil {
		return time.Time{}, 0, false
	}
	rest := middle[10:]
	if rest == "" {
		return d, 0, true
	}
	if !strings.HasPrefix(rest, ".") {
		return time.Time{}, 0, false
	}
	n, err := strconv.Atoi(rest[1:])
	if err != nil || n <= 0 {
		return time.Time{}, 0, false
	}
	return d, n, true
}

func (r *rotatingFile) switchDay(day string) error {
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
	r.day = day
	r.part = 0

	if entries, err := os.ReadDir(r.dir); err == nil {
		for _, e := range entries {
			d, part, ok := r.parseName(e.Name())
			if ok && d.Format("2006-01-02") == day && part > r.part {
				r.part = part
			}
		}
	}
	r.removeOldDays()
	return r.open()
}

func (r *rotatingFile) removeOldDays() {
	todayDate, err := time.ParseInLocation("2006-01-02", r.day, beijing)
	if err != nil {
		return
	}

	cutoff := todayDate.AddDate(0, 0, -(r.maxAgeDays - 1))
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		d, _, ok := r.parseName(e.Name())
		if ok && d.Before(cutoff) {
			_ = os.Remove(filepath.Join(r.dir, e.Name()))
		}
	}
}

func (r *rotatingFile) open() error {
	r.curPath = r.fileName(r.day, r.part)

	f, err := os.OpenFile(r.curPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("读取日志文件信息失败: %w", err)
	}
	r.f, r.size = f, info.Size()
	return nil
}

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if day := r.today(); day != r.day {
		_ = r.switchDay(day)
	} else if r.f != nil && r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		r.nextPart()
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *rotatingFile) nextPart() {
	_ = r.f.Close()
	r.f = nil
	r.part++
	if old := r.part - r.maxBackups - 1; old >= 0 {
		_ = os.Remove(r.fileName(r.day, old))
	}
	_ = r.open()
}

func (r *rotatingFile) currentPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.curPath
}

type redactWriter struct{ file *rotatingFile }

func (w redactWriter) Write(p []byte) (int, error) {
	safe := []byte(Redact(string(p)))
	if w.file != nil {
		_, _ = w.file.Write(safe)
	}
	_, _ = os.Stderr.Write(safe)
	return len(p), nil
}

var _ io.Writer = redactWriter{}

func Setup(path, level string, maxSizeMB, maxBackups, maxAgeDays int) error {
	var file *rotatingFile
	var openErr error
	if path != "" {
		file, openErr = openRotatingFile(path, int64(maxSizeMB)<<20, maxBackups, maxAgeDays)
	}
	std.mu.Lock()
	std.file = file
	std.mu.Unlock()

	slogLevel := slog.LevelInfo
	switch level {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	}
	handler := slog.NewTextHandler(redactWriter{file: file}, &slog.HandlerOptions{
		Level: slogLevel,

		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.String(slog.TimeKey, a.Value.Time().In(beijing).Format("2006-01-02 15:04:05.000 -07:00"))
			}
			return a
		},
	})
	slog.SetDefault(slog.New(handler))
	return openErr
}

func FilePath() string {
	std.mu.Lock()
	file := std.file
	std.mu.Unlock()
	if file == nil {
		return ""
	}
	cur := file.currentPath()
	abs, err := filepath.Abs(cur)
	if err != nil {
		return cur
	}
	return abs
}

func FormatBeijing(t time.Time) string {
	return t.In(beijing).Format("2006-01-02 15:04:05 -07:00")
}
