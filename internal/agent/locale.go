package agent

import "strings"

// Locale selects the language of every prompt layer Corpit injects.
//
// One agent, one language. Mixing English layers with Chinese ones inside a
// single system prompt lowers instruction adherence: the model treats the
// minority-language block as background rather than instruction. Locale is
// therefore resolved once per agent boot and applied to every layer, including
// the per-turn contract.
type Locale string

const (
	// LocaleZH is Simplified Chinese, the default.
	LocaleZH Locale = "zh-CN"
	// LocaleEN is English.
	LocaleEN Locale = "en"
)

// ResolveLocale normalizes a configured locale string. Unknown or empty values
// fall back to Chinese, matching the product's default audience.
func ResolveLocale(raw string) Locale {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "en", "en-us", "en_us", "english":
		return LocaleEN
	case "zh", "zh-cn", "zh_cn", "cn", "chinese", "中文":
		return LocaleZH
	default:
		return LocaleZH
	}
}
