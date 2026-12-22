package twitter

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"

	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/logger"
)

const (
	apiHostname = "x.com"
	apiBase     = "https://" + apiHostname + "/i/api/graphql/"
	apiEndpoint = apiBase + "2ICDjqPd81tulZcYrtpTuQ/TweetResultByRestId"

	syndicationEndpoint = "https://cdn.syndication.twimg.com/tweet-result"
)

var syndicationHeaders = map[string]string{
	"User-Agent": "Googlebot",
	"Origin":     "https://platform.twitter.com",
}

var ShortExtractor = &models.Extractor{
	ID:          "twitter",
	DisplayName: "Twitter (Short)",

	URLPattern: regexp.MustCompile(`https?://t\.co/(?P<id>\w+)`),
	Host:       []string{"t"},

	Redirect: true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		resp, err := ctx.Fetch(
			http.MethodGet,
			ctx.ContentURL,
			nil,
		)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		matchedURL := Extractor.URLPattern.FindSubmatch(body)
		if matchedURL == nil {
			// not a twitter url, most likely a
			// t.co link to something else
			return nil, nil
		}
		return &models.ExtractorResponse{
			URL: string(matchedURL[0]),
		}, nil
	},
}

var Extractor = &models.Extractor{
	ID:          "twitter",
	DisplayName: "Twitter (X)",

	URLPattern: regexp.MustCompile(`https?:\/\/(?:fx|vx|fixup)?(twitter|x)\.com\/([^\/]+)\/status\/(?P<id>\d+)`),
	Host: []string{
		"x",
		"twitter",
		"fxtwitter",
		"vxtwitter",
		"fixuptwitter",
		"fixupx",
	},

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		// method 1: graphql api with cookies
		media, err1 := MediaFromAPI(ctx)
		if err1 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		// method 2: syndication api
		media, err2 := MediaFromSyndication(ctx)
		if err2 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		return nil, fmt.Errorf("all methods failed: %w; %w", err1, err2)
	},
}

func MediaFromAPI(ctx *models.ExtractorContext) (*models.Media, error) {
	tweetData, err := GetTweetAPI(ctx)
	if err != nil {
		return nil, err
	}

	var mediaEntities []*MediaEntity
	switch {
	case tweetData.Entities != nil && len(tweetData.Entities.Media) > 0:
		mediaEntities = tweetData.Entities.Media
	case tweetData.ExtendedEntities != nil && len(tweetData.ExtendedEntities.Media) > 0:
		mediaEntities = tweetData.ExtendedEntities.Media
	}
	return buildMedia(ctx, tweetData.FullText, tweetData.PossiblySensitive, mediaEntities)
}

func MediaFromSyndication(ctx *models.ExtractorContext) (*models.Media, error) {
	tweet, err := GetSyndicationTweet(ctx)
	if err != nil {
		return nil, err
	}
	return buildMedia(ctx, tweet.Text, tweet.PossiblySensitive, tweet.MediaDetails)
}

func buildMedia(
	ctx *models.ExtractorContext,
	text string,
	isSensitive bool,
	mediaEntities []*MediaEntity,
) (*models.Media, error) {
	if len(mediaEntities) == 0 {
		return nil, nil
	}

	media := ctx.NewMedia()
	media.SetCaption(SanitizeCaption(text))
	if isSensitive {
		media.SetNSFW()
	}

	for _, mediaEntity := range mediaEntities {
		item := media.NewItem()

		switch mediaEntity.Type {
		case "video", "animated_gif":
			formats, err := ExtractVideoFormats(mediaEntity)
			if err != nil {
				return nil, err
			}
			item.AddFormats(formats...)
		case "photo":
			photoURL := mediaEntity.MediaURLHTTPS
			item.AddFormats(&models.MediaFormat{
				Type:     database.MediaTypePhoto,
				FormatID: "photo",
				URL: []string{
					photoURL + "?name=orig",
					photoURL + "?name=large",
					photoURL + "?name=medium",
					photoURL,
				},
			})
		}
	}

	if len(media.Items) == 0 {
		// tweet has no media
		return nil, nil
	}

	return media, nil
}

func GetTweetAPI(ctx *models.ExtractorContext) (*Tweet, error) {
	tweetID := ctx.ContentID
	if ctx.HTTPClient.Cookies == nil {
		return nil, fmt.Errorf("auth cookies are required")
	}
	headers := BuildAPIHeaders(ctx.HTTPClient.Cookies)
	if headers == nil {
		return nil, fmt.Errorf("invalid auth cookies")
	}
	query := BuildAPIQuery(tweetID)

	reqURL := apiEndpoint + "?" + query
	resp, err := ctx.Fetch(
		http.MethodGet,
		reqURL, &networking.RequestParams{
			Headers: headers,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch page: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("twitter_api_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}

	var apiResponse APIResponse
	err = sonic.ConfigFastest.NewDecoder(resp.Body).Decode(&apiResponse)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result := apiResponse.Data.TweetResult.Result
	if result == nil {
		return nil, util.ErrUnavailable
	}

	if result.TypeName == "TweetUnavailable" {
		return nil, util.ErrUnavailable
	}

	var tweet *Tweet
	switch {
	case result.Tweet != nil:
		tweet = result.Tweet.Legacy
	case result.Legacy != nil:
		tweet = result.Legacy
	default:
		return nil, fmt.Errorf("tweet data not found")
	}

	return tweet, nil
}

// sensitive tweets are tombstones
func GetSyndicationTweet(ctx *models.ExtractorContext) (*SyndicationTweet, error) {
	params := slices.Concat([][2]string{
		{"id", ctx.ContentID},
		{"lang", "en"},
		{"token", SyndicationToken(ctx.ContentID)},
	}, syndicationSignature(ctx.ContentID))
	query := make([]string, 0, len(params))
	for _, p := range params {
		query = append(query, url.QueryEscape(p[0])+"="+url.QueryEscape(p[1]))
	}
	resp, err := ctx.Fetch(
		http.MethodGet,
		syndicationEndpoint+"?"+strings.Join(query, "&"),
		&networking.RequestParams{
			Headers: syndicationHeaders,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("twitter_syndication_response", resp)

	if resp.StatusCode == http.StatusNotFound {
		return nil, util.ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}

	var tweet SyndicationTweet
	err = sonic.ConfigFastest.NewDecoder(resp.Body).Decode(&tweet)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	switch tweet.TypeName {
	case "Tweet":
		return &tweet, nil
	case "TweetTombstone":
		return nil, util.ErrAgeRestricted
	default:
		return nil, fmt.Errorf("unexpected tweet type: %s", tweet.TypeName)
	}
}
