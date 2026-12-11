package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/crypto-manager/internal/runtimelog"
)

const (
	markPriceWSURL = "wss://fstream.binance.com/market/stream"

	markPriceWSTestnetURL = "wss://stream.binancefuture.com/market/stream"

	markPriceStreamSuffix = "@markPrice@1s"

	markPriceConnectTimeout = 15 * time.Second

	markPriceLogAccount = "标记价格"
)

var markPriceReconnectDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, 60 * time.Second}

type MarkPriceStream struct {
	url        string
	httpClient *http.Client
	onPrice    func(symbol string, markPrice string)

	mu         sync.Mutex
	want       map[string]bool
	subscribed map[string]bool
	conn       *websocket.Conn
	lastUpdate map[string]time.Time
	nextID     int64
	received   bool
	closed     bool

	ctx    context.Context
	cancel context.CancelFunc
}

func NewMarkPriceStream(url string, httpClient *http.Client, onPrice func(symbol string, markPrice string)) *MarkPriceStream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &MarkPriceStream{
		url:        url,
		httpClient: httpClient,
		onPrice:    onPrice,
		want:       make(map[string]bool),
		subscribed: make(map[string]bool),
		lastUpdate: make(map[string]time.Time),
		nextID:     1,
		ctx:        ctx,
		cancel:     cancel,
	}
	go s.run()
	return s
}

func (c *Client) NewMarkPriceStream(onPrice func(symbol string, markPrice string)) *MarkPriceStream {
	url := markPriceWSURL
	if c.futuresURL == futuresTestnetURL {
		url = markPriceWSTestnetURL
	}

	return NewMarkPriceStream(url, c.wsDialHTTPClient(), onPrice)
}

func (s *MarkPriceStream) SetSymbols(symbols []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	want := make(map[string]bool, len(symbols))
	for _, sym := range symbols {
		sym = strings.ToUpper(strings.TrimSpace(sym))
		if sym != "" {
			want[sym] = true
		}
	}
	s.want = want
	if s.conn != nil {
		s.syncSubscriptionsLocked(s.conn)
	}
}

func (s *MarkPriceStream) Fresh(symbol string, maxAge time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.lastUpdate[strings.ToUpper(symbol)]
	return ok && time.Since(t) <= maxAge
}

func (s *MarkPriceStream) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	s.cancel()
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "closing")
	}
}

func (s *MarkPriceStream) run() {
	attempt := 0
	for {
		if s.ctx.Err() != nil {
			return
		}
		received, err := s.connectAndRead()
		if s.ctx.Err() != nil {
			return
		}

		if received {
			attempt = 0
		}

		delay := markPriceReconnectDelays[len(markPriceReconnectDelays)-1]
		if attempt < len(markPriceReconnectDelays) {
			delay = markPriceReconnectDelays[attempt]
		}
		attempt++
		slog.Warn("Binance mark price stream disconnected", "error", err, "retry_in", delay)
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleWS, "binance", markPriceLogAccount,
			"标记价格推送断开: %v,%d 秒后重连(期间盈亏按现货价兜底)", err, int(delay.Seconds()))
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (s *MarkPriceStream) connectAndRead() (received bool, err error) {
	dialCtx, cancel := context.WithTimeout(s.ctx, markPriceConnectTimeout)
	defer cancel()
	opts := &websocket.DialOptions{}
	if s.httpClient != nil {
		opts.HTTPClient = s.httpClient
	}
	conn, _, err := websocket.Dial(dialCtx, s.url, opts)
	if err != nil {
		return false, fmt.Errorf("连接失败: %w", err)
	}
	conn.SetReadLimit(1 << 20)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "closing")
		return false, fmt.Errorf("已关闭")
	}
	s.conn = conn
	s.received = false
	s.subscribed = make(map[string]bool)
	s.syncSubscriptionsLocked(conn)
	count := len(s.want)
	s.mu.Unlock()
	runtimelog.Addf(runtimelog.Success, runtimelog.ModuleWS, "binance", markPriceLogAccount,
		"标记价格推送连接成功,订阅 %d 个交易对", count)

	defer func() {
		s.mu.Lock()
		received = s.received
		if s.conn == conn {
			s.conn = nil
			s.subscribed = make(map[string]bool)
		}
		s.mu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()
	for {
		_, data, readErr := conn.Read(s.ctx)
		if readErr != nil {
			return false, readErr
		}
		s.handleMessage(data)
	}
}

func (s *MarkPriceStream) syncSubscriptionsLocked(conn *websocket.Conn) {
	var add, remove []string
	for sym := range s.want {
		if !s.subscribed[sym] {
			add = append(add, sym)
		}
	}
	for sym := range s.subscribed {
		if !s.want[sym] {
			remove = append(remove, sym)
		}
	}
	sort.Strings(add)
	sort.Strings(remove)

	if len(remove) > 0 {
		if err := s.sendLocked(conn, "UNSUBSCRIBE", remove); err != nil {
			slog.Warn("Binance mark price unsubscribe failed", "error", err)
		}
		for _, sym := range remove {
			delete(s.subscribed, sym)
			delete(s.lastUpdate, sym)
		}
	}
	if len(add) > 0 {
		if err := s.sendLocked(conn, "SUBSCRIBE", add); err != nil {
			slog.Warn("Binance mark price subscribe failed", "error", err)
			return
		}
		for _, sym := range add {
			s.subscribed[sym] = true
		}
	}
}

func (s *MarkPriceStream) sendLocked(conn *websocket.Conn, method string, symbols []string) error {
	params := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		params = append(params, strings.ToLower(sym)+markPriceStreamSuffix)
	}
	id := s.nextID
	s.nextID++
	msg, err := json.Marshal(map[string]any{"method": method, "params": params, "id": id})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, msg)
}

func (s *MarkPriceStream) handleMessage(data []byte) {
	var msg struct {
		Stream string          `json:"stream"`
		Data   json.RawMessage `json:"data"`
		ID     *int64          `json:"id"`
		Error  *struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Warn("Binance mark price: bad message", "error", err)
		return
	}
	if msg.Error != nil {
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleWS, "binance", markPriceLogAccount,
			"标记价格订阅被拒 [%d]: %s(这些交易对的盈亏按现货价兜底)", msg.Error.Code, msg.Error.Msg)
		return
	}
	if len(msg.Data) == 0 {
		return
	}

	var ev struct {
		EventType    string `json:"e"`
		EventTime    int64  `json:"E"`
		Symbol       string `json:"s"`
		MarkPrice    string `json:"p"`
		SettlePrice  string `json:"P"`
		NextFundingT int64  `json:"T"`
	}
	if err := json.Unmarshal(msg.Data, &ev); err != nil {
		slog.Warn("Binance mark price: bad event", "error", err)
		return
	}
	if ev.EventType != "markPriceUpdate" || ev.Symbol == "" || ev.MarkPrice == "" {
		return
	}
	symbol := strings.ToUpper(ev.Symbol)

	s.mu.Lock()
	wanted := s.want[symbol]
	if wanted {
		s.lastUpdate[symbol] = time.Now()
		s.received = true
	}
	s.mu.Unlock()

	if wanted && s.onPrice != nil {
		s.onPrice(symbol, ev.MarkPrice)
	}
}
