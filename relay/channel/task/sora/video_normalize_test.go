package sora

import (
	"mime/multipart"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func TestMapAspectRatioToPixelSize(t *testing.T) {
	cases := map[string]string{
		"16:9":     "1280x720",
		"9:16":     "720x1280",
		"1:1":      "1024x1024",
		"1280x720": "1280x720",
		"":         "",
	}
	for in, want := range cases {
		if got := mapAspectRatioToPixelSize(in); got != want {
			t.Fatalf("mapAspectRatioToPixelSize(%q)=%q want %q", in, got, want)
		}
	}
}

func TestResolutionFromPixelSize(t *testing.T) {
	cases := map[string]string{
		"1280x720":  "720p",
		"720x1280":  "720p",
		"1920x1080": "1080p",
		"854x480":   "480p",
		"16:9":      "",
	}
	for in, want := range cases {
		if got := resolutionFromPixelSize(in); got != want {
			t.Fatalf("resolutionFromPixelSize(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNormalizeVideoBodyMapSeedanceInjectsResolution(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://api.video.aistarslab.com/openai",
			UpstreamModelName: "69:seedance-2.0-mini",
		},
	}
	body := map[string]interface{}{
		"model":   "xc-seedance-2.0-mini-7a",
		"prompt":  "cat",
		"size":    "16:9",
		"seconds": "5",
	}
	normalizeVideoBodyMap(body, info)
	if body["size"] != "1280x720" {
		t.Fatalf("size=%v want 1280x720", body["size"])
	}
	meta, _ := body["metadata"].(map[string]interface{})
	if meta == nil || meta["resolution"] != "720p" {
		t.Fatalf("metadata.resolution=%v want 720p", meta)
	}
}

func TestNormalizeVideoBodyMapMagiSkipsResolution(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://api.video.aistarslab.com/openai",
			UpstreamModelName: "72:magi-2",
		},
	}
	body := map[string]interface{}{
		"model":   "xc-magi-2-39",
		"prompt":  "cat",
		"size":    "1280x720",
		"seconds": "5",
	}
	normalizeVideoBodyMap(body, info)
	if _, ok := body["metadata"]; ok {
		t.Fatalf("magi should not get metadata: %#v", body["metadata"])
	}
	if body["size"] != "1280x720" {
		t.Fatalf("size=%v", body["size"])
	}
}

func TestShouldConvertMultipartToJSON(t *testing.T) {
	aistarslab := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.video.aistarslab.com/openai"},
	}
	ohmybb := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://workbench.ohmybb.xyz/api/openai"},
	}
	emptyForm := &multipart.Form{Value: map[string][]string{"prompt": {"cat"}}, File: map[string][]*multipart.FileHeader{}}
	if !shouldConvertMultipartToJSON(aistarslab, emptyForm) {
		t.Fatal("aistarslab should always convert")
	}
	if !shouldConvertMultipartToJSON(ohmybb, emptyForm) {
		t.Fatal("text-only should convert")
	}
}

func TestExtractUpstreamVideoError(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`{"code":415,"msg":"Content-Type is not supported"}`, "Content-Type is not supported"},
		{`{"error":{"message":"当前模型支持多个分辨率，请选择 resolution","type":"invalid_request_error"}}`, "当前模型支持多个分辨率，请选择 resolution"},
		{`{"id":"x"}`, ""},
	}
	for _, tc := range cases {
		if got := extractUpstreamVideoError([]byte(tc.body)); got != tc.want {
			t.Fatalf("extract(%s)=%q want %q", tc.body, got, tc.want)
		}
	}
}
