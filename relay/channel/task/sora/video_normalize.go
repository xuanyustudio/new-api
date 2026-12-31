package sora

import (
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/tidwall/gjson"
)

// forcesJSONVideoUpstream reports upstreams that reject multipart /v1/videos
// (e.g. aistarslab returns 415 Content-Type not supported).
func forcesJSONVideoUpstream(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	base := strings.ToLower(strings.TrimSpace(info.ChannelBaseUrl))
	return strings.Contains(base, "aistarslab.com")
}

func multipartHasImageFiles(form *multipart.Form) bool {
	if form == nil {
		return false
	}
	for _, key := range openaiMultipartImageKeys {
		if len(form.File[key]) > 0 {
			return true
		}
	}
	for name, fhs := range form.File {
		if len(fhs) == 0 {
			continue
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "image") || strings.Contains(lower, "reference") || strings.Contains(lower, "file") {
			return true
		}
		ct := strings.ToLower(fhs[0].Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "image/") {
			return true
		}
	}
	return false
}

// shouldConvertMultipartToJSON prefers JSON for text-only requests (portable
// across Sora-compatible gateways) and always for upstreams that reject multipart.
func shouldConvertMultipartToJSON(info *relaycommon.RelayInfo, form *multipart.Form) bool {
	if forcesJSONVideoUpstream(info) {
		return true
	}
	return !multipartHasImageFiles(form)
}

func isSeedanceLikeModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "seedance")
}

// mapAspectRatioToPixelSize expands ratio strings to common OpenAI/Sora WxH.
// Pixel sizes pass through unchanged.
func mapAspectRatioToPixelSize(size string) string {
	s := strings.TrimSpace(strings.ToLower(size))
	if s == "" {
		return s
	}
	if strings.Contains(s, "x") && !strings.Contains(s, ":") {
		return size
	}
	switch strings.TrimSpace(size) {
	case "16:9", "16：9":
		return "1280x720"
	case "9:16", "9：16":
		return "720x1280"
	case "1:1", "1：1":
		return "1024x1024"
	case "4:3", "4：3":
		return "960x720"
	case "3:4", "3：4":
		return "720x960"
	case "21:9", "21：9":
		return "1680x720"
	}
	return size
}

// mapPixelSizeToAspectRatio maps WxH to nearest common aspect (for logging /
// upstreams that only accept ratios). Ratio strings pass through.
func mapPixelSizeToAspectRatio(size string) string {
	s := strings.TrimSpace(strings.ToLower(size))
	if s == "" {
		return s
	}
	if strings.Contains(s, ":") {
		return s
	}
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return size
	}
	var w, h float64
	if _, err := fmt.Sscanf(parts[0], "%f", &w); err != nil || w <= 0 {
		return size
	}
	if _, err := fmt.Sscanf(parts[1], "%f", &h); err != nil || h <= 0 {
		return size
	}
	ratio := w / h
	candidates := []struct {
		name  string
		ratio float64
	}{
		{"1:1", 1},
		{"4:3", 4.0 / 3.0},
		{"3:4", 3.0 / 4.0},
		{"16:9", 16.0 / 9.0},
		{"9:16", 9.0 / 16.0},
		{"21:9", 21.0 / 9.0},
	}
	best := "16:9"
	bestDiff := math.MaxFloat64
	for _, c := range candidates {
		diff := math.Abs(ratio - c.ratio)
		if diff < bestDiff {
			bestDiff = diff
			best = c.name
		}
	}
	return best
}

// resolutionFromPixelSize derives 480p/720p/1080p from the shorter side of WxH.
func resolutionFromPixelSize(size string) string {
	s := strings.TrimSpace(strings.ToLower(size))
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return ""
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return ""
	}
	short := w
	if h < w {
		short = h
	}
	switch {
	case short >= 1080:
		return "1080p"
	case short >= 720:
		return "720p"
	case short >= 480:
		return "480p"
	default:
		return "720p"
	}
}

func metadataMap(bodyMap map[string]interface{}) map[string]interface{} {
	if bodyMap == nil {
		return nil
	}
	raw, ok := bodyMap["metadata"]
	if !ok || raw == nil {
		m := map[string]interface{}{}
		bodyMap["metadata"] = m
		return m
	}
	switch m := raw.(type) {
	case map[string]interface{}:
		return m
	default:
		m2 := map[string]interface{}{}
		bodyMap["metadata"] = m2
		return m2
	}
}

