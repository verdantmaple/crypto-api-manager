package models

import (
	"time"

	"gorm.io/gorm"
)

type FuturesTrade struct {
	ID              uint           `gorm:"primarykey" json:"id"`
	UserID          uint           `gorm:"index;not null" json:"user_id"`
	APIKeyID        uint           `gorm:"uniqueIndex:idx_futures_trade_key_sym_tid;not null" json:"api_key_id"`
	Exchange        Exchange       `gorm:"size:30;not null" json:"exchange"`
	Symbol          string         `gorm:"size:30;uniqueIndex:idx_futures_trade_key_sym_tid;not null" json:"symbol"`
	TradeID         int64          `gorm:"uniqueIndex:idx_futures_trade_key_sym_tid;not null" json:"trade_id"`
	OrderID         string         `gorm:"size:64;index" json:"order_id"`
	Side            string         `gorm:"size:10" json:"side"`
	PositionSide    string         `gorm:"size:10" json:"position_side"`
	Price           string         `gorm:"size:40" json:"price"`
	Qty             string         `gorm:"size:40" json:"qty"`
	QuoteQty        string         `gorm:"size:40" json:"quote_qty"`
	RealizedPnl     string         `gorm:"size:40" json:"realized_pnl"`
	Commission      string         `gorm:"size:40" json:"commission"`
	CommissionAsset string         `gorm:"size:20" json:"commission_asset"`
	Maker           bool           `json:"maker"`
	TradeTime       int64          `gorm:"index" json:"trade_time"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

type FuturesIncome struct {
	ID         uint           `gorm:"primarykey" json:"id"`
	UserID     uint           `gorm:"index;not null" json:"user_id"`
	APIKeyID   uint           `gorm:"uniqueIndex:idx_futures_income_key_type_tran;not null" json:"api_key_id"`
	Exchange   Exchange       `gorm:"size:30;not null" json:"exchange"`
	Symbol     string         `gorm:"size:30;index" json:"symbol"`
	IncomeType string         `gorm:"size:40;uniqueIndex:idx_futures_income_key_type_tran;not null" json:"income_type"`
	TranID     string         `gorm:"size:64;uniqueIndex:idx_futures_income_key_type_tran;not null" json:"tran_id"`
	Income     string         `gorm:"size:40" json:"income"`
	Asset      string         `gorm:"size:20" json:"asset"`
	Info       string         `gorm:"size:100" json:"info"`
	TradeID    string         `gorm:"size:64" json:"trade_id"`
	IncomeTime int64          `gorm:"index" json:"income_time"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

type FuturesHistorySyncState struct {
	ID       uint `gorm:"primarykey" json:"id"`
	UserID   uint `gorm:"index;not null" json:"user_id"`
	APIKeyID uint `gorm:"uniqueIndex;not null" json:"api_key_id"`

	SyncedFrom  int64 `json:"synced_from"`
	SyncedUntil int64 `json:"synced_until"`

	PositionsJSON string `gorm:"type:text" json:"-"`

	SyncVersion int `json:"sync_version"`

	PositionModeHint string `gorm:"size:10" json:"position_mode_hint"`

	LastSyncAt int64 `json:"last_sync_at"`

	LastSyncError string         `gorm:"size:500" json:"last_sync_error"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"-"`
}

type HistoryPositionSnapshot struct {
	Symbol string `json:"symbol"`

	PositionSide string `json:"position_side"`

	PositionAmt string `json:"position_amt"`
}

type FuturesUserTradeData struct {
	Symbol          string
	TradeID         int64
	OrderID         string
	Side            string
	PositionSide    string
	Price           string
	Qty             string
	QuoteQty        string
	RealizedPnl     string
	Commission      string
	CommissionAsset string
	Maker           bool
	Time            int64
}

type FuturesIncomeData struct {
	Symbol     string
	IncomeType string
	Income     string
	Asset      string
	Info       string
	TranID     string
	TradeID    string
	Time       int64
}

type FuturesOrderDetail struct {
	Symbol                  string `json:"symbol"`
	OrderID                 string `json:"order_id"`
	ClientOrderID           string `json:"client_order_id"`
	Side                    string `json:"side"`
	PositionSide            string `json:"position_side"`
	Type                    string `json:"type"`
	OrigType                string `json:"orig_type"`
	Status                  string `json:"status"`
	TimeInForce             string `json:"time_in_force"`
	Price                   string `json:"price"`
	AvgPrice                string `json:"avg_price"`
	OrigQty                 string `json:"orig_qty"`
	ExecutedQty             string `json:"executed_qty"`
	CumQuote                string `json:"cum_quote"`
	StopPrice               string `json:"stop_price"`
	ReduceOnly              bool   `json:"reduce_only"`
	ClosePosition           bool   `json:"close_position"`
	WorkingType             string `json:"working_type"`
	PriceProtect            bool   `json:"price_protect"`
	ActivatePrice           string `json:"activate_price"`
	PriceRate               string `json:"price_rate"`
	PriceMatch              string `json:"price_match"`
	SelfTradePreventionMode string `json:"self_trade_prevention_mode"`
	GoodTillDate            int64  `json:"good_till_date"`
	Time                    int64  `json:"time"`
	UpdateTime              int64  `json:"update_time"`
}
