package services

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"golang.org/x/net/proxy"
)

type ProxyService struct{}

func NewProxyService() *ProxyService {
	return &ProxyService{}
}

type CreateProxyRequest struct {
	UserID           uint             `json:"user_id"`
	Label            string           `json:"label"`
	Type             models.ProxyType `json:"type"`
	Host             string           `json:"host"`
	Port             int              `json:"port"`
	Username         string           `json:"username"`
	Password         string           `json:"password"`
	SSRMethod        string           `json:"ssr_method"`
	SSRProtocol      string           `json:"ssr_protocol"`
	SSRObfs          string           `json:"ssr_obfs"`
	SSRObfsParam     string           `json:"ssr_obfs_param"`
	SSRProtocolParam string           `json:"ssr_protocol_param"`
	IsDefault        bool             `json:"is_default"`
}

func (s *ProxyService) Create(req CreateProxyRequest) (*models.ProxyConfig, error) {
	if req.Label == "" {
		return nil, errors.New("标签不能为空")
	}
	if req.Host == "" {
		return nil, errors.New("代理地址不能为空")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return nil, errors.New("端口号无效")
	}

	proxyConfig := models.ProxyConfig{
		UserID:           req.UserID,
		Label:            req.Label,
		Type:             req.Type,
		Host:             req.Host,
		Port:             req.Port,
		Username:         req.Username,
		Password:         req.Password,
		SSRMethod:        req.SSRMethod,
		SSRProtocol:      req.SSRProtocol,
		SSRObfs:          req.SSRObfs,
		SSRObfsParam:     req.SSRObfsParam,
		SSRProtocolParam: req.SSRProtocolParam,
		IsDefault:        req.IsDefault,
		IsActive:         true,
	}

	if req.IsDefault {
		database.GetDB().Model(&models.ProxyConfig{}).Where("user_id = ? AND is_default = ?", req.UserID, true).Update("is_default", false)
	}

	result := database.GetDB().Create(&proxyConfig)
	if result.Error != nil {
		return nil, errors.New("保存代理配置失败")
	}

	return &proxyConfig, nil
}

func (s *ProxyService) List(userID uint) ([]models.ProxyConfig, error) {
	var proxies []models.ProxyConfig
	result := database.GetDB().Where("user_id = ?", userID).Order("is_default DESC, created_at DESC").Find(&proxies)
	if result.Error != nil {
		return nil, result.Error
	}
	return proxies, nil
}

func (s *ProxyService) Update(id uint, req CreateProxyRequest) (*models.ProxyConfig, error) {
	var proxyConfig models.ProxyConfig
	result := database.GetDB().First(&proxyConfig, id)
	if result.Error != nil {
		return nil, errors.New("代理配置不存在")
	}

	proxyConfig.Label = req.Label
	proxyConfig.Type = req.Type
	proxyConfig.Host = req.Host
	proxyConfig.Port = req.Port
	proxyConfig.Username = req.Username
	proxyConfig.Password = req.Password
	proxyConfig.SSRMethod = req.SSRMethod
	proxyConfig.SSRProtocol = req.SSRProtocol
	proxyConfig.SSRObfs = req.SSRObfs
	proxyConfig.SSRObfsParam = req.SSRObfsParam
	proxyConfig.SSRProtocolParam = req.SSRProtocolParam

	if req.IsDefault {
		database.GetDB().Model(&models.ProxyConfig{}).Where("user_id = ? AND is_default = ? AND id != ?", req.UserID, true, id).Update("is_default", false)
	}
	proxyConfig.IsDefault = req.IsDefault

	database.GetDB().Save(&proxyConfig)
	return &proxyConfig, nil
}

func (s *ProxyService) Delete(id uint) error {
	result := database.GetDB().Delete(&models.ProxyConfig{}, id)
	if result.Error != nil {
		return errors.New("删除代理配置失败")
	}
	return nil
}

func (s *ProxyService) GetDefault(userID uint) (*models.ProxyConfig, error) {
	var proxyConfig models.ProxyConfig
	result := database.GetDB().Where("user_id = ? AND is_default = ? AND is_active = ?", userID, true, true).First(&proxyConfig)
	if result.Error != nil {
		return nil, nil
	}
	return &proxyConfig, nil
}

func (s *ProxyService) TestConnection(id uint) (bool, string, error) {
	var proxyConfig models.ProxyConfig
	result := database.GetDB().First(&proxyConfig, id)
	if result.Error != nil {
		return false, "", errors.New("代理配置不存在")
	}

	return s.TestProxyDirect(&proxyConfig)
}

