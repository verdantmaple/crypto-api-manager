package exchanges

import (
	"fmt"

	"github.com/crypto-manager/internal/models"

	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/exchanges/hyperliquid"
	"github.com/crypto-manager/internal/exchanges/okx"
)

func NewClient(cfg models.ExchangeConfig) (ExchangeClient, error) {
	if cfg.APIMode == models.APIModeWebSocket {
		return NewWSClient(cfg)
	}

	switch cfg.Exchange {
	case models.ExchangeBinance:
		return binance.NewClient(cfg)
	case models.ExchangeOKX:
		return okx.NewClient(cfg)
	case models.ExchangeHyperliquid:
		return hyperliquid.NewClient(cfg)
	default:
		return nil, fmt.Errorf("不支持的交易所: %s", cfg.Exchange)
	}
}

func NewWSClient(cfg models.ExchangeConfig) (WSExchangeClient, error) {
	switch cfg.Exchange {
	case models.ExchangeBinance:
		return binance.NewWSClient(cfg)
	case models.ExchangeOKX:
		return okx.NewWSClient(cfg)
	case models.ExchangeHyperliquid:
		return hyperliquid.NewWSClient(cfg)
	default:
		return nil, fmt.Errorf("不支持的交易所 WebSocket: %s", cfg.Exchange)
	}
}

func SupportedExchanges() []ExchangeInfo {
	return []ExchangeInfo{
		{
			Name:           models.ExchangeBinance,
			DisplayName:    "Binance",
			Icon:           "binance",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: false,
			NeedWallet:     false,
			Description:    "全球最大的加密货币交易所",
		},
		{
			Name:           models.ExchangeOKX,
			DisplayName:    "OKX",
			Icon:           "okx",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: true,
			NeedWallet:     false,
			Description:    "全球领先的加密货币交易平台",
		},
		{
			Name:           models.ExchangeHyperliquid,
			DisplayName:    "Hyperliquid",
			Icon:           "hyperliquid",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: false,
			NeedWallet:     true,
			Description:    "去中心化永续合约交易所",
		},
		{
			Name:           models.ExchangeBybit,
			DisplayName:    "Bybit",
			Icon:           "bybit",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: false,
			NeedWallet:     false,
			Description:    "即将支持",
		},
		{
			Name:           models.ExchangeGate,
			DisplayName:    "Gate.io",
			Icon:           "gate",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: false,
			NeedWallet:     false,
			Description:    "即将支持",
		},
		{
			Name:           models.ExchangeBitget,
			DisplayName:    "Bitget",
			Icon:           "bitget",
			SupportREST:    true,
			SupportWS:      true,
			NeedPassphrase: true,
			NeedWallet:     false,
			Description:    "即将支持",
		},
	}
}

type ExchangeInfo struct {
	Name           models.Exchange `json:"name"`
	DisplayName    string          `json:"display_name"`
	Icon           string          `json:"icon"`
	SupportREST    bool            `json:"support_rest"`
	SupportWS      bool            `json:"support_ws"`
	NeedPassphrase bool            `json:"need_passphrase"`
	NeedWallet     bool            `json:"need_wallet"`
	Description    string          `json:"description"`
}
