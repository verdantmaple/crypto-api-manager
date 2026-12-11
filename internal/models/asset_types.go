package models

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

type WithdrawType string

const (
	WithdrawTypeOnChain  WithdrawType = "onchain"
	WithdrawTypeInternal WithdrawType = "internal"
)

func NormalizeWithdrawType(raw string) WithdrawType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(WithdrawTypeInternal):
		return WithdrawTypeInternal
	default:
		return WithdrawTypeOnChain
	}
}

type WithdrawRequest struct {
	Coin         string       `json:"coin"`
	Address      string       `json:"address"`
	Amount       string       `json:"amount"`
	Network      string       `json:"network"`
	AddressTag   string       `json:"address_tag"`
	WalletType   int          `json:"wallet_type"`
	WithdrawType WithdrawType `json:"withdraw_type"`
}

type WithdrawResponse struct {
	WithdrawID string `json:"withdraw_id"`
	TxID       string `json:"tx_id"`
	Coin       string `json:"coin"`
	Amount     string `json:"amount"`
	Network    string `json:"network"`
	Address    string `json:"address"`
	Status     string `json:"status"`
}

type WithdrawRecord struct {
	WithdrawID   string `json:"withdraw_id"`
	TxID         string `json:"tx_id"`
	Coin         string `json:"coin"`
	Network      string `json:"network"`
	Address      string `json:"address"`
	AddressTag   string `json:"address_tag"`
	Amount       string `json:"amount"`
	Fee          string `json:"fee"`
	FeeCcy       string `json:"fee_ccy"`
	Status       string `json:"status"`
	StatusRaw    string `json:"status_raw"`
	Cancellable  bool   `json:"cancellable"`
	WithdrawType string `json:"withdraw_type"`
	CreatedAt    int64  `json:"created_at"`
}

type WithdrawFeeInfo struct {
	Coin            string `json:"coin"`
	Network         string `json:"network"`
	NetworkName     string `json:"network_name"`
	Fee             string `json:"fee"`
	MinAmount       string `json:"min_amount"`
	MaxAmount       string `json:"max_amount"`
	WithdrawAllow   bool   `json:"withdraw_allow"`
	DepositAllow    bool   `json:"deposit_allow"`
	InternalAllow   bool   `json:"internal_allow"`
	NeedTag         bool   `json:"need_tag"`
	WithdrawTickSz  string `json:"withdraw_tick_sz"`
	MinInternal     string `json:"min_internal"`
	ContractAddress string `json:"contract_address"`
}

type DepositRecord struct {
	DepositID  string `json:"deposit_id"`
	TxID       string `json:"tx_id"`
	Coin       string `json:"coin"`
	Chain      string `json:"chain"`
	Amount     string `json:"amount"`
	From       string `json:"from"`
	To         string `json:"to"`
	Status     string `json:"status"`
	StatusText string `json:"status_text"`
	DepType    string `json:"dep_type"`
	Confirm    string `json:"confirm"`
	CreatedAt  int64  `json:"created_at"`
}

type DepositAddress struct {
	Coin     string `json:"coin"`
	Chain    string `json:"chain"`
	Address  string `json:"address"`
	Tag      string `json:"tag"`
	Memo     string `json:"memo"`
	Selected bool   `json:"selected"`
}

type WithdrawDetailStatus struct {
	WdID            string `json:"wd_id"`
	TxID            string `json:"tx_id"`
	State           string `json:"state"`
	EstCompleteTime string `json:"est_complete_time"`
}

type CurrencyInfo struct {
	Coin              string `json:"coin"`
	Name              string `json:"name"`
	Chain             string `json:"chain"`
	CanDeposit        bool   `json:"can_deposit"`
	CanWithdraw       bool   `json:"can_withdraw"`
	CanInternal       bool   `json:"can_internal"`
	MinDeposit        string `json:"min_deposit"`
	MinWithdraw       string `json:"min_withdraw"`
	MaxWithdraw       string `json:"max_withdraw"`
	WithdrawFee       string `json:"withdraw_fee"`
	WithdrawTickSize  string `json:"withdraw_tick_size"`
	WithdrawQuota     string `json:"withdraw_quota"`
	UsedWithdrawQuota string `json:"used_withdraw_quota"`
	NeedTag           bool   `json:"need_tag"`
	MainNet           bool   `json:"main_net"`
}

type FundingBill struct {
	BillID   string `json:"bill_id"`
	Coin     string `json:"coin"`
	ClientID string `json:"client_id"`
	BalChg   string `json:"bal_chg"`
	Bal      string `json:"bal"`
	Type     string `json:"type"`
	TypeText string `json:"type_text"`
	Notes    string `json:"notes"`
	Ts       int64  `json:"ts"`
}

type AccountType string

const (
	AccountSpot    AccountType = "spot"
	AccountFutures AccountType = "futures"
	AccountFunding AccountType = "funding"
	AccountMargin  AccountType = "margin"
	AccountCoin    AccountType = "coin_futures"
)

type TransferRequest struct {
	Coin         string      `json:"coin"`
	Amount       string      `json:"amount"`
	From         AccountType `json:"from"`
	To           AccountType `json:"to"`
	TransferType string      `json:"transfer_type"`
	SubAccount   string      `json:"sub_account"`
}

type TransferResponse struct {
	TransferID string `json:"transfer_id"`
	Coin       string `json:"coin"`
	Amount     string `json:"amount"`
	From       string `json:"from"`
	To         string `json:"to"`
	Status     string `json:"status"`
}

