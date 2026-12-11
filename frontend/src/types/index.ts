
export type Exchange = 'binance' | 'okx' | 'hyperliquid' | 'bybit' | 'gate' | 'bitget'
export type APIMode = 'rest' | 'websocket'
export type OrderSide = 'buy' | 'sell'
export type OrderType = 'market' | 'limit' | 'stop_limit' | 'stop_market'
export type OrderStatus = 'new' | 'partially_filled' | 'filled' | 'canceled' | 'rejected' | 'expired'
export type PositionSide = 'long' | 'short' | 'both'
export type ProxyType = 'http' | 'https' | 'socks5' | 'ssr'

export interface APIKey {
  id: number
  user_id: number
  label: string
  account_name: string
  exchange: Exchange
  api_mode: APIMode
  api_key: string
  secret_key: string
  ws_key: string
  ws_private_key: string
  passphrase: string
  wallet_address: string
  permissions: string
  is_active: boolean
  sync_enabled: boolean
  use_proxy: boolean
  proxy_id: number | null
  notes: string
  sub_account_email?: string
  parent_key_id?: number | null
  account_uid?: string
  account_uid_at?: string | null
  last_used: string | null
  created_at: string
}

export interface CreateAPIKeyRequest {
  user_id: number
  label: string
  account_name: string
  exchange: Exchange
  api_mode: APIMode
  api_key: string
  secret_key: string
  ws_key: string
  ws_private_key: string
  passphrase: string
  wallet_address: string
  permissions: string
  sync_enabled: boolean
  use_proxy: boolean
  proxy_id: number | null
  notes: string
  sub_account_email?: string
  parent_key_id?: number | null
}

export interface ExchangeInfo {
  name: Exchange
  display_name: string
  icon: string
  support_rest: boolean
  support_ws: boolean
  need_passphrase: boolean
  need_wallet: boolean
  description: string
}

export interface PlaceOrderRequest {
  api_key_id: number
  market: 'spot' | 'futures'
  symbol: string
  side: OrderSide
  type: OrderType
  position_side: PositionSide
  price: string
  quantity: string
  stop_price: string
  leverage: number
  reduce_only: boolean
  time_in_force: string
}

export interface OrderResponse {
  order_id: string
  symbol: string
  side: OrderSide
  type: OrderType
  price: string
  quantity: string
  status: OrderStatus
  filled_qty: string
  avg_price: string
  created_time: number
}

export interface OpenOrder {
  exchange: Exchange
  api_key_id: number
  api_key_label: string
  order_id: string
  symbol: string
  side: OrderSide
  type: OrderType
  position_side: PositionSide
  price: string
  quantity: string
  filled_qty: string
  avg_price: string
  status: OrderStatus
  stop_price: string
  pnl: string
  fee: string
  fee_asset: string
  leverage: number
  reduce_only: boolean
  created_time: number
  updated_time: number

  market?: string
  category?: OrderCategory | ''
  is_algo?: boolean
  trigger_price?: string
  tp_trigger_price?: string
  sl_trigger_price?: string
  trigger_by?: string
  close_position?: boolean
  callback_rate?: string
  callback_spread?: string
  activate_price?: string
}

export type OrderCategory = 'normal' | 'take_profit' | 'stop_loss' | 'tp_sl' | 'trailing_stop' | 'trigger'

export const ORDER_CATEGORY_LABELS: Record<OrderCategory, string> = {
  normal: '普通',
  take_profit: '止盈',
  stop_loss: '止损',
  tp_sl: '止盈止损',
  trailing_stop: '追踪止损',
  trigger: '计划委托',
}

export interface Position {
  exchange: Exchange
  api_key_id: number
  api_key_label: string
  symbol: string
  side: PositionSide
  size: string
  entry_price: string
  mark_price: string
  liq_price: string
  unrealized_pnl: string
  realized_pnl: string
  leverage: number
  margin_type: string
  notional: string
  roe: string
}

