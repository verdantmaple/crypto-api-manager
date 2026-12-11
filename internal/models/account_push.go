package models

type AccountPush struct {
	EventTime int64
	Reason    string
	Balances  []AccountPushBalance
	Positions []AccountPushPosition
}

type AccountPushBalance struct {
	Asset         string
	WalletBalance string
}

type AccountPushPosition struct {
	Symbol        string
	PositionSide  string
	Amount        string
	EntryPrice    string
	UnrealizedPnL string
	MarginType    string
}

type OrderPush struct {
	Order OrderInfoData

	Open bool

	Complete bool
}
