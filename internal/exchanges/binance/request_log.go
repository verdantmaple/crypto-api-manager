package binance

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
)

func (c *Client) logRequest(ctx context.Context, method, path string, resp *http.Response, started time.Time, err error) {
	recordBinanceRequest(ctx, c.account, c.egress, method, path, resp, started, err)
}

func recordBinanceRequest(ctx context.Context, account, egress, method, path string, resp *http.Response, started time.Time, err error) {
	status := 0
	if resp != nil {
		status = resp.StatusCode
		if weight, convErr := strconv.Atoi(resp.Header.Get("X-MBX-USED-WEIGHT-1M")); convErr == nil && resp.Request != nil {
			runtimelog.SetEgressUsedWeight(runtimelog.EgressLabel(egress), resp.Request.URL.Host, weight)
		}
	}
	runtimelog.RecordRequest(ctx, runtimelog.Request{
		Exchange: string(models.ExchangeBinance), Account: account, Method: method, Path: path,
		Status: status, Err: err, Elapsed: time.Since(started),
	})
}
