package openai

import (
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Image-via-videos: some upstreams (e.g. aistarslab OpenAI-compatible base) only
// expose image generation through POST /v1/videos (async). Clients still call
// OpenAI Images API; we submit/poll upstream and return dto.ImageResponse.

const (
	imageViaVideosPollInterval = 5 * time.Second
	imageViaVideosInitialWait  = 2 * time.Second
	// Keep total wait long enough that slow image jobs finish instead of
	// client/proxy aborting while upstream already billed the request.
	imageViaVideosMaxWait = 10 * time.Minute
	imageViaVideosHTTPTO  = 60 * time.Second
)

type imageViaVideosCreateRequest struct {
	Model    string                      `json:"model"`
	Prompt   string                      `json:"prompt"`
	Size     string                      `json:"size,omitempty"`
	N        int                         `json:"n,omitempty"`
	Metadata *imageViaVideosCreateMeta   `json:"metadata,omitempty"`
}

type imageViaVideosCreateMeta struct {
	Resolution string `json:"resolution,omitempty"`
	Size       string `json:"size,omitempty"`
}

func shouldRelayImageViaVideos(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	if info.ChannelOtherSettings.ImageViaVideos {
		return true
	}
	if info.ChannelType == constant.ChannelTypeSora {
		return true
	}
	base := strings.ToLower(strings.TrimSpace(info.ChannelBaseUrl))
	if strings.Contains(base, "aistarslab.com") {
		return true
	}
	return false
}

func isImageViaVideosMode(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	if info.RelayMode != relayconstant.RelayModeImagesGenerations &&
		info.RelayMode != relayconstant.RelayModeImagesEdits {
		return false
	}
	return shouldRelayImageViaVideos(info)
}

// mapOpenAIImageSizeToVideoAspect maps OpenAI WxH sizes to aistarslab-style
// aspect ratios (1:1 / 16:9 / 9:16 / 4:3 / 3:4). Already-ratio strings pass through.
func mapOpenAIImageSizeToVideoAspect(size string) string {
	s := strings.TrimSpace(strings.ToLower(size))
	if s == "" || s == "auto" {
		return "1:1"
	}
	if strings.Contains(s, ":") {
		return s
	}
	// Prefer known OpenAI / GPT-Image size presets over pure ratio distance.
	switch s {
	case "256x256", "512x512", "1024x1024":
		return "1:1"
	case "1024x1536", "1024x1792", "768x1344":
		return "9:16"
	case "1536x1024", "1792x1024", "1344x768":
		return "16:9"
	}

	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return "1:1"
	}
	var w, h float64
	if _, err := fmt.Sscanf(parts[0], "%f", &w); err != nil || w <= 0 {
		return "1:1"
	}
	if _, err := fmt.Sscanf(parts[1], "%f", &h); err != nil || h <= 0 {
		return "1:1"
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
	}
	best := "1:1"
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

func mapImageQualityToResolution(quality string) string {
	q := strings.TrimSpace(quality)
	if q == "" {
		return ""
	}
	switch strings.ToLower(q) {
	case "high", "hd", "2k":
		return "2K"
	case "medium", "standard", "1k":
		return "1K"
	case "low":
		return "1K"
	case "4k":
		return "4K"
	default:
		upper := strings.ToUpper(q)
		if upper == "1K" || upper == "2K" || upper == "4K" {
			return upper
		}
		return ""
	}
}

func convertImageRequestToVideosCreate(request dto.ImageRequest) imageViaVideosCreateRequest {
	n := 1
	if request.N != nil && *request.N > 0 {
		n = int(*request.N)
	}
	out := imageViaVideosCreateRequest{
		Model:  request.Model,
		Prompt: request.Prompt,
		Size:   mapOpenAIImageSizeToVideoAspect(request.Size),
		N:      n,
	}
	if res := mapImageQualityToResolution(request.Quality); res != "" {
		out.Metadata = &imageViaVideosCreateMeta{Resolution: res}
	}
	return out
}

func imageViaVideosHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseFormat := strings.TrimSpace(c.GetString("response_format"))
	if responseFormat == "" && info != nil {
		// fall through; url is default
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	service.CloseResponseBodyGracefully(resp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("upstream video create failed: %s", truncateForError(string(body), 500)),
			types.ErrorCodeBadResponseStatusCode,
			resp.StatusCode,
		)
	}

	if errMsg := gjson.GetBytes(body, "error.message").String(); errMsg != "" {
		code := gjson.GetBytes(body, "error.code").String()
		errType := gjson.GetBytes(body, "error.type").String()
		if errType == "" {
			errType = "upstream_error"
		}
		return nil, types.WithOpenAIError(types.OpenAIError{
			Message: errMsg,
			Type:    errType,
			Code:    code,
		}, resp.StatusCode)
	}

	taskID := strings.TrimSpace(gjson.GetBytes(body, "id").String())
	if taskID == "" {
		taskID = strings.TrimSpace(gjson.GetBytes(body, "task_id").String())
	}
	if taskID == "" {
		return nil, types.NewError(fmt.Errorf("upstream video create missing task id: %s", truncateForError(string(body), 500)), types.ErrorCodeBadResponseBody)
	}

	logger.LogDebug(c, fmt.Sprintf("image_via_videos: created task %s, polling up to %s", taskID, imageViaVideosMaxWait))

	finalBody, resultURL, pollErr := pollImageViaVideosTask(c, info, taskID)
	if pollErr != nil {
		return nil, types.NewError(pollErr, types.ErrorCodeBadResponse)
	}
	if resultURL == "" {
		resultURL = extractImageViaVideosResultURL(finalBody)
	}
	if resultURL == "" {
		return nil, types.NewError(fmt.Errorf("image task completed without result url"), types.ErrorCodeBadResponseBody)
	}

	imageResp := dto.ImageResponse{
		Created: info.StartTime.Unix(),
		Data:    []dto.ImageData{},
	}
	item := dto.ImageData{}
	if strings.EqualFold(responseFormat, "b64_json") {
		b64, dlErr := downloadImageAsBase64(info, resultURL)
		if dlErr != nil {
			logger.LogWarn(c, "image_via_videos: b64 download failed, fallback to url: "+dlErr.Error())
			item.Url = resultURL
		} else {
			item.B64Json = b64
		}
	} else {
		item.Url = resultURL
	}
	imageResp.Data = append(imageResp.Data, item)
	// Do not attach upstream video-task JSON as metadata — keep OpenAI Images shape
	// so clients can reliably use data[0].url across all image models.

	jsonResponse, err := common.Marshal(imageResp)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	service.IOCopyBytesGracefully(c, resp, jsonResponse)

	usage := &dto.Usage{}
	return usage, nil
}

