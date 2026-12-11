package runtimelog

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Request struct {
	Exchange string
	Account  string
	Method   string
	Path     string
	Status   int
	Err      error
	Elapsed  time.Duration
}

type Stats struct {
	mu     sync.Mutex
	total  int
	failed int
}

func (s *Stats) Counts() (total, failed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total, s.failed
}

type statsKey struct{}

func WithStats(ctx context.Context) (context.Context, *Stats) {
	s := &Stats{}
	return context.WithValue(ctx, statsKey{}, s), s
}

var restDetail atomic.Bool

func SetRestDetail(on bool) { restDetail.Store(on) }

func RestDetail() bool { return restDetail.Load() }

func RecordRequest(ctx context.Context, r Request) {
	if s, ok := ctx.Value(statsKey{}).(*Stats); ok {
		s.mu.Lock()
		s.total++
		if r.Err != nil {
			s.failed++
		}
		s.mu.Unlock()
	}
	path := r.Path
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if r.Err != nil {

		Addf(Warning, ModuleREST, r.Exchange, r.Account, "请求失败 %s %s(%s):%s", r.Method, path, statusText(r.Status), r.Err.Error())
		return
	}
	if restDetail.Load() {
		Addf(Info, ModuleREST, r.Exchange, r.Account, "%s %s 成功,HTTP %d,耗时 %dms", r.Method, path, r.Status, r.Elapsed.Milliseconds())
	}
}

func statusText(status int) string {
	if status == 0 {
		return "无响应"
	}
	return fmt.Sprintf("HTTP %d", status)
}

type usedWeight struct {
	value int
	at    time.Time
}

type egressHostKey struct {
	egress string
	host   string
}

var (
	weightMu sync.Mutex
	weights  = make(map[string]usedWeight)

	egressWeights = make(map[egressHostKey]usedWeight)
)

const EgressDirect = "直连"

func EgressLabel(proxyURL string) string {
	if strings.TrimSpace(proxyURL) == "" {
		return EgressDirect
	}
	u, err := url.Parse(proxyURL)
	if err != nil || u.Host == "" {
		return "代理(地址无法解析)"
	}
	return u.Scheme + "://" + u.Host
}

func SetUsedWeight(host string, value int) {
	weightMu.Lock()
	defer weightMu.Unlock()
	weights[host] = usedWeight{value: value, at: time.Now()}
}

func SetEgressUsedWeight(egressLabel, host string, value int) {
	now := time.Now()
	weightMu.Lock()
	defer weightMu.Unlock()
	weights[host] = usedWeight{value: value, at: now}
	egressWeights[egressHostKey{egress: egressLabel, host: host}] = usedWeight{value: value, at: now}
}

type EgressWeight struct {
	Egress string
	Host   string
	Value  int
	At     time.Time
}

func UsedWeightsByEgress() []EgressWeight {
	nowMinute := time.Now().Unix() / 60
	weightMu.Lock()
	defer weightMu.Unlock()
	out := make([]EgressWeight, 0, len(egressWeights))
	for k, w := range egressWeights {
		if w.at.Unix()/60 != nowMinute {
			continue
		}
		out = append(out, EgressWeight{Egress: k.egress, Host: k.host, Value: w.value, At: w.at})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Egress != out[j].Egress {
			return out[i].Egress < out[j].Egress
		}
		return out[i].Host < out[j].Host
	})
	return out
}

func EgressUsedWeightNow(egressLabel, host string) int {
	nowMinute := time.Now().Unix() / 60
	weightMu.Lock()
	defer weightMu.Unlock()
	w, ok := egressWeights[egressHostKey{egress: egressLabel, host: host}]
	if !ok || w.at.Unix()/60 != nowMinute {
		return 0
	}
	return w.value
}

func UsedWeight(host string) (int, bool) {
	weightMu.Lock()
	defer weightMu.Unlock()
	w, ok := weights[host]
	if !ok || w.at.Unix()/60 != time.Now().Unix()/60 {
		return 0, false
	}
	return w.value, true
}
