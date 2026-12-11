import type { LocaleMessages } from './zh-CN'

const enUS: LocaleMessages = {
  lang: {
    zhCN: '中文',
    enUS: 'English',
    label: 'Language',
    switchTip: 'Switch UI language',
  },

  common: {
    cancel: 'Cancel',
    confirm: 'Confirm',
    close: 'Close',
    user: 'User',
  },

  menu: {
    dashboard: 'Dashboard',
    apiManagement: 'API Management',
    subAccountApi: 'Sub-account API',
    exchangeWallet: 'DEX Wallet',
    positions: 'Positions & Orders',
    trading: 'Trading',
    orders: 'Order Query',
    web3: 'Web3',
    cexWallet: 'CEX Wallet',
    settings: 'Settings',
    logs: 'Logs',
    unlock: 'Unlock Vault',
    login: 'Login',
  },

  header: {
    proxyOnTip: 'Global proxy is ON (all exchange requests go through the proxy). Click to turn off',
    proxyOffTip: 'Global proxy is OFF. Click to turn on',
    noProxyTitle: 'No proxy available',
    noProxyContent:
      'No proxy server is configured yet. Please add one under "Settings - Proxy Settings" first, then enable the global proxy.',
    goAdd: 'Add proxy',
    proxyEnabledMsg: 'Global proxy enabled. All exchange requests will go through the proxy',
    proxyEnableFailed: 'Failed to enable proxy',
    proxyDisabledMsg: 'Global proxy disabled',
    proxyDisableFailed: 'Failed to disable proxy',
    toLight: 'Switch to light mode',
    toDark: 'Switch to dark mode',
    notifications: 'Notifications',
    lockAndExit: 'Lock & Exit',
    minimize: 'Minimize',
    restore: 'Restore',
    maximize: 'Maximize',
  },

  layout: {
    passwordMismatchTitle: 'Password may be wrong',
  },

  unlock: {
    subtitleFirst: 'First use · Set your password',
    subtitle: 'Enter your password',
    firstTimeAlert:
      'This password encrypts and decrypts your saved API keys (12+ characters recommended). You only need to enter it each time you open the app. It exists only in your memory: if you forget it, encrypted data cannot be recovered.',
    normalAlert:
      'The app does not check whether the password is correct: a wrong password still lets you in, but saved API keys cannot be decrypted (a banner will warn you at the top). In that case do not add keys; reopen the app and enter the correct password.',
    password: 'Password',
    passwordPlaceholder: 'Enter password',
    passwordRequired: 'Please enter the password',
    submitFirst: 'Set & Enter',
    submit: 'Enter',
    enterFailed: 'Failed to enter',
  },

  settings: {
    languageHint:
      'Affects UI text only, takes effect immediately and is saved on this computer. Some pages are still being translated and show Chinese for now',
  },
}

export default enUS
