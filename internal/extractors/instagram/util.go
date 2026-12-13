package instagram

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"

	"github.com/PuerkitoBio/goquery"
	"github.com/bytedance/sonic"
	"github.com/titanous/json5"
)

const (
	graphQLEndpoint = "https://www.instagram.com/api/graphql"
	polarisAction   = "PolarisLoggedOutDesktopWWWPostRootContentQuery"
	polarisDocID    = "27130156389949648"
	v1MediaEndpoint = "https://www.instagram.com/api/v1/media/"

	gatingAgeRestricted = 3

	igramHostname = "api-wh.igram.world"
	igramAPIBase  = "api.igram.world"
	igramHMACKey  = "7e2e09c12948cd1cd2ac0c9e5a28ad154e841accc0ab649fc484d1fa46adbebd"
	igramStaticTS = 1793951696745

	embedRetries = 3

	typeGraphVideo = "GraphVideo"
	typeGraphImage = "GraphImage"
)

var (
	embedPattern = regexp.MustCompile(
		`new ServerJS\(\)\);s\.handle\(({.*})\);requireLazy`)
	jsonScriptPattern = regexp.MustCompile(
		`(?s)<script type="application/json"[^>]*>(.*?)</script>`)
	lsdPattern = regexp.MustCompile(
		`\["LSD",\[\],\{"token":"([^"]+)"`)

	webHeaders = map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		"Accept-Language":           "en-GB,en;q=0.9",
		"Cache-Control":             "max-age=0",
		"Dnt":                       "1",
		"Priority":                  "u=0, i",
		"Sec-Ch-Ua":                 `Chromium";v="124", "Google Chrome";v="124", "Not-A.Brand";v="99`,
		"Sec-Ch-Ua-Mobile":          "?0",
		"Sec-Ch-Ua-Platform":        "macOS",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Upgrade-Insecure-Requests": "1",
		"Cookie":                    "",
	}

	homeHeaders = map[string]string{
		"User-Agent":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"Accept":             "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language":    "en-US,en;q=0.9",
		"Sec-Ch-Ua":          `"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`,
		"Sec-Ch-Ua-Mobile":   "?0",
		"Sec-Ch-Ua-Platform": `"macOS"`,
		"Sec-Fetch-Dest":     "document",
		"Sec-Fetch-Mode":     "navigate",
		"Sec-Fetch-Site":     "none",
		"Sec-Fetch-User":     "?1",
		"Cookie":             "",
	}

	gqlHeaders = map[string]string{
		"User-Agent":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"X-IG-App-ID":        "936619743392459",
		"X-ASBD-ID":          "359341",
		"X-IG-WWW-Claim":     "0",
		"Origin":             "https://www.instagram.com",
		"Accept":             "*/*",
		"Accept-Language":    "en-US,en;q=0.9",
		"Sec-Ch-Ua":          `"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`,
		"Sec-Ch-Ua-Mobile":   "?0",
		"Sec-Ch-Ua-Platform": `"macOS"`,
		"Sec-Fetch-Dest":     "empty",
		"Sec-Fetch-Mode":     "cors",
		"Sec-Fetch-Site":     "same-origin",
		"X-Requested-With":   "XMLHttpRequest",
		"Content-Type":       "application/x-www-form-urlencoded",
		"X-FB-Friendly-Name": polarisAction,
	}

	v1Headers = map[string]string{
		"User-Agent":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"X-IG-App-ID":        "936619743392459",
		"X-ASBD-ID":          "359341",
		"X-IG-WWW-Claim":     "0",
		"Origin":             "https://www.instagram.com",
		"Accept":             "*/*",
		"Accept-Language":    "en-US,en;q=0.9",
		"Sec-Ch-Ua":          `"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`,
		"Sec-Ch-Ua-Mobile":   "?0",
		"Sec-Ch-Ua-Platform": `"macOS"`,
		"Sec-Fetch-Dest":     "empty",
		"Sec-Fetch-Mode":     "cors",
		"Sec-Fetch-Site":     "same-origin",
		"X-Requested-With":   "XMLHttpRequest",
	}

	igramHeaders = map[string]string{
		"Referer": "https://igram.world/",
	}

	shareHeaders = map[string]string{
		"User-Agent": "Mozilla/5.0",
		"Cookie":     "",
	}

	postPageHeaders = map[string]string{
		"User-Agent":     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"Accept":         "text/html",
		"Sec-Fetch-Dest": "document",
		"Sec-Fetch-Mode": "navigate",
		"Sec-Fetch-Site": "none",
		"Cookie":         "",
	}
)

