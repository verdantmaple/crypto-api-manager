package services

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

const accountUIDQueryTimeout = 20 * time.Second

type AccountUIDResult struct {
	KeyID       uint   `json:"key_id"`
	AccountName string `json:"account_name"`
	Supported   bool   `json:"supported"`
	OK          bool   `json:"ok"`
	UID         string `json:"uid"`
	PreviousUID string `json:"previous_uid"`
	QueriedAt   string `json:"queried_at"`

	UpdatedKeyIDs []uint `json:"updated_key_ids"`
	Message       string `json:"message"`
	Suggestion    string `json:"suggestion"`
}

func (s *ExchangeService) QueryAccountUID(userID uint, apiKeyID uint) (*AccountUIDResult, error) {
	result := &AccountUIDResult{KeyID: apiKeyID, UpdatedKeyIDs: []uint{}}

	rec, err := s.apiKeyService.GetByID(apiKeyID)
	if err != nil || rec.UserID != userID {
		return result, errors.New("API 记录不存在或不属于当前用户")
	}
	result.AccountName = rateLimitAccountName(rec)

	if rec.Exchange != models.ExchangeBinance {
		result.Message = "目前只支持查询币安账号的 UID,其它交易所以后支持"
		return result, nil
	}
	result.Supported = true

	group, err := loadAccountGroupRecords(rec)
	if err != nil {
		return result, errors.New("读取账户记录失败")
	}
	queryRec := pickUIDQueryRecord(group)
	if queryRec == nil {

		result.Message = "这个账户没有可用的 API Key"
		result.Suggestion = "给这个账户添加一条 Key(HMAC 或 Ed25519,开'允许读取'权限)后再查"
		return result, nil
	}
	result.KeyID = queryRec.ID
	result.PreviousUID = firstStoredUID(group)

	client, err := s.GetClient(queryRec.ID)
	if err != nil {
		result.Message = "建立交易所客户端失败:" + err.Error()
		result.Suggestion = "在编辑弹窗里核对这条记录的 Key 和 Secret / 私钥"
		return result, nil
	}
	uidClient, ok := client.(exchanges.AccountUIDClient)
	if !ok {
		result.Supported = false
		result.Message = "这个客户端不支持查询 UID"
		return result, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), accountUIDQueryTimeout)
	defer cancel()
	uid, qerr := uidClient.GetAccountUID(ctx)
	if qerr != nil {
		keyKind := "rest"
		if queryRec.APIMode == models.APIModeWebSocket {
			keyKind = "ws"
		}
		msg, fix := explainAccountUIDError(qerr, keyKind)
		result.Message = "查询 UID 失败:" + msg
		result.Suggestion = fix
		return result, nil
	}

	now := time.Now()
	result.OK = true
	result.UID = uid
	result.QueriedAt = formatBeijingTime(now)

	ids := make([]uint, 0, len(group))
	for i := range group {
		ids = append(ids, group[i].ID)
	}
	saveErr := database.GetDB().Model(&models.APIKey{}).
		Where("id IN ? AND user_id = ?", ids, userID).
		Updates(map[string]interface{}{"account_uid": uid, "account_uid_at": &now}).Error
	if saveErr != nil {
		result.Message = "UID 已查到,但保存到本地失败(下次打开要重新查)"
		return result, nil
	}
	result.UpdatedKeyIDs = ids

	if result.PreviousUID != "" && result.PreviousUID != uid {
		result.Message = "注意:与之前记录的 UID " + result.PreviousUID + " 不同,这个账户的 Key 可能换成了另一个币安账户,请核对"
	}
	return result, nil
}

func pickUIDQueryRecord(group []models.APIKey) *models.APIKey {
	var best *models.APIKey
	for i := range group {
		candidate := &group[i]
		if best == nil {
			best = candidate
			continue
		}

		if candidate.IsActive != best.IsActive {
			if candidate.IsActive {
				best = candidate
			}
			continue
		}

		candidateIsREST := candidate.APIMode == models.APIModeREST
		bestIsREST := best.APIMode == models.APIModeREST
		if candidateIsREST != bestIsREST {
			if candidateIsREST {
				best = candidate
			}
			continue
		}

		if candidate.ID < best.ID {
			best = candidate
		}
	}
	return best
}

func firstStoredUID(group []models.APIKey) string {
	for i := range group {
		if uid := strings.TrimSpace(group[i].AccountUID); uid != "" {
			return uid
		}
	}
	return ""
}

var binanceAPIErrPattern = regexp.MustCompile(`Binance API 错误 \[(-?\d+)\]: (.*)`)

var binanceHTTPErrPattern = regexp.MustCompile(`HTTP (\d{3}):`)

func explainAccountUIDError(err error, keyKind string) (message string, suggestion string) {
	if err == nil {
		return "", ""
	}

	var limitErr *binance.RateLimitError
	if errors.As(err, &limitErr) {
		return limitErr.Error(), "等恢复后再查;同一出口上的其它账户也会受影响"
	}

	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		perr := &binance.ProbeError{Network: true, Detail: urlErr.Err.Error()}
		return translateBinanceProbeError(perr, keyKind)
	}

	text := err.Error()
	if m := binanceAPIErrPattern.FindStringSubmatch(text); m != nil {
		code, _ := strconv.Atoi(m[1])
		perr := &binance.ProbeError{Code: code, Msg: strings.TrimSpace(m[2])}
		return translateBinanceProbeError(perr, keyKind)
	}
	if m := binanceHTTPErrPattern.FindStringSubmatch(text); m != nil {
		status, _ := strconv.Atoi(m[1])
		perr := &binance.ProbeError{HTTPStatus: status}
		msg, fix := translateBinanceProbeError(perr, keyKind)

		if fix == "" {
			return "币安返回错误:" + text, ""
		}
		return msg, fix
	}
	return text, ""
}
