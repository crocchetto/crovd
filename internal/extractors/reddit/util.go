package reddit

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
	"github.com/govdbot/govd/internal/util/parser/m3u8"

	"github.com/bytedance/sonic"
)

const (
	hlsURLFormat = "https://v.redd.it/%s/HLSPlaylist.m3u8"

	vxRedditBase = "https://vxreddit.com/"

	embedBase = "https://embed.reddit.com/"
	// the embed needs an existing subreddit
	embedFallbackSub = "r/golang/"
)

var (
	videoURLPattern = regexp.MustCompile(`https?://v\.redd\.it/([^/]+)`)

	vxRedditHeaders = map[string]string{
		"User-Agent": "TelegramBot (like TwitterBot)",
	}

	embedHeaders = map[string]string{
		"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
		"Cookie":          "",
	}

	galleryIDPattern = regexp.MustCompile(`preview\.redd\.it/(?:[^/?]*-)?([a-z0-9]+)\.([a-z0-9]+)`)
	postIDPattern    = regexp.MustCompile(`reddit\.com/(?:(?:r|u|user)/[^/]+/)?(?:gallery|comments)/([a-z0-9]+)`)
)

func GetHLSFormats(
	ctx *models.ExtractorContext,
	videoURL string,
	duration int32,
) ([]*models.MediaFormat, error) {
	matches := videoURLPattern.FindStringSubmatch(videoURL)
	if len(matches) < 2 {
		return nil, nil
	}

	videoID := matches[1]
	hlsURL := fmt.Sprintf(hlsURLFormat, videoID)

	formats, err := m3u8.ParseM3U8FromURL(ctx, hlsURL, nil)
	if err != nil {
		return nil, err
	}

	if duration > 0 {
		for _, format := range formats {
			format.Duration = duration
		}
	}

	return formats, nil
}

func ParseEmbedPost(doc *goquery.Document) (*EmbedPost, error) {
	data, ok := doc.Find("shreddit-screenview-data").First().Attr("data")
	if !ok {
		return nil, fmt.Errorf("embed page has no post data")
	}
	var screenview EmbedScreenview
	if err := sonic.ConfigFastest.UnmarshalFromString(data, &screenview); err != nil {
		return nil, fmt.Errorf("failed to parse embed post data: %w", err)
	}
	if screenview.Post == nil || screenview.Post.ID == "" {
		return nil, fmt.Errorf("embed page has no post data")
	}
	if screenview.Post.Type == "" {
		// deleted or removed
		return nil, util.ErrUnavailable
	}
	return screenview.Post, nil
}

func EmbedTitle(doc *goquery.Document) string {
	title := doc.Find("shreddit-embed-title").First().Text()
	if title == "" {
		title = doc.Find("h1").First().Text()
	}
	return strings.TrimSpace(title)
}

func ParseEmbedMedia(
	ctx *models.ExtractorContext,
	media *models.Media,
	doc *goquery.Document,
	post *EmbedPost,
) (*models.Media, error) {
	switch post.Type {
	case "text":
		return nil, nil

	case "image":
		if !strings.HasPrefix(post.URL, "https://i.redd.it/") {
			return nil, fmt.Errorf("unexpected image url: %s", post.URL)
		}
		media.NewItem().AddFormats(&models.MediaFormat{
			FormatID: "photo",
			Type:     database.MediaTypePhoto,
			URL:      []string{post.URL},
		})
		return media, nil

	case "gallery":
		var images []string
		doc.Find("gallery-carousel faceplate-img").Each(func(_ int, s *goquery.Selection) {
			matches := galleryIDPattern.FindStringSubmatch(s.AttrOr("src", ""))
			if len(matches) == 3 {
				images = append(images, matches[1]+"."+matches[2])
			}
		})
		if len(images) == 0 {
			return nil, fmt.Errorf("no images found in embed gallery")
		}
		for _, image := range images {
			if strings.HasSuffix(image, ".gif") {
				return nil, fmt.Errorf("embed gallery with animated images")
			}
		}
		for _, image := range images {
			media.NewItem().AddFormats(&models.MediaFormat{
				FormatID: "photo",
				Type:     database.MediaTypePhoto,
				URL:      []string{"https://i.redd.it/" + image},
			})
		}
		return media, nil

	case "gif":
		src := doc.Find("shreddit-player").First().AttrOr("src", "")
		if src == "" {
			return nil, fmt.Errorf("no player found in embed page")
		}
		media.NewItem().AddFormats(&models.MediaFormat{
			FormatID:   "gif",
			Type:       database.MediaTypeVideo,
			VideoCodec: database.MediaCodecAvc,
			AudioCodec: database.MediaCodecAac,
			URL:        []string{src},
		})
		return media, nil

	case "video", "link":
		// link: external video with a copy on reddit
		formats, err := EmbedVideoFormats(ctx, doc)
		if err != nil {
			return nil, err
		}
		media.NewItem().AddFormats(formats...)
		return media, nil
	}

	return nil, fmt.Errorf("unsupported embed post type: %s", post.Type)
}

