package service

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const (
	DefaultAistarslabPriceMarkupPercent  = 20.0
	DefaultAistarslabCreditsPerYuan      = 100.0
	DefaultAistarslabPriceSyncIntervalMin = 60
	aistarslabPriceSyncHTTPTimeout       = 20 * time.Second
)

var aistarslabPriceSyncMu sync.Mutex

type aistarslabGenerationConfigResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		ImageConfig []aistarslabChannelConfig `json:"imageConfig"`
		VideoConfig []aistarslabChannelConfig `json:"videoConfig"`
	} `json:"data"`
}

type aistarslabChannelConfig struct {
	Channel string                 `json:"channel"`
	Title   string                 `json:"title"`
	Models  []aistarslabModelConfig `json:"models"`
}

type aistarslabModelConfig struct {
	Model     string                     `json:"model"`
	Label     string                     `json:"label"`
	Qualities []aistarslabQualityOption `json:"qualities"`
}

type aistarslabQualityOption struct {
	Quality string               `json:"quality"`
	Pricing aistarslabVideoPricing `json:"pricing"`
}

type aistarslabVideoPricing struct {
	Type                 string  `json:"type"`
	Credits              int     `json:"credits"`
	InputVideoMultiplier float64 `json:"inputVideoMultiplier"`
}

// SyncedAistarslabPrice is the computed local price for one OpenAI-compatible model id.
type SyncedAistarslabPrice struct {
	ModelID            string
	BillingMode        string // billing_setting.BillingModePerSecond or "" for fixed ModelPrice
	ModelPrice         float64
	ResolutionPrices   map[string]float64
	VideoInputRatio    float64
	HasVideoInputRatio bool
}

// DeriveAistarslabOpenAPIBase converts openai-compatible base URL to native openapi base.
func DeriveAistarslabOpenAPIBase(openaiBase string, override string) string {
	if strings.TrimSpace(override) != "" {
		return strings.TrimRight(strings.TrimSpace(override), "/")
	}
	raw := strings.TrimSpace(openaiBase)
	if raw == "" {
		return "https://api.video.aistarslab.com/openapi"
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		b := strings.TrimRight(raw, "/")
		b = strings.TrimSuffix(b, "/v1")
		if strings.HasSuffix(b, "/openai") {
			return strings.TrimSuffix(b, "/openai") + "/openapi"
		}
		return "https://api.video.aistarslab.com/openapi"
	}
	path := strings.TrimSuffix(u.Path, "/")
	path = strings.TrimSuffix(path, "/v1")
	switch {
	case strings.HasSuffix(path, "/openai"):
		path = strings.TrimSuffix(path, "/openai") + "/openapi"
	case path == "" || path == "/":
		path = "/openapi"
	default:
		if !strings.HasSuffix(path, "/openapi") {
			path = path + "/openapi"
		}
	}
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func NormalizeAistarslabPriceMarkupPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return DefaultAistarslabPriceMarkupPercent
	}
	if v < 0 {
		return 0
	}
	if v > 1000 {
		return 1000
	}
	return v
}

func NormalizeAistarslabCreditsPerYuan(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return DefaultAistarslabCreditsPerYuan
	}
	return v
}

func NormalizeAistarslabPriceSyncIntervalMinutes(v int) int {
	if v < 5 {
		return DefaultAistarslabPriceSyncIntervalMin
	}
	if v > 24*60 {
		return 24 * 60
	}
	return v
}

// creditsToModelPrice converts upstream credits into new-api ModelPrice (USD).
// Flow: credits → CNY (creditsPerYuan) → apply markup → ceil to 分 (¥0.01) → USD (÷ usdExchangeRate).
// Sub-fen remainders always round up so display/billing never undercharge vs a fen.
// Frontends that display CNY multiply ModelPrice by USDExchangeRate again; writing
// CNY directly here would over-convert (e.g. ¥0.096 shown as ¥0.70 when rate=7.3).
func creditsToModelPrice(credits int, creditsPerYuan, markupPercent, usdExchangeRate float64) float64 {
	if credits <= 0 {
		return 0
	}
	if creditsPerYuan <= 0 {
		creditsPerYuan = DefaultAistarslabCreditsPerYuan
	}
	if usdExchangeRate <= 0 {
		usdExchangeRate = 1
	}
	yuan := float64(credits) / creditsPerYuan
	cny := yuan * (1 + markupPercent/100)
	// 不足 1 分的部分向上取整到分
	cny = math.Ceil(cny*100-1e-9) / 100
	if cny < 0.01 && yuan*(1+markupPercent/100) > 0 {
		cny = 0.01
	}
	usd := cny / usdExchangeRate
	return math.Round(usd*1e6) / 1e6
}