export interface SpotAsset {
  exchange: Exchange
  api_key_id: number
  api_key_label: string
  asset: string
  free: string
  locked: string
  total: string
  usd_value: string
}

export interface FuturesAsset {
  exchange: Exchange
  api_key_id: number
  api_key_label: string
  asset: string
  wallet_balance: string
  unrealized_profit: string
  margin_balance: string
  available_balance: string
  used_margin: string
  total_equity: string
}

export interface FundingAsset {
  exchange: Exchange
  api_key_id: number
  api_key_label: string
  asset: string
  balance: string
  frozen: string
  total: string
  usd_value: string
}

export interface AccountAssetSummary {
  api_key_id: number
  api_key_label: string
  account_name: string
  exchange: Exchange
  spot_usd: number
  futures_usd: number
  funding_usd: number
  trading_usd: number
  trading_available_usd: number
  trading_locked_usd: number
  trading_holding_usd: number
  futures_available_usd: number
  futures_locked_usd: number
  futures_position_usd: number
  futures_notional_usd: number
  futures_position_count: number
  spot_available_usd: number
  spot_locked_usd: number
  spot_holding_usd: number
  unrealized_pnl: number
  total_usd: number
}

export type SyncMode = 'rest' | 'websocket' | 'fallback' | 'standby'

export interface KeySyncState {
  api_key_id: number
  label: string
  exchange: Exchange
  configured_mode: APIMode
  active_mode: SyncMode
  sync_enabled: boolean
  is_connected: boolean
  last_sync_time: string
  fallback_count: number
  error_msg: string
  group_key?: string
}

export interface SyncStatus {
  is_running: boolean
  last_sync_time: string
  rest_api_count: number
  ws_api_count: number
  fallback_count: number
  error_count: number
  interval_seconds: number
  key_states: KeySyncState[]
}

export interface SyncError {
  exchange: string
  api_key_label: string
  operation: string
  error: string
  timestamp: string
}

export interface ProxyConfig {
  id: number
  user_id: number
  label: string
  type: ProxyType
  host: string
  port: number
  username: string
  password: string
  ssr_method: string
  ssr_protocol: string
  ssr_obfs: string
  ssr_obfs_param: string
  ssr_protocol_param: string
  is_default: boolean
  is_active: boolean
  created_at: string
}

export interface CreateProxyRequest {
  user_id: number
  label: string
  type: ProxyType
  host: string
  port: number
  username: string
  password: string
  ssr_method: string
  ssr_protocol: string
  ssr_obfs: string
  ssr_obfs_param: string
  ssr_protocol_param: string
  is_default: boolean
}

export interface AppSettings {
  id: number
  user_id: number
  theme: 'dark' | 'light'
  language: string
  refresh_interval: number
  rest_api_refresh_interval: number
  reconciliation_interval: number
  hide_empty_exchanges: boolean
  excluded_stablecoins: string
  default_exchange: string
  default_proxy_id: number | null
  proxy_enabled: boolean
  created_at: string
  updated_at: string
}

export interface Order {
  id: number
  user_id: number
  api_key_id: number
  exchange: Exchange
  exchange_order_id: string
  symbol: string
  side: OrderSide
  type: OrderType
  position_side: PositionSide
  price: string
  quantity: string
  filled_qty: string
  avg_price: string
  status: OrderStatus
  stop_price: string
  pnl: string
  fee: string
  fee_asset: string
  leverage: number
  is_isolated: boolean
  reduce_only: boolean
  order_time: string
  update_time: string
}

export interface User {
  id: number
  username: string
  nickname: string
  role: string
  permission_overrides: string
  is_active: boolean
  last_login: string | null
  created_at: string
  updated_at?: string
}

export interface LoginRequest {
  username: string
  password: string
}

export interface LoginResponse {
  token: string
  user: User
  permissions: string[]
  expire_at: number
}

export interface Role {
  id: number
  name: string
  display_name: string
  description: string
  permissions: string
  is_system: boolean
  created_at: string
  updated_at: string
}

export interface PermissionOverrides {
  granted: string[]
  revoked: string[]
}

