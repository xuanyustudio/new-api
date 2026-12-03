package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

const (
	AistarslabAliasStyleSlug        = "slug"         // xc-seedance-2.0-d8（推荐）
	AistarslabAliasStyleChannelSlug = "channel_slug" // xc-ch47-seedance-2.0
	AistarslabAliasStyleOpaque      = "opaque"       // xc-a1b2c3d4e5f6（最不暴露）
	DefaultAistarslabAliasPrefix    = "xc"
	DefaultAistarslabAliasHashLen   = 2 // slug 尾部短哈希位数
)

var nonAliasSafe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func NormalizeAistarslabAliasPrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return DefaultAistarslabAliasPrefix
	}
	p = nonAliasSafe.ReplaceAllString(p, "-")
	p = strings.Trim(p, "-._")
	if p == "" {
		return DefaultAistarslabAliasPrefix
	}
	return strings.ToLower(p)
}

func NormalizeAistarslabAliasStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case AistarslabAliasStyleChannelSlug, "channel", "ch":
		return AistarslabAliasStyleChannelSlug
	case AistarslabAliasStyleOpaque, "hash", "hide":
		return AistarslabAliasStyleOpaque
	default:
		return AistarslabAliasStyleSlug
	}
}

func sanitizeAliasModelPart(modelPart string) string {
	s := strings.TrimSpace(modelPart)
	s = strings.ReplaceAll(s, ":", "-")
	s = strings.ReplaceAll(s, "|", "-")
	s = strings.ReplaceAll(s, " ", "-")
	s = nonAliasSafe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-._")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	if s == "" {
		return "model"
	}
	// keep readable length
	runes := []rune(s)
	if len(runes) > 48 {
		s = string(runes[:48])
		s = strings.Trim(s, "-._")
	}
	return strings.ToLower(s)
}

func shortAliasHash(upstreamID string, n int) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(upstreamID)))
	hexStr := hex.EncodeToString(sum[:])
	if n <= 0 {
		n = DefaultAistarslabAliasHashLen
	}
	if n > len(hexStr) {
		n = len(hexStr)
	}
	return hexStr[:n]
}

// BuildAistarslabPublicAlias maps upstream id like "47:seedance-2.0" to a public name.
func BuildAistarslabPublicAlias(upstreamID, prefix, style string) string {
	upstreamID = strings.TrimSpace(upstreamID)
	if upstreamID == "" {
		return ""
	}
	// Keep dedicated test models unchanged for easy smoke tests.
	if strings.HasPrefix(upstreamID, "test:") {
		return upstreamID
	}
	prefix = NormalizeAistarslabAliasPrefix(prefix)
	style = NormalizeAistarslabAliasStyle(style)

	channelPart, modelPart, ok := strings.Cut(upstreamID, ":")
	if !ok {
		modelPart = upstreamID
		channelPart = "x"
	}
	channelPart = strings.TrimSpace(channelPart)
	modelSlug := sanitizeAliasModelPart(modelPart)
	hashShort := shortAliasHash(upstreamID, DefaultAistarslabAliasHashLen)
	hash12 := shortAliasHash(upstreamID, 12)

	switch style {
	case AistarslabAliasStyleOpaque:
		return fmt.Sprintf("%s-%s", prefix, hash12)
	case AistarslabAliasStyleChannelSlug:
		ch := sanitizeAliasModelPart(channelPart)
		return fmt.Sprintf("%s-ch%s-%s", prefix, ch, modelSlug)
	default:
		return fmt.Sprintf("%s-%s-%s", prefix, modelSlug, hashShort)
	}
}

// BuildAistarslabAliasMaps returns public->upstream and upstream->public maps.
func BuildAistarslabAliasMaps(upstreamIDs []string, prefix, style string) (publicToUpstream map[string]string, upstreamToPublic map[string]string) {
	publicToUpstream = make(map[string]string, len(upstreamIDs))
	upstreamToPublic = make(map[string]string, len(upstreamIDs))
	usedPublic := make(map[string]struct{}, len(upstreamIDs))

	for _, up := range upstreamIDs {
		up = strings.TrimSpace(up)
		if up == "" {
			continue
		}
		pub := BuildAistarslabPublicAlias(up, prefix, style)
		if pub == "" {
			continue
		}
		// Collision guard: widen hash digits when 2-char suffix collides.
		base := pub
		if _, exists := usedPublic[pub]; exists && publicToUpstream[pub] != up {
			pub = base + "-" + shortAliasHash(up, 2) // e.g. ...-d8-ab
			for i := 0; i < 8; i++ {
				if _, exists := usedPublic[pub]; !exists {
					break
				}
				pub = base + "-" + shortAliasHash(up+fmt.Sprintf(":%d", i), 4)
			}
		}
		usedPublic[pub] = struct{}{}
		publicToUpstream[pub] = up
		upstreamToPublic[up] = pub
	}
	return publicToUpstream, upstreamToPublic
}

// ApplyAistarslabPublicAliases updates model_mapping (always) and optionally channel.Models.
// When updateModels is true, Models is replaced with the full public alias list.
// Returns public model ids and whether models/mapping changed.
func ApplyAistarslabPublicAliases(
	channel *model.Channel,
	settings *dto.ChannelOtherSettings,
	upstreamIDs []string,
	updateModels bool,
) (publicModels []string, changed bool, err error) {
	if channel == nil || settings == nil || !settings.UpstreamPublicAliasEnabled {
		return nil, false, nil
	}
	prefix := settings.UpstreamPublicAliasPrefix
	style := settings.UpstreamPublicAliasStyle
	publicToUpstream, _ := BuildAistarslabAliasMaps(upstreamIDs, prefix, style)
	if len(publicToUpstream) == 0 {
		return nil, false, nil
	}

	publicModels = make([]string, 0, len(publicToUpstream))
	for pub := range publicToUpstream {
		publicModels = append(publicModels, pub)
	}
	sort.Strings(publicModels)

	mappingJSON, err := common.Marshal(publicToUpstream)
	if err != nil {
		return nil, false, err
	}
	mappingStr := string(mappingJSON)

	prevMapping := ""
	if channel.ModelMapping != nil {
		prevMapping = strings.TrimSpace(*channel.ModelMapping)
	}
	if prevMapping != mappingStr {
		channel.ModelMapping = &mappingStr
		changed = true
	}

	if updateModels {
		modelsCSV := strings.Join(publicModels, ",")
		if strings.TrimSpace(channel.Models) != modelsCSV {
			channel.Models = modelsCSV
			changed = true
		}
	}
	return publicModels, changed, nil
}

// PublicAliasListFromUpstream builds sorted public alias names for upstream ids.
func PublicAliasListFromUpstream(upstreamIDs []string, prefix, style string) []string {
	publicToUpstream, _ := BuildAistarslabAliasMaps(upstreamIDs, prefix, style)
	out := make([]string, 0, len(publicToUpstream))
	for pub := range publicToUpstream {
		out = append(out, pub)
	}
	sort.Strings(out)
	return out
}

// RemapAistarslabPricesToPublicAliases rewrites SyncedAistarslabPrice.ModelID from upstream to public.
func RemapAistarslabPricesToPublicAliases(prices []SyncedAistarslabPrice, upstreamToPublic map[string]string) []SyncedAistarslabPrice {
	if len(prices) == 0 || len(upstreamToPublic) == 0 {
		return prices
	}
	out := make([]SyncedAistarslabPrice, 0, len(prices))
	for _, p := range prices {
		if pub, ok := upstreamToPublic[p.ModelID]; ok && pub != "" {
			p.ModelID = pub
		}
		out = append(out, p)
	}
	return out
}
