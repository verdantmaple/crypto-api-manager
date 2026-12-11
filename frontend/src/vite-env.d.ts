/// <reference types="vite/client" />

declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<{}, {}, any>
  export default component
}

interface Window {
  go: {
    services: {
      AuthService: {
        Login: (req: any) => Promise<any>
        Register: (req: any) => Promise<any>
        ValidateToken: (token: string) => Promise<any>
        ChangePassword: (userId: number, oldPwd: string, newPwd: string) => Promise<void>
        HasAdminUser: () => Promise<boolean>
        GetUserCount: () => Promise<number>
      }
      APIKeyService: {
        Create: (req: any) => Promise<any>
        List: (userId: number) => Promise<any[]>
        ListByExchange: (userId: number, exchange: string) => Promise<any[]>
        Update: (id: number, req: any) => Promise<any>
        Delete: (id: number) => Promise<void>
        ToggleActive: (id: number) => Promise<any>
        GetExchangesWithKeys: (userId: number) => Promise<string[]>
      }
      SettingsService: {
        GetSettings: (userId: number) => Promise<any>
        UpdateSettings: (userId: number, updates: any) => Promise<any>
        GetExcludedStablecoins: (userId: number) => Promise<string[]>
      }
      ProxyService: {
        Create: (req: any) => Promise<any>
        List: (userId: number) => Promise<any[]>
        Update: (id: number, req: any) => Promise<any>
        Delete: (id: number) => Promise<void>
        TestConnection: (id: number) => Promise<[boolean, string]>
      }
      ExchangeService: {
        GetSupportedExchanges: () => Promise<any[]>
        GetAllPositions: (userId: number) => Promise<any[]>
        GetAllBalances: (userId: number) => Promise<any[]>
      }
    }
  }
}
