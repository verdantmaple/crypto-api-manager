package services

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTimeSyncSampleOffset(t *testing.T) {
	base := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)

	slow := timeSyncSample{sendAt: base, recvAt: base.Add(200 * time.Millisecond), serverMs: base.Add(3100 * time.Millisecond).UnixMilli()}
	if got := slow.rtt(); got != 200*time.Millisecond {
		t.Fatalf("rtt = %v, want 200ms", got)
	}
	if got := slow.offset(); got != 3000*time.Millisecond {
		t.Fatalf("slow offset = %v, want +3000ms", got)
	}

	fast := timeSyncSample{sendAt: base, recvAt: base.Add(200 * time.Millisecond), serverMs: base.Add(-400 * time.Millisecond).UnixMilli()}
	if got := fast.offset(); got != -500*time.Millisecond {
		t.Fatalf("fast offset = %v, want -500ms", got)
	}
	if describeOffset(fast.offset()) != "本机快 500 毫秒" || describeOffset(slow.offset()) != "本机慢 3000 毫秒" {
		t.Fatalf("describeOffset 文案不对: %q / %q", describeOffset(fast.offset()), describeOffset(slow.offset()))
	}
}

func TestPickBestSample(t *testing.T) {
	if _, ok := pickBestSample(nil); ok {
		t.Fatal("空列表应返回 ok=false")
	}
	base := time.Now()
	samples := []timeSyncSample{
		{sendAt: base, recvAt: base.Add(900 * time.Millisecond), serverMs: 1},
		{sendAt: base, recvAt: base.Add(120 * time.Millisecond), serverMs: 2},
		{sendAt: base, recvAt: base.Add(300 * time.Millisecond), serverMs: 3},
	}
	best, ok := pickBestSample(samples)
	if !ok || best.serverMs != 2 {
		t.Fatalf("应取往返 120ms 那次, got serverMs=%d ok=%v", best.serverMs, ok)
	}
}

type fakeServerTimeClient struct {
	errs  []error
	calls int
}

func (f *fakeServerTimeClient) ServerTime(ctx context.Context) (int64, error) {
	i := f.calls
	f.calls++
	if i < len(f.errs) && f.errs[i] != nil {
		return 0, f.errs[i]
	}
	return time.Now().UnixMilli(), nil
}

func TestMeasurePartialAndAllFail(t *testing.T) {
	s := &TimeSyncService{}

	partial := &fakeServerTimeClient{errs: []error{errors.New("x"), nil, errors.New("y"), nil, nil}}
	_, count, err := s.measure(partial)
	if err != nil || count != 3 || partial.calls != timeSyncSamples {
		t.Fatalf("partial: count=%d calls=%d err=%v, want 3 / %d / nil", count, partial.calls, err, timeSyncSamples)
	}

	boom := errors.New("banned")
	all := &fakeServerTimeClient{errs: []error{boom, boom, boom, boom, boom}}
	if _, _, err := s.measure(all); err == nil {
		t.Fatal("全部失败时应返回错误")
	}
}
