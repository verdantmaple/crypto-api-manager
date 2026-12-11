package binance

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	CredCheckSpotURL = "https://api.binance.com"

	CredCheckFuturesURL = "https://fapi.binance.com"

	CredCheckWSFAPIURL = "wss://ws-fapi.binance.com/ws-fapi/v1"

	credCheckRecvWindow = "5000"
)

const (
	PEMFailEmpty      = "empty"
	PEMFailNotPEM     = "not_pem"
	PEMFailEncrypted  = "encrypted"
	PEMFailWrongType  = "wrong_type"
	PEMFailNotPKCS8   = "not_pkcs8"
	PEMFailNotEd25519 = "not_ed25519"
)

type PEMCheckError struct {
	Kind      string
	BlockType string
	Algo      string
}

func (e *PEMCheckError) Error() string {
	switch e.Kind {
	case PEMFailWrongType, PEMFailEncrypted:
		return fmt.Sprintf("PEM 块类型为 %q，需要 \"PRIVATE KEY\"（未加密的 PKCS#8）", e.BlockType)
	case PEMFailNotEd25519:
		return fmt.Sprintf("PKCS#8 私钥算法为 %s，需要 Ed25519", e.Algo)
	case PEMFailNotPKCS8:
		return "PEM 内容不是合法的 PKCS#8 私钥"
	case PEMFailNotPEM:
		return "不是 PEM 格式（缺少 -----BEGIN PRIVATE KEY----- / -----END PRIVATE KEY----- 行）"
	default:
		return "私钥为空"
	}
}

func ParseEd25519PrivateKeyPEM(pemText string) (ed25519.PrivateKey, error) {
	trimmed := strings.TrimSpace(pemText)
	if trimmed == "" {
		return nil, &PEMCheckError{Kind: PEMFailEmpty}
	}

	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		return nil, &PEMCheckError{Kind: PEMFailNotPEM}
	}

	defer func() {
		for i := range block.Bytes {
			block.Bytes[i] = 0
		}
	}()

	if block.Type == "ENCRYPTED PRIVATE KEY" {
		return nil, &PEMCheckError{Kind: PEMFailEncrypted, BlockType: block.Type}
	}
	if block.Type != "PRIVATE KEY" {
		return nil, &PEMCheckError{Kind: PEMFailWrongType, BlockType: block.Type}
	}

	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, &PEMCheckError{Kind: PEMFailNotPKCS8, BlockType: block.Type}
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, &PEMCheckError{Kind: PEMFailNotEd25519, BlockType: block.Type, Algo: fmt.Sprintf("%T", parsed)}
	}
	return key, nil
}

type QuerySigner func(query string) string

func HMACQuerySigner(secret string) QuerySigner {
	return func(query string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(query))
		return hex.EncodeToString(mac.Sum(nil))
	}
}

func Ed25519QuerySigner(key ed25519.PrivateKey) QuerySigner {
	return func(query string) string {
		return url.QueryEscape(SignEd25519Base64(key, query))
	}
}

func SignEd25519Base64(key ed25519.PrivateKey, payload string) string {
	sig := ed25519.Sign(key, []byte(payload))
	return base64.StdEncoding.EncodeToString(sig)
}