func pollImageViaVideosTask(c *gin.Context, info *relaycommon.RelayInfo, taskID string) ([]byte, string, error) {
	deadline := time.Now().Add(imageViaVideosMaxWait)
	time.Sleep(imageViaVideosInitialWait)

	var lastBody []byte
	step := 0
	for time.Now().Before(deadline) {
		step++
		if c.Request != nil && c.Request.Context().Err() != nil {
			return lastBody, "", fmt.Errorf("client canceled while waiting for image task %s", taskID)
		}

		body, status, err := fetchImageViaVideosTask(info, taskID)
		lastBody = body
		if err != nil {
			logger.LogWarn(c, fmt.Sprintf("image_via_videos poll step %d err: %v", step, err))
			time.Sleep(imageViaVideosPollInterval)
			continue
		}

		st := strings.ToLower(strings.TrimSpace(status))
		resultURL := extractImageViaVideosResultURL(body)
		logger.LogDebug(c, fmt.Sprintf("image_via_videos poll step %d status=%s has_url=%v", step, st, resultURL != ""))

		switch st {
		case "completed", "succeeded", "success":
			if resultURL == "" {
				return body, "", fmt.Errorf("image task %s completed without result url", taskID)
			}
			return body, resultURL, nil
		case "failed", "cancelled", "canceled", "error":
			msg := gjson.GetBytes(body, "error.message").String()
			if msg == "" {
				msg = "image task failed"
			}
			return body, "", fmt.Errorf("%s", msg)
		case "unknown", "":
			if resultURL != "" {
				return body, resultURL, nil
			}
		}

		time.Sleep(imageViaVideosPollInterval)
	}
	return lastBody, "", fmt.Errorf("image task %s timed out after %s", taskID, imageViaVideosMaxWait)
}

func fetchImageViaVideosTask(info *relaycommon.RelayInfo, taskID string) ([]byte, string, error) {
	url := fmt.Sprintf("%s/v1/videos/%s", strings.TrimRight(info.ChannelBaseUrl, "/"), taskID)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+info.ApiKey)

	client := &http.Client{Timeout: imageViaVideosHTTPTO}
	if info.ChannelSetting.Proxy != "" {
		proxyClient, proxyErr := service.GetHttpClientWithProxy(info.ChannelSetting.Proxy)
		if proxyErr != nil {
			return nil, "", proxyErr
		}
		client = proxyClient
		client.Timeout = imageViaVideosHTTPTO
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return body, "", fmt.Errorf("status %d: %s", resp.StatusCode, truncateForError(string(body), 300))
	}
	status := gjson.GetBytes(body, "status").String()
	return body, status, nil
}

func extractImageViaVideosResultURL(respBody []byte) string {
	for _, path := range []string{
		"metadata.result_url",
		"metadata.url",
		"metadata.video_url",
		"url",
		"video_url",
	} {
		u := strings.TrimSpace(gjson.GetBytes(respBody, path).String())
		if u != "" && strings.HasPrefix(u, "http") {
			return u
		}
	}
	return ""
}

func downloadImageAsBase64(info *relaycommon.RelayInfo, imageURL string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, imageURL, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: imageViaVideosHTTPTO}
	if info != nil && info.ChannelSetting.Proxy != "" {
		proxyClient, proxyErr := service.GetHttpClientWithProxy(info.ChannelSetting.Proxy)
		if proxyErr != nil {
			return "", proxyErr
		}
		client = proxyClient
		client.Timeout = imageViaVideosHTTPTO
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func truncateForError(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
