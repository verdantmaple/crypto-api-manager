package exchanges

import (
	"context"
	"time"

	"github.com/crypto-manager/internal/models"
)

type ExchangeClient interface {
	GetName() models.Exchange

	GetBalance(ctx context.Context) ([]models.SpotAsset, error)
	GetFuturesBalance(ctx context.Context) ([]models.FuturesAsset, error)
	GetFundingBalance(ctx context.Context) ([]models.FundingAsset, error)
	GetPositions(ctx context.Context) ([]models.Position, error)

	SpotOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error)
	CancelSpotOrder(ctx context.Context, symbol string, orderID string) error

	FuturesOrder(ctx context.Context, req models.OrderRequest) (*models.OrderResponse, error)
	CancelFuturesOrder(ctx context.Context, symbol string, orderID string) error

	GetOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error)
	GetOrderHistory(ctx context.Context, market string, symbol string, startTime int64, endTime int64, limit int) ([]models.OrderInfoData, error)
	GetOrderDetail(ctx context.Context, symbol string, orderID string) (*models.OrderInfoData, error)

	GetPrice(ctx context.Context, symbol string) (string, error)
	GetPrices(ctx context.Context) (map[string]string, error)

	Ping(ctx context.Context) error
	Close() error
}

type AssetClient interface {
	Withdraw(ctx context.Context, req models.WithdrawRequest) (*models.WithdrawResponse, error)

	CancelWithdraw(ctx context.Context, withdrawID string) error

	GetWithdrawHistory(ctx context.Context, coin string, limit int) ([]models.WithdrawRecord, error)

	GetWithdrawFees(ctx context.Context, coin string) ([]models.WithdrawFeeInfo, error)

	Transfer(ctx context.Context, req models.TransferRequest) (*models.TransferResponse, error)

	GetTransferHistory(ctx context.Context, coin string, limit int) ([]models.TransferRecord, error)

	GetAddressBook(ctx context.Context, coin string) ([]models.AddressBookEntry, error)

	GetDepositHistory(ctx context.Context, coin string, limit int) ([]models.DepositRecord, error)

	GetDepositAddress(ctx context.Context, coin string, network string) ([]models.DepositAddress, error)

	GetWithdrawDetailStatus(ctx context.Context, withdrawID string) (*models.WithdrawDetailStatus, error)

	GetCurrencies(ctx context.Context, coin string) ([]models.CurrencyInfo, error)
}

type SubAccountClient interface {
	SubAccountTransfer(ctx context.Context, req models.SubAccountTransferRequest) (*models.TransferResponse, error)

	GetTransferableAmount(ctx context.Context, account models.AccountType, coin string) (string, error)
}

type SubAccountAPIClient interface {
	GetAPIRestrictions(ctx context.Context) (*models.RemoteAPIRestrictions, error)

	ListSubAccounts(ctx context.Context) ([]models.RemoteSubAccount, error)

	ListSubAccountKeys(ctx context.Context, email string) ([]models.RemoteSubAccountKey, error)

	GetSubAccountKeyIP(ctx context.Context, email string, apiKey string) (*models.RemoteKeyIP, error)

	SetSubAccountKeyIP(ctx context.Context, email string, apiKey string, restrict bool, ips []string) error

	DeleteSubAccountKeyIPs(ctx context.Context, email string, apiKey string, ips []string) error

	SetSubAccountKeyPermissions(ctx context.Context, email string, apiKey string, permissions []string) error

	CreateSubAccountKey(ctx context.Context, req models.RemoteCreateKeyRequest) (*models.RemoteCreatedKey, error)

	DeleteSubAccountKey(ctx context.Context, email string, apiKey string) error
}

type ConditionalOrderClient interface {
	GetOpenConditionalOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error)

	CancelConditionalOrder(ctx context.Context, symbol string, orderID string) error
}

type ConditionalOrderPlacer interface {
	PlaceConditionalOrder(ctx context.Context, req models.ConditionalOrderRequest) (string, error)
}

type FuturesHistoryClient interface {
	GetFuturesUserTrades(ctx context.Context, symbol string, startTime int64, endTime int64, limit int) ([]models.FuturesUserTradeData, error)

	GetFuturesUserTradesFromID(ctx context.Context, symbol string, fromID int64, limit int) ([]models.FuturesUserTradeData, error)

	GetFuturesIncomeHistory(ctx context.Context, startTime int64, endTime int64, limit int) ([]models.FuturesIncomeData, error)

	GetFuturesPositionSnapshots(ctx context.Context) ([]models.HistoryPositionSnapshot, error)

	GetFuturesOrderDetail(ctx context.Context, symbol string, orderID string) (*models.FuturesOrderDetail, error)

	GetFuturesOrderTrades(ctx context.Context, symbol string, orderID string) ([]models.FuturesUserTradeData, error)
}

type WSExchangeClient interface {
	ExchangeClient

	Connect(ctx context.Context) error

	SubscribeAccount(ctx context.Context) error

	OnPositionUpdate(callback func([]models.Position))
	OnBalanceUpdate(callback func([]models.SpotAsset))
	OnFuturesBalanceUpdate(callback func([]models.FuturesAsset))
	OnOrderUpdate(callback func(models.OrderInfoData))

	IsConnected() bool

	Reconnect(ctx context.Context) error
}

type RateLimitAware interface {
	RateLimitedUntil() (until time.Time, reason string, limited bool)
}

type FuturesOpenOrdersClient interface {
	GetFuturesOpenOrders(ctx context.Context, symbol string) ([]models.OrderInfoData, error)
}

type ConnectionCounter interface {
	ConnectCount() uint64
}

type AccountPushClient interface {
	OnAccountPush(callback func(models.AccountPush))
}

type OrderPushClient interface {
	OnOrderPush(callback func(models.OrderPush))
}

type AccountUIDClient interface {
	GetAccountUID(ctx context.Context) (string, error)
}