type TransferRecord struct {
	TransferID   string `json:"transfer_id"`
	Coin         string `json:"coin"`
	Amount       string `json:"amount"`
	From         string `json:"from"`
	To           string `json:"to"`
	TransferType string `json:"transfer_type"`
	Status       string `json:"status"`
	CreatedAt    int64  `json:"created_at"`
}

type AddressBookEntry struct {
	Name        string `json:"name"`
	Coin        string `json:"coin"`
	Network     string `json:"network"`
	Address     string `json:"address"`
	AddressTag  string `json:"address_tag"`
	OriginType  string `json:"origin_type"`
	Whitelisted bool   `json:"whitelisted"`
}

type WithdrawOrderRequest struct {
	APIKeyID     uint   `json:"api_key_id"`
	Coin         string `json:"coin"`
	Address      string `json:"address"`
	Amount       string `json:"amount"`
	Network      string `json:"network"`
	AddressTag   string `json:"address_tag"`
	WalletType   int    `json:"wallet_type"`
	WithdrawType string `json:"withdraw_type"`
}

type TransferOrderRequest struct {
	APIKeyID     uint        `json:"api_key_id"`
	Coin         string      `json:"coin"`
	Amount       string      `json:"amount"`
	From         AccountType `json:"from"`
	To           AccountType `json:"to"`
	TransferType string      `json:"transfer_type"`
	SubAccount   string      `json:"sub_account"`
}

type SubAccountTransferDirection string

const (
	SubTransferSubToMaster SubAccountTransferDirection = "sub_to_master"

	SubTransferMasterToSub SubAccountTransferDirection = "master_to_sub"
)

type SubAccountTransferRequest struct {
	Coin      string      `json:"coin"`
	Amount    string      `json:"amount"`
	FromEmail string      `json:"from_email"`
	ToEmail   string      `json:"to_email"`
	From      AccountType `json:"from"`
	To        AccountType `json:"to"`
}

type SubAccountTransferOrderRequest struct {
	SubKeyID  uint                        `json:"sub_key_id"`
	Direction SubAccountTransferDirection `json:"direction"`
	Coin      string                      `json:"coin"`
	Amount    string                      `json:"amount"`
	From      AccountType                 `json:"from"`
	To        AccountType                 `json:"to"`
}

type BatchOperationResult struct {
	APIKeyID    uint   `json:"api_key_id"`
	APIKeyLabel string `json:"api_key_label"`
	Exchange    string `json:"exchange"`
	Success     bool   `json:"success"`
	Message     string `json:"message"`
}

type LocalWithdrawRecord struct {
	ID                 uint           `gorm:"primaryKey" json:"id"`
	LocalOrderID       string         `gorm:"size:64;uniqueIndex;not null" json:"local_order_id"`
	UserID             uint           `gorm:"index;not null" json:"user_id"`
	APIKeyID           uint           `gorm:"index;not null" json:"api_key_id"`
	Exchange           Exchange       `gorm:"size:30;index" json:"exchange"`
	APIKeyLabel        string         `gorm:"size:120" json:"api_key_label"`
	WithdrawType       string         `gorm:"size:16;default:onchain" json:"withdraw_type"`
	Coin               string         `gorm:"size:30;not null" json:"coin"`
	Network            string         `gorm:"size:80" json:"network"`
	Amount             string         `gorm:"size:60;not null" json:"amount"`
	Address            string         `gorm:"size:255;not null" json:"address"`
	AddressTag         string         `gorm:"size:120" json:"address_tag"`
	WalletType         int            `json:"wallet_type"`
	LocalStatus        string         `gorm:"size:32;index" json:"local_status"`
	ExchangeStatus     string         `gorm:"size:64;index" json:"exchange_status"`
	ExchangeWithdrawID string         `gorm:"size:128;index" json:"exchange_withdraw_id"`
	TxID               string         `gorm:"size:255" json:"tx_id"`
	ErrorMessage       string         `gorm:"size:500" json:"error_message"`
	SubmittedAt        time.Time      `gorm:"index" json:"submitted_at"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	DeletedAt          gorm.DeletedAt `gorm:"index" json:"-"`
}

type LocalTransferRecord struct {
	ID                 uint           `gorm:"primaryKey" json:"id"`
	LocalOrderID       string         `gorm:"size:64;uniqueIndex;not null" json:"local_order_id"`
	UserID             uint           `gorm:"index;not null" json:"user_id"`
	APIKeyID           uint           `gorm:"index;not null" json:"api_key_id"`
	Exchange           Exchange       `gorm:"size:30;index" json:"exchange"`
	APIKeyLabel        string         `gorm:"size:120" json:"api_key_label"`
	Coin               string         `gorm:"size:30;not null" json:"coin"`
	Amount             string         `gorm:"size:60;not null" json:"amount"`
	FromAccount        string         `gorm:"size:32;index" json:"from_account"`
	ToAccount          string         `gorm:"size:32;index" json:"to_account"`
	TransferType       string         `gorm:"size:16;index" json:"transfer_type"`
	SubAccount         string         `gorm:"size:120;index" json:"sub_account"`
	LocalStatus        string         `gorm:"size:32;index" json:"local_status"`
	ExchangeStatus     string         `gorm:"size:64;index" json:"exchange_status"`
	ExchangeTransferID string         `gorm:"size:128;index" json:"exchange_transfer_id"`
	ErrorMessage       string         `gorm:"size:500" json:"error_message"`
	SubmittedAt        time.Time      `gorm:"index" json:"submitted_at"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	DeletedAt          gorm.DeletedAt `gorm:"index" json:"-"`
}
