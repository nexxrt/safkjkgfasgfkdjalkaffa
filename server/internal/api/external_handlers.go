package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"hypercord/server/internal/auth"
)

var (
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reOgTitle = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)["']`)
	reOgDesc  = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:description["'][^>]+content=["']([^"']+)["']`)
	reOgImg   = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)["']`)
)

func (s *Server) handleLinkPreview(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if len(rawURL) == 0 || len(rawURL) > 2048 {
		writeErr(w, http.StatusBadRequest, "invalid or unsafe url")
		return
	}
	if !s.auth.AllowExternalFetch(auth.ClientIP(r), 15) {
		writeErr(w, http.StatusTooManyRequests, "external preview rate limit exceeded")
		return
	}
	if !s.acquireExternalFetch() {
		writeErr(w, http.StatusServiceUnavailable, "external preview capacity is busy")
		return
	}
	defer s.releaseExternalFetch()
	u, err := url.Parse(rawURL)
	if err != nil || validatePublicURL(r.Context(), u, net.DefaultResolver) != nil {
		writeErr(w, http.StatusBadRequest, "invalid or unsafe url")
		return
	}

	client := newSafeHTTPClient(4 * time.Second)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if isYouTubeHost(host) {
		values := url.Values{}
		values.Set("url", rawURL)
		values.Set("format", "json")
		oembedURL := "https://www.youtube.com/oembed?" + values.Encode()
		if req, reqErr := http.NewRequestWithContext(r.Context(), http.MethodGet, oembedURL, nil); reqErr == nil {
			if resp, fetchErr := client.Do(req); fetchErr == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
					if readErr == nil && len(body) <= 64*1024 {
						var oe struct {
							Title      string `json:"title"`
							AuthorName string `json:"author_name"`
							Thumb      string `json:"thumbnail_url"`
						}
						if json.Unmarshal(body, &oe) == nil && oe.Title != "" {
							writeJSON(w, http.StatusOK, map[string]any{
								"url":         rawURL,
								"title":       oe.Title,
								"description": oe.AuthorName,
								"image":       fetchPreviewImageDataURL(r.Context(), u, oe.Thumb, client, net.DefaultResolver),
							})
							return
						}
					}
				}
			}
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid url")
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HyperCordPreview/1.0)")
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "fetch failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		writeErr(w, http.StatusBadGateway, "upstream returned an error")
		return
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if err != nil || len(bodyBytes) > 512*1024 {
		writeErr(w, http.StatusBadGateway, "preview response too large")
		return
	}
	html := string(bodyBytes)

	title := ""
	if m := reOgTitle.FindStringSubmatch(html); len(m) > 1 {
		title = strings.TrimSpace(m[1])
	} else if m := reTitle.FindStringSubmatch(html); len(m) > 1 {
		title = strings.TrimSpace(m[1])
	}
	desc := ""
	if m := reOgDesc.FindStringSubmatch(html); len(m) > 1 {
		desc = strings.TrimSpace(m[1])
	}
	img := ""
	if m := reOgImg.FindStringSubmatch(html); len(m) > 1 {
		img = fetchPreviewImageDataURL(r.Context(), u, m[1], client, net.DefaultResolver)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":         rawURL,
		"title":       title,
		"description": desc,
		"image":       img,
	})
}

const maxPreviewImageBytes int64 = 1 << 20

func detectPreviewImageMIME(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return "image/avif"
	default:
		return ""
	}
}

func fetchPreviewImageDataURL(ctx context.Context, pageURL *url.URL, raw string, client *http.Client, resolver ipResolver) string {
	if pageURL == nil || client == nil || strings.TrimSpace(raw) == "" {
		return ""
	}
	imageURL, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	imageURL = pageURL.ResolveReference(imageURL)
	if !strings.EqualFold(imageURL.Scheme, "https") || validatePublicURL(ctx, imageURL, resolver) != nil {
		return ""
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL.String(), nil)
	if err != nil {
		return ""
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HyperCordPreview/1.0)")
	resp, err := client.Do(request)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPreviewImageBytes+1))
	if err != nil || len(body) == 0 || int64(len(body)) > maxPreviewImageBytes {
		return ""
	}
	mediaType := detectPreviewImageMIME(body)
	if mediaType == "" {
		return ""
	}
	if declared, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); parseErr == nil && declared != "" {
		if declared != mediaType && !(declared == "image/jpg" && mediaType == "image/jpeg") {
			return ""
		}
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(body)
}

func isYouTubeHost(host string) bool {
	switch strings.TrimSuffix(strings.ToLower(host), ".") {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "youtu.be", "www.youtu.be":
		return true
	default:
		return false
	}
}

