package main

import (
	"crypto/rand"
	"embed"
	_ "embed"
	"encoding/hex"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/crypto-manager/internal/config"
	appCrypto "github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"github.com/crypto-manager/internal/runtimelog"
	"github.com/crypto-manager/internal/services"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/tray.png
var trayIcon []byte

func ensureJWTSecret(dbPath string) (string, error) {
	secretPath := filepath.Join(filepath.Dir(dbPath), "app.secret")
	if data, err := os.ReadFile(secretPath); err == nil {
		if s := strings.TrimSpace(string(data)); len(s) >= 32 {
			return s, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	if err := os.WriteFile(secretPath, []byte(secret), 0600); err != nil {
		return "", err
	}
	slog.Info("Generated new JWT secret", "path", secretPath)
	return secret, nil
}

func locateConfigFile() (string, error) {
	const name = "config.yaml"
	candidates := []string{"."}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, exeDir, filepath.Dir(exeDir))
	}
	for _, dir := range candidates {
		full := filepath.Join(dir, name)
		if _, err := os.Stat(full); err == nil {
			if dir != "." {
				if err := os.Chdir(dir); err != nil {
					return "", err
				}
			}
			return name, nil
		}
	}
	return "", os.ErrNotExist
}

func main() {

	cfgPath, err := locateConfigFile()
	if err != nil {
		log.Fatalf("Failed to find config.yaml (looked in current dir, exe dir and its parent): %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	if err := runtimelog.Setup(cfg.Logging.File, cfg.Logging.Level, cfg.Logging.MaxSizeMB, cfg.Logging.MaxBackups, cfg.Logging.MaxAgeDays); err != nil {
		runtimelog.Addf(runtimelog.Warning, runtimelog.ModuleSystem, "", "", "日志文件打不开,本次只在界面显示: %v", err)
	}
	runtimelog.Addf(runtimelog.Info, runtimelog.ModuleSystem, "", "", "软件启动,版本 %s", cfg.App.Version)
	slog.Info("Starting Crypto API Manager", "version", cfg.App.Version)

	if err := database.Initialize(cfg.Database.Path); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer database.Close()

	jwtSecret, err := ensureJWTSecret(cfg.Database.Path)
	if err != nil {
		log.Fatalf("Failed to initialize JWT secret: %v", err)
	}
	config.Update(func(c *config.Config) { c.Security.JWTSecret = jwtSecret })

	aesCrypto := appCrypto.NewLockedAESCrypto()

	authService := services.NewAuthService()
	authService.SetCrypto(aesCrypto)
	vaultService := services.NewVaultService(aesCrypto, cfg.Security.EncryptionKey)
	apiKeyService := services.NewAPIKeyService(aesCrypto)
	settingsService := services.NewSettingsService()
	proxyService := services.NewProxyService()

	exchangeService := services.NewExchangeService(apiKeyService, proxyService, settingsService)
	dataSyncManager := services.NewDataSyncManager(exchangeService, settingsService, apiKeyService)
	permissionService := services.NewPermissionService()
	assetService := services.NewAssetService(exchangeService, apiKeyService)
	operationLogService := services.NewOperationLogService()
	runtimeLogService := services.NewRuntimeLogService(dataSyncManager)

	subAccountAPIService := services.NewSubAccountAPIService(exchangeService, apiKeyService, vaultService, operationLogService)

	futuresHistoryService := services.NewFuturesHistoryService(exchangeService, apiKeyService)

	timeSyncService := services.NewTimeSyncService(exchangeService, settingsService, dataSyncManager)

	marginModeService := services.NewMarginModeService(exchangeService, apiKeyService)

	credentialCopyService := services.NewCredentialCopyService(apiKeyService, vaultService, operationLogService)

	if err := permissionService.SeedRoles(); err != nil {
		slog.Error("Failed to seed roles", "error", err)
	}

	app := application.New(application.Options{
		Name:        cfg.App.Name,
		Description: "Cryptocurrency Exchange API Management Tool",
		Services: []application.Service{
			application.NewService(authService),
			application.NewService(vaultService),
			application.NewService(apiKeyService),
			application.NewService(settingsService),
			application.NewService(proxyService),
			application.NewService(exchangeService),
			application.NewService(dataSyncManager),
			application.NewService(permissionService),
			application.NewService(assetService),
			application.NewService(operationLogService),
			application.NewService(runtimeLogService),
			application.NewService(subAccountAPIService),
			application.NewService(credentialCopyService),
			application.NewService(futuresHistoryService),
			application.NewService(timeSyncService),
			application.NewService(marginModeService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{

			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})

	dataSyncManager.SetApp(app)

	runtimelog.SetEmitter(func(batch []models.RuntimeLogEntry) {
		app.Event.Emit(services.EventRuntimeLog, batch)
	})

	futuresHistoryService.SetApp(app)
	marginModeService.SetApp(app)
	credentialCopyService.SetApp(app)

	backgroundType := application.BackgroundTypeTransparent
	backgroundColour := application.NewRGB(0, 0, 0)
	windowsOptions := application.WindowsWindow{
		Theme: application.SystemDefault,
	}

	if runtime.GOOS == "windows" {
		backgroundType = application.BackgroundTypeSolid
		backgroundColour = application.NewRGB(245, 247, 250)
		windowsOptions.DisableFramelessWindowDecorations = true
		windowsOptions.ResizeDebounceMS = 16
	}

	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Crypto API Manager",
		Width:            1680,
		Height:           1060,
		MinWidth:         1280,
		MinHeight:        860,
		Frameless:        true,
		BackgroundType:   backgroundType,
		BackgroundColour: backgroundColour,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		Windows: windowsOptions,
		URL:     "/",
	})

	showMainWindow := func() {
		mainWindow.Show()
		mainWindow.UnMinimise()
		mainWindow.Focus()
	}

	mainWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		mainWindow.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Crypto API Manager")
	trayMenu := app.NewMenu()
	trayMenu.Add("显示主窗口").OnClick(func(_ *application.Context) { showMainWindow() })
	trayMenu.AddSeparator()
	trayMenu.Add("退出").OnClick(func(_ *application.Context) {

		tray.Destroy()
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	tray.OnClick(showMainWindow)
	tray.OnDoubleClick(showMainWindow)

	slog.Info("Application ready", "window", "1680x1060 frameless", "tray", true)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
