package controller

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

type WechatPayRequest struct {
	Amount int64  `json:"amount"`
	Client string `json:"client"`
}

func getWechatPayMoney(amount float64, group string) float64 {
	originalAmount := amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		amount = amount / common.QuotaPerUnit
	}
	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(originalAmount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	return amount * setting.WechatPayUnitPrice * topupGroupRatio * discount
}

func getWechatPayMinTopup() int64 {
	minTopup := setting.WechatPayMinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		minTopup = minTopup * int(common.QuotaPerUnit)
	}
	return int64(minTopup)
}

func RequestWechatPayAmount(c *gin.Context) {
	var req WechatPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "参数错误"})
		return
	}
	if req.Amount < getWechatPayMinTopup() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", setting.WechatPayMinTopUp)})
		return
	}
	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "获取用户分组失败"})
		return
	}
	payMoney := getWechatPayMoney(float64(req.Amount), group)
	if payMoney <= 0.01 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值金额过低"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": fmt.Sprintf("%.2f", payMoney)})
}

func RequestWechatPay(c *gin.Context) {
	if !isWechatPayTopUpEnabled() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "官方微信支付未启用"})
		return
	}

	var req WechatPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "参数错误"})
		return
	}
	if req.Amount < getWechatPayMinTopup() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", setting.WechatPayMinTopUp)})
		return
	}

	id := c.GetInt("id")
	user, err := model.GetUserById(id, false)
	if err != nil || user == nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "用户不存在"})
		return
	}

	group, _ := model.GetUserGroup(id, true)
	payMoney := getWechatPayMoney(float64(req.Amount), group)
	if payMoney < 0.01 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值金额过低"})
		return
	}
	amountFen := service.WechatPayMoneyToFen(payMoney)
	if amountFen < 1 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值金额过低"})
		return
	}

	amount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		amount = int64(float64(req.Amount) / common.QuotaPerUnit)
		if amount < 1 {
			amount = 1
		}
	}

	tradeNo := service.GenerateWechatPayTradeNo(id)
	if len(tradeNo) < 6 || len(tradeNo) > 32 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}

	topUp := &model.TopUp{
		UserId:          id,
		Amount:          amount,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWechatPay,
		PaymentProvider: model.PaymentProviderWechatPay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("官方微信支付创建充值订单失败 user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}

	callbackAddr := strings.TrimRight(service.GetCallbackAddress(), "/")
	notifyURL := callbackAddr + "/api/wechatpay/notify"

	var codeURL, h5URL string
	if strings.EqualFold(strings.TrimSpace(req.Client), "mobile") {
		h5Result, h5Err := service.CreateWechatPayH5Order("余额充值", tradeNo, notifyURL, c.ClientIP(), amountFen)
		if h5Err != nil {
			logger.LogWarn(c.Request.Context(), fmt.Sprintf("官方微信 H5 下单失败，回退 Native trade_no=%s error=%q", tradeNo, h5Err.Error()))
		} else {
			returnURL := paymentReturnPath("/console/topup?show_history=true&wechatpay_trade_no=" + url.QueryEscape(tradeNo))
			h5URL = h5Result.H5URL + "&redirect_url=" + url.QueryEscape(returnURL)
		}
	}
	if h5URL == "" {
		nativeResult, nativeErr := service.CreateWechatPayNativeOrder("余额充值", tradeNo, notifyURL, amountFen)
		if nativeErr != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("官方微信支付下单失败 user_id=%d trade_no=%s error=%q", id, tradeNo, nativeErr.Error()))
			topUp.Status = common.TopUpStatusFailed
			_ = topUp.Update()
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": nativeErr.Error()})
			return
		}
		codeURL = nativeResult.CodeURL
	}

	logger.LogInfo(c.Request.Context(), fmt.Sprintf("官方微信支付订单创建成功 user_id=%d trade_no=%s amount=%d money=%.2f notify_url=%s", id, tradeNo, req.Amount, payMoney, notifyURL))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"code_url": codeURL,
			"h5_url":   h5URL,
			"trade_no": tradeNo,
			"money":    fmt.Sprintf("%.2f", payMoney),
		},
	})
}

