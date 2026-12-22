package twitter

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/models"

	"github.com/bytedance/sonic"
)

const authToken = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"

var resolutionRegex = regexp.MustCompile(`(\d+)x(\d+)`)

func BuildAPIHeaders(cookies []*http.Cookie) map[string]string {
	var csrfToken string
	for _, cookie := range cookies {
		if cookie.Name == "ct0" {
			csrfToken = cookie.Value
			break
		}
	}
	if csrfToken == "" {
		return nil
	}
	headers := map[string]string{
		"authorization":             "Bearer " + authToken,
		"x-twitter-auth-type":       "OAuth2Client",
		"x-twitter-client-language": "en",
		"x-twitter-active-user":     "yes",
	}

	if csrfToken != "" {
		headers["x-csrf-token"] = csrfToken
	}

	return headers
}

func BuildAPIQuery(tweetID string) string {
	variables := map[string]any{
		"tweetId":                tweetID,
		"withCommunity":          false,
		"includePromotedContent": false,
		"withVoice":              false,
	}

	features := map[string]any{
		"creator_subscriptions_tweet_preview_api_enabled":                         true,
		"tweetypie_unmention_optimization_enabled":                                true,
		"responsive_web_edit_tweet_api_enabled":                                   true,
		"graphql_is_translatable_rweb_tweet_is_translatable_enabled":              true,
		"view_counts_everywhere_api_enabled":                                      true,
		"longform_notetweets_consumption_enabled":                                 true,
		"responsive_web_twitter_article_tweet_consumption_enabled":                false,
		"tweet_awards_web_tipping_enabled":                                        false,
		"freedom_of_speech_not_reach_fetch_enabled":                               true,
		"standardized_nudges_misinfo":                                             true,
		"tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled": true,
		"longform_notetweets_rich_text_read_enabled":                              true,
		"longform_notetweets_inline_media_enabled":                                true,
		"responsive_web_graphql_exclude_directive_enabled":                        true,
		"verified_phone_label_enabled":                                            false,
		"responsive_web_media_download_video_enabled":                             false,
		"responsive_web_graphql_skip_user_profile_image_extensions_enabled":       false,
		"responsive_web_graphql_timeline_navigation_enabled":                      true,
		"responsive_web_enhance_cards_enabled":                                    false,
	}

	fieldToggles := map[string]any{
		"withArticleRichContentState": false,
	}

	variablesJSON, _ := sonic.ConfigFastest.Marshal(variables)
	featuresJSON, _ := sonic.ConfigFastest.Marshal(features)
	fieldTogglesJSON, _ := sonic.ConfigFastest.Marshal(fieldToggles)

	params := map[string]string{
		"variables":    string(variablesJSON),
		"features":     string(featuresJSON),
		"fieldToggles": string(fieldTogglesJSON),
	}

	query := url.Values{}
	for key, value := range params {
		query.Add(key, value)
	}
	return query.Encode()
}

func SanitizeCaption(caption string) string {
	if caption == "" {
		return ""
	}
	regex := regexp.MustCompile(`https?://t\.co/\S+`)
	return strings.TrimSpace(regex.ReplaceAllString(caption, ""))
}

func ExtractVideoFormats(media *MediaEntity) ([]*models.MediaFormat, error) {
	var formats []*models.MediaFormat

	if media.VideoInfo == nil {
		return formats, nil
	}

	duration := int32(media.VideoInfo.DurationMillis / 1000)

	for _, variant := range media.VideoInfo.Variants {
		if variant.ContentType == "video/mp4" {
			width, height := ResolutionFromURL(variant.URL)

			formats = append(formats, &models.MediaFormat{
				Type:         database.MediaTypeVideo,
				FormatID:     fmt.Sprintf("mp4_%d", variant.Bitrate),
				URL:          []string{variant.URL},
				VideoCodec:   database.MediaCodecAvc,
				AudioCodec:   database.MediaCodecAac,
				Duration:     duration,
				ThumbnailURL: []string{media.MediaURLHTTPS},
				Width:        width,
				Height:       height,
				Bitrate:      variant.Bitrate,
			})
		}
	}

	return formats, nil
}

func ResolutionFromURL(url string) (int32, int32) {
	matches := resolutionRegex.FindStringSubmatch(url)
	if len(matches) >= 3 {
		width, _ := strconv.ParseInt(matches[1], 10, 32)
		height, _ := strconv.ParseInt(matches[2], 10, 32)
		return int32(width), int32(height)
	}
	return 0, 0
}

func SyndicationToken(tweetID string) string {
	id, err := strconv.ParseFloat(tweetID, 64)
	if err != nil {
		return ""
	}
	// float64() avoids FMA on arm64, same result as js
	token := jsToString36(float64(float64(id/1e15) * math.Pi))
	return strings.NewReplacer("0", "", ".", "").Replace(token)
}

