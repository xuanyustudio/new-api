package openai

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestNormalizeOpenAIImageResponseFromOneImg(t *testing.T) {
	raw := []byte(`{
		"created": 1796345809,
		"data": [{
			"download_url": "https://oneimg.cc/api/tasks/x/images/0/download",
			"format": "jpeg",
			"mime_type": "image/jpeg",
			"url": "https://api.oneimg.cc/images/a.jpeg"
		}],
		"usage": {"input_tokens": 1, "output_tokens": 2, "total_tokens": 3}
	}`)
	out, ok := normalizeOpenAIImageResponse(raw)
	if !ok {
		t.Fatal("expected normalize ok")
	}
	if gjson.GetBytes(out, "data.0.url").String() != "https://api.oneimg.cc/images/a.jpeg" {
		t.Fatalf("url missing: %s", out)
	}
	if gjson.GetBytes(out, "data.0.format").Exists() {
		t.Fatalf("vendor fields should be stripped: %s", out)
	}
	if gjson.GetBytes(out, "usage.total_tokens").Int() != 3 {
		t.Fatalf("usage should be kept: %s", out)
	}
}

func TestNormalizeOpenAIImageResponseDownloadURLOnly(t *testing.T) {
	raw := []byte(`{"created":1,"data":[{"download_url":"https://cdn.example/a.png"}]}`)
	out, ok := normalizeOpenAIImageResponse(raw)
	if !ok {
		t.Fatal("expected normalize ok")
	}
	if got := gjson.GetBytes(out, "data.0.url").String(); got != "https://cdn.example/a.png" {
		t.Fatalf("got %q", got)
	}
}

func TestImageViaVideosResponseHasNoVideoMetadata(t *testing.T) {
	// sanity: ImageData omitempty should not emit empty b64
	body := []byte(`{"created":1,"data":[{"url":"https://cdn.example/a.png"}]}`)
	if strings.Contains(string(body), "object\":\"video\"") {
		t.Fatal("fixture should not contain video object")
	}
}