func WechatPayNotify(c *gin.Context) {
	if !isWechatPayWebhookEnabled() {
		writeWechatPayNotifyResult(c, false, "微信支付未启用")
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeWechatPayNotifyResult(c, false, "读取回调失败")
		return
	}
	tx, err := service.ParseAndVerifyWechatPayNotify(c.Request.Header, body)
	if err != nil {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("官方微信支付回调校验失败 client_ip=%s error=%q", c.ClientIP(), err.Error()))
		writeWechatPayNotifyResult(c, false, err.Error())
		return
	}
	if tx.TradeState != "SUCCESS" {
		writeWechatPayNotifyResult(c, true, "忽略非成功状态")
		return
	}
	if err := settleWechatPayTransaction(tx, c.ClientIP()); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("官方微信支付入账失败 trade_no=%s error=%q", tx.OutTradeNo, err.Error()))
		writeWechatPayNotifyResult(c, false, "入账失败")
		return
	}
	writeWechatPayNotifyResult(c, true, "成功")
}

type WechatPaySyncRequest struct {
	TradeNo string `json:"trade_no"`
}

func RequestWechatPaySync(c *gin.Context) {
	if !isWechatPayTopUpEnabled() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "官方微信支付未启用"})
		return
	}
	var req WechatPaySyncRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.TradeNo) == "" {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "参数错误"})
		return
	}
	tradeNo := strings.TrimSpace(req.TradeNo)
	userId := c.GetInt("id")
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "订单不存在"})
		return
	}
	if topUp.PaymentProvider != model.PaymentProviderWechatPay {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "非官方微信支付订单"})
		return
	}
	if topUp.Status == common.TopUpStatusSuccess {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": gin.H{"status": "success", "paid": true}})
		return
	}
	if err := SyncWechatPayTopUpByQuery(tradeNo, c.ClientIP()); err != nil {
		if strings.Contains(err.Error(), "未支付") {
			c.JSON(http.StatusOK, gin.H{"message": "success", "data": gin.H{"status": "pending", "paid": false}})
			return
		}
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("官方微信用户查单失败 user_id=%d trade_no=%s error=%q", userId, tradeNo, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": gin.H{"status": "success", "paid": true}})
}

func SyncWechatPayTopUpByQuery(tradeNo string, callerIP string) error {
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		return fmt.Errorf("充值订单不存在")
	}
	if topUp.PaymentProvider != model.PaymentProviderWechatPay {
		return fmt.Errorf("非官方微信支付订单")
	}
	if topUp.Status == common.TopUpStatusSuccess {
		return nil
	}
	if topUp.Status != common.TopUpStatusPending {
		return fmt.Errorf("订单状态不是待支付")
	}
	tx, err := service.QueryWechatPayOrder(tradeNo)
	if err != nil {
		return err
	}
	if tx.TradeState != "SUCCESS" {
		return fmt.Errorf("微信订单未支付，状态=%s", tx.TradeState)
	}
	return settleWechatPayTransaction(tx, callerIP)
}

func settleWechatPayTransaction(tx *service.WechatPayTransaction, callerIP string) error {
	if tx == nil || strings.TrimSpace(tx.OutTradeNo) == "" {
		return fmt.Errorf("回调订单号为空")
	}
	if tx.MchID != "" && tx.MchID != strings.TrimSpace(setting.WechatPayMchId) {
		return fmt.Errorf("商户号不匹配")
	}
	if tx.AppID != "" && tx.AppID != strings.TrimSpace(setting.WechatPayAppId) {
		return fmt.Errorf("AppID 不匹配")
	}
	topUp := model.GetTopUpByTradeNo(tx.OutTradeNo)
	if topUp == nil {
		return fmt.Errorf("充值订单不存在")
	}
	if topUp.PaymentProvider != model.PaymentProviderWechatPay {
		return model.ErrPaymentMethodMismatch
	}
	expectFen := service.WechatPayMoneyToFen(topUp.Money)
	if tx.Amount.Total > 0 && tx.Amount.Total != expectFen {
		return fmt.Errorf("支付金额不匹配 expect=%d got=%d", expectFen, tx.Amount.Total)
	}
	if tx.Amount.Currency != "" && !strings.EqualFold(tx.Amount.Currency, "CNY") {
		return fmt.Errorf("支付币种不匹配")
	}
	// 金额用分核对，避免浮点误差导致误判
	if math.Abs(topUp.Money-float64(expectFen)/100) > 0.001 {
		return fmt.Errorf("本地订单金额异常")
	}

	LockOrder(tx.OutTradeNo)
	defer UnlockOrder(tx.OutTradeNo)
	return model.RechargeWechatPay(tx.OutTradeNo, callerIP)
}

func writeWechatPayNotifyResult(c *gin.Context, ok bool, message string) {
	if ok {
		c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": message})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": message})
}
