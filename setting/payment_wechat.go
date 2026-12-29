package setting

import "strings"

var (
	WechatPayEnabled     bool
	WechatPayAppId       string
	WechatPayMchId       string
	WechatPayApiV3Key    string
	WechatPaySerialNo    string
	WechatPayPrivateKey  string
	WechatPayPublicKey   string
	WechatPayPublicKeyId string
	WechatPayUnitPrice   float64 = 1.0
	WechatPayMinTopUp    int     = 1
)

func IsWechatPayConfigured() bool {
	return strings.TrimSpace(WechatPayAppId) != "" &&
		strings.TrimSpace(WechatPayMchId) != "" &&
		strings.TrimSpace(WechatPayApiV3Key) != "" &&
		strings.TrimSpace(WechatPaySerialNo) != "" &&
		strings.TrimSpace(WechatPayPrivateKey) != ""
}
