package sora

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel/task/facepass"
	"github.com/QuantumNous/new-api/service"
)

var openaiImageURLBodyKeys = []string{
	"images", "image", "input_reference", "referenceImages", "reference_images",
}

var openaiMultipartImageKeys = []string{
	"input_reference", "image", "images", "reference_images", "referenceImages", "file",
}

func openaiFacePassEnabled(settings dto.ChannelOtherSettings) bool {
	return facepass.BoolDefaultTrue(settings.OpenaiFacePass)
}

func openaiFaceOptsFromSettings(settings dto.ChannelOtherSettings) facepass.Options {
	return facepass.NormalizeOptions(facepass.Options{
		SingleEye: facepass.BoolDefaultTrue(settings.OpenaiFaceSingleEye),
		Size:      facepass.ClampSize(settings.OpenaiFaceSize),
	})
}

// applyOpenaiFacePassJSON processes images in bodyMap and rewrites URL fields.
// http(s) URLs and data: URLs (from multipart→JSON conversion) are both handled.
func applyOpenaiFacePassJSON(bodyMap map[string]interface{}, proxy string, opts facepass.Options) error {
	if bodyMap == nil {
		return nil
	}
	urls := facepass.CollectImageURLs(bodyMap, openaiImageURLBodyKeys)
	blobs := collectDataURLImageBlobs(bodyMap, openaiImageURLBodyKeys)
	if len(urls) == 0 && len(blobs) == 0 {
		return nil
	}
	outURLs, err := facepass.Process(blobs, urls, proxy, opts, "openai_face_pass")
	if err != nil {
		return err
	}
	if len(outURLs) == 0 {
		return nil
	}
	rewriteJSONImageURLs(bodyMap, outURLs)
	return nil
}

// collectDataURLImageBlobs extracts image bytes from data: URL fields so that
// multipart→JSON conversions still go through face-pass before upstream.
func collectDataURLImageBlobs(bodyMap map[string]interface{}, keys []string) [][]byte {
	if bodyMap == nil {
		return nil
	}
	out := make([][]byte, 0)
	add := func(s string) {
		s = strings.TrimSpace(s)
		if !strings.HasPrefix(strings.ToLower(s), "data:") {
			return
		}
		raw, err := decodeDataURLImage(s)
		if err != nil || len(raw) == 0 {
			return
		}
		out = append(out, raw)
	}
	for _, key := range keys {
		v, ok := bodyMap[key]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			add(t)
		case []string:
			for _, s := range t {
				add(s)
			}
		case []interface{}:
			for _, item := range t {
				if s, ok := item.(string); ok {
					add(s)
				}
			}
		}
	}
	return out
}

func decodeDataURLImage(dataURL string) ([]byte, error) {
	// data:[<mediatype>][;base64],<data>
	comma := strings.Index(dataURL, ",")
	if comma < 0 {
		return nil, fmt.Errorf("invalid data url")
	}
	meta := strings.ToLower(dataURL[:comma])
	payload := dataURL[comma+1:]
	if !strings.Contains(meta, ";base64") {
		return nil, fmt.Errorf("data url not base64")
	}
	if strings.Contains(meta, "image/") || strings.HasPrefix(meta, "data:;") || strings.HasPrefix(meta, "data:application/octet-stream") {
		raw, err := decodeBase64Payload(payload)
		return raw, err
	}
	// Still try — multipart conversion may omit a precise mime.
	return decodeBase64Payload(payload)
}

func decodeBase64Payload(payload string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		// Some clients emit raw/url-safe base64 without padding.
		raw, err = base64.RawStdEncoding.DecodeString(payload)
		if err != nil {
			raw, err = base64.URLEncoding.DecodeString(payload)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty data url payload")
	}
	return raw, nil
}

func rewriteJSONImageURLs(bodyMap map[string]interface{}, outURLs []string) {
	hadImagesArray := false
	if v, ok := bodyMap["images"]; ok {
		switch v.(type) {
		case []interface{}, []string:
			hadImagesArray = true
		}
	}
	hadInputRef := false
	if _, ok := bodyMap["input_reference"]; ok {
		hadInputRef = true
	}

	for _, key := range openaiImageURLBodyKeys {
		delete(bodyMap, key)
	}

	if hadImagesArray || len(outURLs) > 1 || !hadInputRef {
		bodyMap["images"] = outURLs
		return
	}
	bodyMap["input_reference"] = outURLs[0]
}

