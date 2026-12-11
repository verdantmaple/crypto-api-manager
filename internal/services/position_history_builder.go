package services

import (
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/crypto-manager/internal/models"
)

type AssetAmount struct {
	Asset  string `json:"asset"`
	Amount string `json:"amount"`
}

type PositionHistoryCycle struct {
	ID     string `json:"id"`
	Symbol string `json:"symbol"`

	PositionSide string `json:"position_side"`

	Direction string `json:"direction"`

	Status string `json:"status"`

	Incomplete bool `json:"incomplete"`

	StartQty string `json:"start_qty"`

	OpenTime int64 `json:"open_time"`

	CloseTime int64 `json:"close_time"`

	LastTradeTime int64 `json:"last_trade_time"`

	OpenQty  string `json:"open_qty"`
	CloseQty string `json:"close_qty"`
	MaxQty   string `json:"max_qty"`

	CurrentQty string `json:"current_qty"`

	AvgOpenPrice  string `json:"avg_open_price"`
	AvgClosePrice string `json:"avg_close_price"`

	RealizedPnl string `json:"realized_pnl"`

	SettleAsset string `json:"settle_asset"`

	Commission string `json:"commission"`

	OtherCommissions []AssetAmount `json:"other_commissions"`

	FundingFee string `json:"funding_fee"`

	FundingAmbiguous bool `json:"funding_ambiguous"`

	NetPnl string `json:"net_pnl"`

	TradeCount int `json:"trade_count"`
	OrderCount int `json:"order_count"`
}

type cycleTradePart struct {
	Trade      *models.FuturesTrade
	Qty        *big.Rat
	Role       string
	Commission *big.Rat
	Pnl        *big.Rat
}

type cycleBuilder struct {
	symbol        string
	positionSide  string
	direction     string
	incomplete    bool
	startQty      *big.Rat
	openQty       *big.Rat
	openNotional  *big.Rat
	closeQty      *big.Rat
	closeNotional *big.Rat
	maxQty        *big.Rat
	curQty        *big.Rat
	realizedPnl   *big.Rat
	commissions   map[string]*big.Rat
	fundingFee    *big.Rat
	fundingAmbig  bool
	openTime      int64
	closeTime     int64
	lastTradeTime int64
	firstTradeID  int64
	firstPartSeq  int
	parts         []cycleTradePart
}

func newCycleBuilder(symbol, positionSide, direction string) *cycleBuilder {
	return &cycleBuilder{
		symbol:        symbol,
		positionSide:  positionSide,
		direction:     direction,
		startQty:      new(big.Rat),
		openQty:       new(big.Rat),
		openNotional:  new(big.Rat),
		closeQty:      new(big.Rat),
		closeNotional: new(big.Rat),
		maxQty:        new(big.Rat),
		curQty:        new(big.Rat),
		realizedPnl:   new(big.Rat),
		commissions:   make(map[string]*big.Rat),
		fundingFee:    new(big.Rat),
	}
}

func (b *cycleBuilder) id() string {
	return b.symbol + "|" + b.positionSide + "|" + strconv.FormatInt(b.firstTradeID, 10) + "|" + strconv.Itoa(b.firstPartSeq)
}

func (b *cycleBuilder) addPart(t *models.FuturesTrade, qty *big.Rat, role string, commission *big.Rat, pnl *big.Rat, partSeq int) {
	price := parseHistoryRat(t.Price)
	notional := new(big.Rat).Mul(price, qty)

	if len(b.parts) == 0 {
		b.firstTradeID = t.TradeID
		b.firstPartSeq = partSeq
		b.openTime = t.TradeTime
	}

	if role == "open" {
		b.openQty.Add(b.openQty, qty)
		b.openNotional.Add(b.openNotional, notional)
		b.curQty.Add(b.curQty, qty)
		if b.curQty.Cmp(b.maxQty) > 0 {
			b.maxQty.Set(b.curQty)
		}
	} else {
		b.closeQty.Add(b.closeQty, qty)
		b.closeNotional.Add(b.closeNotional, notional)
		b.curQty.Sub(b.curQty, qty)
	}

	b.realizedPnl.Add(b.realizedPnl, pnl)

	asset := strings.ToUpper(strings.TrimSpace(t.CommissionAsset))
	if asset == "" {
		asset = "?"
	}
	if _, ok := b.commissions[asset]; !ok {
		b.commissions[asset] = new(big.Rat)
	}
	b.commissions[asset].Add(b.commissions[asset], commission)

	b.lastTradeTime = t.TradeTime
	b.parts = append(b.parts, cycleTradePart{Trade: t, Qty: qty, Role: role, Commission: commission, Pnl: pnl})
}

