package models

import (
	"time"

	"gorm.io/gorm"
)

type OrderSide string

const (
	OrderSideBuy  OrderSide = "buy"
	OrderSideSell OrderSide = "sell"
)

type OrderType string

const (
	OrderTypeMarket     OrderType = "market"
	OrderTypeLimit      OrderType = "limit"
	OrderTypeStopLimit  OrderType = "stop_limit"
	OrderTypeStopMarket OrderType = "stop_market"
)

type OrderStatus string

const (
	OrderStatusNew             OrderStatus = "new"
	OrderStatusPartiallyFilled OrderStatus = "partially_filled"
	OrderStatusFilled          OrderStatus = "filled"
	OrderStatusCanceled        OrderStatus = "canceled"
	OrderStatusRejected        OrderStatus = "rejected"
	OrderStatusExpired         OrderStatus = "expired"
)

type PositionSide string

const (
	PositionSideLong  PositionSide = "long"
	PositionSideShort PositionSide = "short"
	PositionSideBoth  PositionSide = "both"
)

type Order struct {
	ID              uint           `gorm:"primarykey" json:"id"`
	UserID          uint           `gorm:"index;not null" json:"user_id"`
	APIKeyID        uint           `gorm:"index;not null" json:"api_key_id"`
	Exchange        Exchange       `gorm:"size:30;not null;index" json:"exchange"`
	Market          string         `gorm:"size:20;index" json:"market"`
	ExchangeOrderID string         `gorm:"size:100;index" json:"exchange_order_id"`
	Symbol          string         `gorm:"size:30;not null;index" json:"symbol"`
	Side            OrderSide      `gorm:"size:10;not null" json:"side"`
	Type            OrderType      `gorm:"size:20;not null" json:"type"`
	PositionSide    PositionSide   `gorm:"size:10" json:"position_side"`
	Price           string         `gorm:"size:30" json:"price"`
	Quantity        string         `gorm:"size:30;not null" json:"quantity"`
	FilledQty       string         `gorm:"size:30" json:"filled_qty"`
	AvgPrice        string         `gorm:"size:30" json:"avg_price"`
	Status          OrderStatus    `gorm:"size:20;not null;index" json:"status"`
	StopPrice       string         `gorm:"size:30" json:"stop_price"`
	PnL             string         `gorm:"size:30" json:"pnl"`
	Fee             string         `gorm:"size:30" json:"fee"`
	FeeAsset        string         `gorm:"size:20" json:"fee_asset"`
	Leverage        int            `json:"leverage"`
	IsIsolated      bool           `json:"is_isolated"`
	ReduceOnly      bool           `json:"reduce_only"`
	RawData         string         `gorm:"type:text" json:"raw_data"`
	OrderTime       time.Time      `gorm:"index" json:"order_time"`
	UpdateTime      time.Time      `json:"update_time"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

type Position struct {
	Exchange      Exchange     `json:"exchange"`
	APIKeyID      uint         `json:"api_key_id"`
	APIKeyLabel   string       `json:"api_key_label"`
	Symbol        string       `json:"symbol"`
	Side          PositionSide `json:"side"`
	Size          string       `json:"size"`
	EntryPrice    string       `json:"entry_price"`
	MarkPrice     string       `json:"mark_price"`
	LiqPrice      string       `json:"liq_price"`
	UnrealizedPnL string       `json:"unrealized_pnl"`
	RealizedPnL   string       `json:"realized_pnl"`
	Leverage      int          `json:"leverage"`
	MarginType    string       `json:"margin_type"`
	Notional      string       `json:"notional"`
	ROE           string       `json:"roe"`
}

type SpotAsset struct {
	Exchange    Exchange `json:"exchange"`
	APIKeyID    uint     `json:"api_key_id"`
	APIKeyLabel string   `json:"api_key_label"`
	Asset       string   `json:"asset"`
	Free        string   `json:"free"`
	Locked      string   `json:"locked"`
	Total       string   `json:"total"`
	USDValue    string   `json:"usd_value"`
}

type FuturesAsset struct {
	Exchange         Exchange `json:"exchange"`
	APIKeyID         uint     `json:"api_key_id"`
	APIKeyLabel      string   `json:"api_key_label"`
	Asset            string   `json:"asset"`
	WalletBalance    string   `json:"wallet_balance"`
	UnrealizedProfit string   `json:"unrealized_profit"`
	MarginBalance    string   `json:"margin_balance"`
	AvailableBalance string   `json:"available_balance"`
	UsedMargin       string   `json:"used_margin"`
	TotalEquity      string   `json:"total_equity"`
}

type FundingAsset struct {
	Exchange    Exchange `json:"exchange"`
	APIKeyID    uint     `json:"api_key_id"`
	APIKeyLabel string   `json:"api_key_label"`
	Asset       string   `json:"asset"`
	Balance     string   `json:"balance"`
	Frozen      string   `json:"frozen"`
	Total       string   `json:"total"`
	USDValue    string   `json:"usd_value"`
}

type AccountAssetSummary struct {
	APIKeyID    uint     `json:"api_key_id"`
	APIKeyLabel string   `json:"api_key_label"`
	AccountName string   `json:"account_name"`
	Exchange    Exchange `json:"exchange"`
	SpotUSD     float64  `json:"spot_usd"`
	FuturesUSD  float64  `json:"futures_usd"`
	FundingUSD  float64  `json:"funding_usd"`

	TradingUSD          float64 `json:"trading_usd"`
	TradingAvailableUSD float64 `json:"trading_available_usd"`
	TradingLockedUSD    float64 `json:"trading_locked_usd"`
	TradingHoldingUSD   float64 `json:"trading_holding_usd"`

	FuturesAvailableUSD float64 `json:"futures_available_usd"`
	FuturesLockedUSD    float64 `json:"futures_locked_usd"`
	FuturesPositionUSD  float64 `json:"futures_position_usd"`
	SpotAvailableUSD    float64 `json:"spot_available_usd"`
	SpotLockedUSD       float64 `json:"spot_locked_usd"`
	SpotHoldingUSD      float64 `json:"spot_holding_usd"`

	FuturesNotionalUSD float64 `json:"futures_notional_usd"`

	FuturesPositionCount int `json:"futures_position_count"`

	UnrealizedPnL float64 `json:"unrealized_pnl"`
	TotalUSD      float64 `json:"total_usd"`
}
