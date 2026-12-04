package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
)

func TestMapOpenAIImageSizeToVideoAspect(t *testing.T) {
	cases := map[string]string{
		"":          "1:1",
		"auto":      "1:1",
		"1:1":       "1:1",
		"16:9":      "16:9",
		"1024x1024": "1:1",
		"1536x1024": "16:9",
		"1024x1536": "9:16",
		"1792x1024": "16:9",
		"1024x1792": "9:16",
	}

	for in, want := range cases {
		if got := mapOpenAIImageSizeToVideoAspect(in); got != want {
			t.Fatalf("size %q: got %q want %q", in, got, want)
		}
	}
}

func TestMapImageQualityToResolution(t *testing.T) {
	if got := mapImageQualityToResolution("hd"); got != "2K" {
		t.Fatalf("hd => %q", got)
	}
	if got := mapImageQualityToResolution("1K"); got != "1K" {
		t.Fatalf("1K => %q", got)
	}
	if got := mapImageQualityToResolution(""); got != "" {
		t.Fatalf("empty => %q", got)
	}
}

func TestShouldRelayImageViaVideos(t *testing.T) {
	if shouldRelayImageViaVideos(nil) {
		t.Fatal("nil should be false")
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeOpenAI,
			ChannelBaseUrl: "https://api3.655gm.com",
		},
	}
	if shouldRelayImageViaVideos(info) {
		t.Fatal("normal openai channel should not use videos path")
	}

	info.ChannelBaseUrl = "https://api.video.aistarslab.com/openai"
	if !shouldRelayImageViaVideos(info) {
		t.Fatal("aistarslab base should enable image-via-videos")
	}

	info.ChannelBaseUrl = "https://example.com"
	info.ChannelType = constant.ChannelTypeSora
	if !shouldRelayImageViaVideos(info) {
		t.Fatal("sora channel should enable image-via-videos")
	}

	info.ChannelType = constant.ChannelTypeOpenAI
	info.ChannelOtherSettings = dto.ChannelOtherSettings{ImageViaVideos: true}
	if !shouldRelayImageViaVideos(info) {
		t.Fatal("explicit ImageViaVideos should enable")
	}
}

func TestIsImageViaVideosMode(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSora,
			ChannelBaseUrl: "https://api.video.aistarslab.com/openai",
		},
	}
	if isImageViaVideosMode(info) {
		t.Fatal("chat mode should not be image-via-videos")
	}
	info.RelayMode = relayconstant.RelayModeImagesGenerations
	if !isImageViaVideosMode(info) {
		t.Fatal("image generations on sora should be image-via-videos")
	}
}

func TestConvertImageRequestToVideosCreate(t *testing.T) {
	n := uint(1)
	req := dto.ImageRequest{
		Model:   "46:gpt-image-2",
		Prompt:  "mug",
		Size:    "1024x1024",
		Quality: "high",
		N:       &n,
	}
	out := convertImageRequestToVideosCreate(req)
	if out.Model != "46:gpt-image-2" || out.Prompt != "mug" || out.Size != "1:1" || out.N != 1 {
		t.Fatalf("unexpected convert: %+v", out)
	}
	if out.Metadata == nil || out.Metadata.Resolution != "2K" {
		t.Fatalf("expected metadata.resolution=2K, got %+v", out.Metadata)
	}
}

func TestExtractImageViaVideosResultURL(t *testing.T) {
	body := []byte(`{"status":"completed","metadata":{"result_url":"https://cdn.example.com/a.png"}}`)
	if got := extractImageViaVideosResultURL(body); got != "https://cdn.example.com/a.png" {
		t.Fatalf("got %q", got)
	}
}
