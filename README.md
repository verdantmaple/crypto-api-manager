# Crypto API Manager

一个本地运行的桌面工具，用来集中管理多个交易所账户的 API Key（交易所发给你的程序访问凭证），实时查看各账户的持仓、委托和资产，并管理币安子账户的 API Key 与 IP 白名单（只允许指定 IP 使用这把 Key 的名单）。

所有数据只存在你自己的电脑上，API 密钥用你设定的启动密码加密保存，不上传到任何服务器。

> English: A local desktop app to manage exchange API keys for multiple accounts, view positions / orders / balances in real time, and manage Binance sub-account API keys and IP whitelists. Everything stays on your machine; keys are encrypted with your master password. UI language: Chinese (default) or English (shell only for now).

## 截图

> 截图里的账户、UID、邮箱、IP、Key、持仓和金额都是演示用的模拟数据，不对应任何真实账户。

**API 管理**：主账户与子账户归组显示，UID、Key 类型、各账户资产一目了然

![API 管理](docs/screenshots/api-management.png)

**持仓与委托**：按账户查看合约持仓，标出没有止损的仓位

![持仓与委托](docs/screenshots/positions.png)

**子账户 API**：查看子账户的 API Key、权限和 IP 白名单

![子账户 API](docs/screenshots/sub-account-api.png)

**仪表盘**

![仪表盘](docs/screenshots/dashboard.png)

## 功能

| 页面 | 能做什么 |
|---|---|
| 仪表盘 | 全部账户的持仓数量、未实现盈亏、持仓价值、现货资产汇总 |
| API 管理 | 添加 / 编辑 / 删除 / 验证 API Key；主账户与子账户归组显示；查询币安账号 UID（币安给每个账户分配的数字编号）；查看限频（交易所对请求频率的限制）用量；提币、划转；右键复制完整密钥（每次都要输启动密码） |
| 子账户 API | 用币安主账户的 Key 查看、创建、删除子账户的 API Key，修改 IP 白名单（单个或批量），给 IP 起名字 |
| 持仓与委托 | 各账户合约持仓、当前委托、条件单（止盈止损等）、历史持仓、历史委托、成交明细、手续费统计、批量设置保证金模式与杠杆 |
| 交易 | 手动下单 |
| 订单查询 | 查询历史订单 |
| DEX钱包 | 提币与记录 |
| 设置 | 主题、界面语言、数据刷新间隔、同步币安时间、代理设置、修改启动密码 |
| 日志 | 操作日志（你做了什么）和运行日志（软件自动做了什么） |

支持的交易所：币安（Binance，功能最全）、OKX、Hyperliquid。

数据刷新方式：

- REST（普通 HTTP 接口，按固定间隔查询）：默认 10 秒一次，最低 3 秒，可在设置里改。
- WS（WebSocket 推送连接，交易所有变化时主动推送）：币安账户自动连账户推送，持仓和委托变化实时显示。

## 安全说明

- **启动密码**：第一次打开时设置。它通过 Argon2id（一种专门用来从密码派生密钥的算法，故意算得慢，防暴力破解）派生出加密密钥，只留在内存里，不写进任何文件。**忘了就无法解密已保存的 Key**，只能删库重来。
- **API 密钥**：用 AES-256-GCM（常用的对称加密算法）加密后存进本地 SQLite 数据库（`data/crypto_manager.db`）。
- **日志**：写入前会去掉 Key、签名、listenKey（币安账户推送凭证）、代理密码。
- **建议**：给 API Key 只开需要的权限，并绑定 IP 白名单；不需要提现就不要开提币权限。

## 从源码构建

需要：

- Go 1.25+
- Node.js 20+（前端构建）
- [Wails v3](https://v3alpha.wails.io/)（Go 写桌面程序的框架，本项目用 v3 alpha）命令行：`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`
- Linux 上还需要 GTK3 和 WebKit2GTK 开发库（Windows、macOS 不需要）

获取代码并安装前端依赖：

```bash
git clone https://github.com/verdantmaple/crypto-api-manager.git
cd crypto-api-manager/frontend && npm ci && cd ..
```

开发模式（改代码自动重载）：

```bash
wails3 dev -config ./build/config.yml
```

打包当前系统的版本：

```bash
wails3 task build
```

在 Linux 上交叉编译 Windows 版（不需要 GTK）：

```bash
cd frontend && npm ci && npm run build && cd ..
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -trimpath -ldflags="-w -s -H windowsgui" -o bin/crypto-manager.exe .
```

运行时 `config.yaml` 要放在程序旁边（程序依次在当前目录、exe 所在目录、exe 上一级目录查找）。数据库和日志默认放在 `config.yaml` 所在目录下的 `data/`、`logs/`。

改了 Go 服务的方法后，要重新生成前端调用后端用的 TypeScript 绑定：

```bash
wails3 generate bindings -clean=true -ts -d frontend/bindings
```

## 项目结构

```
main.go                  程序入口:初始化数据库、注册各个服务、创建窗口和托盘
config.yaml              配置文件(数据库路径、日志、默认设置)
internal/
  models/                数据结构(数据库表、前后端传的数据)
  services/              业务逻辑,前端通过 Wails 绑定直接调用
  exchanges/             交易所适配器:binance/、okx/、hyperliquid/
  crypto/                启动密码派生密钥、字段加解密
  database/              SQLite 初始化与自动建表
  proxy/                 代理(HTTP / SOCKS5)
  runtimelog/            运行日志(写文件、脱敏、推给前端)
frontend/
  src/views/             各个页面
  src/components/        弹窗和页面里的组件
  src/stores/            Pinia(Vue 的状态管理库)数据仓库
  src/locales/           界面文字表(中文 / English)
  bindings/              Wails 自动生成的后端调用代码,不要手改
build/                   各平台打包配置和图标
docs/screenshots/        README 里的截图(模拟数据)
```

## 界面语言

顶部栏的「文/A」按钮、设置 → 通用设置、解锁页底部都能切换中文 / English，默认中文。目前侧边栏、顶部栏、页面标题、解锁页已翻译，各页面正文还是中文。欢迎补充翻译：文字放在 `frontend/src/locales/zh-CN.ts` 和 `frontend/src/locales/en-US.ts`。

## 免责声明

本软件按「原样」提供，不保证没有错误。用它下单、提币、划转造成的任何损失由使用者自己承担。使用前请先用小额资金或只读 Key 熟悉功能。

## 许可证

[MIT](LICENSE)
