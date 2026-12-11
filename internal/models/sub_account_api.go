package models

type RemoteAPIRestrictions struct {
	IPRestrict          bool
	EnableSpotAndMargin bool
}

type RemoteSubAccount struct {
	Email             string
	Remark            string
	IsFrozen          bool
	IsManaged         bool
	IsAssetManagement bool
	CreateTime        int64
}

type RemoteSubAccountKey struct {
	Name        string
	APIKey      string
	Permissions []string
	UpdateTime  int64
}

type RemoteKeyIP struct {
	Restrict   bool
	IPList     []string
	UpdateTime int64
}

type RemoteCreateKeyRequest struct {
	Email        string
	Name         string
	IPs          []string
	Permissions  []string
	PublicKeyPEM string
}

type RemoteCreatedKey struct {
	APIKey    string
	SecretKey string
	Status    string
	IPList    []string
}

const (
	SubKeyPermSpotMargin        = "spot_margin"
	SubKeyPermMarginLoan        = "margin_loan"
	SubKeyPermFutures           = "futures"
	SubKeyPermUniversalTransfer = "universal_transfer"
	SubKeyPermOptions           = "options"
	SubKeyPermFIXTrading        = "fix_trading"
	SubKeyPermFIXReading        = "fix_reading"
)

type SubAccountMaster struct {
	KeyID         uint   `json:"key_id"`
	Name          string `json:"name"`
	KeyIDs        []uint `json:"key_ids"`
	LocalSubCount int    `json:"local_sub_count"`
}

type SubAccountMasterCheck struct {
	SpotMargin bool   `json:"spot_margin"`
	IPRestrict bool   `json:"ip_restrict"`
	Network    string `json:"network"`
	ExitIP     string `json:"exit_ip"`
}

type SubAccountInfo struct {
	Email             string `json:"email"`
	Remark            string `json:"remark"`
	IsFrozen          bool   `json:"is_frozen"`
	IsManaged         bool   `json:"is_managed"`
	IsAssetManagement bool   `json:"is_asset_management"`
	CreateTime        int64  `json:"create_time"`
	LocalName         string `json:"local_name"`
	LocalKeyIDs       []uint `json:"local_key_ids"`
}

type SubAccountLocalKey struct {
	KeyID    uint    `json:"key_id"`
	Account  string  `json:"account"`
	Mode     APIMode `json:"mode"`
	IsActive bool    `json:"is_active"`
}

type SubAccountKeyInfo struct {
	Ref         string               `json:"ref"`
	Name        string               `json:"name"`
	Masked      string               `json:"masked"`
	Complete    bool                 `json:"complete"`
	Permissions []string             `json:"permissions"`
	UpdateTime  int64                `json:"update_time"`
	LocalKeys   []SubAccountLocalKey `json:"local_keys"`
}

type SubAccountKeyIPInfo struct {
	Ref        string   `json:"ref"`
	Restrict   bool     `json:"restrict"`
	IPList     []string `json:"ip_list"`
	UpdateTime int64    `json:"update_time"`
}

const (
	SubWriteSuccess = "success"
	SubWritePartial = "partial"
	SubWriteFailed  = "failed"
	SubWriteUnknown = "unknown"
)

type SubAccountSaveOptions struct {
	LocalName   string   `json:"local_name"`
	Modes       []string `json:"modes"`
	DefaultName string   `json:"default_name"`
}

type SubKeyIPUpdateRequest struct {
	MasterKeyID      uint     `json:"master_key_id"`
	Email            string   `json:"email"`
	Ref              string   `json:"ref"`
	ExpectedRestrict bool     `json:"expected_restrict"`
	ExpectedIPs      []string `json:"expected_ips"`
	Restrict         bool     `json:"restrict"`
	IPs              []string `json:"ips"`
	Password         string   `json:"password"`
}

type SubKeyPermUpdateRequest struct {
	MasterKeyID   uint     `json:"master_key_id"`
	Email         string   `json:"email"`
	Ref           string   `json:"ref"`
	ExpectedPerms []string `json:"expected_perms"`
	Permissions   []string `json:"permissions"`
}

type SubKeyDeleteRequest struct {
	MasterKeyID uint   `json:"master_key_id"`
	Email       string `json:"email"`
	Ref         string `json:"ref"`
	Tail        string `json:"tail"`
	Password    string `json:"password"`
}

const (
	SubKeyTypeEd25519 = "ed25519"
	SubKeyTypeHMAC    = "hmac"
)

const (
	SubKeySaveNew     = "new"
	SubKeySaveAttach  = "attach"
	SubKeySaveSpare   = "spare"
	SubKeySaveReplace = "replace"
)

type SubKeyCreateRequest struct {
	MasterKeyID uint     `json:"master_key_id"`
	Email       string   `json:"email"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	IPs         []string `json:"ips"`
	SaveMode    string   `json:"save_mode"`
	AccountName string   `json:"account_name"`
}

type SubAccountWriteResult struct {
	Status       string               `json:"status"`
	Message      string               `json:"message"`
	Limited      bool                 `json:"limited"`
	IP           *SubAccountKeyIPInfo `json:"ip"`
	LocalChanged bool                 `json:"local_changed"`
	SyncChanged  bool                 `json:"sync_changed"`
	PendingID    string               `json:"pending_id"`
}