func EmbedVideoFormats(
	ctx *models.ExtractorContext,
	doc *goquery.Document,
) ([]*models.MediaFormat, error) {
	player := doc.Find("shreddit-player").First()
	if player.Length() == 0 {
		return nil, fmt.Errorf("no player found in embed page")
	}

	// not always in the page
	var packaged EmbedPackagedMedia
	if data, ok := player.Attr("packaged-media-json"); ok &&
		sonic.ConfigFastest.UnmarshalFromString(data, &packaged) == nil {
		var formats []*models.MediaFormat
		for _, permutation := range packaged.PlaybackMP4s.Permutations {
			source := permutation.Source
			if source.URL == "" {
				continue
			}
			formats = append(formats, &models.MediaFormat{
				FormatID:   fmt.Sprintf("mp4-%dp", source.Dimensions.Height),
				Type:       database.MediaTypeVideo,
				VideoCodec: database.MediaCodecAvc,
				AudioCodec: database.MediaCodecAac,
				Duration:   packaged.PlaybackMP4s.Duration,
				Width:      source.Dimensions.Width,
				Height:     source.Dimensions.Height,
				Bitrate:    source.BitrateBps,
				URL:        []string{source.URL},
			})
		}
		if len(formats) > 0 {
			return formats, nil
		}
	}

	// player playlist, up to 1080p (HLSPlaylist.m3u8 without params stops at 720p)
	src := player.AttrOr("src", "")
	if src == "" {
		return nil, fmt.Errorf("no video found in embed page")
	}
	formats, err := m3u8.ParseM3U8FromURL(ctx, src, nil)
	if err != nil {
		return nil, err
	}
	if len(formats) == 0 {
		return nil, fmt.Errorf("no video found in embed page")
	}
	return formats, nil
}

// last resort
func GetVxRedditPage(ctx *models.ExtractorContext) (*goquery.Document, error) {
	resp, err := ctx.Fetch(
		http.MethodGet,
		vxRedditBase+ctx.MatchGroups["slug"]+"/",
		&networking.RequestParams{
			Headers: vxRedditHeaders,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("vxreddit_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get vxreddit page: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse vxreddit page: %w", err)
	}
	if doc.Find("meta[property='og:url']").Length() == 0 {
		return nil, fmt.Errorf("vxreddit page has no post data")
	}
	return doc, nil
}

func MediaFromVxReddit(ctx *models.ExtractorContext) (*models.Media, error) {
	doc, err := GetVxRedditPage(ctx)
	if err != nil {
		return nil, err
	}
	return ParseVxRedditMedia(ctx, doc)
}

func ParseVxRedditMedia(ctx *models.ExtractorContext, doc *goquery.Document) (*models.Media, error) {
	meta := func(attr, name string) string {
		return doc.Find("meta["+attr+"='"+name+"']").First().AttrOr("content", "")
	}
	card := meta("name", "twitter:card")
	if card == "" {
		return nil, fmt.Errorf("vxreddit: %s", meta("property", "og:description"))
	}

	media := ctx.NewMedia()
	caption := meta("property", "og:title")
	if caption == "vxReddit" {
		caption = meta("property", "og:description")
	}
	media.SetCaption(caption)

	videoTag := doc.Find("meta[property='og:video'], meta[property='og:video:secure_url']").First()
	if card == "player" && videoTag.Length() > 0 {
		videoURL, err := url.Parse(videoTag.AttrOr("content", ""))
		if err != nil {
			return nil, fmt.Errorf("failed to parse video url: %w", err)
		}
		formats, err := GetHLSFormats(ctx, videoURL.Query().Get("video_url"), 0)
		if err != nil {
			return nil, err
		}
		if len(formats) == 0 {
			return nil, fmt.Errorf("no reddit video found")
		}
		media.NewItem().AddFormats(formats...)
		return media, nil
	}

	seen := make(map[string]bool)
	doc.Find("meta[property='og:image']").Each(func(_ int, s *goquery.Selection) {
		imageURL := s.AttrOr("content", "")
		if imageURL == "" || seen[imageURL] {
			return
		}
		seen[imageURL] = true
		media.NewItem().AddFormats(&models.MediaFormat{
			FormatID: "photo",
			Type:     database.MediaTypePhoto,
			URL:      []string{imageURL},
		})
	})
	if len(media.Items) == 0 {
		if card == "summary" {
			return nil, nil
		}
		return nil, fmt.Errorf("no media found in vxreddit page")
	}
	return media, nil
}

func GetVxRedditLocation(ctx *models.ExtractorContext) (string, error) {
	doc, err := GetVxRedditPage(ctx)
	if err != nil {
		return "", err
	}
	location := doc.Find("meta[property='og:url']").AttrOr("content", "")
	if !Extractor.URLPattern.MatchString(location) {
		return "", fmt.Errorf("vxreddit did not resolve the share link")
	}
	return location, nil
}
