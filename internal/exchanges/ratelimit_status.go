package exchanges

import (
	"context"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

type RateLimitStatusClient interface {
	QueryRateLimitStatus(ctx context.Context, includeSpotOrders bool) (*models.BinanceRateLimitStatus, error)
}

var (
	_ RateLimitStatusClient = (*binance.Client)(nil)
	_ RateLimitStatusClient = (*binance.WSClient)(nil)
)