func (s *Server) handleGiphy(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 128 {
		writeErr(w, http.StatusBadRequest, "search query too long")
		return
	}
	apiKey := strings.TrimSpace(os.Getenv("GIPHY_API_KEY"))
	if !s.auth.AllowExternalFetch(auth.ClientIP(r), 30) {
		writeErr(w, http.StatusTooManyRequests, "Giphy rate limit exceeded")
		return
	}
	if !s.acquireExternalFetch() {
		writeErr(w, http.StatusServiceUnavailable, "Giphy capacity is busy")
		return
	}
	defer s.releaseExternalFetch()
	client := newSafeHTTPClient(6 * time.Second)
	if apiKey == "" {
		// Fetch live GIFs from Tenor web search/trending (works in Russian & English, no API key required)
		tenorURL := "https://tenor.com/ru/"
		if q != "" {
			slug := strings.ReplaceAll(strings.TrimSpace(q), " ", "-")
			tenorURL = "https://tenor.com/ru/search/" + url.PathEscape(slug) + "-gifs"
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, tenorURL, nil)
		if err == nil {
			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
			req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7")
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
					if readErr == nil {
						matches := tenorGifRe.FindAllString(string(bodyBytes), 120)
						seen := make(map[string]bool, 32)
						items := make([]map[string]string, 0, 24)
						for _, rawURL := range matches {
							if seen[rawURL] {
								continue
							}
							seen[rawURL] = true
							parts := strings.Split(rawURL, "/")
							slugName := parts[len(parts)-1]
							title := strings.TrimSuffix(slugName, ".gif")
							title = strings.ReplaceAll(title, "-", " ")
							items = append(items, map[string]string{
								"id":      fmt.Sprintf("tenor_%d", len(items)+1),
								"title":   title,
								"preview": rawURL,
								"url":     rawURL,
							})
							if len(items) >= 24 {
								break
							}
						}
						if len(items) > 0 {
							writeJSON(w, http.StatusOK, map[string]any{"items": items})
							return
						}
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	endpoint := "https://api.giphy.com/v1/gifs/trending?limit=24&rating=pg-13&api_key=" + url.QueryEscape(apiKey)
	if q != "" {
		endpoint = "https://api.giphy.com/v1/gifs/search?limit=24&rating=pg-13&api_key=" + url.QueryEscape(apiKey) + "&q=" + url.QueryEscape(q)
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	resp, err := client.Do(request)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(body) > 2*1024*1024 {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	var parsed struct {
		Meta struct {
			Status int `json:"status"`
		} `json:"meta"`
		Data []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Images struct {
				FixedHeight struct {
					URL string `json:"url"`
				} `json:"fixed_height"`
				Original struct {
					URL string `json:"url"`
				} `json:"original"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Meta.Status != http.StatusOK || len(parsed.Data) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	items := make([]map[string]string, 0, len(parsed.Data))
	for _, gif := range parsed.Data {
		preview := gif.Images.FixedHeight.URL
		original := gif.Images.Original.URL
		if preview == "" {
			preview = original
		}
		if isAllowedGiphyURL(preview) && isAllowedGiphyURL(original) {
			items = append(items, map[string]string{
				"id":      gif.ID,
				"title":   gif.Title,
				"preview": preview,
				"url":     original,
			})
		}
	}
	if len(items) == 0 {
		items = fallbackGifs(q)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

var tenorGifRe = regexp.MustCompile(`https://media[0-9]*\.tenor\.com/[A-Za-z0-9_-]+AAAAM/[A-Za-z0-9_.-]+\.gif`)

func isAllowedGiphyURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host == "giphy.com" || strings.HasSuffix(host, ".giphy.com") || host == "tenor.com" || strings.HasSuffix(host, ".tenor.com")
}

func fallbackGifs(q string) []map[string]string {
	curated := []map[string]string{
		{"id": "fb_1", "title": "Cat Dance", "preview": "https://media.tenor.com/aGj-frNYMFEAAAAM/cat-cat-dance.gif", "url": "https://media.tenor.com/aGj-frNYMFEAAAAM/cat-cat-dance.gif"},
		{"id": "fb_2", "title": "Handshake Cat", "preview": "https://media.tenor.com/NkREwRhR13cAAAAM/handshake-cat-meme.gif", "url": "https://media.tenor.com/NkREwRhR13cAAAAM/handshake-cat-meme.gif"},
		{"id": "fb_3", "title": "Yes Happy", "preview": "https://media.tenor.com/AuPZfkloWjkAAAAM/yes-happy.gif", "url": "https://media.tenor.com/AuPZfkloWjkAAAAM/yes-happy.gif"},
		{"id": "fb_4", "title": "Thumbs Up", "preview": "https://media.giphy.com/media/111ebonMs90YLu/200.gif", "url": "https://media.giphy.com/media/111ebonMs90YLu/giphy.gif"},
		{"id": "fb_5", "title": "Dancing Party", "preview": "https://media.giphy.com/media/blSTtZehjAZ8I/200.gif", "url": "https://media.giphy.com/media/blSTtZehjAZ8I/giphy.gif"},
		{"id": "fb_6", "title": "Mind Blown", "preview": "https://media.giphy.com/media/26ufdipQqU2lhNA4g/200.gif", "url": "https://media.giphy.com/media/26ufdipQqU2lhNA4g/giphy.gif"},
	}
	if q == "" {
		return curated
	}
	lq := strings.ToLower(q)
	var filtered []map[string]string
	for _, g := range curated {
		if strings.Contains(strings.ToLower(g["title"]), lq) {
			filtered = append(filtered, g)
		}
	}
	if len(filtered) > 0 {
		return filtered
	}
	return curated
}