// applyOpenaiFacePassMultipart processes multipart images and rebuilds the form.
// Returns (nil, "", nil) when there is nothing to process.
func applyOpenaiFacePassMultipart(form *multipart.Form, proxy string, opts facepass.Options, upstreamModel string) (io.Reader, string, error) {
	bodyMap := multipartFormValuesToMap(form)
	urls := facepass.CollectImageURLs(bodyMap, openaiImageURLBodyKeys)
	blobs, err := facepass.CollectMultipartImageBlobs(form, openaiMultipartImageKeys)
	if err != nil {
		return nil, "", err
	}
	if len(urls) == 0 && len(blobs) == 0 {
		common.SysLog("[openai_face_pass] multipart skipped; no images")
		return nil, "", nil
	}
	common.SysLog(fmt.Sprintf("[openai_face_pass] multipart facePass=true singleEye=%v size=%d image_urls=%d blobs=%d",
		opts.SingleEye, opts.Size, len(urls), len(blobs)))
	outURLs, err := facepass.Process(blobs, urls, proxy, opts, "openai_face_pass")
	if err != nil {
		return nil, "", err
	}
	if len(outURLs) == 0 {
		return nil, "", nil
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	for key, values := range form.Value {
		if key == "model" || isOpenaiImageURLField(key) {
			continue
		}
		for _, v := range values {
			_ = writer.WriteField(key, v)
		}
	}
	if upstreamModel != "" {
		_ = writer.WriteField("model", upstreamModel)
	}

	hasSeconds := len(form.Value["seconds"]) > 0
	durationVal := ""
	if vals := form.Value["duration"]; len(vals) > 0 {
		durationVal = strings.TrimSpace(vals[0])
	}
	if !hasSeconds && durationVal != "" {
		_ = writer.WriteField("seconds", durationVal)
	}
	if len(form.Value["duration"]) == 0 {
		if secs := form.Value["seconds"]; len(secs) > 0 && strings.TrimSpace(secs[0]) != "" {
			_ = writer.WriteField("duration", strings.TrimSpace(secs[0]))
		}
	}

	// Write processed refs once. Emitting both input_reference file parts AND
	// images=URL fields makes OhMyBB/Seedance count each image twice (4→8, 6→12
	// then hit the "max 9 references" error).
	for i, u := range outURLs {
		data, err := downloadProcessedImage(u)
		if err != nil {
			_ = writer.Close()
			return nil, "", fmt.Errorf("download face-pass result[%d]: %w", i, err)
		}
		filename := fmt.Sprintf("ref_%d.webp", i)
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="input_reference"; filename="%s"`, filename))
		h.Set("Content-Type", "image/webp")
		part, err := writer.CreatePart(h)
		if err != nil {
			_ = writer.Close()
			return nil, "", err
		}
		if _, err := part.Write(data); err != nil {
			_ = writer.Close()
			return nil, "", err
		}
	}

	for fieldName, fileHeaders := range form.File {
		if isOpenaiImageFileField(fieldName) {
			continue
		}
		for _, fh := range fileHeaders {
			if fh == nil {
				continue
			}
			f, err := fh.Open()
			if err != nil {
				continue
			}
			ct := fh.Header.Get("Content-Type")
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fh.Filename))
			if ct != "" {
				h.Set("Content-Type", ct)
			}
			part, err := writer.CreatePart(h)
			if err != nil {
				f.Close()
				continue
			}
			_, _ = io.Copy(part, f)
			f.Close()
		}
	}

	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}

func multipartFormValuesToMap(form *multipart.Form) map[string]interface{} {
	out := map[string]interface{}{}
	if form == nil {
		return out
	}
	for key, values := range form.Value {
		if len(values) == 0 {
			continue
		}
		if isOpenaiImageURLField(key) && len(values) > 1 {
			cp := make([]string, len(values))
			copy(cp, values)
			out[key] = cp
			continue
		}
		out[key] = values[0]
	}
	return out
}

func isOpenaiImageURLField(key string) bool {
	switch key {
	case "images", "image", "input_reference", "referenceImages", "reference_images":
		return true
	default:
		return false
	}
}

func isOpenaiImageFileField(key string) bool {
	switch key {
	case "input_reference", "image", "images", "reference_images", "referenceImages", "file":
		return true
	default:
		return false
	}
}

func downloadProcessedImage(rawURL string) ([]byte, error) {
	resp, err := service.DoDownloadRequest(rawURL, "openai_face_pass")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const maxBytes = 20 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("image exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func hasJSONImages(bodyMap map[string]interface{}) bool {
	return len(facepass.CollectImageURLs(bodyMap, openaiImageURLBodyKeys)) > 0
}

// multipartHasImages reports whether form has image files or image URL fields.
func multipartHasImages(form *multipart.Form) bool {
	if form == nil {
		return false
	}
	bodyMap := multipartFormValuesToMap(form)
	if len(facepass.CollectImageURLs(bodyMap, openaiImageURLBodyKeys)) > 0 {
		return true
	}
	for _, key := range openaiMultipartImageKeys {
		if len(form.File[key]) > 0 {
			return true
		}
	}
	return false
}
