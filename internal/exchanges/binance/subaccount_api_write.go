package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

func subKeyParams(email, apiKey string) (url.Values, error) {
	email = strings.TrimSpace(email)
	apiKey = strings.TrimSpace(apiKey)
	if email == "" || apiKey == "" {
		return nil, fmt.Errorf("子账户邮箱和 API Key 不能为空")
	}
	params := url.Values{}
	params.Set("email", email)
	params.Set("subAccountApiKey", apiKey)
	return params, nil
}

func (c *Client) SetSubAccountKeyIP(ctx context.Context, email string, apiKey string, restrict bool, ips []string) error {
	params, err := subKeyParams(email, apiKey)
	if err != nil {
		return err
	}
	if restrict {
		if len(ips) == 0 {
			return fmt.Errorf("IP 白名单不能为空")
		}
		params.Set("status", "2")
		params.Set("ipAddress", strings.Join(ips, ","))
	} else {
		params.Set("status", "1")
	}
	if _, err := c.doSignedPostInQuery(ctx, c.spotURL, "/sapi/v2/sub-account/subAccountApi/ipRestriction", params); err != nil {
		return fmt.Errorf("设置 IP 白名单失败: %w", err)
	}
	return nil
}

func (c *Client) DeleteSubAccountKeyIPs(ctx context.Context, email string, apiKey string, ips []string) error {
	params, err := subKeyParams(email, apiKey)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return fmt.Errorf("没有要删除的 IP")
	}
	params.Set("ipAddress", strings.Join(ips, ","))
	if _, err := c.doSignedRequest(ctx, http.MethodDelete, c.spotURL, "/sapi/v1/sub-account/subAccountApi/ipRestriction/ipList", params); err != nil {
		return fmt.Errorf("删除 IP 失败: %w", err)
	}
	return nil
}

func setPermissionParams(params url.Values, permissions []string) error {
	names := map[string]string{
		models.SubKeyPermSpotMargin:        "canTrade",
		models.SubKeyPermMarginLoan:        "canMarginLoanRepay",
		models.SubKeyPermFutures:           "canFuturesTrade",
		models.SubKeyPermUniversalTransfer: "canUniversalTransfer",
		models.SubKeyPermOptions:           "canVanillaOptions",
	}
	for _, name := range names {
		params.Set(name, "false")
	}
	for _, p := range permissions {
		name, ok := names[p]
		if !ok {
			return fmt.Errorf("不支持的权限: %s", p)
		}
		params.Set(name, "true")
	}
	return nil
}

func (c *Client) SetSubAccountKeyPermissions(ctx context.Context, email string, apiKey string, permissions []string) error {
	params, err := subKeyParams(email, apiKey)
	if err != nil {
		return err
	}
	if err := setPermissionParams(params, permissions); err != nil {
		return err
	}
	if _, err := c.doSignedPostInQuery(ctx, c.spotURL, "/sapi/v1/sub-account/subAccountApiPermission", params); err != nil {
		return fmt.Errorf("修改权限失败: %w", err)
	}
	return nil
}

func (c *Client) DeleteSubAccountKey(ctx context.Context, email string, apiKey string) error {
	params, err := subKeyParams(email, apiKey)
	if err != nil {
		return err
	}
	if _, err := c.doSignedRequest(ctx, http.MethodDelete, c.spotURL, "/sapi/v1/sub-account/subAccountApi", params); err != nil {
		return fmt.Errorf("删除 API Key 失败: %w", err)
	}
	return nil
}

