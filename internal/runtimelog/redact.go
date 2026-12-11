package runtimelog

import "regexp"

var (
	wsURLPattern = regexp.MustCompile(`(?i)\b(wss?://)(?:[^\s"'/@]*@)?([^\s"'/?]+)[^\s"']*`)

	urlPattern = regexp.MustCompile(`(?i)\b((?:https?|socks5h?)://)(?:[^\s"'/@]*@)?([^\s"'?]+)(?:\?[^\s"']*)?`)

	wsPathPattern = regexp.MustCompile(`(?i)\b(https?://[^\s"']*?/ws/)[^\s"']+`)

	paramPattern = regexp.MustCompile(`(?i)(["']?(?:signature|listenkey|api[_-]?key|secret(?:[_-]?key)?|passphrase|password|private[_-]?key|token|X-MBX-APIKEY)["']?\s*[=:]\s*)["']?[^\s"'&,;}]+["']?`)

	pemPattern = regexp.MustCompile(`(?s)-----BEGIN[^-]*PRIVATE KEY-----.*?(?:-----END[^-]*PRIVATE KEY-----|$)`)
)

func Redact(text string) string {
	text = pemPattern.ReplaceAllString(text, "[私钥已隐藏]")
	text = wsURLPattern.ReplaceAllString(text, "${1}${2}/***")
	text = urlPattern.ReplaceAllString(text, "${1}${2}")
	text = wsPathPattern.ReplaceAllString(text, "${1}***")
	text = paramPattern.ReplaceAllString(text, "${1}***")
	return text
}