func BuildAistarslabSyncedPrices(
	cfg *aistarslabGenerationConfigResponse,
	markupPercent float64,
	creditsPerYuan float64,
	usdExchangeRate float64,
) []SyncedAistarslabPrice {
	if cfg == nil {
		return nil
	}
	markupPercent = NormalizeAistarslabPriceMarkupPercent(markupPercent)
	creditsPerYuan = NormalizeAistarslabCreditsPerYuan(creditsPerYuan)
	if usdExchangeRate <= 0 {
		usdExchangeRate = 1
	}

	out := make([]SyncedAistarslabPrice, 0)
	appendConfigs := func(list []aistarslabChannelConfig) {
		for _, ch := range list {
			channelCode := strings.TrimSpace(ch.Channel)
			if channelCode == "" {
				continue
			}
			for _, m := range ch.Models {
				modelCode := strings.TrimSpace(m.Model)
				if modelCode == "" || len(m.Qualities) == 0 {
					continue
				}
				modelID := channelCode + ":" + modelCode
				synced := SyncedAistarslabPrice{
					ModelID:          modelID,
					ResolutionPrices: make(map[string]float64),
				}

				var (
					preferredPrice float64
					preferredFound bool
					locked720p     bool
					anyPerSecond   bool
					anyFixed       bool
					videoMultSum   float64
					videoMultN     int
				)

				for _, q := range m.Qualities {
					price := creditsToModelPrice(q.Pricing.Credits, creditsPerYuan, markupPercent, usdExchangeRate)
					if price <= 0 {
						continue
					}
					ptype := strings.TrimSpace(strings.ToLower(q.Pricing.Type))
					if ptype == "per_second" {
						anyPerSecond = true
					} else {
						anyFixed = true
					}
					tier := billing_setting.NormalizeResolutionTier(q.Quality)
					if _, ok := synced.ResolutionPrices[tier]; !ok {
						synced.ResolutionPrices[tier] = price
					}
					qualityLower := strings.ToLower(strings.TrimSpace(q.Quality))
					is720 := qualityLower == "720p" || qualityLower == "720"
					if !preferredFound || (is720 && !locked720p) {
						preferredPrice = price
						preferredFound = true
						if is720 {
							locked720p = true
						}
					}
					if q.Pricing.InputVideoMultiplier > 0 {
						videoMultSum += q.Pricing.InputVideoMultiplier
						videoMultN++
					}
				}

				if !preferredFound {
					continue
				}
				synced.ModelPrice = preferredPrice
				if anyPerSecond && !anyFixed {
					synced.BillingMode = billing_setting.BillingModePerSecond
					if synced.ResolutionPrices[billing_setting.ResolutionTierOther] <= 0 {
						synced.ResolutionPrices[billing_setting.ResolutionTierOther] = preferredPrice
					}
				} else {
					// fixed_total (or mixed): keep ModelPrice only; clear resolution table
					synced.ResolutionPrices = nil
				}
				if videoMultN > 0 {
					avg := videoMultSum / float64(videoMultN)
					if avg > 0 && math.Abs(avg-1) > 1e-9 {
						synced.VideoInputRatio = avg
						synced.HasVideoInputRatio = true
					}
				}
				out = append(out, synced)
			}
		}
	}
	appendConfigs(cfg.Data.ImageConfig)
	appendConfigs(cfg.Data.VideoConfig)
	return out
}

func fetchAistarslabGenerationConfig(openapiBase, apiKey, proxy string) (*aistarslabGenerationConfigResponse, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, fmt.Errorf("empty api key")
	}
	endpoint := strings.TrimRight(openapiBase, "/") + "/generation/config"
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	client, err := GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: aistarslabPriceSyncHTTPTimeout}
	} else {
		client.Timeout = aistarslabPriceSyncHTTPTimeout
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream status %d: %s", resp.StatusCode, truncateForLog(body, 300))
	}
	var parsed aistarslabGenerationConfigResponse
	if err := common.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("upstream code=%d msg=%s", parsed.Code, parsed.Msg)
	}
	return &parsed, nil
}

