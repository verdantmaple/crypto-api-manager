package models

type RateLimitHeader struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}

type RateLimitRule struct {
	RateLimitType string `json:"rate_limit_type"`
	Interval      string `json:"interval"`
	IntervalNum   int    `json:"interval_num"`
	Limit         int64  `json:"limit"`
	HasCount      bool   `json:"has_count"`
	Count         int64  `json:"count"`
}

type RateLimitProbe struct {
	Key     string            `json:"key"`
	Name    string            `json:"name"`
	Path    string            `json:"path"`
	OK      bool              `json:"ok"`
	Skipped bool              `json:"skipped"`
	Cached  bool              `json:"cached"`
	Error   string            `json:"error"`
	Headers []RateLimitHeader `json:"headers"`
	Rules   []RateLimitRule   `json:"rules"`
}

type WeightUsage struct {
	Known      bool   `json:"known"`
	Used       int64  `json:"used"`
	Header     string `json:"header"`
	LimitKnown bool   `json:"limit_known"`
	Limit      int64  `json:"limit"`
	Window     string `json:"window"`
}

type BinanceRateLimitStatus struct {
	QueriedAt int64 `json:"queried_at"`

	GateBlocked bool   `json:"gate_blocked"`
	GateReason  string `json:"gate_reason"`
	GateUntil   int64  `json:"gate_until"`

	FuturesIPWeight WeightUsage `json:"futures_ip_weight"`
	SpotIPWeight    WeightUsage `json:"spot_ip_weight"`
	SapiIPWeight    WeightUsage `json:"sapi_ip_weight"`

	SapiUIDWeight      WeightUsage     `json:"sapi_uid_weight"`
	FuturesOrderLimits []RateLimitRule `json:"futures_order_limits"`
	SpotOrderCounts    []RateLimitRule `json:"spot_order_counts"`

	Probes []RateLimitProbe `json:"probes"`
}