export const PERMISSIONS = {
  DASHBOARD_VIEW: 'dashboard:view',
  API_KEY_VIEW: 'api_key:view',
  API_KEY_CREATE: 'api_key:create',
  API_KEY_EDIT: 'api_key:edit',
  API_KEY_DELETE: 'api_key:delete',
  POSITION_VIEW: 'position:view',
  POSITION_CLOSE: 'position:close',
  TRADE_VIEW: 'trade:view',
  TRADE_EXECUTE: 'trade:execute',
  ORDER_VIEW: 'order:view',
  ORDER_CANCEL: 'order:cancel',
  SETTINGS_VIEW: 'settings:view',
  SETTINGS_MANAGE: 'settings:manage',
  USER_MANAGE: 'user:manage',
  PROXY_MANAGE: 'proxy:manage',
  LOG_VIEW: 'log:view',
  WEB3_VIEW: 'web3:view',
} as const

export type Permission = typeof PERMISSIONS[keyof typeof PERMISSIONS]

export const PERMISSION_LABELS: Record<string, string> = {
  'dashboard:view': '查看仪表盘',
  'api_key:view': '查看 API 密钥',
  'api_key:create': '创建 API 密钥',
  'api_key:edit': '编辑 API 密钥',
  'api_key:delete': '删除 API 密钥',
  'position:view': '查看持仓',
  'position:close': '快速平仓',
  'trade:view': '查看交易页',
  'trade:execute': '执行交易',
  'order:view': '查看订单',
  'order:cancel': '撤销订单',
  'settings:view': '查看设置',
  'settings:manage': '管理设置',
  'user:manage': '管理用户',
  'proxy:manage': '管理代理',
  'log:view': '查看日志',
  'web3:view': '查看Web3模块',
}

export const ROLE_OPTIONS = [
  { label: '超级管理员', value: 'admin' },
  { label: '操作员', value: 'operator' },
  { label: '观察者', value: 'viewer' },
]

export type AccountType = 'spot' | 'futures' | 'funding' | 'margin' | 'coin_futures'

export interface WithdrawOrderRequest {
  api_key_id: number
  coin: string
  address: string
  amount: string
  network: string
  address_tag: string
  wallet_type: number
  withdraw_type: string
}

export interface WithdrawResponse {
  withdraw_id: string
  tx_id: string
  coin: string
  amount: string
  network: string
  address: string
  status: string
}

export interface WithdrawRecord {
  withdraw_id: string
  tx_id: string
  coin: string
  network: string
  address: string
  address_tag: string
  amount: string
  fee: string
  status: string
  created_at: number
}

export interface WithdrawFeeInfo {
  coin: string
  network: string
  network_name: string
  fee: string
  min_amount: string
  max_amount: string
  withdraw_allow: boolean
  deposit_allow?: boolean
  need_tag?: boolean
}

export interface TransferOrderRequest {
  api_key_id: number
  coin: string
  amount: string
  from: AccountType
  to: AccountType
  transfer_type?: string
  sub_account?: string
}

export type SubAccountTransferDirection = 'sub_to_master' | 'master_to_sub'

export interface SubAccountTransferOrderRequest {
  sub_key_id: number
  direction: SubAccountTransferDirection
  coin: string
  amount: string
  from: AccountType
  to: AccountType
}

export interface SubMasterTransferPair {
  sub: APIKey
  master: APIKey
  sub_email: string
}

export interface SubMasterTransferSkipped {
  label: string
  reason: string
}

export interface TransferResponse {
  transfer_id: string
  coin: string
  amount: string
  from: string
  to: string
  status: string
}

export interface BatchOperationResult {
  api_key_id: number
  api_key_label: string
  exchange: string
  success: boolean
  message: string
}

export const ACCOUNT_TYPE_LABELS: Record<AccountType, string> = {
  spot: '现货账户',
  futures: 'U本位合约',
  funding: '资金账户',
  margin: '杠杆账户',
  coin_futures: '币本位合约',
}