func ParseGQLMedia(ctx *models.ExtractorContext, data *Media) (*models.Media, error) {
	var caption string
	if data.EdgeMediaToCaption != nil && len(data.EdgeMediaToCaption.Edges) > 0 {
		caption = data.EdgeMediaToCaption.Edges[0].Node.Text
	}

	media := ctx.NewMedia()
	media.SetCaption(caption)

	switch data.Typename {
	case typeGraphVideo, "XDTGraphVideo":
		if data.VideoURL == "" {
			return nil, fmt.Errorf("empty video url")
		}
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID:     "video",
			Type:         database.MediaTypeVideo,
			VideoCodec:   database.MediaCodecAvc,
			AudioCodec:   database.MediaCodecAac,
			URL:          []string{data.VideoURL},
			ThumbnailURL: []string{data.DisplayURL},
			Width:        data.Dimensions.Width,
			Height:       data.Dimensions.Height,
		})
	case typeGraphImage, "XDTGraphImage":
		if data.DisplayURL == "" {
			return nil, fmt.Errorf("empty image url")
		}
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID: "image",
			Type:     database.MediaTypePhoto,
			URL:      []string{data.DisplayURL},
		})
	case "GraphSidecar", "XDTGraphSidecar":
		if data.EdgeSidecarToChildren != nil && len(data.EdgeSidecarToChildren.Edges) > 0 {
			edges := data.EdgeSidecarToChildren.Edges

			for i := range edges {
				node := edges[i].Node

				typename := node.Typename
				if typename == "" {
					if node.IsVideo || node.VideoURL != "" {
						typename = typeGraphVideo
					} else {
						typename = typeGraphImage
					}
				}

				switch typename {
				case typeGraphVideo, "XDTGraphVideo":
					if node.VideoURL == "" {
						continue
					}
					item := media.NewItem()
					item.AddFormats(&models.MediaFormat{
						FormatID:     "video",
						Type:         database.MediaTypeVideo,
						VideoCodec:   database.MediaCodecAvc,
						AudioCodec:   database.MediaCodecAac,
						URL:          []string{node.VideoURL},
						ThumbnailURL: []string{node.DisplayURL},
						Width:        node.Dimensions.Width,
						Height:       node.Dimensions.Height,
					})

				case typeGraphImage, "XDTGraphImage":
					if node.DisplayURL == "" {
						continue
					}
					item := media.NewItem()
					item.AddFormats(&models.MediaFormat{
						FormatID: "image",
						Type:     database.MediaTypePhoto,
						URL:      []string{node.DisplayURL},
					})
				}
			}
		}
	}

	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no media found")
	}

	return media, nil
}

func ParseEmbedGQL(body []byte) (*Media, error) {
	match := embedPattern.FindSubmatch(body)
	if len(match) < 2 {
		return nil, fmt.Errorf("gql json not found")
	}
	jsonData := match[1]

	var data map[string]any
	if err := json5.Unmarshal(jsonData, &data); err != nil {
		return nil, fmt.Errorf("failed to unmarshal JSON: %w", err)
	}
	igCtx := util.TraverseJSON(data, "contextJSON")
	if igCtx == nil {
		return nil, errEmbedNoContext
	}
	var ctxJSON ContextJSON
	switch v := igCtx.(type) {
	case string:
		if err := json5.Unmarshal([]byte(v), &ctxJSON); err != nil {
			return nil, fmt.Errorf("failed to unmarshal contextJSON: %w", err)
		}
	default:
		return nil, fmt.Errorf("unexpected type for contextJSON: %T", v)
	}
	if ctxJSON.GqlData == nil {
		return nil, fmt.Errorf("gql_data not found")
	}
	if ctxJSON.GqlData.ShortcodeMedia == nil {
		return nil, fmt.Errorf("shortcode_media not found")
	}
	return ctxJSON.GqlData.ShortcodeMedia, nil
}

var errEmbedNoContext = errors.New("contextJSON not found")

