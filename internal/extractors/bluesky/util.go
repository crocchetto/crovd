package bluesky

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
)

const (
	apiBase = "https://public.api.bsky.app/xrpc/app.bsky.feed.getPostThread"
)

var (
	webHeaders = map[string]string{
		"Accept":          "application/json",
		"Accept-Language": "en-us,en;q=0.9",
	}
)

func GetPost(ctx *models.ExtractorContext) (*PostView, error) {
	handle := ctx.MatchGroups["handle"]
	rkey := ctx.MatchGroups["id"]

	atURI := fmt.Sprintf("at://%s/app.bsky.feed.post/%s", handle, rkey)

	reqURL := fmt.Sprintf("%s?uri=%s", apiBase, atURI)

	resp, err := ctx.Fetch(
		http.MethodGet,
		reqURL,
		&networking.RequestParams{
			Headers: webHeaders,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch post: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bad response: %s", resp.Status)
	}

	var threadResp PostThreadResponse
	if err := sonic.ConfigFastest.NewDecoder(resp.Body).Decode(&threadResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if threadResp.Thread == nil || threadResp.Thread.Post == nil {
		return nil, fmt.Errorf("post not found")
	}

	return threadResp.Thread.Post, nil
}

var nsfwLabels = []string{"porn", "sexual", "nudity", "graphic-media", "gore", "nsfl", "!hide"}

func isNSFW(post *PostView) bool {
	labels := post.Labels
	if post.Author != nil {
		labels = slices.Concat(labels, post.Author.Labels)
	}
	for _, label := range labels {
		if label != nil && slices.Contains(nsfwLabels, label.Val) {
			return true
		}
	}
	return false
}

func isVideoEmbed(embed *EmbedView) bool {
	return strings.HasPrefix(embed.Type, "app.bsky.embed.video")
}

func isImagesEmbed(embed *EmbedView) bool {
	return strings.HasPrefix(embed.Type, "app.bsky.embed.images")
}
