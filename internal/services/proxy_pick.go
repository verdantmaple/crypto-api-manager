package services

import (
	"errors"

	"github.com/crypto-manager/internal/models"
)

func pickProxyForKey(proxies []models.ProxyConfig, boundID *uint, globalProxyOn, useProxy bool) (*models.ProxyConfig, error) {

	if !globalProxyOn && !useProxy {
		return nil, nil
	}

	if boundID != nil {
		for i := range proxies {
			if proxies[i].ID == *boundID {
				return &proxies[i], nil
			}
		}

	}

	for i := range proxies {
		if proxies[i].IsDefault && proxies[i].IsActive {
			return &proxies[i], nil
		}
	}

	for i := range proxies {
		if proxies[i].IsActive {
			return &proxies[i], nil
		}
	}

	if globalProxyOn {
		return nil, errors.New("已启用全局代理,但没有可用的代理配置,请先在 设置-代理设置 中添加代理")
	}
	return nil, errors.New("已勾选'使用代理',但没有可用的代理配置,请先在 设置-代理设置 中添加代理,或关闭'使用代理'")
}
