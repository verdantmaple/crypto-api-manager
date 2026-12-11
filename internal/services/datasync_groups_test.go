package services

import (
	"sort"
	"testing"
	"time"

	"github.com/crypto-manager/internal/models"
)

func newStates() map[uint]*KeySyncState {
	mk := func(id uint, mode models.APIMode, group string, enabled bool) *KeySyncState {
		active := SyncModeREST
		if mode == models.APIModeWebSocket {
			active = SyncModeWebSocket
		}
		return &KeySyncState{APIKeyID: id, ConfiguredMode: mode, ActiveMode: active, SyncEnabled: enabled, GroupKey: group}
	}
	return map[uint]*KeySyncState{
		1: mk(1, models.APIModeREST, "binance::a", true),
		2: mk(2, models.APIModeWebSocket, "binance::a", true),
		3: mk(3, models.APIModeWebSocket, "binance::b", true),
		4: mk(4, models.APIModeREST, "binance::c", true),
		5: mk(5, models.APIModeREST, "binance::d", true),
		6: mk(6, models.APIModeWebSocket, "binance::d", false),
	}
}

func sorted(ids []uint) []uint {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func equalIDs(a, b []uint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAccountGroupKey(t *testing.T) {
	if got := accountGroupKey(models.ExchangeBinance, " 9813主账户 ", "9813", 1); got != "binance::9813主账户" {
		t.Fatalf("got %q", got)
	}
	if got := accountGroupKey(models.ExchangeBinance, "", "Bin子账户", 3); got != "binance::bin子账户" {
		t.Fatalf("label fallback: got %q", got)
	}
	if got := accountGroupKey(models.ExchangeOKX, "", "", 7); got != "okx::7" {
		t.Fatalf("id fallback: got %q", got)
	}
}

func TestRestPollKeyIDsByWSState(t *testing.T) {
	st := newStates()

	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{1, 3, 4, 5}) {
		t.Fatalf("all ws down: got %v", got)
	}

	st[2].IsConnected = true
	st[3].IsConnected = true
	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{4, 5}) {
		t.Fatalf("ws live: got %v", got)
	}

	st[2].IsConnected = false
	st[2].ActiveMode = SyncModeFallback
	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{1, 4, 5}) {
		t.Fatalf("A down: got %v", got)
	}
}

func TestWSPrimaryAndStandbyModes(t *testing.T) {
	st := newStates()
	if got := sorted(wsPrimaryKeyIDs(st)); !equalIDs(got, []uint{2, 3}) {
		t.Fatalf("primaries: got %v", got)
	}

	applyStandbyModes(st)
	if st[1].ActiveMode != SyncModeREST {
		t.Fatalf("A rest while ws down: %s", st[1].ActiveMode)
	}

	st[2].IsConnected = true
	applyStandbyModes(st)
	if st[1].ActiveMode != SyncModeStandby || st[2].ActiveMode != SyncModeWebSocket {
		t.Fatalf("A live: rest=%s ws=%s", st[1].ActiveMode, st[2].ActiveMode)
	}

	if st[4].ActiveMode != SyncModeREST || st[5].ActiveMode != SyncModeREST {
		t.Fatalf("non-ws accounts changed: c=%s d=%s", st[4].ActiveMode, st[5].ActiveMode)
	}
}

func TestWSRetryDelay(t *testing.T) {
	cases := map[int]time.Duration{0: time.Minute, 1: time.Minute, 2: 2 * time.Minute, 3: 4 * time.Minute, 4: 8 * time.Minute, 5: 10 * time.Minute, 50: 10 * time.Minute}
	for n, want := range cases {
		if got := wsRetryDelay(n); got != want {
			t.Fatalf("fail=%d: got %v want %v", n, got, want)
		}
	}
}

func TestWSPrimaryWithHMACPush(t *testing.T) {
	mk := func(id uint, mode models.APIMode, group string, enabled, push bool) *KeySyncState {
		return &KeySyncState{APIKeyID: id, ConfiguredMode: mode, ActiveMode: SyncModeREST, SyncEnabled: enabled, GroupKey: group, PushCapable: push}
	}
	st := map[uint]*KeySyncState{
		7:  mk(7, models.APIModeREST, "binance::e", true, true),
		8:  mk(8, models.APIModeREST, "binance::f", true, true),
		9:  mk(9, models.APIModeWebSocket, "binance::f", true, false),
		10: mk(10, models.APIModeREST, "binance::g", true, true),
		11: mk(11, models.APIModeWebSocket, "binance::g", false, false),
		12: mk(12, models.APIModeREST, "okx::h", true, false),
	}
	if got := sorted(wsPrimaryKeyIDs(st)); !equalIDs(got, []uint{7, 9, 10}) {
		t.Fatalf("primaries: got %v", got)
	}

	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{7, 8, 10, 12}) {
		t.Fatalf("all down: got %v", got)
	}

	for _, id := range []uint{7, 9, 10} {
		st[id].ActiveMode = SyncModeWebSocket
		st[id].IsConnected = true
	}
	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{12}) {
		t.Fatalf("all live: got %v", got)
	}

	applyStandbyModes(st)
	if st[8].ActiveMode != SyncModeStandby || st[7].ActiveMode != SyncModeWebSocket {
		t.Fatalf("standby: f-rest=%s e=%s", st[8].ActiveMode, st[7].ActiveMode)
	}

	st[7].IsConnected = false
	st[7].ActiveMode = SyncModeFallback
	if got := sorted(restPollKeyIDs(st)); !equalIDs(got, []uint{7, 12}) {
		t.Fatalf("E down: got %v", got)
	}
}
