package services

import (
	"testing"

	"github.com/crypto-manager/internal/models"
)

func newMergeTestManager() *DataSyncManager {
	mk := func(id uint, label, account string) *KeySyncState {
		return &KeySyncState{
			APIKeyID: id,
			Label:    label,
			Exchange: models.ExchangeBinance,
			GroupKey: accountGroupKey(models.ExchangeBinance, account, label, id),
		}
	}
	return &DataSyncManager{
		keyStates: map[uint]*KeySyncState{
			1:  mk(1, "main", "主账户"),
			2:  mk(2, "main", "主账户"),
			11: mk(11, "Bin子账户", "子账户e4eotm"),
			12: mk(12, "Bin子账户", "子账户e4eotm"),
			21: mk(21, "Bin子账户", "子账户e3eotm"),
			22: mk(22, "Bin子账户", "子账户e3eotm"),
		},
	}
}

func spot(keyID uint, asset, free string) models.SpotAsset {
	return models.SpotAsset{Exchange: models.ExchangeBinance, APIKeyID: keyID, APIKeyLabel: "Bin子账户", Asset: asset, Free: free, Total: free}
}

func TestAccountKeyIDSet(t *testing.T) {
	dm := newMergeTestManager()
	got := dm.accountKeyIDSet(12)
	if len(got) != 2 || !got[11] || !got[12] {
		t.Fatalf("set for key 12 = %v, want {11,12}", got)
	}
	if got[21] || got[22] {
		t.Fatalf("other sub-account with same label must not be in the set: %v", got)
	}

	if s := dm.accountKeyIDSet(999); len(s) != 1 || !s[999] {
		t.Fatalf("unknown key set = %v", s)
	}
}

func TestMergeSameLabelSubAccounts(t *testing.T) {
	dm := newMergeTestManager()
	var cache []models.SpotAsset

	cache = mergeSpotsByKey(cache, []models.SpotAsset{spot(12, "USDT", "10")}, dm.accountKeyIDSet(12))
	cache = mergeSpotsByKey(cache, []models.SpotAsset{spot(22, "USDT", "28")}, dm.accountKeyIDSet(22))

	if len(cache) != 2 {
		t.Fatalf("both sub-accounts should keep data, got %+v", cache)
	}
	seen := map[uint]string{}
	for _, a := range cache {
		seen[a.APIKeyID] = a.Free
	}
	if seen[12] != "10" || seen[22] != "28" {
		t.Fatalf("unexpected cache %+v", cache)
	}
}

func TestMergeSameAccountRESTAndWS(t *testing.T) {
	dm := newMergeTestManager()
	var cache []models.SpotAsset

	cache = mergeSpotsByKey(cache, []models.SpotAsset{spot(12, "USDT", "10")}, dm.accountKeyIDSet(12))
	cache = mergeSpotsByKey(cache, []models.SpotAsset{spot(11, "USDT", "15")}, dm.accountKeyIDSet(11))

	if len(cache) != 1 || cache[0].APIKeyID != 11 || cache[0].Free != "15" {
		t.Fatalf("REST data should replace WS data of the same account, got %+v", cache)
	}
}

func TestMergeRemoveAccount(t *testing.T) {
	dm := newMergeTestManager()
	cache := []models.SpotAsset{spot(11, "USDT", "1"), spot(22, "USDT", "2"), spot(1, "USDT", "3")}

	cache = mergeSpotsByKey(cache, nil, dm.accountKeyIDSet(12))

	if len(cache) != 2 {
		t.Fatalf("only account e4 should be removed, got %+v", cache)
	}
	for _, a := range cache {
		if a.APIKeyID == 11 || a.APIKeyID == 12 {
			t.Fatalf("account e4 data should be removed, got %+v", cache)
		}
	}
}

func TestMergeOtherDataTypes(t *testing.T) {
	dm := newMergeTestManager()
	ids12 := dm.accountKeyIDSet(12)
	ids22 := dm.accountKeyIDSet(22)

	pos := mergePositionsByKey(nil, []models.Position{{APIKeyID: 12, APIKeyLabel: "Bin子账户"}}, ids12)
	pos = mergePositionsByKey(pos, []models.Position{{APIKeyID: 22, APIKeyLabel: "Bin子账户"}}, ids22)
	fut := mergeFuturesByKey(nil, []models.FuturesAsset{{APIKeyID: 12, APIKeyLabel: "Bin子账户"}}, ids12)
	fut = mergeFuturesByKey(fut, []models.FuturesAsset{{APIKeyID: 22, APIKeyLabel: "Bin子账户"}}, ids22)
	fund := mergeFundingByKey(nil, []models.FundingAsset{{APIKeyID: 12, APIKeyLabel: "Bin子账户"}}, ids12)
	fund = mergeFundingByKey(fund, []models.FundingAsset{{APIKeyID: 22, APIKeyLabel: "Bin子账户"}}, ids22)
	ord := mergeOrdersByKey(nil, []models.OrderInfoData{{APIKeyID: 12, APIKeyLabel: "Bin子账户"}}, ids12)
	ord = mergeOrdersByKey(ord, []models.OrderInfoData{{APIKeyID: 22, APIKeyLabel: "Bin子账户"}}, ids22)

	if len(pos) != 2 || len(fut) != 2 || len(fund) != 2 || len(ord) != 2 {
		t.Fatalf("each type should keep both accounts: pos=%d fut=%d fund=%d ord=%d", len(pos), len(fut), len(fund), len(ord))
	}
}

func TestComputeAssetSummariesFuturesNotional(t *testing.T) {
	dm := newMergeTestManager()
	cache := &CachedAccountData{
		Positions: []models.Position{
			{Exchange: models.ExchangeBinance, APIKeyID: 12, Symbol: "BTCUSDT", Size: "0.01", Notional: "650.5", MarkPrice: "65050"},
			{Exchange: models.ExchangeBinance, APIKeyID: 12, Symbol: "ETHUSDT", Size: "-0.5", Notional: "-1500", MarkPrice: "3000"},
			{Exchange: models.ExchangeBinance, APIKeyID: 22, Symbol: "SOLUSDT", Size: "2", Notional: "", MarkPrice: "150"},
			{Exchange: models.ExchangeBinance, APIKeyID: 22, Symbol: "XRPUSDT", Size: "0", Notional: "0", MarkPrice: "0.5"},
		},
		FuturesAssets: []models.FuturesAsset{
			{Exchange: models.ExchangeBinance, APIKeyID: 12, Asset: "USDT", WalletBalance: "6", AvailableBalance: "2.30",
				UsedMargin: "3.70", UnrealizedProfit: "0", TotalEquity: "6"},
		},
	}
	byKey := map[uint]models.AccountAssetSummary{}
	for _, s := range dm.computeAssetSummaries(cache) {
		byKey[s.APIKeyID] = s
	}

	if s := byKey[12]; s.FuturesNotionalUSD != 2150.5 || s.FuturesPositionCount != 2 {
		t.Fatalf("key 12 notional = %v count = %d, want 2150.5 / 2", s.FuturesNotionalUSD, s.FuturesPositionCount)
	}
	if s := byKey[22]; s.FuturesNotionalUSD != 300 || s.FuturesPositionCount != 1 {
		t.Fatalf("key 22 notional = %v count = %d, want 300 / 1 (size×mark fallback, closed skipped)", s.FuturesNotionalUSD, s.FuturesPositionCount)
	}

	if s := byKey[12]; s.TotalUSD != 6 {
		t.Fatalf("notional must not be added to TotalUSD, got %v", s.TotalUSD)
	}
}