func historyGroupKey(symbol, positionSide string) string {
	return strings.ToUpper(symbol) + "|" + strings.ToUpper(positionSide)
}

func buildPositionCycles(trades []models.FuturesTrade, snapshots []models.HistoryPositionSnapshot, fundings []models.FuturesIncome) []*cycleBuilder {

	groups := make(map[string][]*models.FuturesTrade)
	groupOrder := make([]string, 0)
	for i := range trades {
		t := &trades[i]
		key := historyGroupKey(t.Symbol, t.PositionSide)
		if _, ok := groups[key]; !ok {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], t)
	}
	sort.Strings(groupOrder)

	endQty := make(map[string]*big.Rat)
	hasSnapshot := snapshots != nil
	for _, sn := range snapshots {
		key := historyGroupKey(sn.Symbol, sn.PositionSide)
		amt := parseHistoryRat(sn.PositionAmt)

		if strings.EqualFold(sn.PositionSide, "SHORT") && amt.Sign() > 0 {
			amt.Neg(amt)
		}
		if _, ok := endQty[key]; !ok {
			endQty[key] = new(big.Rat)
		}
		endQty[key].Add(endQty[key], amt)
	}

	all := make([]*cycleBuilder, 0)
	for _, key := range groupOrder {
		list := groups[key]

		sort.SliceStable(list, func(i, j int) bool {
			if list[i].TradeTime != list[j].TradeTime {
				return list[i].TradeTime < list[j].TradeTime
			}
			return list[i].TradeID < list[j].TradeID
		})

		startSigned := new(big.Rat)
		if hasSnapshot {
			netDelta := new(big.Rat)
			for _, t := range list {
				netDelta.Add(netDelta, signedTradeQty(t))
			}
			if end, ok := endQty[key]; ok {
				startSigned.Set(end)
			}
			startSigned.Sub(startSigned, netDelta)

			if strings.EqualFold(list[0].PositionSide, "LONG") && startSigned.Sign() < 0 {
				startSigned.SetInt64(0)
			}
			if strings.EqualFold(list[0].PositionSide, "SHORT") && startSigned.Sign() > 0 {
				startSigned.SetInt64(0)
			}
		}

		all = append(all, buildGroupCycles(list, startSigned)...)
	}

	assignFundingFees(all, fundings)
	return all
}

func signedTradeQty(t *models.FuturesTrade) *big.Rat {
	q := parseHistoryRat(t.Qty)
	if strings.EqualFold(t.Side, "SELL") {
		q.Neg(q)
	}
	return q
}

func buildGroupCycles(list []*models.FuturesTrade, startSigned *big.Rat) []*cycleBuilder {
	result := make([]*cycleBuilder, 0)
	if len(list) == 0 {
		return result
	}
	symbol := strings.ToUpper(list[0].Symbol)
	positionSide := strings.ToUpper(list[0].PositionSide)

	s := new(big.Rat).Set(startSigned)
	var cur *cycleBuilder
	if s.Sign() != 0 {
		cur = newCycleBuilder(symbol, positionSide, directionOfSign(s.Sign()))
		cur.incomplete = true
		cur.startQty = new(big.Rat).Abs(s)
		cur.curQty.Set(cur.startQty)
		cur.maxQty.Set(cur.startQty)
		result = append(result, cur)
	}

	for _, t := range list {
		delta := signedTradeQty(t)
		qty := new(big.Rat).Abs(delta)
		if qty.Sign() == 0 {
			continue
		}
		commission := parseHistoryRat(t.Commission)
		pnl := parseHistoryRat(t.RealizedPnl)

		if s.Sign() == 0 {
			cur = newCycleBuilder(symbol, positionSide, directionOfSign(delta.Sign()))
			result = append(result, cur)
			cur.addPart(t, qty, "open", commission, pnl, 0)
			s.Add(s, delta)
			continue
		}

		if delta.Sign() == s.Sign() {
			cur.addPart(t, qty, "open", commission, pnl, 0)
			s.Add(s, delta)
			continue
		}

		held := new(big.Rat).Abs(s)
		if qty.Cmp(held) <= 0 {

			cur.addPart(t, qty, "close", commission, pnl, 0)
			s.Add(s, delta)
			if s.Sign() == 0 {
				cur.closeTime = t.TradeTime
				cur = nil
			}
			continue
		}

		rest := new(big.Rat).Sub(qty, held)
		closeCommission := new(big.Rat).Mul(commission, new(big.Rat).Quo(held, qty))
		openCommission := new(big.Rat).Sub(commission, closeCommission)

		cur.addPart(t, held, "close", closeCommission, pnl, 0)
		cur.closeTime = t.TradeTime

		cur = newCycleBuilder(symbol, positionSide, directionOfSign(delta.Sign()))
		result = append(result, cur)
		cur.addPart(t, rest, "open", openCommission, new(big.Rat), 1)
		s.Add(s, delta)
	}
	return result
}

