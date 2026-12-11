const zhCN = {
  lang: {
    zhCN: '中文',
    enUS: 'English',
    label: '界面语言',
    switchTip: '切换界面语言',
  },

  common: {
    cancel: '取消',
    confirm: '确认',
    close: '关闭',
    user: '用户',
  },

  menu: {
    dashboard: '仪表盘',
    apiManagement: 'API 管理',
    subAccountApi: '子账户 API',
    exchangeWallet: 'DEX钱包',
    positions: '持仓与委托',
    trading: '交易',
    orders: '订单查询',
    web3: 'Web3',
    cexWallet: 'CEX钱包',
    settings: '设置',
    logs: '日志',
    unlock: '解锁保险库',
    login: '登录',
  },

  header: {
    proxyOnTip: '全局代理已启用(所有交易所请求走代理),点击关闭',
    proxyOffTip: '全局代理已关闭,点击启用',
    noProxyTitle: '无可用代理',
    noProxyContent: '还没有配置代理服务器,请先在「设置 - 代理设置」中添加代理,再启用全局代理。',
    goAdd: '去添加',
    proxyEnabledMsg: '全局代理已启用,所有交易所请求将走代理',
    proxyEnableFailed: '启用代理失败',
    proxyDisabledMsg: '全局代理已关闭',
    proxyDisableFailed: '关闭代理失败',
    toLight: '切换到浅色模式',
    toDark: '切换到深色模式',
    notifications: '通知',
    lockAndExit: '锁定并退出',
    minimize: '最小化',
    restore: '还原',
    maximize: '最大化',
  },

  layout: {
    passwordMismatchTitle: '密码可能输错',
  },

  unlock: {
    subtitleFirst: '首次使用 · 设置你的密码',
    subtitle: '输入密码进入',
    firstTimeAlert:
      '这个密码用来加解密你保存的 API 密钥（建议 12 位以上）。以后每次打开软件只需输入它。它只存在于你的记忆中，忘记后已加密的数据无法恢复，请务必牢记。',
    normalAlert:
      '软件不校验密码对错：输错也会进入，但已保存的 API 密钥将无法解密（顶部会提示），此时不要新增 Key，重新打开软件输入正确密码即可。',
    password: '密码',
    passwordPlaceholder: '请输入密码',
    passwordRequired: '请输入密码',
    submitFirst: '设置并进入',
    submit: '进入',
    enterFailed: '进入失败',
  },

  settings: {
    languageHint: '只影响界面文字,立即生效,保存在本机;部分页面仍在翻译中,暂时显示中文',
  },
}

export default zhCN

type DeepString<T> = { [K in keyof T]: T[K] extends string ? string : DeepString<T[K]> }
export type LocaleMessages = DeepString<typeof zhCN>
