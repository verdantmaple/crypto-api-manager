package models

type OrderRequest struct {
	Symbol       string       `json:"symbol"`
	Side         OrderSide    `json:"side"`
	Type         OrderType    `json:"type"`
	PositionSide PositionSide `json:"position_side"`
	Price        string       `json:"price"`
	Quantity     string       `json:"quantity"`
	StopPrice    string       `json:"stop_price"`
	Leverage     int          `json:"leverage"`
	ReduceOnly   bool         `json:"reduce_only"`
	TimeInForce  string       `json:"time_in_force"`
}

type OrderResponse struct {
	OrderID     string      `json:"order_id"`
	Symbol      string      `json:"symbol"`
	Side        OrderSide   `json:"side"`
	Type        OrderType   `json:"type"`
	Price       string      `json:"price"`
	Quantity    string      `json:"quantity"`
	Status      OrderStatus `json:"status"`
	FilledQty   string      `json:"filled_qty"`
	AvgPrice    string      `json:"avg_price"`
	CreatedTime int64       `json:"created_time"`
}

type OrderInfoData struct {
	Exchange     Exchange     `json:"exchange"`
	APIKeyID     uint         `json:"api_key_id"`
	APIKeyLabel  string       `json:"api_key_label"`
	OrderID      string       `json:"order_id"`
	Symbol       string       `json:"symbol"`
	Side         OrderSide    `json:"side"`
	Type         OrderType    `json:"type"`
	PositionSide PositionSide `json:"position_side"`
	Price        string       `json:"price"`
	Quantity     string       `json:"quantity"`
	FilledQty    string       `json:"filled_qty"`
	AvgPrice     string       `json:"avg_price"`
	Status       OrderStatus  `json:"status"`
	StopPrice    string       `json:"stop_price"`
	PnL          string       `json:"pnl"`
	Fee          string       `json:"fee"`
	FeeAsset     string       `json:"fee_asset"`
	Leverage     int          `json:"leverage"`
	ReduceOnly   bool         `json:"reduce_only"`
	CreatedTime  int64        `json:"created_time"`
	UpdatedTime  int64        `json:"updated_time"`

	Market string `json:"market"`

	Category OrderCategory `json:"category"`

	IsAlgo bool `json:"is_algo"`

	TriggerPrice string `json:"trigger_price"`

	TpTriggerPrice string `json:"tp_trigger_price"`
	SlTriggerPrice string `json:"sl_trigger_price"`

	TriggerBy string `json:"trigger_by"`

	ClosePosition bool `json:"close_position"`

	CallbackRate   string `json:"callback_rate"`
	CallbackSpread string `json:"callback_spread"`
	ActivatePrice  string `json:"activate_price"`
}

type OrderCategory string

const (
	OrderCategoryNormal       OrderCategory = "normal"
	OrderCategoryTakeProfit   OrderCategory = "take_profit"
	OrderCategoryStopLoss     OrderCategory = "stop_loss"
	OrderCategoryTpSl         OrderCategory = "tp_sl"
	OrderCategoryTrailingStop OrderCategory = "trailing_stop"
	OrderCategoryTrigger      OrderCategory = "trigger"
)

type PlaceOrderRequest struct {
	APIKeyID     uint         `json:"api_key_id"`
	Market       string       `json:"market"`
	Symbol       string       `json:"symbol"`
	Side         OrderSide    `json:"side"`
	Type         OrderType    `json:"type"`
	PositionSide PositionSide `json:"position_side"`
	Price        string       `json:"price"`
	Quantity     string       `json:"quantity"`
	StopPrice    string       `json:"stop_price"`
	Leverage     int          `json:"leverage"`
	ReduceOnly   bool         `json:"reduce_only"`
	TimeInForce  string       `json:"time_in_force"`
}

type ConditionalOrderKind string

const (
	ConditionalKindPositionTP ConditionalOrderKind = "position_tp"
	ConditionalKindPositionSL ConditionalOrderKind = "position_sl"
	ConditionalKindTPMarket   ConditionalOrderKind = "tp_market"
	ConditionalKindTPLimit    ConditionalOrderKind = "tp_limit"
	ConditionalKindSLMarket   ConditionalOrderKind = "sl_market"
	ConditionalKindSLLimit    ConditionalOrderKind = "sl_limit"
	ConditionalKindTrailing   ConditionalOrderKind = "trailing"
)

type ConditionalOrderRequest struct {
	APIKeyID     uint                 `json:"api_key_id"`
	Symbol       string               `json:"symbol"`
	PositionSide PositionSide         `json:"position_side"`
	Kind         ConditionalOrderKind `json:"kind"`
	Quantity     string               `json:"quantity"`
	TriggerPrice string               `json:"trigger_price"`
	OrderPrice   string               `json:"order_price"`
	TriggerBy    string               `json:"trigger_by"`
	PriceProtect bool                 `json:"price_protect"`
	CallbackRate string               `json:"callback_rate"`

	ActivatePrice string `json:"activate_price"`

	ReplaceOrderID string `json:"replace_order_id"`

	ReplaceTriggerPrice string `json:"replace_trigger_price"`
	ReplaceTriggerBy    string `json:"replace_trigger_by"`
}

type ConditionalOrderResult struct {
	Kind         ConditionalOrderKind `json:"kind"`
	Status       string               `json:"status"`
	OrderID      string               `json:"order_id"`
	TriggerPrice string               `json:"trigger_price"`
	Quantity     string               `json:"quantity"`
	Message      string               `json:"message"`
}

type ExchangeConfig struct {
	Exchange      Exchange `json:"exchange"`
	APIKey        string   `json:"api_key"`
	SecretKey     string   `json:"secret_key"`
	Passphrase    string   `json:"passphrase"`
	WalletAddress string   `json:"wallet_address"`
	APIMode       APIMode  `json:"api_mode"`
	ProxyURL      string   `json:"proxy_url"`
	Testnet       bool     `json:"testnet"`

	AccountLabel string `json:"account_label"`
}