export interface BatchCloseRequest {
  api_key_id: number
  symbol: string
  side: PositionSide
  quantity: string
  market: string
}

export interface MenuItem {
  label: string
  key: string
  icon?: any
  children?: MenuItem[]
}

export interface TabItem {
  name: string
  label: string
  icon?: any
}

export interface AssetAmount {
  asset: string
  amount: string
}

export interface PositionHistoryCycle {
  id: string
  symbol: string
  position_side: string
  direction: 'long' | 'short'
  status: 'closed' | 'open'
  incomplete: boolean
  start_qty: string
  open_time: number
  close_time: number
  last_trade_time: number
  open_qty: string
  close_qty: string
  max_qty: string
  current_qty: string
  avg_open_price: string
  avg_close_price: string
  realized_pnl: string
  settle_asset: string
  commission: string
  other_commissions: AssetAmount[]
  funding_fee: string
  funding_ambiguous: boolean
  net_pnl: string
  trade_count: number
  order_count: number
}

export interface FuturesHistoryState {
  api_key_id: number
  synced_from: number
  synced_until: number
  last_sync_at: number
  last_sync_error: string
  position_mode_hint: string
  syncing: boolean
}

export interface FuturesHistorySyncProgress {
  api_key_id: number
  stage: string
  message: string
  done: number
  total: number
}

export interface HistoryAccount {
  name: string
  exchange: string
  primaryId: number
}

export interface TradeDetailTarget {
  symbol: string
  orderId: string
}

export interface FuturesOrderDetail {
  symbol: string
  order_id: string
  client_order_id: string
  side: string
  position_side: string
  type: string
  orig_type: string
  status: string
  time_in_force: string
  price: string
  avg_price: string
  orig_qty: string
  executed_qty: string
  cum_quote: string
  stop_price: string
  reduce_only: boolean
  close_position: boolean
  working_type: string
  price_protect: boolean
  activate_price: string
  price_rate: string
  price_match: string
  self_trade_prevention_mode: string
  good_till_date: number
  time: number
  update_time: number
}

export interface OrderTradeRow {
  trade_id: number
  time: number
  side: string
  position_side: string
  price: string
  qty: string
  quote_qty: string
  realized_pnl: string
  commission: string
  commission_asset: string
  maker: boolean
}

export interface HistoryOrderStat {
  trade_count: number
  trade_qty: string
  realized_pnl: string
  commissions: AssetAmount[]
  complete: boolean
}

export interface OrderTradeDetail {
  api_key_id: number
  symbol: string
  order_id: string
  order: FuturesOrderDetail | null
  order_error: string
  local_order: Order | null
  trades: OrderTradeRow[]
  trade_source: string
  trade_error: string
  total_qty: string
  total_quote: string
  avg_price: string
  realized_pnl: string
  commissions: AssetAmount[]
  maker_count: number
  taker_count: number
  first_time: number
  last_time: number
}

export interface FeeAmounts {
  commission: string
  rebate: string
  net_commission: string
  funding_received: string
  funding_paid: string
  funding_net: string
  commission_count: number
  funding_count: number
  rebate_count: number
}

export interface FeeAssetTotal extends FeeAmounts {
  asset: string
  price_usdt: string
}

export interface FeeGroupRow extends FeeAmounts {
  key: string
  asset: string
}

export interface FeeTypeRow {
  income_type: string
  category: string
  asset: string
  count: number
  total: string
}

export interface FeeUsdtEstimate {
  commission: string
  rebate: string
  net_commission: string
  funding_net: string
  complete: boolean
  missing_assets: string[]
  only_usdt: boolean
  price_time: number
}

export interface FeeSummaryResult {
  state: FuturesHistoryState
  from_ms: number
  to_ms: number
  covered_from: number
  covered_to: number
  start_incomplete: boolean
  end_cut: boolean
  income_count: number
  totals: FeeAssetTotal[]
  estimate: FeeUsdtEstimate
  by_symbol: FeeGroupRow[]
  by_day: FeeGroupRow[]
  by_type: FeeTypeRow[]
}
