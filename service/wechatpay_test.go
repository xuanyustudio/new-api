package service

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting"
)

func TestWechatPayMoneyToFen(t *testing.T) {
	if got := WechatPayMoneyToFen(1); got != 100 {
		t.Fatalf("expected 100, got %d", got)
	}
	if got := WechatPayMoneyToFen(1.235); got != 124 {
		t.Fatalf("expected 124, got %d", got)
	}
}

func TestGenerateWechatPayTradeNo(t *testing.T) {
	tradeNo := GenerateWechatPayTradeNo(42)
	if len(tradeNo) < 6 || len(tradeNo) > 32 {
		t.Fatalf("trade no length out of range: %s", tradeNo)
	}
	for _, ch := range tradeNo {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') {
			t.Fatalf("unexpected character %q in %s", ch, tradeNo)
		}
	}
}

func TestDecryptWechatPayResource(t *testing.T) {
	key := "12345678901234567890123456789012"
	nonce := "123456789012"
	plain := []byte(`{"out_trade_no":"W1","trade_state":"SUCCESS"}`)
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	sealed := gcm.Seal(nil, []byte(nonce), plain, []byte("transaction"))
	got, err := DecryptWechatPayResource(base64.StdEncoding.EncodeToString(sealed), nonce, "transaction", key)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(plain) {
		t.Fatalf("decrypt mismatch: %s", got)
	}
}

func TestVerifyWechatPaySignatureWithConfiguredPublicKey(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	setting.WechatPayPublicKey = string(pubPEM)
	setting.WechatPayPublicKeyId = "PUB_KEY_ID_TEST"
	t.Cleanup(func() {
		setting.WechatPayPublicKey = ""
		setting.WechatPayPublicKeyId = ""
	})

	body := []byte(`{"id":"evt"}`)
	timestamp := "1710000000"
	nonce := "nonce-value"
	message := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyWechatPaySignature("PUB_KEY_ID_TEST", timestamp, nonce, body, base64.StdEncoding.EncodeToString(sig)); err != nil {
		t.Fatal(err)
	}
	if err := verifyWechatPaySignature("PUB_KEY_ID_TEST", timestamp, nonce, []byte(`{"id":"other"}`), base64.StdEncoding.EncodeToString(sig)); err == nil {
		t.Fatal("expected signature mismatch")
	}
}

func TestParseWechatPayPrivateKeyPKCS8(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	parsed, err := parseWechatPayPrivateKey(string(pemBytes))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.N.Cmp(priv.N) != 0 {
		t.Fatal("parsed private key mismatch")
	}

	escaped := strings.ReplaceAll(string(pemBytes), "\n", `\n`)
	parsedEscaped, err := parseWechatPayPrivateKey(escaped)
	if err != nil {
		t.Fatal(err)
	}
	if parsedEscaped.N.Cmp(priv.N) != 0 {
		t.Fatal("escaped private key mismatch")
	}
}

func TestWechatPayNotifyRejectsStaleTimestamp(t *testing.T) {
	headers := make(map[string][]string)
	headers["Wechatpay-Timestamp"] = []string{"1"}
	headers["Wechatpay-Nonce"] = []string{"n"}
	headers["Wechatpay-Signature"] = []string{"c2ln"}
	headers["Wechatpay-Serial"] = []string{"serial"}
	_, err := ParseAndVerifyWechatPayNotify(headers, []byte(`{}`))
	if err == nil {
		t.Fatal("expected stale timestamp error")
	}
	_ = time.Now()
}