func (s *ProxyService) TestConfig(req CreateProxyRequest) (bool, string, error) {
	if req.Host == "" {
		return false, "", errors.New("代理地址不能为空")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return false, "", errors.New("端口号无效")
	}

	pc := models.ProxyConfig{
		Type:     req.Type,
		Host:     req.Host,
		Port:     req.Port,
		Username: req.Username,
		Password: req.Password,
	}
	return s.TestProxyDirect(&pc)
}

func (s *ProxyService) TestProxyDirect(pc *models.ProxyConfig) (bool, string, error) {
	testURL := "https://api.binance.com/api/v3/ping"
	timeout := 10 * time.Second

	switch pc.Type {
	case models.ProxyTypeHTTP, models.ProxyTypeHTTPS:
		return s.testHTTPProxy(pc, testURL, timeout)
	case models.ProxyTypeSOCKS5:
		return s.testSOCKS5Proxy(pc, testURL, timeout)
	case models.ProxyTypeSSR:
		return false, "SSR 代理测试暂未实现", nil
	default:
		return false, "", errors.New("不支持的代理类型")
	}
}

func (s *ProxyService) testHTTPProxy(pc *models.ProxyConfig, testURL string, timeout time.Duration) (bool, string, error) {
	proxyURL := fmt.Sprintf("http://%s:%d", pc.Host, pc.Port)
	if pc.Username != "" {
		proxyURL = fmt.Sprintf("http://%s:%s@%s:%d", pc.Username, pc.Password, pc.Host, pc.Port)
	}

	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return false, "", errors.New("代理地址格式错误")
	}

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(parsedURL),
		},
		Timeout: timeout,
	}

	start := time.Now()
	resp, err := client.Get(testURL)
	elapsed := time.Since(start)

	if err != nil {
		return false, fmt.Sprintf("连接失败: %v", err), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		return true, buildTestSuccessMessage(client, elapsed), nil
	}
	return false, fmt.Sprintf("连接失败, HTTP状态码: %d", resp.StatusCode), nil
}

func (s *ProxyService) testSOCKS5Proxy(pc *models.ProxyConfig, testURL string, timeout time.Duration) (bool, string, error) {
	addr := fmt.Sprintf("%s:%d", pc.Host, pc.Port)
	var auth *proxy.Auth
	if pc.Username != "" {
		auth = &proxy.Auth{
			User:     pc.Username,
			Password: pc.Password,
		}
	}

	dialer, err := proxy.SOCKS5("tcp", addr, auth, &net.Dialer{Timeout: timeout})
	if err != nil {
		return false, fmt.Sprintf("创建 SOCKS5 代理失败: %v", err), nil
	}

	client := &http.Client{
		Transport: &http.Transport{
			Dial: dialer.Dial,
		},
		Timeout: timeout,
	}

	start := time.Now()
	resp, err := client.Get(testURL)
	elapsed := time.Since(start)

	if err != nil {
		return false, fmt.Sprintf("连接失败: %v", err), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		return true, buildTestSuccessMessage(client, elapsed), nil
	}
	return false, fmt.Sprintf("连接失败, HTTP状态码: %d", resp.StatusCode), nil
}

func buildTestSuccessMessage(client *http.Client, elapsed time.Duration) string {
	msg := fmt.Sprintf("连接成功, 延迟: %dms", elapsed.Milliseconds())
	if ip := fetchExitIP(client); ip != "" {
		msg += fmt.Sprintf(", 出口IP: %s", ip)
	}
	return msg
}

func fetchExitIP(client *http.Client) string {
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return ""
	}
	ip := strings.TrimSpace(string(body))

	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

func (s *ProxyService) GetHTTPTransport(pc *models.ProxyConfig) (*http.Transport, error) {
	if pc == nil {
		return &http.Transport{}, nil
	}

	switch pc.Type {
	case models.ProxyTypeHTTP, models.ProxyTypeHTTPS:
		proxyURL := fmt.Sprintf("http://%s:%d", pc.Host, pc.Port)
		if pc.Username != "" {
			proxyURL = fmt.Sprintf("http://%s:%s@%s:%d", pc.Username, pc.Password, pc.Host, pc.Port)
		}
		parsedURL, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		return &http.Transport{
			Proxy: http.ProxyURL(parsedURL),
		}, nil

	case models.ProxyTypeSOCKS5:
		addr := fmt.Sprintf("%s:%d", pc.Host, pc.Port)
		var auth *proxy.Auth
		if pc.Username != "" {
			auth = &proxy.Auth{
				User:     pc.Username,
				Password: pc.Password,
			}
		}
		dialer, err := proxy.SOCKS5("tcp", addr, auth, proxy.Direct)
		if err != nil {
			return nil, err
		}
		return &http.Transport{
			Dial: dialer.Dial,
		}, nil

	default:
		return &http.Transport{}, nil
	}
}