// ty InstaFix
func ParseEmbedHTML(ctx *models.ExtractorContext, body []byte) (*models.Media, error) {
	if bytes.Contains(body, []byte("WatchOnInstagram")) {
		return nil, fmt.Errorf("video blocked in embed page")
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse embed html: %w", err)
	}

	format := &models.MediaFormat{
		FormatID: "image",
		Type:     database.MediaTypePhoto,
	}
	embedMedia := doc.Find(".EmbeddedMediaImage").First()
	if embedMedia.Length() == 0 {
		embedMedia = doc.Find(".EmbeddedMediaVideo").First()
		format.FormatID = "video"
		format.Type = database.MediaTypeVideo
		format.VideoCodec = database.MediaCodecAvc
		format.AudioCodec = database.MediaCodecAac
	}
	mediaURL := bestFromSrcset(embedMedia.AttrOr("srcset", ""))
	if mediaURL == "" {
		mediaURL = embedMedia.AttrOr("src", "")
	}
	if mediaURL == "" {
		return nil, fmt.Errorf("embedded media not found")
	}
	format.URL = []string{mediaURL}

	caption := doc.Find(".Caption").First()
	caption.Find(".CaptionUsername, .CaptionComments").Remove()
	caption.Find("br").ReplaceWithHtml("\n")

	media := ctx.NewMedia()
	media.SetCaption(strings.TrimSpace(caption.Text()))
	media.NewItem().AddFormats(format)
	return media, nil
}

func MediaIDToShortcode(mediaID string) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	id, err := strconv.ParseUint(mediaID, 10, 64)
	if err != nil || id == 0 {
		return "", fmt.Errorf("invalid media id: %s", mediaID)
	}
	var shortcode []byte
	for id > 0 {
		shortcode = append([]byte{alphabet[id%64]}, shortcode...)
		id /= 64
	}
	return string(shortcode), nil
}

func ShortcodeToMediaID(shortcode string) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var id uint64
	for _, c := range shortcode {
		i := strings.IndexRune(alphabet, c)
		if i < 0 || id > (math.MaxUint64-uint64(i))/64 {
			return "", fmt.Errorf("invalid shortcode: %s", shortcode)
		}
		id = id*64 + uint64(i)
	}
	return strconv.FormatUint(id, 10), nil
}

func bestFromSrcset(srcset string) string {
	var bestURL string
	var bestWidth int
	for part := range strings.SplitSeq(srcset, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 {
			continue
		}
		width, err := strconv.Atoi(strings.TrimSuffix(fields[1], "w"))
		if err != nil {
			continue
		}
		if width > bestWidth {
			bestWidth = width
			bestURL = fields[0]
		}
	}
	return bestURL
}

func ParsePostPage(body []byte) (*PolarisMedia, error) {
	for _, match := range jsonScriptPattern.FindAllSubmatch(body, -1) {
		if !bytes.Contains(match[1], []byte("xig_polaris_media")) {
			continue
		}
		var data any
		if err := sonic.ConfigFastest.Unmarshal(match[1], &data); err != nil {
			return nil, fmt.Errorf("failed to unmarshal post page data: %w", err)
		}
		polaris := util.TraverseJSON(data, "xig_polaris_media")
		if polaris == nil {
			continue
		}
		polarisBytes, err := sonic.ConfigFastest.Marshal(polaris)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal polaris media: %w", err)
		}
		var media PolarisMedia
		if err := sonic.ConfigFastest.Unmarshal(polarisBytes, &media); err != nil {
			return nil, fmt.Errorf("failed to unmarshal polaris media: %w", err)
		}
		return &media, nil
	}
	return nil, fmt.Errorf("xig_polaris_media not found")
}

// xig_polaris_media
func ParsePolarisMedia(ctx *models.ExtractorContext, polaris *PolarisMedia) (*models.Media, error) {
	if polaris.IfNotGatedLoggedOut != nil {
		return ParseV1Media(ctx, polaris.IfNotGatedLoggedOut)
	}
	if polaris.GatingRuling != nil && polaris.GatingRuling.GatingType == gatingAgeRestricted {
		return nil, util.ErrAgeRestricted
	}
	return nil, fmt.Errorf("media not available (%s)", polaris.Typename)
}