func (c *Client) CreateSubAccountKey(ctx context.Context, req models.RemoteCreateKeyRequest) (*models.RemoteCreatedKey, error) {
	if strings.TrimSpace(req.Email) == "" || strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("子账户邮箱和名称不能为空")
	}
	if len(req.IPs) == 0 {
		return nil, fmt.Errorf("创建 API Key 必须填 IP 白名单")
	}

	build := func() (url.Values, error) {
		params := url.Values{}
		params.Set("email", strings.TrimSpace(req.Email))
		params.Set("apiName", strings.TrimSpace(req.Name))
		params.Set("status", "2")
		params.Set("ipAddress", strings.Join(req.IPs, ","))
		err := setPermissionParams(params, req.Permissions)
		return params, err
	}

	params, err := build()
	if err != nil {
		return nil, err
	}
	var body []byte
	if req.PublicKeyPEM == "" {
		body, err = c.doSignedPostInQuery(ctx, c.spotURL, "/sapi/v1/sub-account/subAccountApi", params)
	} else {
		body, err = c.createEd25519Key(ctx, build, req.PublicKeyPEM)
	}
	if err != nil {
		return nil, fmt.Errorf("创建 API Key 失败: %w", err)
	}

	var resp struct {
		APIKey    string          `json:"apiKey"`
		SecretKey string          `json:"secretKey"`
		Status    json.RawMessage `json:"status"`
		IPList    []string        `json:"ipList"`
	}

	if json.Unmarshal(body, &resp) != nil || resp.APIKey == "" {
		return nil, fmt.Errorf("创建 API Key 的返回内容无法解析")
	}
	return &models.RemoteCreatedKey{
		APIKey:    strings.TrimSpace(resp.APIKey),
		SecretKey: strings.TrimSpace(resp.SecretKey),
		Status:    strings.Trim(string(resp.Status), `"`),
		IPList:    resp.IPList,
	}, nil
}

func (c *Client) createEd25519Key(ctx context.Context, build func() (url.Values, error), publicKey string) ([]byte, error) {
	type attempt struct {
		name string
		send func(params url.Values) ([]byte, error)
	}
	const pathV2 = "/sapi/v2/sub-account/subAccountApi"
	attempts := []attempt{
		{"V1 参数放 URL", func(params url.Values) ([]byte, error) {
			params.Set("publicKey", publicKey)
			return c.doSignedPostInQuery(ctx, c.spotURL, "/sapi/v1/sub-account/subAccountApi", params)
		}},
		{"V2 公钥放请求体(签编码后)", func(params url.Values) ([]byte, error) {
			return c.doSignedPostPublicKey(ctx, pathV2, params, publicKey, true)
		}},
		{"V2 公钥放请求体(签编码前)", func(params url.Values) ([]byte, error) {
			return c.doSignedPostPublicKey(ctx, pathV2, params, publicKey, false)
		}},
	}

	failures := make([]string, 0, len(attempts))
	for _, a := range attempts {
		params, err := build()
		if err != nil {
			return nil, err
		}
		body, err := a.send(params)
		if err == nil {
			return body, nil
		}
		failures = append(failures, a.name+": "+err.Error())
		if !ed25519CreateNotExecuted(err) {

			return nil, err
		}
	}
	return nil, fmt.Errorf("三种发法都被币安拒绝(请求都没有执行,没有创建): %s", strings.Join(failures, ";"))
}

func ed25519CreateNotExecuted(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	for _, code := range []string{"[-1022]", "[-1100]", "[-1101]", "[-1102]", "[-1104]", "[-1106]"} {
		if strings.Contains(text, code) {
			return true
		}
	}
	return false
}

func (c *Client) doSignedPostPublicKey(ctx context.Context, path string, params url.Values, publicKey string, signEncoded bool) (result []byte, retErr error) {
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", defaultRecvWindow)
	query := params.Encode()
	body := "publicKey=" + url.QueryEscape(publicKey)

	payload := query + body
	if !signEncoded {
		payload = query + "publicKey=" + publicKey
	}
	body += "&signature=" + c.signPayload(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.spotURL+path+"?"+query, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("X-MBX-APIKEY", c.apiKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if err := checkRateLimit(c.egress, req); err != nil {
		return nil, err
	}
	started := time.Now()
	var resp *http.Response
	defer func() { c.logRequest(ctx, http.MethodPost, path, resp, started, retErr) }()

	resp, err = c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr binanceAPIError
		parsed := json.Unmarshal(respData, &apiErr) == nil
		if limitErr := recordRateLimit(c.egress, req, resp, apiErr.Code, apiErr.Msg); limitErr != nil {
			return nil, limitErr
		}
		if parsed && apiErr.Code != 0 {
			return nil, fmt.Errorf("Binance API 错误 [%d]: %s", apiErr.Code, apiErr.Msg)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respData))
	}
	return respData, nil
}

func (c *Client) signPayload(payload string) string {
	if c.edKey != nil {
		return url.QueryEscape(SignEd25519Base64(c.edKey, payload))
	}
	return HMACQuerySigner(c.secretKey)(payload)
}
