package service

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/billing_setting"
)

func TestDeriveAistarslabOpenAPIBase(t *testing.T) {
	got := DeriveAistarslabOpenAPIBase("https://api.video.aistarslab.com/openai", "")
	want := "https://api.video.aistarslab.com/openapi"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	got = DeriveAistarslabOpenAPIBase("https://api.video.aistarslab.com/openai/v1", "")
	if got != want {
		t.Fatalf("v1 got %q want %q", got, want)
	}
	got = DeriveAistarslabOpenAPIBase("https://x.example/openai", "https://custom.example/openapi/")
	if got != "https://custom.example/openapi" {
		t.Fatalf("override got %q", got)
	}
}

func TestCreditsToModelPrice(t *testing.T) {
	// 52 credits / 100 * 1.2 = 0.624 CNY → ceil to 分 = 0.63; rate=1 → 0.63 USD
	got := creditsToModelPrice(52, 100, 20, 1)
	if got != 0.63 {
		t.Fatalf("got %v want 0.63", got)
	}
	if creditsToModelPrice(0, 100, 20, 1) != 0 {
		t.Fatal("zero credits should be 0")
	}
	// 8 credits / 100 * 1.2 = 0.096 CNY → ceil to 分 = 0.10; ÷ 7.3 ≈ 0.013699 USD (display ¥0.10)
	got = creditsToModelPrice(8, 100, 20, 7.3)
	if got != 0.013699 {
		t.Fatalf("got %v want 0.013699", got)
	}
	// exact fen stays unchanged: 10 credits / 100 * 1.2 = 0.12
	got = creditsToModelPrice(10, 100, 20, 1)
	if got != 0.12 {
		t.Fatalf("exact fen got %v want 0.12", got)
	}
}

func TestBuildAistarslabSyncedPrices(t *testing.T) {
	cfg := &aistarslabGenerationConfigResponse{}
	cfg.Code = 0
	cfg.Data.VideoConfig = []aistarslabChannelConfig{
		{
			Channel: "12",
			Models: []aistarslabModelConfig{
				{
					Model: "seedance-demo",
					Qualities: []aistarslabQualityOption{
						{Quality: "480p", Pricing: aistarslabVideoPricing{Type: "per_second", Credits: 30, InputVideoMultiplier: 1.5}},
						{Quality: "720p", Pricing: aistarslabVideoPricing{Type: "per_second", Credits: 52, InputVideoMultiplier: 1.5}},
						{Quality: "1080p", Pricing: aistarslabVideoPricing{Type: "per_second", Credits: 80, InputVideoMultiplier: 1.5}},
					},
				},
			},
		},
	}
	cfg.Data.ImageConfig = []aistarslabChannelConfig{
		{
			Channel: "21",
			Models: []aistarslabModelConfig{
				{
					Model: "img-demo",
					Qualities: []aistarslabQualityOption{
						{Quality: "1K", Pricing: aistarslabVideoPricing{Type: "fixed_total", Credits: 100}},
					},
				},
			},
		},
	}

	prices := BuildAistarslabSyncedPrices(cfg, 20, 100, 1)
	if len(prices) != 2 {
		t.Fatalf("len=%d want 2", len(prices))
	}

	var video, image *SyncedAistarslabPrice
	for i := range prices {
		switch prices[i].ModelID {
		case "12:seedance-demo":
			video = &prices[i]
		case "21:img-demo":
			image = &prices[i]
		}
	}
	if video == nil || image == nil {
		t.Fatalf("missing models: %#v", prices)
	}
	if video.BillingMode != billing_setting.BillingModePerSecond {
		t.Fatalf("video mode=%q", video.BillingMode)
	}
	if video.ModelPrice != 0.63 {
		t.Fatalf("video price=%v want 0.63", video.ModelPrice)
	}
	if video.ResolutionPrices[billing_setting.ResolutionTier720p] != 0.63 {
		t.Fatalf("720p=%v", video.ResolutionPrices[billing_setting.ResolutionTier720p])
	}
	if !video.HasVideoInputRatio || video.VideoInputRatio != 1.5 {
		t.Fatalf("video input ratio=%v", video.VideoInputRatio)
	}
	if image.BillingMode != "" {
		t.Fatalf("image should be fixed, mode=%q", image.BillingMode)
	}
	if image.ModelPrice != 1.2 {
		t.Fatalf("image price=%v want 1.2", image.ModelPrice)
	}
}