func ParseV1Media(ctx *models.ExtractorContext, data *V1Item) (*models.Media, error) {
	media := ctx.NewMedia()
	if data.Caption != nil {
		media.SetCaption(data.Caption.Text)
	}

	items := data.CarouselMedia
	if len(items) == 0 {
		items = []*V1Item{data}
	}
	for _, it := range items {
		var image *Candidates
		if it.ImageVersions != nil {
			image = GetBestCandidate(it.ImageVersions.Candidates)
		}
		if len(it.VideoVersions) > 0 {
			video := GetBestVideoVersion(it.VideoVersions)
			format := &models.MediaFormat{
				FormatID:   "video",
				Type:       database.MediaTypeVideo,
				VideoCodec: database.MediaCodecAvc,
				AudioCodec: database.MediaCodecAac,
				URL:        []string{video.URL},
				Width:      it.OriginalWidth,
				Height:     it.OriginalHeight,
			}
			if image != nil {
				format.ThumbnailURL = []string{image.URL}
			}
			media.NewItem().AddFormats(format)
			continue
		}
		if image == nil {
			continue
		}
		media.NewItem().AddFormats(&models.MediaFormat{
			FormatID: "image",
			Type:     database.MediaTypePhoto,
			URL:      []string{image.URL},
		})
	}

	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no media found")
	}
	return media, nil
}

func IGramBodyFromURL(contentURL string) (io.Reader, error) {
	return igramBuildPayload(map[string]string{
		"target_url": contentURL,
	})
}

func IGramBodyFromParams(params map[string]string) (io.Reader, error) {
	return igramBuildPayload(params)
}

func igramBuildPayload(urlParams map[string]string) (io.Reader, error) {
	nowMs := time.Now().UnixMilli()
	serverMs := getIGramServerTime()

	drift := serverMs - nowMs
	var correction int64
	if drift >= 60000 || drift <= -60000 {
		correction = drift
	}
	ts := nowMs + correction

	// partial payload fields that get signed
	partial := map[string]any{
		"_sc": 0,
		"_ef": 0,
		"_df": 0,
	}
	for k, v := range urlParams {
		partial[k] = v
	}

	sig, err := igramSign(partial, ts)
	if err != nil {
		return nil, err
	}

	// assemble final payload
	final := make(map[string]any, len(partial)+5)
	for k, v := range partial {
		final[k] = v
	}
	final["ts"] = ts
	final["_ts"] = igramStaticTS
	final["_tsc"] = correction
	final["_sv"] = 2
	final["_s"] = sig

	jsonBytes, err := sonic.ConfigFastest.Marshal(final)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %w", err)
	}

	return strings.NewReader(string(jsonBytes)), nil
}

