package binance

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	rateLimitDefaultWait = 60 * time.Second

	rateLimitDefaultBan = 2 * time.Minute

	rateLimitMaxWait = 73 * time.Hour

	rateLimitPadding = 2 * time.Second
)

var bannedUntilPattern = regexp.MustCompile(`banned until (\d{13})`)

type RateLimitError struct {
	Host     string
	Until    time.Time
	Banned   bool
	Original string
}

func (e *RateLimitError) Error() string {
	reason := "请求过于频繁,已被币安限频"
	if e.Banned {
		reason = "出口 IP 已被币安临时封禁(请求过于频繁)"
	}
	return fmt.Sprintf("%s,预计北京时间 %s 恢复,在此之前软件暂停访问 %s。币安原文: %s",
		reason, e.Until.In(BeijingLocation()).Format("2006-01-02 15:04:05 -07:00"), e.Host, e.Original)
}

type rateLimitGate struct {
	mu      sync.Mutex
	blocked map[string]RateLimitError
}

var sharedRateLimitGate = &rateLimitGate{blocked: make(map[string]RateLimitError)}

func rateLimitHostScope(egress, host string) string {
	return egress + "|" + host
}

func rateLimitSapiScope(egress, host, apiKey string) string {
	return egress + "|" + host + "|sapi|" + apiKey
}

func (g *rateLimitGate) blockedAt(scope string, now time.Time) *RateLimitError {
	g.mu.Lock()
	defer g.mu.Unlock()
	info, ok := g.blocked[scope]
	if !ok {
		return nil
	}
	if !now.Before(info.Until) {
		delete(g.blocked, scope)
		runtimelog.Addf(runtimelog.Info, runtimelog.ModuleLimit, string(models.ExchangeBinance), "", "限频结束,恢复访问 %s", info.Host)
		return nil
	}
	result := info
	return &result
}

func (g *rateLimitGate) block(scope string, info RateLimitError) (result RateLimitError, isNew bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	old, ok := g.blocked[scope]
	if ok && !info.Until.After(old.Until) {
		return old, false
	}
	g.blocked[scope] = info

	if ok && info.Until.Sub(old.Until) < 5*time.Second {
		return info, false
	}
	return info, true
}

func checkRateLimit(egress string, req *http.Request) error {
	now := time.Now()
	host := req.URL.Host
	if info := sharedRateLimitGate.blockedAt(rateLimitHostScope(egress, host), now); info != nil {
		return info
	}
	if strings.HasPrefix(req.URL.Path, "/sapi/") {
		scope := rateLimitSapiScope(egress, host, req.Header.Get("X-MBX-APIKEY"))
		if info := sharedRateLimitGate.blockedAt(scope, now); info != nil {
			return info
		}
	}
	return nil
}

func recordRateLimit(egress string, req *http.Request, resp *http.Response, code int, msg string) error {
	matched := bannedUntilPattern.FindStringSubmatch(msg)
	banned := resp.StatusCode == http.StatusTeapot || len(matched) == 2
	if !banned && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}

	if !banned && code == -1015 {
		return nil
	}

	now := time.Now()
	wait := rateLimitDefaultWait
	if banned {
		wait = rateLimitDefaultBan
	}
	if sec, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && sec > 0 {
		wait = time.Duration(sec) * time.Second
	}
	if len(matched) == 2 {
		if untilMs, err := strconv.ParseInt(matched[1], 10, 64); err == nil {

			serverNow := now
			if d, derr := http.ParseTime(resp.Header.Get("Date")); derr == nil {
				serverNow = d
			}
			if left := time.UnixMilli(untilMs).Sub(serverNow); left > 0 {
				wait = left
			}
		}
	}
	wait += rateLimitPadding
	if wait > rateLimitMaxWait {
		wait = rateLimitMaxWait
	}

	host := req.URL.Host
	scope := rateLimitHostScope(egress, host)
	if !banned && strings.HasPrefix(req.URL.Path, "/sapi/") {
		scope = rateLimitSapiScope(egress, host, req.Header.Get("X-MBX-APIKEY"))
	}

	original := fmt.Sprintf("[%d] %s", code, msg)
	if code == 0 {
		original = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	info, isNew := sharedRateLimitGate.block(scope, RateLimitError{
		Host: host, Until: now.Add(wait), Banned: banned, Original: original,
	})
	if isNew {
		slog.Warn("Binance rate limited, requests paused", "host", host, "path", req.URL.Path,
			"status", resp.StatusCode, "code", code, "banned", banned, "wait", wait.String(),
			"used_weight_1m", resp.Header.Get("X-MBX-USED-WEIGHT-1M"))
		level := runtimelog.Warning
		if banned {
			level = runtimelog.Error
		}
		runtimelog.Addf(level, runtimelog.ModuleLimit, string(models.ExchangeBinance), "", "%s(触发接口 %s,本分钟已用权重 %s)",
			info.Error(), req.URL.Path, resp.Header.Get("X-MBX-USED-WEIGHT-1M"))
	}
	return &info
}

func (c *Client) RateLimitedUntil() (until time.Time, reason string, limited bool) {
	now := time.Now()
	for _, base := range []string{c.futuresURL, c.spotURL} {
		u, err := url.Parse(base)
		if err != nil {
			continue
		}
		info := sharedRateLimitGate.blockedAt(rateLimitHostScope(c.egress, u.Host), now)
		if info != nil && info.Until.After(until) {
			until, reason, limited = info.Until, info.Error(), true
		}
	}
	return until, reason, limited
}
