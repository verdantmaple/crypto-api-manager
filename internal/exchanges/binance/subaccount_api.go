package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/crypto-manager/internal/models"
)

const (
	subAccountListPageSize = 200

	subAccountKeyPageSize = 100

	subAccountMaxPages = 50
)

func (c *Client) GetAPIRestrictions(ctx context.Context) (*models.RemoteAPIRestrictions, error) {
	body, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/account/apiRestrictions", nil)
	if err != nil {
		return nil, fmt.Errorf("查询主账户 Key 权限失败: %w", err)
	}
	var resp APIRestrictions
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析主账户 Key 权限失败: %w", err)
	}
	return &models.RemoteAPIRestrictions{
		IPRestrict:          resp.IPRestrict,
		EnableSpotAndMargin: resp.EnableSpotAndMargin,
	}, nil
}

func (c *Client) ListSubAccounts(ctx context.Context) ([]models.RemoteSubAccount, error) {
	result := make([]models.RemoteSubAccount, 0)
	for page := 1; page <= subAccountMaxPages; page++ {
		params := url.Values{}
		params.Set("page", strconv.Itoa(page))
		params.Set("limit", strconv.Itoa(subAccountListPageSize))
		body, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/sub-account/list", params)
		if err != nil {
			return nil, fmt.Errorf("查询子账户列表失败: %w", err)
		}
		var resp struct {
			SubAccounts []struct {
				Email                       string `json:"email"`
				Remark                      string `json:"remark"`
				IsFreeze                    bool   `json:"isFreeze"`
				CreateTime                  int64  `json:"createTime"`
				IsManagedSubAccount         bool   `json:"isManagedSubAccount"`
				IsAssetManagementSubAccount bool   `json:"isAssetManagementSubAccount"`
			} `json:"subAccounts"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("解析子账户列表失败: %w", err)
		}
		for _, s := range resp.SubAccounts {
			result = append(result, models.RemoteSubAccount{
				Email:             s.Email,
				Remark:            s.Remark,
				IsFrozen:          s.IsFreeze,
				IsManaged:         s.IsManagedSubAccount,
				IsAssetManagement: s.IsAssetManagementSubAccount,
				CreateTime:        s.CreateTime,
			})
		}

		if len(resp.SubAccounts) < subAccountListPageSize {
			return result, nil
		}
	}
	return nil, fmt.Errorf("子账户列表超过 %d 页,已停止读取", subAccountMaxPages)
}

func (c *Client) ListSubAccountKeys(ctx context.Context, email string) ([]models.RemoteSubAccountKey, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, fmt.Errorf("子账户邮箱不能为空")
	}
	result := make([]models.RemoteSubAccountKey, 0)
	for page := 1; page <= subAccountMaxPages; page++ {
		params := url.Values{}
		params.Set("email", email)
		params.Set("page", strconv.Itoa(page))
		params.Set("size", strconv.Itoa(subAccountKeyPageSize))
		body, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/sub-account/subAccountApi", params)
		if err != nil {
			return nil, fmt.Errorf("查询子账户 API Key 失败: %w", err)
		}
		var resp struct {
			Total int `json:"total"`
			Rows  []struct {
				APIName              string `json:"apiName"`
				APIKey               string `json:"apikey"`
				CanTrade             bool   `json:"canTrade"`
				CanMarginLoanRepay   bool   `json:"canMarginLoanRepay"`
				CanFuturesTrade      bool   `json:"canFuturesTrade"`
				CanUniversalTransfer bool   `json:"canUniversalTransfer"`
				CanVanillaOptions    bool   `json:"canVanillaOptions"`
				CanFIXAPITrading     bool   `json:"canFixApiTrading"`
				CanFIXAPIReading     bool   `json:"canFixApiReading"`
				Timestamp            int64  `json:"timestamp"`
			} `json:"rows"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("解析子账户 API Key 失败: %w", err)
		}
		for _, r := range resp.Rows {

			perms := make([]string, 0)
			for _, p := range []struct {
				on   bool
				code string
			}{
				{r.CanTrade, models.SubKeyPermSpotMargin},
				{r.CanMarginLoanRepay, models.SubKeyPermMarginLoan},
				{r.CanFuturesTrade, models.SubKeyPermFutures},
				{r.CanUniversalTransfer, models.SubKeyPermUniversalTransfer},
				{r.CanVanillaOptions, models.SubKeyPermOptions},
				{r.CanFIXAPITrading, models.SubKeyPermFIXTrading},
				{r.CanFIXAPIReading, models.SubKeyPermFIXReading},
			} {
				if p.on {
					perms = append(perms, p.code)
				}
			}
			result = append(result, models.RemoteSubAccountKey{
				Name:        r.APIName,
				APIKey:      strings.TrimSpace(r.APIKey),
				Permissions: perms,
				UpdateTime:  r.Timestamp,
			})
		}

		if len(result) >= resp.Total || len(resp.Rows) < subAccountKeyPageSize {
			return result, nil
		}
	}
	return nil, fmt.Errorf("子账户 API Key 超过 %d 页,已停止读取", subAccountMaxPages)
}

func (c *Client) GetSubAccountKeyIP(ctx context.Context, email string, apiKey string) (*models.RemoteKeyIP, error) {
	email = strings.TrimSpace(email)
	apiKey = strings.TrimSpace(apiKey)
	if email == "" || apiKey == "" {
		return nil, fmt.Errorf("子账户邮箱和 API Key 不能为空")
	}
	params := url.Values{}
	params.Set("email", email)
	params.Set("subAccountApiKey", apiKey)
	body, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/sapi/v1/sub-account/subAccountApi/ipRestriction", params)
	if err != nil {
		return nil, fmt.Errorf("查询 IP 白名单失败: %w", err)
	}
	var resp struct {
		IPRestrict json.RawMessage `json:"ipRestrict"`
		IPList     []string        `json:"ipList"`
		UpdateTime int64           `json:"updateTime"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析 IP 白名单失败: %w", err)
	}
	restrict, err := strconv.ParseBool(strings.Trim(string(resp.IPRestrict), `"`))
	if err != nil {
		return nil, fmt.Errorf("解析 IP 白名单失败: 无法识别的限制状态")
	}
	ips := resp.IPList
	if ips == nil {
		ips = []string{}
	}
	return &models.RemoteKeyIP{Restrict: restrict, IPList: ips, UpdateTime: resp.UpdateTime}, nil
}
