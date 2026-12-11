package exchanges

import (
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/exchanges/hyperliquid"
	"github.com/crypto-manager/internal/exchanges/okx"
)

var (
	_ ConditionalOrderClient = (*binance.Client)(nil)
	_ ConditionalOrderClient = (*binance.WSClient)(nil)
	_ ConditionalOrderClient = (*okx.Client)(nil)
	_ ConditionalOrderClient = (*okx.WSClient)(nil)
	_ ConditionalOrderClient = (*hyperliquid.Client)(nil)
	_ ConditionalOrderClient = (*hyperliquid.WSClient)(nil)
)

var (
	_ SubAccountAPIClient = (*binance.Client)(nil)
	_ SubAccountAPIClient = (*binance.WSClient)(nil)
)

var (
	_ AccountUIDClient = (*binance.Client)(nil)
	_ AccountUIDClient = (*binance.WSClient)(nil)
)