func jsToString36(value float64) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	const radix = 36
	if value == 0 {
		return "0"
	}
	integer, fraction := math.Modf(value)
	ulp := math.Nextafter(value, math.Inf(1)) - value
	delta := math.Max(math.Nextafter(0, math.Inf(1)), ulp/2)

	var fractionDigits []int
	for fraction >= delta {
		delta *= radix
		var digit float64
		// float64(): no FMA
		digit, fraction = math.Modf(float64(fraction * radix))
		fractionDigits = append(fractionDigits, int(digit))
		needsRounding := fraction > 0.5 || (fraction == 0.5 && int(digit)&1 == 1)
		if needsRounding && fraction+delta > 1 {
			carry := true
			for i := len(fractionDigits) - 1; i >= 0; i-- {
				if fractionDigits[i]+1 < radix {
					fractionDigits[i]++
					carry = false
					break
				}
				fractionDigits = fractionDigits[:i]
			}
			if carry {
				integer++
			}
			break
		}
	}

	var sb strings.Builder
	integerDigits := strconv.FormatUint(uint64(integer), radix)
	sb.WriteString(integerDigits)
	if len(fractionDigits) > 0 {
		sb.WriteByte('.')
		for _, d := range fractionDigits {
			sb.WriteByte(digits[d])
		}
	}
	return sb.String()
}

func syndicationSignature(tweetID string) [][2]string {
	id, err := strconv.ParseFloat(tweetID, 64)
	if err != nil {
		return nil
	}
	seed := int32(9)
	for _, c := range []byte(tweetID) {
		seed = imul(seed^int32(c), 387420489)
	}
	seed ^= int32(uint32(seed) >> 9)

	state := float64(seed)
	random := func() float64 {
		state += 0x6d2b79f5
		h := imul(jsInt32(state)^int32(jsUint32(state)>>15), jsInt32(state)|1)
		h ^= jsInt32(float64(h) + float64(imul(h^int32(uint32(h)>>7), h|61)))
		return float64(uint32(h^int32(uint32(h)>>14))) / (1 << 32)
	}
	randomByte := func() float64 {
		return math.Floor(random() * 256)
	}
	between := func(lo, hi float64) float64 {
		v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(randomByte()*(hi-lo))/255+lo, 'f', 2, 64), 64)
		return v
	}

	var params [][2]string
	for i := 0; float64(i) < between(4, 10); i++ {
		name := jsToString36(random())
		name = name[min(2, len(name)):min(8, len(name))]
		digits := jsNumberString(float64(id * randomByte()))
		if n := int(between(7, 15)); n < len(digits) {
			digits = digits[len(digits)-n:]
		}
		digits, _, _ = strings.Cut(digits, "e")
		if digits == "" {
			digits = "-1"
		}
		reversed := []byte(digits)
		slices.Reverse(reversed)
		value := math.NaN()
		if r := strings.ReplaceAll(string(reversed), "0", ""); r == "" {
			value = 0
		} else if n, err := strconv.ParseFloat(r, 64); err == nil {
			value = n
		}
		encoded := "NaN"
		if !math.IsNaN(value) {
			encoded = strings.Replace(jsToString36(float64(value*math.Pi)), ".", "8", 1)
		}
		params = setParam(params, name, encoded)
	}
	return jsKeyOrder(params)
}

// like assigning to a js object
func setParam(params [][2]string, name, value string) [][2]string {
	for i := range params {
		if params[i][0] == name {
			params[i][1] = value
			return params
		}
	}
	return append(params, [2]string{name, value})
}

// js objects list integer-like keys first, in ascending order
func jsKeyOrder(params [][2]string) [][2]string {
	index := func(k string) (uint64, bool) {
		n, err := strconv.ParseUint(k, 10, 32)
		return n, err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == k
	}
	slices.SortStableFunc(params, func(a, b [2]string) int {
		na, ia := index(a[0])
		nb, ib := index(b[0])
		switch {
		case ia && ib:
			return cmp.Compare(na, nb)
		case ia:
			return -1
		case ib:
			return 1
		}
		return 0
	})
	return params
}

func imul(a, b int32) int32 {
	return int32(uint32(a) * uint32(b))
}

// ToUint32/ToInt32 of a js number
func jsUint32(v float64) uint32 {
	return uint32(int64(math.Trunc(math.Mod(v, 1<<32))))
}

func jsInt32(v float64) int32 {
	return int32(jsUint32(v))
}

// Number#toString of a non negative js number
func jsNumberString(v float64) string {
	if v >= 1e21 {
		return strconv.FormatFloat(v, 'e', -1, 64)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