func directionOfSign(sign int) string {
	if sign < 0 {
		return "short"
	}
	return "long"
}

func assignFundingFees(cycles []*cycleBuilder, fundings []models.FuturesIncome) {

	bySymbol := make(map[string][]*cycleBuilder)
	for _, c := range cycles {
		bySymbol[c.symbol] = append(bySymbol[c.symbol], c)
	}

	for _, f := range fundings {
		if !strings.EqualFold(f.IncomeType, "FUNDING_FEE") {
			continue
		}
		candidates := bySymbol[strings.ToUpper(f.Symbol)]
		matched := make([]*cycleBuilder, 0, 2)
		for _, c := range candidates {
			if cycleCoversTime(c, f.IncomeTime) {
				matched = append(matched, c)
			}
		}
		if len(matched) == 1 {
			matched[0].fundingFee.Add(matched[0].fundingFee, parseHistoryRat(f.Income))
			continue
		}
		if len(matched) > 1 {
			for _, c := range matched {
				c.fundingAmbig = true
			}
		}

	}
}

func cycleCoversTime(c *cycleBuilder, ts int64) bool {
	if !c.incomplete && ts < c.openTime {
		return false
	}
	if c.closeTime > 0 && ts > c.closeTime {
		return false
	}
	return true
}

func settleAssetOfSymbol(symbol string) string {
	upper := strings.ToUpper(symbol)
	for _, suffix := range []string{"USDT", "USDC", "FDUSD", "BUSD"} {
		if strings.HasSuffix(upper, suffix) {
			return suffix
		}
	}
	return ""
}

func cycleToDTO(b *cycleBuilder) PositionHistoryCycle {
	settle := settleAssetOfSymbol(b.symbol)

	settleCommission := new(big.Rat)
	others := make([]AssetAmount, 0)
	assets := make([]string, 0, len(b.commissions))
	for asset := range b.commissions {
		assets = append(assets, asset)
	}
	sort.Strings(assets)
	for _, asset := range assets {
		amount := b.commissions[asset]
		if settle != "" && asset == settle {
			settleCommission.Add(settleCommission, amount)
			continue
		}
		if amount.Sign() == 0 {
			continue
		}
		others = append(others, AssetAmount{Asset: asset, Amount: formatHistoryRat(amount, 8)})
	}

	net := new(big.Rat).Add(b.realizedPnl, b.fundingFee)
	net.Sub(net, settleCommission)

	status := "open"
	if b.closeTime > 0 {
		status = "closed"
	}

	orderSet := make(map[string]struct{})
	tradeSet := make(map[int64]struct{})
	for _, p := range b.parts {
		orderSet[p.Trade.OrderID] = struct{}{}
		tradeSet[p.Trade.TradeID] = struct{}{}
	}

	dto := PositionHistoryCycle{
		ID:               b.id(),
		Symbol:           b.symbol,
		PositionSide:     b.positionSide,
		Direction:        b.direction,
		Status:           status,
		Incomplete:       b.incomplete,
		OpenTime:         b.openTime,
		CloseTime:        b.closeTime,
		LastTradeTime:    b.lastTradeTime,
		OpenQty:          formatHistoryRat(b.openQty, 8),
		CloseQty:         formatHistoryRat(b.closeQty, 8),
		MaxQty:           formatHistoryRat(b.maxQty, 8),
		CurrentQty:       formatHistoryRat(b.curQty, 8),
		RealizedPnl:      formatHistoryRat(b.realizedPnl, 8),
		SettleAsset:      settle,
		Commission:       formatHistoryRat(settleCommission, 8),
		OtherCommissions: others,
		FundingFee:       formatHistoryRat(b.fundingFee, 8),
		FundingAmbiguous: b.fundingAmbig,
		NetPnl:           formatHistoryRat(net, 8),
		TradeCount:       len(tradeSet),
		OrderCount:       len(orderSet),
	}
	if b.incomplete {
		dto.StartQty = formatHistoryRat(b.startQty, 8)
	}
	if b.openQty.Sign() > 0 {
		dto.AvgOpenPrice = formatHistoryRat(new(big.Rat).Quo(b.openNotional, b.openQty), 10)
	}
	if b.closeQty.Sign() > 0 {
		dto.AvgClosePrice = formatHistoryRat(new(big.Rat).Quo(b.closeNotional, b.closeQty), 10)
	}
	return dto
}