func igramSign(partial map[string]any, ts int64) (string, error) {
	// sonic.ConfigStd sorts map keys alphabetically, matching
	// the signing: JSON.stringify(sorted_partial) + String(ts)
	jsonBytes, err := sonic.ConfigStd.Marshal(partial)
	if err != nil {
		return "", fmt.Errorf("failed to marshal partial payload: %w", err)
	}

	data := string(jsonBytes) + strconv.FormatInt(ts, 10)

	keyBytes, err := hex.DecodeString(igramHMACKey)
	if err != nil {
		return "", fmt.Errorf("failed to decode HMAC key: %w", err)
	}

	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func getIGramServerTime() int64 {
	apiURL := fmt.Sprintf("https://%s/msec", igramAPIBase)
	resp, err := http.Get(apiURL)
	if err != nil {
		return time.Now().UnixMilli()
	}
	defer resp.Body.Close()

	var result struct {
		Msec float64 `json:"msec"`
	}
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	if err := decoder.Decode(&result); err != nil {
		return time.Now().UnixMilli()
	}
	return int64(result.Msec * 1000)
}

func ParseIGramResponse(body []byte) (*IGramResponse, error) {
	// try to unmarshal as a single IGramMedia and then as a slice
	var media IGramMedia

	if err := sonic.ConfigFastest.Unmarshal(body, &media); err != nil {
		// try with slice
		var mediaList []*IGramMedia
		if err := sonic.ConfigFastest.Unmarshal(body, &mediaList); err != nil {
			return nil, fmt.Errorf("failed to decode response: %w", err)
		}
		return &IGramResponse{
			Items: mediaList,
		}, nil
	}
	if media.Success != nil && !(*media.Success) {
		return nil, util.ErrUnavailable
	}
	return &IGramResponse{
		Items: []*IGramMedia{&media},
	}, nil
}

func GetCDNURL(contentURL string) (string, error) {
	parsedURL, err := url.Parse(contentURL)
	if err != nil {
		return "", fmt.Errorf("can't parse igram URL: %w", err)
	}
	queryParams, err := url.ParseQuery(parsedURL.RawQuery)
	if err != nil {
		return "", fmt.Errorf("can't unescape igram URL: %w", err)
	}
	cdnURL := queryParams.Get("uri")
	return cdnURL, nil
}

func getGQLSession(ctx *models.ExtractorContext) (string, []*http.Cookie, error) {
	resp, err := ctx.Fetch(
		http.MethodGet, "https://www.instagram.com/",
		&networking.RequestParams{
			Headers: homeHeaders,
		},
	)
	if err != nil {
		return "", nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read response body: %w", err)
	}
	match := lsdPattern.FindSubmatch(body)
	if match == nil {
		return "", nil, fmt.Errorf("lsd token not found")
	}
	return string(match[1]), resp.Cookies(), nil
}

func GetGQLData(ctx *models.ExtractorContext) (*PolarisMedia, error) {
	mediaID, err := ShortcodeToMediaID(ctx.ContentID)
	if err != nil {
		return nil, err
	}
	lsd, cookies, err := getGQLSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get session: %w", err)
	}
	formData := url.Values{}
	formData.Set("lsd", lsd)
	formData.Set("fb_api_caller_class", "RelayModern")
	formData.Set("fb_api_req_friendly_name", polarisAction)
	variables := map[string]any{
		"media_id": mediaID,
	}
	variablesJSON, err := sonic.ConfigFastest.Marshal(variables)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal variables: %w", err)
	}
	formData.Set("variables", string(variablesJSON))
	formData.Set("server_timestamps", "true")
	formData.Set("doc_id", polarisDocID)

	graphHeaders := maps.Clone(gqlHeaders)
	graphHeaders["Referer"] = "https://www.instagram.com/p/" + ctx.ContentID + "/"
	graphHeaders["X-FB-LSD"] = lsd
	sessionCookies := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		if cookie.Name == "csrftoken" {
			graphHeaders["X-CSRFToken"] = cookie.Value
		}
		sessionCookies = append(sessionCookies, cookie.Name+"="+cookie.Value)
	}
	graphHeaders["Cookie"] = strings.Join(sessionCookies, "; ")
	resp, err := ctx.Fetch(
		http.MethodPost, graphQLEndpoint,
		&networking.RequestParams{
			Headers: graphHeaders,
			Body:    strings.NewReader(formData.Encode()),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("iggql_api_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}
	var response GraphQLResponse
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	if err := decoder.Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if response.Data == nil {
		return nil, fmt.Errorf("data is nil")
	}
	if response.Data.PolarisMedia == nil {
		return nil, fmt.Errorf("xig_polaris_media is nil")
	}
	return response.Data.PolarisMedia, nil
}

func GetBestCandidate(candidates []*Candidates) *Candidates {
	if len(candidates) == 0 {
		return nil
	}
	best := candidates[0]
	for _, candidate := range candidates {
		if candidate.Width > best.Width {
			best = candidate
		}
	}
	return best
}

func GetBestVideoVersion(versions []*VideoVersions) *VideoVersions {
	if len(versions) == 0 {
		return nil
	}
	best := versions[0]
	for _, version := range versions {
		if version.Width > best.Width {
			best = version
		}
	}
	return best
}

func GetV1Data(ctx *models.ExtractorContext) (*V1Item, error) {
	if len(ctx.HTTPClient.Cookies) == 0 {
		return nil, fmt.Errorf("auth cookies are required")
	}
	mediaID, err := ShortcodeToMediaID(ctx.ContentID)
	if err != nil {
		return nil, err
	}
	headers := maps.Clone(v1Headers)
	headers["Referer"] = "https://www.instagram.com/p/" + ctx.ContentID + "/"
	for _, cookie := range ctx.HTTPClient.Cookies {
		if cookie.Name == "csrftoken" {
			headers["X-CSRFToken"] = cookie.Value
		}
	}
	resp, err := ctx.Fetch(
		http.MethodGet, v1MediaEndpoint+mediaID+"/info/",
		&networking.RequestParams{
			Headers: headers,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_v1_response", resp)

	path := resp.Request.URL.Path
	if strings.HasPrefix(path, "/accounts/login") || strings.HasPrefix(path, "/consent") {
		return nil, fmt.Errorf("redirected to %s: %w", path, util.ErrAuthenticationNeeded)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("invalid response code: %s: %w", resp.Status, util.ErrAuthenticationNeeded)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}
	var info V1MediaInfo
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	if err := decoder.Decode(&info); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if len(info.Items) == 0 {
		return nil, fmt.Errorf("no items in response")
	}
	return info.Items[0], nil
}
