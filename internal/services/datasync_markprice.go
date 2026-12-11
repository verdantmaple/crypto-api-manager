package services

import (
	"time"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

const (
	markPriceFreshAge = 15 * time.Second

	markPriceEmitDelay = 500 * time.Millisecond
)

type markPriceStreamFactory interface {
	NewMarkPriceStream(onPrice func(symbol string, markPrice string)) *binance.MarkPriceStream
}

var (
	_ markPriceStreamFactory = (*binance.Client)(nil)
	_ markPriceStreamFactory = (*binance.WSClient)(nil)
)

func (dm *DataSyncManager) syncMarkPriceStream(userID uint, symbols []string, keyID uint) map[string]bool {
	dm.markStreamMu.Lock()
	stream := dm.markStream
	dm.markStreamMu.Unlock()

	if stream == nil && len(symbols) > 0 && keyID != 0 && dm.exchangeService != nil {
		client, err := dm.exchangeService.GetClient(keyID)
		if err == nil {
			if factory, ok := client.(markPriceStreamFactory); ok {
				stream = factory.NewMarkPriceStream(func(symbol, markPrice string) {
					dm.handleMarkPrice(userID, symbol, markPrice)
				})
				dm.markStreamMu.Lock()
				dm.markStream = stream
				dm.markStreamMu.Unlock()
			}
		}
	}

	if stream != nil {
		stream.SetSymbols(symbols)
	}

	stale := make(map[string]bool)
	for _, symbol := range symbols {
		if stream == nil || !stream.Fresh(symbol, markPriceFreshAge) {
			stale[symbol] = true
		}
	}
	return stale
}

func (dm *DataSyncManager) closeMarkPriceStream() {
	dm.markStreamMu.Lock()
	stream := dm.markStream
	dm.markStream = nil
	dm.markEmitPending = false
	dm.markStreamMu.Unlock()
	if stream != nil {
		stream.Close()
	}
}

func (dm *DataSyncManager) handleMarkPrice(userID uint, symbol string, markPrice string) {
	dm.cacheMu.Lock()
	changed := applyMarkPrice(dm.userDataCache[userID], symbol, markPrice)
	dm.cacheMu.Unlock()
	if changed {
		dm.scheduleMarkPriceEmit(userID)
	}
}

func applyMarkPrice(cache *CachedAccountData, symbol string, markPrice string) bool {
	if cache == nil || markPrice == "" {
		return false
	}
	changed := false
	for i := range cache.Positions {
		p := &cache.Positions[i]
		if p.Exchange != models.ExchangeBinance || p.Symbol != symbol || p.MarkPrice == markPrice {
			continue
		}
		p.MarkPrice = markPrice
		recalculatePositionPnl(p)
		changed = true
	}
	return changed
}

func (dm *DataSyncManager) scheduleMarkPriceEmit(userID uint) {
	dm.markStreamMu.Lock()
	if dm.markEmitPending {
		dm.markStreamMu.Unlock()
		return
	}
	dm.markEmitPending = true
	dm.markStreamMu.Unlock()

	time.AfterFunc(markPriceEmitDelay, func() {
		dm.markStreamMu.Lock()
		dm.markEmitPending = false
		dm.markStreamMu.Unlock()

		dm.cacheMu.RLock()
		cache, ok := dm.userDataCache[userID]
		var snapshot []models.Position
		if ok {
			snapshot = make([]models.Position, len(cache.Positions))
			copy(snapshot, cache.Positions)
		}
		dm.cacheMu.RUnlock()
		if ok {
			dm.safeEmit(EventPositionsUpdated, snapshot)
		}
	})
}
