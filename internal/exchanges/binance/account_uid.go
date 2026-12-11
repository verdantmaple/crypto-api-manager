package binance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *Client) GetAccountUID(ctx context.Context) (string, error) {

	params := url.Values{}
	params.Set("omitZeroBalances", "true")

	data, err := c.doSignedRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/account", params)
	if err != nil {

		return "", err
	}
	return parseAccountUID(data)
}

func parseAccountUID(data []byte) (string, error) {
	var resp struct {
		UID json.RawMessage `json:"uid"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&resp); err != nil {
		return "", fmt.Errorf("解析币安账户信息失败: %w", err)
	}

	raw := strings.TrimSpace(string(resp.UID))
	raw = strings.Trim(raw, `"`)
	if raw == "" || raw == "null" {
		return "", errors.New("币安没有返回 UID(响应里没有 uid 字段)")
	}
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return "", fmt.Errorf("币安返回的 UID 不是整数: %s", raw)
		}
	}

	trimmed := strings.TrimLeft(raw, "0")
	if trimmed == "" {
		return "", errors.New("币安返回的 UID 为 0,视为无效")
	}
	return trimmed, nil
}