func metadataString(meta map[string]interface{}, key string) string {
	if meta == nil {
		return ""
	}
	v, ok := meta[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

// normalizeVideoBodyMap unifies client size/resolution for Sora-compatible
// upstreams so callers can send either multipart or JSON, and either WxH or
// aspect-ratio size, without per-model branching.
func normalizeVideoBodyMap(bodyMap map[string]interface{}, info *relaycommon.RelayInfo) {
	if bodyMap == nil {
		return
	}

	size := strings.TrimSpace(fmt.Sprint(bodyMap["size"]))
	if size == "<nil>" {
		size = ""
	}
	if size != "" {
		// Prefer pixel size: OhMyBB rejects ratios; aistarslab remaps WxH→ratio itself.
		bodyMap["size"] = mapAspectRatioToPixelSize(size)
		size = strings.TrimSpace(fmt.Sprint(bodyMap["size"]))
	}

	model := ""
	if info != nil {
		model = info.UpstreamModelName
		if model == "" {
			model = info.OriginModelName
		}
	}
	if model == "" {
		model = strings.TrimSpace(fmt.Sprint(bodyMap["model"]))
	}

	meta := metadataMap(bodyMap)

	// Promote top-level resolution / aspect_ratio / ratio into metadata when missing.
	if metadataString(meta, "resolution") == "" {
		if r := strings.TrimSpace(fmt.Sprint(bodyMap["resolution"])); r != "" && r != "<nil>" {
			meta["resolution"] = r
		}
	}
	if metadataString(meta, "aspect_ratio") == "" {
		if ar := strings.TrimSpace(fmt.Sprint(bodyMap["aspect_ratio"])); ar != "" && ar != "<nil>" {
			meta["aspect_ratio"] = ar
		} else if r := strings.TrimSpace(fmt.Sprint(bodyMap["ratio"])); r != "" && r != "<nil>" {
			meta["aspect_ratio"] = r
		}
	}

	// Seedance on aistarslab requires metadata.resolution; derive from WxH when absent.
	if isSeedanceLikeModel(model) && metadataString(meta, "resolution") == "" {
		if res := resolutionFromPixelSize(size); res != "" {
			meta["resolution"] = res
		} else if forcesJSONVideoUpstream(info) {
			// Default for ratio-only / missing size on seedance upstreams.
			meta["resolution"] = "720p"
		}
	}

	// Drop empty metadata object.
	if len(meta) == 0 {
		delete(bodyMap, "metadata")
	}
}

// multipartFormToBodyMap copies text fields into a JSON-serializable map.
// File parts become data URLs under input_reference / images when present.
func multipartFormToBodyMap(form *multipart.Form, upstreamModel string) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	if form == nil {
		return body, nil
	}

	for key, values := range form.Value {
		if len(values) == 0 {
			continue
		}
		v := strings.TrimSpace(values[0])
		switch key {
		case "model":
			continue // set by caller to UpstreamModelName
		case "seconds", "duration", "size", "prompt", "mode",
			"image", "input_reference", "aspect_ratio", "ratio", "resolution":
			if v != "" {
				body[key] = v
			}
		case "generate_audio", "watermark", "draft":
			if b, ok := parseFormBool(v); ok {
				body[key] = b
			}
		case "images":
			var imgs []string
			for _, item := range values {
				item = strings.TrimSpace(item)
				if item != "" {
					imgs = append(imgs, item)
				}
			}
			if len(imgs) > 0 {
				body["images"] = imgs
			}
		case "metadata":
			var meta map[string]interface{}
			if err := common.Unmarshal([]byte(v), &meta); err == nil {
				body["metadata"] = meta
			}
		default:
			// Unknown fields go to metadata (same as ValidateMultipartDirect path).
			meta := metadataMap(body)
			if intVal, err := strconv.Atoi(v); err == nil {
				meta[key] = intVal
			} else if floatVal, err := strconv.ParseFloat(v, 64); err == nil {
				meta[key] = floatVal
			} else if b, ok := parseFormBool(v); ok && (v == "true" || v == "false" || v == "1" || v == "0") {
				meta[key] = b
			} else {
				meta[key] = v
			}
		}
	}

	body["model"] = upstreamModel

	var dataURLs []string
	for _, key := range openaiMultipartImageKeys {
		for _, fh := range form.File[key] {
			u, err := fileHeaderToDataURL(fh)
			if err != nil {
				return nil, err
			}
			if u != "" {
				dataURLs = append(dataURLs, u)
			}
		}
	}
	if len(dataURLs) == 1 {
		body["input_reference"] = dataURLs[0]
	} else if len(dataURLs) > 1 {
		body["images"] = dataURLs
	}

	return body, nil
}

func parseFormBool(s string) (bool, bool) {
	ls := strings.ToLower(strings.TrimSpace(s))
	switch ls {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

func fileHeaderToDataURL(fh *multipart.FileHeader) (string, error) {
	if fh == nil {
		return "", nil
	}
	f, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", nil
	}
	ct := fh.Header.Get("Content-Type")
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(raw)
	}
	if !strings.HasPrefix(ct, "image/") {
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		switch ext {
		case ".png":
			ct = "image/png"
		case ".jpg", ".jpeg":
			ct = "image/jpeg"
		case ".webp":
			ct = "image/webp"
		case ".gif":
			ct = "image/gif"
		default:
			ct = "application/octet-stream"
		}
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

// extractUpstreamVideoError pulls a human-readable error from failed upstream bodies.
func extractUpstreamVideoError(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	if msg := strings.TrimSpace(gjson.GetBytes(body, "error.message").String()); msg != "" {
		return msg
	}
	if msg := strings.TrimSpace(gjson.GetBytes(body, "msg").String()); msg != "" {
		return msg
	}
	if msg := strings.TrimSpace(gjson.GetBytes(body, "message").String()); msg != "" {
		return msg
	}
	if msg := strings.TrimSpace(gjson.GetBytes(body, "error").String()); msg != "" && msg[0] != '{' {
		return msg
	}
	return ""
}