func BuildWSSignPayload(params map[string]string) string {
	names := make([]string, 0, len(params))
	for name := range params {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	for i, name := range names {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(name)
		b.WriteByte('=')
		b.WriteString(params[name])
	}
	return b.String()
}

type ProbeError struct {
	Network    bool
	HTTPStatus int
	Code       int
	Msg        string
	Detail     string
}

func (e *ProbeError) Error() string {
	if e.Network {
		return "网络错误: " + e.Detail
	}
	if e.Code != 0 {
		return fmt.Sprintf("HTTP %d, 币安错误码 %d: %s", e.HTTPStatus, e.Code, e.Msg)
	}
	return fmt.Sprintf("HTTP %d: %s", e.HTTPStatus, e.Msg)
}

func networkProbeError(err error) *ProbeError {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {

		err = urlErr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ProbeError{Network: true, Detail: "超时（交易所或代理在规定时间内没有响应）"}
	}
	return &ProbeError{Network: true, Detail: err.Error()}
}

type APIRestrictions struct {
	IPRestrict               bool `json:"ipRestrict"`
	EnableReading            bool `json:"enableReading"`
	EnableFutures            bool `json:"enableFutures"`
	EnableInternalTransfer   bool `json:"enableInternalTransfer"`
	EnableWithdrawals        bool `json:"enableWithdrawals"`
	EnableSpotAndMargin      bool `json:"enableSpotAndMarginTrading"`
	PermitsUniversalTransfer bool `json:"permitsUniversalTransfer"`
}

type FuturesUSDTBalance struct {
	Found            bool
	Balance          string
	AvailableBalance string
}

func doSignedGET(ctx context.Context, client *http.Client, baseURL, path, apiKey string, signer QuerySigner, nowMs int64) ([]byte, *ProbeError) {

	query := "timestamp=" + strconv.FormatInt(nowMs, 10) + "&recvWindow=" + credCheckRecvWindow
	fullURL := baseURL + path + "?" + query + "&signature=" + signer(query)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {

		return nil, &ProbeError{Network: true, Detail: "构造请求失败（地址不合法）"}
	}
	req.Header.Set("X-MBX-APIKEY", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return nil, networkProbeError(err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, networkProbeError(err)
	}

	if resp.StatusCode != http.StatusOK {
		perr := &ProbeError{HTTPStatus: resp.StatusCode}
		var apiErr struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Code != 0 {
			perr.Code = apiErr.Code
			perr.Msg = apiErr.Msg
		} else {

			text := strings.TrimSpace(string(body))
			if len(text) > 120 {
				text = text[:120] + "..."
			}
			perr.Msg = text
		}
		return nil, perr
	}
	return body, nil
}

func QueryAPIRestrictions(ctx context.Context, client *http.Client, spotBaseURL, apiKey string, signer QuerySigner) (*APIRestrictions, *ProbeError) {
	body, perr := doSignedGET(ctx, client, spotBaseURL, "/sapi/v1/account/apiRestrictions", apiKey, signer, time.Now().UnixMilli())
	if perr != nil {
		return nil, perr
	}
	var out APIRestrictions
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, &ProbeError{HTTPStatus: http.StatusOK, Msg: "返回内容无法解析"}
	}
	return &out, nil
}

func QueryFuturesUSDTBalance(ctx context.Context, client *http.Client, futuresBaseURL, apiKey string, signer QuerySigner) (*FuturesUSDTBalance, *ProbeError) {
	body, perr := doSignedGET(ctx, client, futuresBaseURL, "/fapi/v2/balance", apiKey, signer, time.Now().UnixMilli())
	if perr != nil {
		return nil, perr
	}
	var rows []struct {
		Asset            string `json:"asset"`
		Balance          string `json:"balance"`
		AvailableBalance string `json:"availableBalance"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, &ProbeError{HTTPStatus: http.StatusOK, Msg: "返回内容无法解析"}
	}
	for _, r := range rows {
		if r.Asset == "USDT" {
			return &FuturesUSDTBalance{Found: true, Balance: r.Balance, AvailableBalance: r.AvailableBalance}, nil
		}
	}
	return &FuturesUSDTBalance{Found: false}, nil
}

type wsLogonRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params struct {
		APIKey    string `json:"apiKey"`
		Signature string `json:"signature"`
		Timestamp int64  `json:"timestamp"`
	} `json:"params"`
}

type wsLogonResponse struct {
	ID     string `json:"id"`
	Status int    `json:"status"`
	Error  *struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	} `json:"error"`
}

func ProbeWSFAPILogon(ctx context.Context, httpClient *http.Client, wsURL, apiKey string, key ed25519.PrivateKey) *ProbeError {
	dialOpts := &websocket.DialOptions{HTTPClient: httpClient}
	conn, resp, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {

		if resp != nil && resp.StatusCode != 0 && resp.StatusCode != http.StatusSwitchingProtocols {
			return &ProbeError{HTTPStatus: resp.StatusCode, Msg: "WebSocket 握手被拒绝"}
		}
		return networkProbeError(err)
	}

	defer conn.Close(websocket.StatusNormalClosure, "credential test done")
	conn.SetReadLimit(1 << 20)

	ts := time.Now().UnixMilli()
	payload := BuildWSSignPayload(map[string]string{
		"apiKey":    apiKey,
		"timestamp": strconv.FormatInt(ts, 10),
	})
	var reqFrame wsLogonRequest
	reqFrame.ID = "credtest-logon-" + strconv.FormatInt(ts, 10)
	reqFrame.Method = "session.logon"
	reqFrame.Params.APIKey = apiKey
	reqFrame.Params.Signature = SignEd25519Base64(key, payload)
	reqFrame.Params.Timestamp = ts

	frame, err := json.Marshal(reqFrame)
	if err != nil {
		return &ProbeError{Network: true, Detail: "构造登录请求失败"}
	}
	if err := conn.Write(ctx, websocket.MessageText, frame); err != nil {
		return networkProbeError(err)
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return networkProbeError(err)
		}
		var reply wsLogonResponse
		if json.Unmarshal(data, &reply) != nil || reply.ID != reqFrame.ID {
			continue
		}
		if reply.Status == http.StatusOK {
			return nil
		}
		perr := &ProbeError{HTTPStatus: reply.Status}
		if reply.Error != nil {
			perr.Code = reply.Error.Code
			perr.Msg = reply.Error.Msg
		}
		return perr
	}
}

const CredCheckPrivateStreamURL = futuresWSBaseURL

const (
	PushStageListenKey = "listen_key"
	PushStageConnect   = "connect"
	PushStageSubscribe = "subscribe"
)

type UserDataStreamProbe struct {
	ListenKey string
	Stage     string
}

func probeHTTPError(status int, body []byte) *ProbeError {
	perr := &ProbeError{HTTPStatus: status}
	var apiErr struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if json.Unmarshal(body, &apiErr) == nil && apiErr.Code != 0 {
		perr.Code = apiErr.Code
		perr.Msg = apiErr.Msg
		return perr
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 120 {
		text = text[:120] + "..."
	}
	perr.Msg = text
	return perr
}

func requestListenKey(ctx context.Context, client *http.Client, futuresBaseURL, apiKey string, signer QuerySigner) (string, *ProbeError) {
	var body io.Reader
	if signer != nil {
		query := "timestamp=" + strconv.FormatInt(time.Now().UnixMilli(), 10) + "&recvWindow=" + credCheckRecvWindow
		body = strings.NewReader(query + "&signature=" + signer(query))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, futuresBaseURL+"/fapi/v1/listenKey", body)
	if err != nil {
		return "", &ProbeError{Network: true, Detail: "构造请求失败（地址不合法）"}
	}
	req.Header.Set("X-MBX-APIKEY", apiKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return "", networkProbeError(err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", networkProbeError(err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", probeHTTPError(resp.StatusCode, data)
	}
	var out struct {
		ListenKey string `json:"listenKey"`
	}
	if json.Unmarshal(data, &out) != nil || strings.TrimSpace(out.ListenKey) == "" {
		return "", &ProbeError{HTTPStatus: http.StatusOK, Msg: "返回内容里没有 listenKey"}
	}
	return strings.TrimSpace(out.ListenKey), nil
}

func ProbeUserDataStream(ctx context.Context, restClient, wsHTTPClient *http.Client, futuresBaseURL, streamURL, apiKey string, signer QuerySigner) (UserDataStreamProbe, *ProbeError) {
	probe := UserDataStreamProbe{}

	listenKey, perr := requestListenKey(ctx, restClient, futuresBaseURL, apiKey, signer)
	if perr != nil {
		probe.Stage = PushStageListenKey
		return probe, perr
	}
	probe.ListenKey = listenKey

	conn, resp, err := websocket.Dial(ctx, streamURL, &websocket.DialOptions{HTTPClient: wsHTTPClient})
	if err != nil {
		probe.Stage = PushStageConnect

		if resp != nil && resp.StatusCode != 0 && resp.StatusCode != http.StatusSwitchingProtocols {
			return probe, &ProbeError{HTTPStatus: resp.StatusCode, Msg: "WebSocket 握手被拒绝"}
		}
		return probe, networkProbeError(err)
	}

	defer conn.Close(websocket.StatusNormalClosure, "credential test done")
	conn.SetReadLimit(1 << 20)

	if _, err := subscribeUserData(ctx, conn, listenKey); err != nil {
		probe.Stage = PushStageSubscribe

		return probe, &ProbeError{Msg: hideListenKey(err.Error(), listenKey)}
	}
	return probe, nil
}
