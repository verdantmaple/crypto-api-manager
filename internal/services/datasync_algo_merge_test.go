package services

import (
	"testing"

	"github.com/crypto-manager/internal/models"
)

func countOrders(list []models.OrderInfoData, keyID uint) (normal int, algo int) {
	for _, o := range list {
		if o.APIKeyID != keyID {
			continue
		}
		if o.IsAlgo {
			algo++
		} else {
			normal++
		}
	}
	return normal, algo
}

func TestMergeNormalAndAlgoOrdersSeparately(t *testing.T) {
	account1 := map[uint]bool{1: true}

	cache := []models.OrderInfoData{
		{APIKeyID: 1, OrderID: "n1"},
		{APIKeyID: 1, OrderID: "n2"},
		{APIKeyID: 1, OrderID: "a1", IsAlgo: true},
		{APIKeyID: 2, OrderID: "n9"},
		{APIKeyID: 2, OrderID: "a9", IsAlgo: true},
	}

	cache = mergeOrdersByKey(cache, []models.OrderInfoData{{APIKeyID: 1, OrderID: "n3"}}, account1)
	if n, a := countOrders(cache, 1); n != 1 || a != 1 {
		t.Fatalf("after normal refresh, account1 want 1 normal + 1 algo, got %d + %d", n, a)
	}

	cache = mergeAlgoOrdersByKey(cache, []models.OrderInfoData{
		{APIKeyID: 1, OrderID: "a2", IsAlgo: true},
		{APIKeyID: 1, OrderID: "a3", IsAlgo: true},
	}, account1)
	if n, a := countOrders(cache, 1); n != 1 || a != 2 {
		t.Fatalf("after algo refresh, account1 want 1 normal + 2 algo, got %d + %d", n, a)
	}

	cache = mergeAlgoOrdersByKey(cache, nil, account1)
	if n, a := countOrders(cache, 1); n != 1 || a != 0 {
		t.Fatalf("after algo cleared, account1 want 1 normal + 0 algo, got %d + %d", n, a)
	}

	if n, a := countOrders(cache, 2); n != 1 || a != 1 {
		t.Fatalf("account2 should be untouched, got %d + %d", n, a)
	}
}
