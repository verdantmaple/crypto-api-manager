package proxymanager

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"github.com/crypto-manager/internal/models"
	"golang.org/x/net/proxy"
)

type Manager struct {
	mu        sync.RWMutex
	proxies   map[uint]*models.ProxyConfig
	transport map[uint]*http.Transport
}

func NewManager() *Manager {
	return &Manager{
		proxies:   make(map[uint]*models.ProxyConfig),
		transport: make(map[uint]*http.Transport),
	}
}

func (m *Manager) SetProxy(pc *models.ProxyConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxies[pc.ID] = pc
	delete(m.transport, pc.ID)
}

func (m *Manager) RemoveProxy(id uint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.proxies, id)
	delete(m.transport, id)
}

func (m *Manager) GetTransport(proxyID uint) (*http.Transport, error) {
	m.mu.RLock()
	if t, ok := m.transport[proxyID]; ok {
		m.mu.RUnlock()
		return t, nil
	}
	pc, ok := m.proxies[proxyID]
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("proxy %d not found", proxyID)
	}

	t, err := m.createTransport(pc)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.transport[proxyID] = t
	m.mu.Unlock()

	return t, nil
}

func (m *Manager) GetHTTPClient(proxyID *uint) (*http.Client, error) {
	if proxyID == nil {
		return &http.Client{}, nil
	}

	transport, err := m.GetTransport(*proxyID)
	if err != nil {
		return nil, err
	}

	return &http.Client{Transport: transport}, nil
}

func (m *Manager) GetProxyURL(proxyID uint) (string, error) {
	m.mu.RLock()
	pc, ok := m.proxies[proxyID]
	m.mu.RUnlock()

	if !ok {
		return "", fmt.Errorf("proxy %d not found", proxyID)
	}

	switch pc.Type {
	case models.ProxyTypeHTTP, models.ProxyTypeHTTPS:
		if pc.Username != "" {
			return fmt.Sprintf("http://%s:%s@%s:%d", pc.Username, pc.Password, pc.Host, pc.Port), nil
		}
		return fmt.Sprintf("http://%s:%d", pc.Host, pc.Port), nil
	case models.ProxyTypeSOCKS5:
		if pc.Username != "" {
			return fmt.Sprintf("socks5://%s:%s@%s:%d", pc.Username, pc.Password, pc.Host, pc.Port), nil
		}
		return fmt.Sprintf("socks5://%s:%d", pc.Host, pc.Port), nil
	default:
		return "", fmt.Errorf("unsupported proxy type: %s", pc.Type)
	}
}

func (m *Manager) GetWebViewProxyArgs(proxyID uint) (string, error) {
	m.mu.RLock()
	pc, ok := m.proxies[proxyID]
	m.mu.RUnlock()

	if !ok {
		return "", fmt.Errorf("proxy %d not found", proxyID)
	}

	switch pc.Type {
	case models.ProxyTypeHTTP, models.ProxyTypeHTTPS:

		return fmt.Sprintf("--proxy-server=http://%s:%d", pc.Host, pc.Port), nil
	case models.ProxyTypeSOCKS5:
		return fmt.Sprintf("--proxy-server=socks5://%s:%d", pc.Host, pc.Port), nil
	case models.ProxyTypeSSR:

		return "", fmt.Errorf("SSR proxy is not supported for WebView")
	default:
		return "", fmt.Errorf("unsupported proxy type for WebView: %s", pc.Type)
	}
}

func (m *Manager) createTransport(pc *models.ProxyConfig) (*http.Transport, error) {
	switch pc.Type {
	case models.ProxyTypeHTTP, models.ProxyTypeHTTPS:
		proxyURLStr := fmt.Sprintf("http://%s:%d", pc.Host, pc.Port)
		if pc.Username != "" {
			proxyURLStr = fmt.Sprintf("http://%s:%s@%s:%d", pc.Username, pc.Password, pc.Host, pc.Port)
		}
		proxyURL, err := url.Parse(proxyURLStr)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", err)
		}
		return &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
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
			return nil, fmt.Errorf("failed to create SOCKS5 dialer: %w", err)
		}
		return &http.Transport{
			Dial: dialer.Dial,
		}, nil

	default:
		return &http.Transport{}, nil
	}
}
