package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

func (c *Client) ServerTime(ctx context.Context) (int64, error) {
	data, err := c.doRequest(ctx, http.MethodGet, c.spotURL, "/api/v3/time", nil, false)
	if err != nil {
		return 0, err
	}

	var resp struct {
		ServerTime int64 `json:"serverTime"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("解析币安服务器时间失败: %w", err)
	}
	if resp.ServerTime <= 0 {
		return 0, fmt.Errorf("币安返回的服务器时间无效: %d", resp.ServerTime)
	}
	return resp.ServerTime, nil
}