// ApplyAistarslabSyncedPrices merges synced prices into global ModelPrice / billing settings.
func ApplyAistarslabSyncedPrices(prices []SyncedAistarslabPrice) (updated int, err error) {
	if len(prices) == 0 {
		return 0, nil
	}
	aistarslabPriceSyncMu.Lock()
	defer aistarslabPriceSyncMu.Unlock()

	modelPrices := ratio_setting.GetModelPriceCopy()
	billingModes := billing_setting.GetBillingModeCopy()
	videoInputRatios := billing_setting.GetVideoInputRatioCopy()
	resPrices := billing_setting.GetPerSecondResolutionPriceCopy()

	for _, p := range prices {
		if p.ModelID == "" || p.ModelPrice <= 0 {
			continue
		}
		modelPrices[p.ModelID] = p.ModelPrice
		if p.BillingMode == billing_setting.BillingModePerSecond {
			billingModes[p.ModelID] = billing_setting.BillingModePerSecond
			if len(p.ResolutionPrices) > 0 {
				cp := make(billing_setting.PerSecondResolutionPrice, len(p.ResolutionPrices))
				for k, v := range p.ResolutionPrices {
					if v > 0 {
						cp[k] = v
					}
				}
				if cp[billing_setting.ResolutionTierOther] <= 0 {
					cp[billing_setting.ResolutionTierOther] = p.ModelPrice
				}
				resPrices[p.ModelID] = cp
			}
		} else {
			delete(billingModes, p.ModelID)
			delete(resPrices, p.ModelID)
		}
		if p.HasVideoInputRatio && p.VideoInputRatio > 0 {
			videoInputRatios[p.ModelID] = p.VideoInputRatio
		}
		updated++
	}

	if updated == 0 {
		return 0, nil
	}

	priceJSON, err := common.Marshal(modelPrices)
	if err != nil {
		return 0, err
	}
	if err := model.UpdateOption("ModelPrice", string(priceJSON)); err != nil {
		return 0, err
	}

	modeJSON, err := common.Marshal(billingModes)
	if err != nil {
		return 0, err
	}
	if err := model.UpdateOption("billing_setting.billing_mode", string(modeJSON)); err != nil {
		return 0, err
	}

	resJSON, err := common.Marshal(resPrices)
	if err != nil {
		return 0, err
	}
	if err := model.UpdateOption("billing_setting.per_second_resolution_price", string(resJSON)); err != nil {
		return 0, err
	}

	virJSON, err := common.Marshal(videoInputRatios)
	if err != nil {
		return 0, err
	}
	if err := model.UpdateOption("billing_setting.video_input_ratio", string(virJSON)); err != nil {
		return 0, err
	}

	return updated, nil
}

// SyncAistarslabChannelPrices fetches upstream config and applies marked-up prices for one channel.
// aliasChanged is true when public alias mapping/models were updated on the channel.
func SyncAistarslabChannelPrices(channel *model.Channel, settings *dto.ChannelOtherSettings, force bool) (updated int, skipped bool, aliasChanged bool, err error) {
	if channel == nil || settings == nil || !settings.UpstreamPriceSyncEnabled {
		return 0, true, false, nil
	}
	now := common.GetTimestamp()
	intervalMin := NormalizeAistarslabPriceSyncIntervalMinutes(settings.UpstreamPriceSyncIntervalMinutes)
	if !force && settings.UpstreamPriceSyncLastTime > 0 &&
		now-settings.UpstreamPriceSyncLastTime < int64(intervalMin)*60 {
		return 0, true, false, nil
	}

	openapiBase := DeriveAistarslabOpenAPIBase(channel.GetBaseURL(), settings.UpstreamOpenAPIBaseURL)
	key, _, apiErr := channel.GetNextEnabledKey()
	if apiErr != nil {
		return 0, false, false, fmt.Errorf("get channel key: %w", apiErr)
	}
	proxy := ""
	if channel.GetSetting().Proxy != "" {
		proxy = channel.GetSetting().Proxy
	}

	cfg, err := fetchAistarslabGenerationConfig(openapiBase, key, proxy)
	if err != nil {
		return 0, false, false, err
	}
	usdRate := operation_setting.USDExchangeRate
	if usdRate <= 0 {
		usdRate = 1
	}
	prices := BuildAistarslabSyncedPrices(
		cfg,
		settings.UpstreamPriceMarkupPercent,
		settings.UpstreamPriceCreditsPerYuan,
		usdRate,
	)

	upstreamIDs := make([]string, 0, len(prices))
	for _, p := range prices {
		upstreamIDs = append(upstreamIDs, p.ModelID)
	}
	if settings.UpstreamPublicAliasEnabled {
		// Price sync owns models when alias is on: public names only.
		var aliasErr error
		_, aliasChanged, aliasErr = ApplyAistarslabPublicAliases(channel, settings, upstreamIDs, true)
		if aliasErr != nil {
			return 0, false, false, aliasErr
		}
		_, upstreamToPublic := BuildAistarslabAliasMaps(
			upstreamIDs,
			settings.UpstreamPublicAliasPrefix,
			settings.UpstreamPublicAliasStyle,
		)
		prices = RemapAistarslabPricesToPublicAliases(prices, upstreamToPublic)
	}

	updated, err = ApplyAistarslabSyncedPrices(prices)
	if err != nil {
		return 0, false, aliasChanged, err
	}
	settings.UpstreamPriceSyncLastTime = now
	return updated, false, aliasChanged, nil
}