func parseHistoryRat(s string) *big.Rat {
	r := new(big.Rat)
	s = strings.TrimSpace(s)
	if s == "" {
		return r
	}
	if _, ok := r.SetString(s); !ok {
		return new(big.Rat)
	}
	return r
}

func formatHistoryRat(r *big.Rat, decimals int) string {
	if r == nil {
		return "0"
	}
	s := r.FloatString(decimals)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

const (
	historyWindowMs = int64(7 * 24 * time.Hour / time.Millisecond)
)

func splitHistoryWindows(from, to int64) [][2]int64 {
	windows := make([][2]int64, 0)
	for start := from; start <= to; {
		end := start + historyWindowMs - 1
		if end > to {
			end = to
		}
		windows = append(windows, [2]int64{start, end})
		start = end + 1
	}
	return windows
}

func windowIndexOf(windows [][2]int64, ts int64) int {
	for i, w := range windows {
		if ts >= w[0] && ts <= w[1] {
			return i
		}
	}
	return -1
}

type OrderTradeRow struct {
	TradeID         int64  `json:"trade_id"`
	Time            int64  `json:"time"`
	Side            string `json:"side"`
	PositionSide    string `json:"position_side"`
	Price           string `json:"price"`
	Qty             string `json:"qty"`
	QuoteQty        string `json:"quote_qty"`
	RealizedPnl     string `json:"realized_pnl"`
	Commission      string `json:"commission"`
	CommissionAsset string `json:"commission_asset"`
	Maker           bool   `json:"maker"`
}

type OrderTradeDetail struct {
	APIKeyID uint   `json:"api_key_id"`
	Symbol   string `json:"symbol"`
	OrderID  string `json:"order_id"`

	Order      *models.FuturesOrderDetail `json:"order"`
	OrderError string                     `json:"order_error"`

	LocalOrder *models.Order `json:"local_order"`

	Trades []OrderTradeRow `json:"trades"`

	TradeSource string `json:"trade_source"`
	TradeError  string `json:"trade_error"`

	TotalQty    string        `json:"total_qty"`
	TotalQuote  string        `json:"total_quote"`
	AvgPrice    string        `json:"avg_price"`
	RealizedPnl string        `json:"realized_pnl"`
	Commissions []AssetAmount `json:"commissions"`
	MakerCount  int           `json:"maker_count"`
	TakerCount  int           `json:"taker_count"`
	FirstTime   int64         `json:"first_time"`
	LastTime    int64         `json:"last_time"`
}

func fillOrderTradeSummary(detail *OrderTradeDetail, trades []models.FuturesTrade) {
	var qty, quote, pnl ratSum
	commissions := make(map[string]*ratSum)
	assets := make([]string, 0)
	for _, t := range trades {
		detail.Trades = append(detail.Trades, OrderTradeRow{
			TradeID:         t.TradeID,
			Time:            t.TradeTime,
			Side:            t.Side,
			PositionSide:    t.PositionSide,
			Price:           t.Price,
			Qty:             t.Qty,
			QuoteQty:        t.QuoteQty,
			RealizedPnl:     t.RealizedPnl,
			Commission:      t.Commission,
			CommissionAsset: t.CommissionAsset,
			Maker:           t.Maker,
		})
		qty.add(parseHistoryRat(t.Qty))

		if strings.TrimSpace(t.QuoteQty) != "" {
			quote.add(parseHistoryRat(t.QuoteQty))
		} else {
			quote.addProduct(parseHistoryRat(t.Price), parseHistoryRat(t.Qty))
		}
		pnl.add(parseHistoryRat(t.RealizedPnl))
		asset := strings.ToUpper(strings.TrimSpace(t.CommissionAsset))
		if _, ok := commissions[asset]; !ok {
			commissions[asset] = &ratSum{}
			assets = append(assets, asset)
		}
		commissions[asset].add(parseHistoryRat(t.Commission))
		if t.Maker {
			detail.MakerCount++
		} else {
			detail.TakerCount++
		}
		if detail.FirstTime == 0 || t.TradeTime < detail.FirstTime {
			detail.FirstTime = t.TradeTime
		}
		if t.TradeTime > detail.LastTime {
			detail.LastTime = t.TradeTime
		}
	}
	detail.TotalQty = formatHistoryRat(qty.value(), 8)
	detail.TotalQuote = formatHistoryRat(quote.value(), 8)
	detail.RealizedPnl = formatHistoryRat(pnl.value(), 8)
	if qty.value().Sign() > 0 {
		avg := quote.value()
		avg.Quo(avg, qty.value())
		detail.AvgPrice = formatHistoryRat(avg, 10)
	}
	for _, asset := range assets {
		detail.Commissions = append(detail.Commissions, AssetAmount{Asset: asset, Amount: formatHistoryRat(commissions[asset].value(), 8)})
	}
}

type ratSum struct {
	v *big.Rat
}

func (r *ratSum) add(x *big.Rat) {
	if x == nil {
		return
	}
	if r.v == nil {
		r.v = new(big.Rat)
	}
	r.v.Add(r.v, x)
}

func (r *ratSum) addProduct(a, b *big.Rat) {
	r.add(new(big.Rat).Mul(a, b))
}

func (r *ratSum) value() *big.Rat {
	if r.v == nil {
		return new(big.Rat)
	}
	return new(big.Rat).Set(r.v)
}

type HistoryOrderStat struct {
	TradeCount int `json:"trade_count"`

	TradeQty string `json:"trade_qty"`

	RealizedPnl string `json:"realized_pnl"`

	Commissions []AssetAmount `json:"commissions"`

	Complete bool `json:"complete"`
}

func historyOrderStatKey(symbol, orderID string) string {
	return strings.ToUpper(strings.TrimSpace(symbol)) + "|" + strings.TrimSpace(orderID)
}

func buildHistoryOrderStats(orders []models.Order, trades []models.FuturesTrade) map[string]HistoryOrderStat {
	result := make(map[string]HistoryOrderStat)

	filledQty := make(map[string]*big.Rat)
	for _, o := range orders {
		qty := parseHistoryRat(o.FilledQty)
		if qty.Sign() <= 0 {
			continue
		}
		filledQty[historyOrderStatKey(o.Symbol, o.ExchangeOrderID)] = qty
	}

	type acc struct {
		count       int
		qty         ratSum
		pnl         ratSum
		commissions map[string]*ratSum
		assets      []string
	}
	accs := make(map[string]*acc)
	for _, t := range trades {
		key := historyOrderStatKey(t.Symbol, t.OrderID)
		if _, need := filledQty[key]; !need {
			continue
		}
		a, ok := accs[key]
		if !ok {
			a = &acc{commissions: make(map[string]*ratSum)}
			accs[key] = a
		}
		a.count++
		a.qty.add(parseHistoryRat(t.Qty))
		a.pnl.add(parseHistoryRat(t.RealizedPnl))
		asset := strings.ToUpper(strings.TrimSpace(t.CommissionAsset))
		if _, ok := a.commissions[asset]; !ok {
			a.commissions[asset] = &ratSum{}
			a.assets = append(a.assets, asset)
		}
		a.commissions[asset].add(parseHistoryRat(t.Commission))
	}

	for key, a := range accs {
		stat := HistoryOrderStat{
			TradeCount:  a.count,
			TradeQty:    formatHistoryRat(a.qty.value(), 8),
			RealizedPnl: formatHistoryRat(a.pnl.value(), 8),
			Commissions: []AssetAmount{},
			Complete:    a.qty.value().Cmp(filledQty[key]) >= 0,
		}
		for _, asset := range a.assets {
			stat.Commissions = append(stat.Commissions, AssetAmount{Asset: asset, Amount: formatHistoryRat(a.commissions[asset].value(), 8)})
		}
		result[key] = stat
	}
	return result
}
