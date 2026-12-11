package services

import (
	"fmt"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

const SyncModeStandby SyncMode = "standby"

func accountGroupKey(exchange models.Exchange, accountName, label string, id uint) string {
	name := strings.TrimSpace(accountName)
	if name == "" {
		name = strings.TrimSpace(label)
	}
	if name == "" {
		name = fmt.Sprintf("%d", id)
	}
	return fmt.Sprintf("%s::%s", exchange, strings.ToLower(name))
}

func canPush(s *KeySyncState) bool {
	return s.ConfiguredMode == models.APIModeWebSocket || s.PushCapable
}

func groupWSPrimary(states map[uint]*KeySyncState, group string) (id uint, ok bool) {
	bestIsWSMode := false
	for sid, s := range states {
		if s.GroupKey != group || !s.SyncEnabled || !canPush(s) {
			continue
		}
		isWSMode := s.ConfiguredMode == models.APIModeWebSocket
		if !ok {
			id, ok, bestIsWSMode = sid, true, isWSMode
			continue
		}

		if isWSMode != bestIsWSMode {
			if isWSMode {
				id, bestIsWSMode = sid, true
			}
			continue
		}
		if sid < id {
			id = sid
		}
	}
	return id, ok
}

func groupFallbackKey(states map[uint]*KeySyncState, group string, wsPrimary uint) uint {
	var best uint
	found := false
	for sid, s := range states {
		if s.GroupKey != group || !s.SyncEnabled || s.ConfiguredMode != models.APIModeREST {
			continue
		}
		if !found || sid < best {
			best, found = sid, true
		}
	}
	if found {
		return best
	}
	return wsPrimary
}

func isWSLive(s *KeySyncState) bool {
	return s != nil && s.ActiveMode == SyncModeWebSocket && s.IsConnected
}

func restPollKeyIDs(states map[uint]*KeySyncState) []uint {
	var ids []uint
	for id, s := range states {
		if !s.SyncEnabled {
			continue
		}
		wsPrimary, hasWS := groupWSPrimary(states, s.GroupKey)
		if !hasWS {

			ids = append(ids, id)
			continue
		}
		if isWSLive(states[wsPrimary]) {

			continue
		}

		if id == groupFallbackKey(states, s.GroupKey, wsPrimary) {
			ids = append(ids, id)
		}
	}
	return ids
}

func wsPrimaryKeyIDs(states map[uint]*KeySyncState) []uint {
	var ids []uint
	for id, s := range states {

		if !s.SyncEnabled || !canPush(s) {
			continue
		}
		if primary, ok := groupWSPrimary(states, s.GroupKey); ok && primary == id {
			ids = append(ids, id)
		}
	}
	return ids
}

func applyStandbyModes(states map[uint]*KeySyncState) {
	for id, s := range states {
		wsPrimary, hasWS := groupWSPrimary(states, s.GroupKey)
		if !hasWS || id == wsPrimary {
			continue
		}
		if !s.SyncEnabled {
			continue
		}
		if isWSLive(states[wsPrimary]) {
			s.ActiveMode = SyncModeStandby
			continue
		}
		if id == groupFallbackKey(states, s.GroupKey, wsPrimary) {
			s.ActiveMode = SyncModeREST
		} else {
			s.ActiveMode = SyncModeStandby
		}
	}
}

func wsRetryDelay(failCount int) time.Duration {
	if failCount < 1 {
		failCount = 1
	}
	delay := time.Minute
	for i := 1; i < failCount; i++ {
		delay *= 2
		if delay >= 10*time.Minute {
			return 10 * time.Minute
		}
	}
	return delay
}

const wsGiveUpAfter = 10 * time.Minute

const wsConnectTimeout = 15 * time.Second

const wsRefreshDebounce = time.Second

const wsSuperviseInterval = 10 * time.Second
