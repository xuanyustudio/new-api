package service

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/thanhpk/randstr"
)

const (
	wechatPayAPIHost         = "https://api.mch.weixin.qq.com"
	wechatPayNotifySkew      = 5 * time.Minute
	wechatPayCertRefreshSkew = 12 * time.Hour
)

type WechatPayCreateResult struct {
	CodeURL string
	H5URL   string
}

type WechatPayTransaction struct {
	AppID         string `json:"appid"`
	MchID         string `json:"mchid"`
	OutTradeNo    string `json:"out_trade_no"`
	TransactionID string `json:"transaction_id"`
	TradeState    string `json:"trade_state"`
	Amount        struct {
		Total    int    `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

type wechatPayAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type wechatPayNotifyEnvelope struct {
	ID           string `json:"id"`
	CreateTime   string `json:"create_time"`
	EventType    string `json:"event_type"`
	ResourceType string `json:"resource_type"`
	Resource     struct {
		Algorithm      string `json:"algorithm"`
		Ciphertext     string `json:"ciphertext"`
		Nonce          string `json:"nonce"`
		AssociatedData string `json:"associated_data"`
	} `json:"resource"`
}

type wechatPayCertificateList struct {
	Data []struct {
		SerialNo           string `json:"serial_no"`
		ExpireTime         string `json:"expire_time"`
		EncryptCertificate struct {
			Algorithm      string `json:"algorithm"`
			Nonce          string `json:"nonce"`
			AssociatedData string `json:"associated_data"`
			Ciphertext     string `json:"ciphertext"`
		} `json:"encrypt_certificate"`
	} `json:"data"`
}

type wechatPayCachedCert struct {
	publicKey *rsa.PublicKey
	expireAt  time.Time
}

var (
	wechatPayCertMu    sync.Mutex
	wechatPayCertCache = map[string]wechatPayCachedCert{}
	wechatPayCertUntil time.Time
)

func WechatPayMoneyToFen(money float64) int {
	return int(math.Round(money * 100))
}

func GenerateWechatPayTradeNo(userID int) string {
	return fmt.Sprintf("W%s%s%s",
		strconv.FormatInt(int64(userID), 36),
		strconv.FormatInt(time.Now().UnixMilli(), 36),
		strings.ToLower(randstr.String(6)),
	)
}

func CreateWechatPayNativeOrder(description, tradeNo, notifyURL string, amountFen int) (*WechatPayCreateResult, error) {
	body := map[string]any{
		"appid":        strings.TrimSpace(setting.WechatPayAppId),
		"mchid":        strings.TrimSpace(setting.WechatPayMchId),
		"description":  description,
		"out_trade_no": tradeNo,
		"notify_url":   notifyURL,
		"amount": map[string]any{
			"total":    amountFen,
			"currency": "CNY",
		},
	}
	respBody, err := wechatPayRequest(http.MethodPost, "/v3/pay/transactions/native", body)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		CodeURL string `json:"code_url"`
	}
	if err := common.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("解析微信支付下单响应失败: %w", err)
	}
	if strings.TrimSpace(parsed.CodeURL) == "" {
		return nil, errors.New("微信支付未返回付款码")
	}
	return &WechatPayCreateResult{CodeURL: parsed.CodeURL}, nil
}

func CreateWechatPayH5Order(description, tradeNo, notifyURL, clientIP string, amountFen int) (*WechatPayCreateResult, error) {
	if strings.TrimSpace(clientIP) == "" {
		clientIP = "127.0.0.1"
	}
	body := map[string]any{
		"appid":        strings.TrimSpace(setting.WechatPayAppId),
		"mchid":        strings.TrimSpace(setting.WechatPayMchId),
		"description":  description,
		"out_trade_no": tradeNo,
		"notify_url":   notifyURL,
		"amount": map[string]any{
			"total":    amountFen,
			"currency": "CNY",
		},
		"scene_info": map[string]any{
			"payer_client_ip": clientIP,
			"h5_info": map[string]any{
				"type": "Wap",
			},
		},
	}
	respBody, err := wechatPayRequest(http.MethodPost, "/v3/pay/transactions/h5", body)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		H5URL string `json:"h5_url"`
	}
	if err := common.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("解析微信 H5 下单响应失败: %w", err)
	}
	if strings.TrimSpace(parsed.H5URL) == "" {
		return nil, errors.New("微信支付未返回 H5 链接")
	}
	return &WechatPayCreateResult{H5URL: parsed.H5URL}, nil
}

func QueryWechatPayOrder(tradeNo string) (*WechatPayTransaction, error) {
	path := "/v3/pay/transactions/out-trade-no/" + url.PathEscape(tradeNo) + "?mchid=" + url.QueryEscape(strings.TrimSpace(setting.WechatPayMchId))
	respBody, err := wechatPayRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var tx WechatPayTransaction
	if err := common.Unmarshal(respBody, &tx); err != nil {
		return nil, fmt.Errorf("解析微信查单响应失败: %w", err)
	}
	return &tx, nil
}

func ParseAndVerifyWechatPayNotify(headers http.Header, body []byte) (*WechatPayTransaction, error) {
	timestamp := strings.TrimSpace(headers.Get("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(headers.Get("Wechatpay-Nonce"))
	signature := strings.TrimSpace(headers.Get("Wechatpay-Signature"))
	serial := strings.TrimSpace(headers.Get("Wechatpay-Serial"))
	if timestamp == "" || nonce == "" || signature == "" || serial == "" {
		return nil, errors.New("微信支付回调缺少签名头")
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return nil, errors.New("微信支付回调时间戳无效")
	}
	delta := time.Since(time.Unix(ts, 0))
	if delta < 0 {
		delta = -delta
	}
	if delta > wechatPayNotifySkew {
		return nil, errors.New("微信支付回调时间戳超出允许范围")
	}
	if err := verifyWechatPaySignature(serial, timestamp, nonce, body, signature); err != nil {
		return nil, err
	}

	var envelope wechatPayNotifyEnvelope
	if err := common.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("解析微信支付回调失败: %w", err)
	}
	plain, err := DecryptWechatPayResource(envelope.Resource.Ciphertext, envelope.Resource.Nonce, envelope.Resource.AssociatedData, setting.WechatPayApiV3Key)
	if err != nil {
		return nil, err
	}
	var tx WechatPayTransaction
	if err := common.Unmarshal(plain, &tx); err != nil {
		return nil, fmt.Errorf("解析微信支付回调解密内容失败: %w", err)
	}
	return &tx, nil
}

func DecryptWechatPayResource(ciphertextB64, nonce, associatedData, apiV3Key string) ([]byte, error) {
	key := []byte(strings.TrimSpace(apiV3Key))
	if len(key) != 32 {
		return nil, errors.New("APIv3 密钥必须是 32 位")
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return nil, errors.New("微信支付密文无效")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, []byte(nonce), raw, []byte(associatedData))
	if err != nil {
		return nil, errors.New("微信支付回调解密失败")
	}
	return plain, nil
}

func wechatPayRequest(method, path string, payload any) ([]byte, error) {
	if !setting.IsWechatPayConfigured() {
		return nil, errors.New("微信支付凭证未配置完整")
	}
	var bodyBytes []byte
	if payload != nil {
		encoded, err := common.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyBytes = encoded
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randstr.String(32)
	signature, err := signWechatPayMessage(method, path, timestamp, nonce, bodyBytes)
	if err != nil {
		return nil, err
	}
	auth := fmt.Sprintf(
		`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`,
		strings.TrimSpace(setting.WechatPayMchId),
		nonce,
		signature,
		timestamp,
		strings.TrimSpace(setting.WechatPaySerialNo),
	)

	var reader io.Reader
	if len(bodyBytes) > 0 {
		reader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequest(method, wechatPayAPIHost+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", auth)
	req.Header.Set("User-Agent", "new-api-wechatpay")
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := GetHttpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if err := verifyWechatPayResponse(resp.Header, respBody); err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr wechatPayAPIError
		_ = common.Unmarshal(respBody, &apiErr)
		if apiErr.Message != "" {
			return nil, fmt.Errorf("微信支付失败: %s", apiErr.Message)
		}
		return nil, fmt.Errorf("微信支付失败: HTTP %d", resp.StatusCode)
	}
	return respBody, nil
}

func verifyWechatPayResponse(headers http.Header, body []byte) error {
	timestamp := strings.TrimSpace(headers.Get("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(headers.Get("Wechatpay-Nonce"))
	signature := strings.TrimSpace(headers.Get("Wechatpay-Signature"))
	serial := strings.TrimSpace(headers.Get("Wechatpay-Serial"))
	if timestamp == "" || nonce == "" || signature == "" || serial == "" {
		return errors.New("微信支付响应缺少签名头")
	}
	return verifyWechatPaySignature(serial, timestamp, nonce, body, signature)
}

func verifyWechatPaySignature(serial, timestamp, nonce string, body []byte, signatureB64 string) error {
	pub, err := wechatPayVerifyKey(serial)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil {
		return errors.New("微信支付签名无效")
	}
	message := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(message))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return errors.New("微信支付签名校验失败")
	}
	return nil
}

func wechatPayVerifyKey(serial string) (*rsa.PublicKey, error) {
	configuredID := strings.TrimSpace(setting.WechatPayPublicKeyId)
	configuredKey := strings.TrimSpace(setting.WechatPayPublicKey)
	if configuredID != "" && configuredKey != "" && serial == configuredID {
		return parseWechatPayPublicKey(configuredKey)
	}
	if pub := lookupWechatPayCert(serial); pub != nil {
		return pub, nil
	}
	if err := refreshWechatPayCertificates(true); err != nil {
		return nil, err
	}
	if pub := lookupWechatPayCert(serial); pub != nil {
		return pub, nil
	}
	return nil, fmt.Errorf("未找到微信支付平台证书: %s", serial)
}

func lookupWechatPayCert(serial string) *rsa.PublicKey {
	wechatPayCertMu.Lock()
	defer wechatPayCertMu.Unlock()
	cached, ok := wechatPayCertCache[serial]
	if !ok || time.Now().After(cached.expireAt) {
		return nil
	}
	return cached.publicKey
}

func refreshWechatPayCertificates(force bool) error {
	wechatPayCertMu.Lock()
	fresh := time.Now().Before(wechatPayCertUntil) && len(wechatPayCertCache) > 0
	wechatPayCertMu.Unlock()
	if fresh && !force {
		return nil
	}

	path := "/v3/certificates"
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randstr.String(32)
	signature, err := signWechatPayMessage(http.MethodGet, path, timestamp, nonce, nil)
	if err != nil {
		return err
	}
	auth := fmt.Sprintf(
		`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`,
		strings.TrimSpace(setting.WechatPayMchId),
		nonce,
		signature,
		timestamp,
		strings.TrimSpace(setting.WechatPaySerialNo),
	)
	req, err := http.NewRequest(http.MethodGet, wechatPayAPIHost+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", auth)
	req.Header.Set("User-Agent", "new-api-wechatpay")

	resp, err := GetHttpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("下载微信支付平台证书失败: HTTP %d", resp.StatusCode)
	}

	var list wechatPayCertificateList
	if err := common.Unmarshal(respBody, &list); err != nil {
		return fmt.Errorf("解析微信支付平台证书失败: %w", err)
	}
	next := make(map[string]wechatPayCachedCert, len(list.Data))
	var latest time.Time
	for _, item := range list.Data {
		plain, err := DecryptWechatPayResource(
			item.EncryptCertificate.Ciphertext,
			item.EncryptCertificate.Nonce,
			item.EncryptCertificate.AssociatedData,
			setting.WechatPayApiV3Key,
		)
		if err != nil {
			return err
		}
		pub, err := parseWechatPayPublicKey(string(plain))
		if err != nil {
			return err
		}
		expireAt := time.Now().Add(24 * time.Hour)
		if parsed, err := time.Parse(time.RFC3339, item.ExpireTime); err == nil {
			expireAt = parsed
		}
		next[item.SerialNo] = wechatPayCachedCert{publicKey: pub, expireAt: expireAt}
		if expireAt.After(latest) {
			latest = expireAt
		}
	}
	if len(next) == 0 {
		return errors.New("微信支付平台证书为空")
	}

	serial := strings.TrimSpace(resp.Header.Get("Wechatpay-Serial"))
	if cert, ok := next[serial]; ok {
		sig := strings.TrimSpace(resp.Header.Get("Wechatpay-Signature"))
		ts := strings.TrimSpace(resp.Header.Get("Wechatpay-Timestamp"))
		respNonce := strings.TrimSpace(resp.Header.Get("Wechatpay-Nonce"))
		if err := verifyWechatPaySignatureWithKey(cert.publicKey, ts, respNonce, respBody, sig); err != nil {
			return err
		}
	}

	wechatPayCertMu.Lock()
	wechatPayCertCache = next
	if latest.IsZero() {
		wechatPayCertUntil = time.Now().Add(wechatPayCertRefreshSkew)
	} else {
		wechatPayCertUntil = latest.Add(-wechatPayCertRefreshSkew)
		if wechatPayCertUntil.Before(time.Now().Add(time.Hour)) {
			wechatPayCertUntil = time.Now().Add(time.Hour)
		}
	}
	wechatPayCertMu.Unlock()
	return nil
}

func verifyWechatPaySignatureWithKey(pub *rsa.PublicKey, timestamp, nonce string, body []byte, signatureB64 string) error {
	sig, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil {
		return errors.New("微信支付签名无效")
	}
	message := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(message))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return errors.New("微信支付签名校验失败")
	}
	return nil
}

func signWechatPayMessage(method, path, timestamp, nonce string, body []byte) (string, error) {
	key, err := parseWechatPayPrivateKey(setting.WechatPayPrivateKey)
	if err != nil {
		return "", err
	}
	message := method + "\n" + path + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

func normalizeWechatPayPEM(raw string) string {
	text := strings.TrimSpace(raw)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.Contains(text, `\n`) {
		text = strings.ReplaceAll(text, `\n`, "\n")
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-----") {
			lines[i] = line
			continue
		}
		lines[i] = strings.ReplaceAll(line, " ", "")
	}
	return strings.Join(lines, "\n")
}

func parseWechatPayPrivateKey(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(normalizeWechatPayPEM(raw)))
	if block == nil {
		return nil, errors.New("商户 API 私钥格式无效")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("商户 API 私钥不是 RSA 密钥")
		}
		return rsaKey, nil
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("商户 API 私钥解析失败")
	}
	return key, nil
}

func parseWechatPayPublicKey(raw string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(normalizeWechatPayPEM(raw)))
	if block == nil {
		return nil, errors.New("微信支付公钥或平台证书格式无效")
	}
	if block.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errors.New("微信支付平台证书解析失败")
		}
		pub, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("微信支付平台证书不是 RSA 公钥")
		}
		return pub, nil
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("微信支付公钥解析失败")
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("微信支付公钥不是 RSA 公钥")
	}
	return pub, nil
}
