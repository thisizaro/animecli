package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ─── DEBUG LOGGER ─────────────────────────────────────────────────────────────

var (
	debugMode   bool
	debugLogger *log.Logger
	debugFile   *os.File
)

func initDebug(logPath string) {
	var err error
	debugFile, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] Cannot open log file %s: %v\n", logPath, err)
		debugLogger = log.New(os.Stderr, "", 0)
		return
	}
	debugLogger = log.New(debugFile, "", log.Ltime|log.Lmicroseconds)
	fmt.Printf("[DEBUG] Logging to: %s\n\n", logPath)
}

func dbg(format string, args ...interface{}) {
	if !debugMode || debugLogger == nil {
		return
	}
	debugLogger.Printf(format, args...)
}

func dbgHTTP(label, method, u string, reqBody []byte, status int, respBody []byte, elapsed time.Duration) {
	if !debugMode || debugLogger == nil {
		return
	}
	debugLogger.Printf("--- HTTP %s ---", label)
	debugLogger.Printf("  METHOD : %s", method)
	debugLogger.Printf("  URL    : %s", u)
	if len(reqBody) > 0 {
		debugLogger.Printf("  REQ    : %s", truncate(string(reqBody), 500))
	}
	debugLogger.Printf("  STATUS : %d  (%.0fms)", status, elapsed.Seconds()*1000)
	if len(respBody) > 0 {
		debugLogger.Printf("  RESP   : %s", truncate(string(respBody), 800))
	}
	debugLogger.Printf("---")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "...(truncated)"
}

// ─── ANSI Colors ─────────────────────────────────────────────────────────────

const (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorBlue   = "\033[34m"
	colorPurple = "\033[35m"
	colorCyan   = "\033[36m"
	colorBold   = "\033[1m"
	colorDim    = "\033[2m"
)

func colored(s, color string) string { return color + s + colorReset }
func bold(s string) string           { return colorBold + s + colorReset }

// ─── CONFIG / HISTORY ────────────────────────────────────────────────────────

type WatchEntry struct {
	AnimeID   int    `json:"anime_id"`
	Title     string `json:"title"`
	Episode   int    `json:"episode"`
	Source    string `json:"source"`
	Timestamp string `json:"timestamp"`
}

type Config struct {
	History     []WatchEntry `json:"history"`
	DefaultSub  string       `json:"default_sub"`
	DownloadDir string       `json:"download_dir"`
}

func configPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".animecli", "config.json")
}

func loadConfig() Config {
	cfg := Config{DefaultSub: "sub", DownloadDir: filepath.Join(os.TempDir(), "animecli-downloads")}
	data, err := os.ReadFile(configPath())
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(data, &cfg)
	return cfg
}

func saveConfig(cfg Config) {
	_ = os.MkdirAll(filepath.Dir(configPath()), 0755)
	data, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(configPath(), data, 0644)
}

func addHistory(cfg *Config, entry WatchEntry) {
	filtered := cfg.History[:0]
	for _, h := range cfg.History {
		if !(h.AnimeID == entry.AnimeID && h.Episode == entry.Episode) {
			filtered = append(filtered, h)
		}
	}
	cfg.History = append([]WatchEntry{entry}, filtered...)
	if len(cfg.History) > 200 {
		cfg.History = cfg.History[:200]
	}
	saveConfig(*cfg)
}

// ─── HTTP CLIENT ──────────────────────────────────────────────────────────────

// Chrome-like headers that AllAnime's strict header check requires.
// Without sec-ch-ua-platform and a modern UA, it returns 200 with null data.
const (
	chromeUA        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	allAnimeReferer = "https://allanime.to/"
	allAnimeAPI     = "https://api.allanime.day/api"
)

func httpGET(label, rawURL string, headers map[string]string) ([]byte, int, error) {
	start := time.Now()
	dbg("[GET %s] %s", label, rawURL)

	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		dbg("[GET %s] NewRequest error: %v", label, err)
		return nil, 0, err
	}

	// Default headers
	req.Header.Set("User-Agent", chromeUA)
	req.Header.Set("sec-ch-ua-platform", `"Windows"`)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", "https://allanime.to")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		dbg("[GET %s] Do error: %v", label, err)
		return nil, 0, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	elapsed := time.Since(start)
	dbgHTTP(label, "GET", rawURL, nil, resp.StatusCode, body, elapsed)

	return body, resp.StatusCode, nil
}

func httpPOST(label, rawURL string, payload interface{}, headers map[string]string) ([]byte, int, error) {
	start := time.Now()
	reqBody, _ := json.Marshal(payload)
	dbg("[POST %s] %s  body=%s", label, rawURL, truncate(string(reqBody), 300))

	req, err := http.NewRequest("POST", rawURL, bytes.NewBuffer(reqBody))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	elapsed := time.Since(start)
	dbgHTTP(label, "POST", rawURL, reqBody, resp.StatusCode, body, elapsed)

	return body, resp.StatusCode, nil
}

// ─── ANILIST API ──────────────────────────────────────────────────────────────

const anilistURL = "https://graphql.anilist.co"

type AniListMedia struct {
	ID           int    `json:"id"`
	Episodes     *int   `json:"episodes"`
	Status       string `json:"status"`
	AverageScore *int   `json:"averageScore"`
	Title        struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
	} `json:"title"`
	Description       string   `json:"description"`
	Genres            []string `json:"genres"`
	Season            string   `json:"season"`
	SeasonYear        *int     `json:"seasonYear"`
	NextAiringEpisode *struct {
		Episode int `json:"episode"`
	} `json:"nextAiringEpisode"`
}

func anilistQuery(queryStr string, variables map[string]interface{}, result interface{}) error {
	dbg("[AniList] query variables=%v", variables)
	body, status, err := httpPOST("AniList", anilistURL,
		map[string]interface{}{"query": queryStr, "variables": variables},
		map[string]string{"User-Agent": "animecli/1.0"},
	)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("AniList returned HTTP %d", status)
	}

	var wrapper struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return fmt.Errorf("AniList parse error: %w (body: %s)", err, truncate(string(body), 200))
	}
	if len(wrapper.Errors) > 0 {
		return fmt.Errorf("AniList error: %s", wrapper.Errors[0].Message)
	}
	return json.Unmarshal(wrapper.Data, result)
}

func searchAnime(query string, page int) ([]AniListMedia, int, error) {
	q := `query ($search: String, $page: Int, $perPage: Int) {
	  Page(page: $page, perPage: $perPage) {
	    pageInfo { lastPage }
	    media(search: $search, type: ANIME, sort: SEARCH_MATCH) {
	      id episodes status averageScore season seasonYear
	      title { romaji english }
	      description(asHtml: false)
	      genres
	      nextAiringEpisode { episode }
	    }
	  }
	}`
	var data struct {
		Page struct {
			PageInfo struct {
				LastPage int `json:"lastPage"`
			} `json:"pageInfo"`
			Media []AniListMedia `json:"media"`
		} `json:"Page"`
	}
	err := anilistQuery(q, map[string]interface{}{
		"search": query, "page": page, "perPage": 10,
	}, &data)
	return data.Page.Media, data.Page.PageInfo.LastPage, err
}

func browseByGenre(genre, season string, year, page int) ([]AniListMedia, int, error) {
	q := `query ($genre: String, $season: MediaSeason, $year: Int, $page: Int, $perPage: Int) {
	  Page(page: $page, perPage: $perPage) {
	    pageInfo { lastPage }
	    media(genre: $genre, season: $season, seasonYear: $year, type: ANIME, sort: POPULARITY_DESC) {
	      id episodes status averageScore season seasonYear
	      title { romaji english }
	      description(asHtml: false)
	      genres
	      nextAiringEpisode { episode }
	    }
	  }
	}`
	vars := map[string]interface{}{"page": page, "perPage": 10}
	if genre != "" {
		vars["genre"] = genre
	}
	if season != "" {
		vars["season"] = season
	}
	if year > 0 {
		vars["year"] = year
	}

	var data struct {
		Page struct {
			PageInfo struct {
				LastPage int `json:"lastPage"`
			} `json:"pageInfo"`
			Media []AniListMedia `json:"media"`
		} `json:"Page"`
	}
	err := anilistQuery(q, vars, &data)
	return data.Page.Media, data.Page.PageInfo.LastPage, err
}

// ─── ALLANIME — CORRECT PERSISTED QUERY PROTOCOL ─────────────────────────────
//
// AllAnime moved to GET-based persisted queries (Apollo APQ).
// The API enforces header checks: modern Chrome UA + correct Referer.
// Without these it returns 200 OK with {"data":null} → empty JSON → our old error.
//
// Protocol:
//
//	GET https://api.allanime.day/api
//	  ?variables={"search":{"query":"..."},"limit":10,"page":1,"translationType":"sub","countryOrigin":"ALL"}
//	  &extensions={"persistedQuery":{"version":1,"sha256Hash":"<hash>"}}
//	Headers: User-Agent: Chrome..., Referer: https://allanime.to/, sec-ch-ua-platform: "Windows"
//
// Known persisted query hashes (from ani-cli / shadler source):
const (
	hashSearch  = "9343797cc3d9e3f444e2d3b7db9a84d759b816a4d84512ea72d079f85bb96fc4"
	hashEpisode = "5f1a64b73793cc2234a389cf3a8f93ad82de7043017dd2ae8972fdb9d29c8908"
	hashStream  = "5eb8e8c6d3e0def7e7c1ecf1d3f92d3bcf453376bc2736dc8e2a0a09d56b7d7e"
)

type AllAnimeShow struct {
	ID   string `json:"_id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// allAnimeGET performs a GET persisted query against AllAnime's API.
func allAnimeGET(label string, variables map[string]interface{}, hash string) (json.RawMessage, error) {
	varsJSON, _ := json.Marshal(variables)
	extJSON, _ := json.Marshal(map[string]interface{}{
		"persistedQuery": map[string]interface{}{
			"version":    1,
			"sha256Hash": hash,
		},
	})

	rawURL := fmt.Sprintf("%s?variables=%s&extensions=%s",
		allAnimeAPI,
		url.QueryEscape(string(varsJSON)),
		url.QueryEscape(string(extJSON)),
	)

	dbg("[AllAnime GET %s] variables=%s", label, string(varsJSON))

	body, status, err := httpGET(label, rawURL, map[string]string{
		"Referer":            allAnimeReferer,
		"sec-ch-ua-platform": `"Windows"`,
	})
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, fmt.Errorf("AllAnime HTTP %d", status)
	}

	// Check for null data (header validation failure)
	if bytes.Contains(body, []byte(`"data":null`)) {
		dbg("[AllAnime %s] Got data:null — header check failed or hash rotated", label)
		return nil, fmt.Errorf("AllAnime returned null data (header check or hash may have changed)")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("AllAnime returned empty body")
	}

	var wrapper struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, fmt.Errorf("AllAnime parse error: %w  (raw: %s)", err, truncate(string(body), 300))
	}
	if len(wrapper.Errors) > 0 {
		return nil, fmt.Errorf("AllAnime API error: %s", wrapper.Errors[0].Message)
	}
	return wrapper.Data, nil
}

func allAnimeSearch(query, subType string) ([]AllAnimeShow, error) {
	dbg("[AllAnime] Searching for %q subType=%s", query, subType)

	data, err := allAnimeGET("search", map[string]interface{}{
		"search": map[string]interface{}{
			"query":   query,
			"isManga": false,
		},
		"limit":           10,
		"page":            1,
		"translationType": subType,
		"countryOrigin":   "ALL",
	}, hashSearch)
	if err != nil {
		return nil, err
	}

	dbg("[AllAnime search] raw data: %s", truncate(string(data), 400))

	// Try "shows" key first, then "animes"
	var result struct {
		Shows *struct {
			Edges []AllAnimeShow `json:"edges"`
		} `json:"shows"`
		Animes *struct {
			Edges []AllAnimeShow `json:"edges"`
		} `json:"animes"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("AllAnime search parse: %w", err)
	}
	if result.Shows != nil {
		dbg("[AllAnime search] found %d shows via 'shows' key", len(result.Shows.Edges))
		return result.Shows.Edges, nil
	}
	if result.Animes != nil {
		dbg("[AllAnime search] found %d shows via 'animes' key", len(result.Animes.Edges))
		return result.Animes.Edges, nil
	}
	return nil, fmt.Errorf("AllAnime: no 'shows' or 'animes' key in response (data=%s)", truncate(string(data), 200))
}

type StreamURL struct {
	URL         string
	Quality     string
	IsM3U8      bool
	SubtitleURL string
}

func allAnimeGetEpisodeSources(showID, episodeNum, subType string) ([]string, error) {
	dbg("[AllAnime] Getting episode sources: showID=%s ep=%s sub=%s", showID, episodeNum, subType)

	data, err := allAnimeGET("episode", map[string]interface{}{
		"showId":          showID,
		"episodeString":   episodeNum,
		"translationType": subType,
	}, hashEpisode)
	if err != nil {
		return nil, err
	}

	dbg("[AllAnime episode] raw data: %s", truncate(string(data), 600))

	// sourceUrls can be []string or []object with sourceUrl field
	var ep struct {
		Episode *struct {
			SourceUrls json.RawMessage `json:"sourceUrls"`
		} `json:"episode"`
	}
	if err := json.Unmarshal(data, &ep); err != nil {
		return nil, fmt.Errorf("AllAnime episode parse: %w", err)
	}
	if ep.Episode == nil {
		return nil, fmt.Errorf("AllAnime: episode not found (showID=%s ep=%s sub=%s)", showID, episodeNum, subType)
	}

	var rawURLs []string
	// Try []string first
	if err := json.Unmarshal(ep.Episode.SourceUrls, &rawURLs); err != nil {
		// Try []object
		var objs []struct {
			SourceURL string  `json:"sourceUrl"`
			Priority  float64 `json:"priority"`
		}
		if err2 := json.Unmarshal(ep.Episode.SourceUrls, &objs); err2 == nil {
			for _, o := range objs {
				rawURLs = append(rawURLs, o.SourceURL)
			}
		} else {
			dbg("[AllAnime episode] sourceUrls parse failed: %v | raw: %s", err, string(ep.Episode.SourceUrls))
		}
	}

	dbg("[AllAnime episode] %d raw source URLs found", len(rawURLs))
	for i, u := range rawURLs {
		dbg("  [%d] %s", i, u)
	}
	return rawURLs, nil
}

// decodeAllAnimeURL decodes AllAnime's ROT13-like obfuscation on source URLs.
// URLs starting with "--" are encoded; others are used as-is.
func decodeAllAnimeURL(encoded string) string {
	if !strings.HasPrefix(encoded, "--") {
		dbg("[decode] URL not encoded (no -- prefix): %s", encoded)
		return encoded
	}
	raw := encoded[2:]
	var out strings.Builder
	for _, c := range raw {
		switch {
		case c >= '0' && c <= '9':
			out.WriteRune('0' + (c-'0'+8)%10)
		case c >= 'a' && c <= 'z':
			out.WriteRune('a' + (c-'a'+13)%26)
		case c >= 'A' && c <= 'Z':
			out.WriteRune('A' + (c-'A'+13)%26)
		default:
			out.WriteRune(c)
		}
	}
	result := out.String()
	if !strings.HasPrefix(result, "http") {
		result = "https://blog.allanime.pro" + result
	}
	dbg("[decode] %s  ->  %s", encoded[:minInt(40, len(encoded))], result[:minInt(80, len(result))])
	return result
}

// resolveStream fetches a source URL and tries to extract an m3u8 or mp4 from it.
func resolveStream(sourceURL string) ([]StreamURL, error) {
	dbg("[resolve] fetching: %s", sourceURL)

	body, status, err := httpGET("stream-resolve", sourceURL, map[string]string{
		"Referer": allAnimeReferer,
	})
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, fmt.Errorf("stream source HTTP %d", status)
	}

	bodyStr := string(body)
	var streams []StreamURL

	// 1. Try JSON response with links array (AllAnime CDN format)
	var jsonResp struct {
		Links []struct {
			Link      string `json:"link"`
			Quality   string `json:"quality"`
			HLS       bool   `json:"hls"`
			Subtitles []struct {
				Label string `json:"label"`
				File  string `json:"file"`
			} `json:"subtitles"`
		} `json:"links"`
	}
	if err := json.Unmarshal(body, &jsonResp); err == nil && len(jsonResp.Links) > 0 {
		dbg("[resolve] found %d links in JSON response", len(jsonResp.Links))
		for _, l := range jsonResp.Links {
			sub := ""
			for _, s := range l.Subtitles {
				if strings.Contains(strings.ToLower(s.Label), "eng") || s.Label == "English" {
					sub = s.File
					break
				}
			}
			isM3U8 := l.HLS || strings.Contains(l.Link, ".m3u8")
			q := l.Quality
			if q == "" {
				q = "auto"
			}
			streams = append(streams, StreamURL{URL: l.Link, Quality: q, IsM3U8: isM3U8, SubtitleURL: sub})
		}
		return streams, nil
	}

	// 2. Scan body text for m3u8 or mp4 URLs
	for _, line := range strings.Split(bodyStr, "\n") {
		line = strings.TrimSpace(line)
		if (strings.HasPrefix(line, "http") || strings.HasPrefix(line, "//")) &&
			(strings.Contains(line, ".m3u8") || strings.Contains(line, ".mp4")) {
			if strings.HasPrefix(line, "//") {
				line = "https:" + line
			}
			isM3U8 := strings.Contains(line, ".m3u8")
			streams = append(streams, StreamURL{URL: line, Quality: "auto", IsM3U8: isM3U8})
		}
	}

	if len(streams) == 0 {
		dbg("[resolve] no streams found in response. body preview: %s", truncate(bodyStr, 300))
	}
	return streams, nil
}

func allAnimeGetStreams(showID, episodeNum, subType string) ([]StreamURL, error) {
	rawSources, err := allAnimeGetEpisodeSources(showID, episodeNum, subType)
	if err != nil {
		return nil, err
	}
	if len(rawSources) == 0 {
		return nil, fmt.Errorf("no source URLs in episode (episode may not be available yet)")
	}

	var streams []StreamURL
	for _, raw := range rawSources {
		decoded := decodeAllAnimeURL(raw)
		if decoded == "" {
			continue
		}

		// Filter out unsupported embed players we can't resolve server-side
		skip := false
		for _, bad := range []string{"mp4upload", "filemoon", "streamlare", "dood", "kwik", "vidstreaming"} {
			if strings.Contains(decoded, bad) {
				dbg("[stream] skipping embed player: %s", bad)
				skip = true
				break
			}
		}
		if skip {
			continue
		}

		// If it's already a direct stream link
		if strings.HasSuffix(decoded, ".m3u8") || strings.Contains(decoded, ".m3u8?") {
			dbg("[stream] direct m3u8: %s", decoded)
			streams = append(streams, StreamURL{URL: decoded, Quality: "auto", IsM3U8: true})
			continue
		}
		if strings.HasSuffix(decoded, ".mp4") {
			dbg("[stream] direct mp4: %s", decoded)
			streams = append(streams, StreamURL{URL: decoded, Quality: "auto", IsM3U8: false})
			continue
		}

		// Try to resolve via HTTP
		resolved, err := resolveStream(decoded)
		if err != nil {
			dbg("[stream] resolve failed for %s: %v", decoded, err)
			continue
		}
		streams = append(streams, resolved...)
	}

	dbg("[stream] total resolved streams: %d", len(streams))
	return streams, nil
}

// ─── MPV LAUNCHER ────────────────────────────────────────────────────────────

func launchMPV(streamURL, title, subtitleURL, episodeStr string) error {
	args := []string{
		streamURL,
		fmt.Sprintf("--title=%s - Episode %s", title, episodeStr),
		"--really-quiet",
		fmt.Sprintf("--http-header-fields=Referer: %s", allAnimeReferer),
		"--user-agent=" + chromeUA,
	}
	if subtitleURL != "" {
		args = append(args, "--sub-file="+subtitleURL)
	}
	mpvPath := "mpv"
	if runtime.GOOS == "windows" {
		mpvPath = "mpv.exe"
	}
	dbg("[MPV] launching: %s %v", mpvPath, args)
	cmd := exec.Command(mpvPath, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func checkMPV() bool {
	mpvPath := "mpv"
	if runtime.GOOS == "windows" {
		mpvPath = "mpv.exe"
	}
	return exec.Command(mpvPath, "--version").Run() == nil
}

// ─── DOWNLOAD ────────────────────────────────────────────────────────────────

func downloadEpisode(streamURL, title, episodeStr, downloadDir string) error {
	_ = os.MkdirAll(downloadDir, 0755)
	ext := ".mp4"
	if strings.Contains(streamURL, ".m3u8") {
		ext = ".ts"
	}
	filename := sanitizeFilename(fmt.Sprintf("%s_E%s%s", title, episodeStr, ext))
	outPath := filepath.Join(downloadDir, filename)
	fmt.Printf("  Downloading to: %s\n", outPath)
	dbg("[download] outPath=%s url=%s", outPath, streamURL)

	if _, err := exec.LookPath("yt-dlp"); err == nil {
		cmd := exec.Command("yt-dlp", "-o", outPath,
			"--add-header", "Referer:"+allAnimeReferer,
			"--no-playlist", streamURL)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		cmd := exec.Command("ffmpeg",
			"-headers", "Referer: "+allAnimeReferer+"\r\nUser-Agent: "+chromeUA,
			"-i", streamURL, "-c", "copy", "-bsf:a", "aac_adtstoasc", outPath)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	return rawDownload(streamURL, outPath)
}

func rawDownload(u, outPath string) error {
	client := &http.Client{Timeout: 0}
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", chromeUA)
	req.Header.Set("Referer", allAnimeReferer)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	total := int64(0)
	start := time.Now()
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			f.Write(buf[:n])
			total += int64(n)
			fmt.Printf("\r  %.1f MB | %.1f KB/s  ", float64(total)/1024/1024, float64(total)/time.Since(start).Seconds()/1024)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	fmt.Println()
	return nil
}

// ─── UI HELPERS ──────────────────────────────────────────────────────────────

var scanner = bufio.NewReader(os.Stdin)

func readLine(prompt string) string {
	fmt.Print(prompt)
	line, _ := scanner.ReadString('\n')
	return strings.TrimRight(line, "\r\n")
}

func readInt(prompt string, mn, mx int) int {
	for {
		s := strings.TrimSpace(readLine(prompt))
		n, err := strconv.Atoi(s)
		if err == nil && n >= mn && n <= mx {
			return n
		}
		fmt.Printf("%s Enter a number between %d and %d\n", colored("[!]", colorRed), mn, mx)
	}
}

func printBanner() {
	banner := `
   ▄▄▄·  ▐ ▄ ▪  • ▌ ▄ ·. ▄▄▄ .  ▄▄·  ▄▄▌  ▪
  ▐█ ▀█ •█▌▐███  ·██ ▐███▪▀▄.▀·▐█ ▌▪ ██•  ██
  ▄█▀▀█ ▐█▐▐▌▐█· ▐█ ▌▐▌▐█·▐▀▀▪▄██ ▄▄ ██▪  ▐█·
  ▐█ ▪▐▌██▐█▌▐█▌ ██ ██▌▐█▌▐█▄▄▌▐███▌ ▐█▌▐▌▐█▌
   ▀  ▀ ▀▀ █▪▀▀▀ ▀▀  █▪▀▀▀ ▀▀▀ ·▀▀▀  .▀▀▀ ▀▀▀`
	fmt.Println(colored(banner, colorPurple))
	fmt.Println(colored("         watch anime from your terminal", colorDim))
	fmt.Println(colored("  powered by AniList + AllAnime  |  streams in MPV", colorDim))
	if debugMode {
		fmt.Println(colored("  [DEBUG MODE ON]", colorYellow))
	}
	fmt.Println()
}

func printMenu() {
	fmt.Println(colored("+---------------------------------+", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("1.") + " Search anime by name        " + colored("|", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("2.") + " Browse by genre / season    " + colored("|", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("3.") + " Watch history               " + colored("|", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("4.") + " Continue last watched       " + colored("|", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("5.") + " Settings                    " + colored("|", colorBlue))
	fmt.Println(colored("|", colorBlue) + "  " + bold("0.") + " Quit                        " + colored("|", colorBlue))
	fmt.Println(colored("+---------------------------------+", colorBlue))
}

func printAnimeCard(m AniListMedia, idx int) {
	title := m.Title.English
	if title == "" {
		title = m.Title.Romaji
	}
	score := "N/A"
	if m.AverageScore != nil {
		score = fmt.Sprintf("%.1f/10", float64(*m.AverageScore)/10)
	}
	eps := "?"
	if m.Episodes != nil {
		eps = strconv.Itoa(*m.Episodes)
	} else if m.NextAiringEpisode != nil {
		eps = fmt.Sprintf("%d+ airing", m.NextAiringEpisode.Episode-1)
	}
	year := ""
	if m.SeasonYear != nil {
		year = strconv.Itoa(*m.SeasonYear)
	}
	genres := strings.Join(m.Genres, ", ")
	if len(genres) > 42 {
		genres = genres[:42] + "..."
	}
	fmt.Printf("%s %s\n", colored(fmt.Sprintf("[%d]", idx), colorYellow), bold(title))
	fmt.Printf("    %s  %s eps  %s  %s %s\n",
		colored("* "+score, colorGreen),
		colored(eps, colorCyan),
		colored(m.Status, colorDim),
		colored(m.Season+" "+year, colorDim),
		colored(genres, colorPurple),
	)
}

func stripHTML(s string) string {
	var out strings.Builder
	in := false
	for _, c := range s {
		if c == '<' {
			in = true
		} else if c == '>' {
			in = false
		} else if !in {
			out.WriteRune(c)
		}
	}
	result := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, out.String())
	result = strings.TrimSpace(result)
	if len(result) > 300 {
		result = result[:300] + "..."
	}
	return result
}

func sanitizeFilename(s string) string {
	var out strings.Builder
	for _, c := range s {
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-' || c == '_' || c == '.' {
			out.WriteRune(c)
		} else {
			out.WriteRune('_')
		}
	}
	return out.String()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ─── WATCH FLOW ───────────────────────────────────────────────────────────────

func watchAnimeFlow(media AniListMedia, cfg *Config) {
	title := media.Title.English
	if title == "" {
		title = media.Title.Romaji
	}

	if desc := stripHTML(media.Description); desc != "" {
		fmt.Println()
		fmt.Println(colored("  Synopsis:", colorCyan))
		fmt.Printf("  %s\n", colored(desc, colorDim))
	}
	fmt.Println()

	totalEps := 9999
	if media.Episodes != nil {
		totalEps = *media.Episodes
	} else if media.NextAiringEpisode != nil {
		totalEps = media.NextAiringEpisode.Episode - 1
	}

	epInput := strings.TrimSpace(readLine(fmt.Sprintf(
		"%s Episode [1-%d or range e.g. 1-5]: ", colored("->", colorYellow), totalEps,
	)))

	var episodes []string
	if strings.Contains(epInput, "-") {
		parts := strings.SplitN(epInput, "-", 2)
		s, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		e, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if e1 == nil && e2 == nil && s <= e {
			for i := s; i <= e; i++ {
				episodes = append(episodes, strconv.Itoa(i))
			}
		}
	}
	if len(episodes) == 0 {
		episodes = []string{epInput}
	}

	subType := cfg.DefaultSub
	if c := strings.ToLower(strings.TrimSpace(
		readLine(fmt.Sprintf("%s Sub or Dub [sub/dub] (default: %s): ", colored("->", colorYellow), subType)),
	)); c == "sub" || c == "dub" {
		subType = c
	}

	action := "watch"
	if len(episodes) > 1 {
		if c := strings.TrimSpace(readLine(colored("-> Multiple episodes: [watch/download] (default: download): ", colorYellow))); c == "watch" {
			action = "watch"
		} else {
			action = "download"
		}
	} else {
		if c := strings.ToLower(strings.TrimSpace(
			readLine(fmt.Sprintf("%s [watch/download] (default: watch): ", colored("->", colorYellow))),
		)); c == "download" {
			action = "download"
		}
	}

	fmt.Printf("\n%s Searching AllAnime for %q (%s)...\n", colored("[~]", colorCyan), title, subType)
	shows, err := allAnimeSearch(title, subType)
	if err != nil || len(shows) == 0 {
		errMsg := "no results"
		if err != nil {
			errMsg = err.Error()
		}
		fmt.Printf("%s AllAnime search failed: %s\n", colored("[!]", colorRed), errMsg)
		if debugMode {
			fmt.Printf("  Check the debug log for full details.\n")
		} else {
			fmt.Printf("  Tip: run with --debug flag to see exactly what the API returned.\n")
		}
		return
	}

	var show AllAnimeShow
	if len(shows) == 1 {
		show = shows[0]
		fmt.Printf("%s Found: %s (id=%s)\n", colored("[OK]", colorGreen), bold(show.Name), show.ID)
	} else {
		fmt.Println()
		fmt.Println(colored("  Multiple matches:", colorYellow))
		for i, s := range shows {
			fmt.Printf("  %s %s\n", colored(fmt.Sprintf("[%d]", i+1), colorYellow), s.Name)
		}
		idx := readInt(fmt.Sprintf("%s Choose [1-%d]: ", colored("->", colorYellow), len(shows)), 1, len(shows))
		show = shows[idx-1]
	}

	for _, ep := range episodes {
		fmt.Printf("\n%s Getting stream for Episode %s...\n", colored("[~]", colorCyan), ep)
		streams, err := allAnimeGetStreams(show.ID, ep, subType)
		if err != nil || len(streams) == 0 {
			msg := "no streams found"
			if err != nil {
				msg = err.Error()
			}
			fmt.Printf("%s Stream failed: %s\n", colored("[!]", colorRed), msg)
			if !debugMode {
				fmt.Printf("  Run with --debug for full API trace.\n")
			}
			continue
		}

		stream := streams[0]
		fmt.Printf("%s Stream: %s\n", colored("[OK]", colorGreen),
			colored(truncate(stream.URL, 70), colorDim))

		epNum, _ := strconv.Atoi(ep)

		if action == "watch" {
			if !checkMPV() {
				fmt.Printf("%s MPV not found. Stream URL:\n  %s\n", colored("[!]", colorRed), colored(stream.URL, colorCyan))
				fmt.Println("  Install MPV: https://mpv.io/installation/")
				return
			}
			fmt.Printf("%s Opening MPV...\n", colored("[>]", colorGreen))
			if err := launchMPV(stream.URL, title, stream.SubtitleURL, ep); err != nil {
				fmt.Printf("%s MPV closed: %v\n", colored("[!]", colorYellow), err)
			}
			addHistory(cfg, WatchEntry{
				AnimeID: media.ID, Title: title, Episode: epNum,
				Source: "allanime", Timestamp: time.Now().Format("2006-01-02 15:04"),
			})
			fmt.Printf("%s Saved to history.\n", colored("[OK]", colorGreen))
		} else {
			if err := downloadEpisode(stream.URL, title, ep, cfg.DownloadDir); err != nil {
				fmt.Printf("%s Download failed: %v\n", colored("[!]", colorRed), err)
			} else {
				fmt.Printf("%s Episode %s saved to %s\n", colored("[OK]", colorGreen), ep, cfg.DownloadDir)
			}
		}
	}
}

// ─── MENU FLOWS ───────────────────────────────────────────────────────────────

func flowSearch(cfg *Config) {
	query := strings.TrimSpace(readLine(colored("  Anime name: ", colorYellow)))
	if query == "" {
		return
	}
	page := 1
	for {
		fmt.Printf("\n%s Searching AniList...\n", colored("[~]", colorCyan))
		results, lastPage, err := searchAnime(query, page)
		if err != nil {
			fmt.Printf("%s Search error: %v\n", colored("[!]", colorRed), err)
			return
		}
		if len(results) == 0 {
			fmt.Printf("%s No results.\n", colored("[!]", colorYellow))
			return
		}
		fmt.Println()
		for i, m := range results {
			printAnimeCard(m, i+1)
		}
		nav := ""
		if lastPage > page {
			nav = " [n=next]"
		}
		choice := strings.TrimSpace(readLine(fmt.Sprintf(
			"\n%s Choose [1-%d]%s [q=back]: ", colored("->", colorYellow), len(results), nav,
		)))
		if choice == "q" || choice == "" {
			return
		}
		if choice == "n" && lastPage > page {
			page++
			continue
		}
		if choice == "p" && page > 1 {
			page--
			continue
		}
		idx, err := strconv.Atoi(choice)
		if err != nil || idx < 1 || idx > len(results) {
			fmt.Printf("%s Invalid choice.\n", colored("[!]", colorRed))
			continue
		}
		watchAnimeFlow(results[idx-1], cfg)
		return
	}
}

func flowBrowse(cfg *Config) {
	genres := []string{"Action", "Adventure", "Comedy", "Drama", "Fantasy", "Horror",
		"Mecha", "Mystery", "Romance", "Sci-Fi", "Slice of Life", "Sports", "Supernatural", "Thriller"}
	seasons := []string{"WINTER", "SPRING", "SUMMER", "FALL"}

	fmt.Println()
	for i, g := range genres {
		fmt.Printf("  %s %-18s", colored(fmt.Sprintf("[%2d]", i+1), colorYellow), g)
		if (i+1)%3 == 0 {
			fmt.Println()
		}
	}
	fmt.Println()

	selectedGenre := ""
	if g, err := strconv.Atoi(strings.TrimSpace(
		readLine(colored("\n  Genre number (Enter to skip): ", colorYellow)),
	)); err == nil && g >= 1 && g <= len(genres) {
		selectedGenre = genres[g-1]
	}

	for i, s := range seasons {
		fmt.Printf("  %s %s  ", colored(fmt.Sprintf("[%d]", i+1), colorYellow), s)
	}
	fmt.Println()
	selectedSeason := ""
	if s, err := strconv.Atoi(strings.TrimSpace(
		readLine(colored("  Season number (Enter to skip): ", colorYellow)),
	)); err == nil && s >= 1 && s <= len(seasons) {
		selectedSeason = seasons[s-1]
	}

	selectedYear := 0
	if y, err := strconv.Atoi(strings.TrimSpace(
		readLine(colored("  Year (Enter to skip): ", colorYellow)),
	)); err == nil && y > 1960 && y < 2100 {
		selectedYear = y
	}

	page := 1
	for {
		fmt.Printf("\n%s Browsing...\n", colored("[~]", colorCyan))
		results, lastPage, err := browseByGenre(selectedGenre, selectedSeason, selectedYear, page)
		if err != nil {
			fmt.Printf("%s Browse error: %v\n", colored("[!]", colorRed), err)
			return
		}
		if len(results) == 0 {
			fmt.Printf("%s No results.\n", colored("[!]", colorYellow))
			return
		}
		fmt.Println()
		for i, m := range results {
			printAnimeCard(m, i+1)
		}
		nav := ""
		if lastPage > page {
			nav = " [n=next]"
		}
		choice := strings.TrimSpace(readLine(fmt.Sprintf(
			"\n%s Choose [1-%d]%s [q=back]: ", colored("->", colorYellow), len(results), nav,
		)))
		if choice == "q" || choice == "" {
			return
		}
		if choice == "n" && lastPage > page {
			page++
			continue
		}
		idx, err := strconv.Atoi(choice)
		if err != nil || idx < 1 || idx > len(results) {
			continue
		}
		watchAnimeFlow(results[idx-1], cfg)
		return
	}
}

func flowHistory(cfg *Config) {
	if len(cfg.History) == 0 {
		fmt.Printf("\n%s No history yet.\n", colored("[i]", colorCyan))
		return
	}
	limit := minInt(20, len(cfg.History))
	fmt.Println()
	fmt.Println(colored("  Watch History:", colorCyan))
	fmt.Println(colored("  -----------------------------------------------", colorDim))
	for i, h := range cfg.History[:limit] {
		fmt.Printf("  %s %-35s | Ep %-4d %s\n",
			colored(fmt.Sprintf("[%2d]", i+1), colorYellow),
			h.Title, h.Episode, colored(h.Timestamp, colorDim),
		)
	}
	choice := strings.TrimSpace(readLine(fmt.Sprintf(
		"\n%s Choose to rewatch [1-%d] [q=back]: ", colored("->", colorYellow), limit,
	)))
	if choice == "q" || choice == "" {
		return
	}
	idx, err := strconv.Atoi(choice)
	if err != nil || idx < 1 || idx > limit {
		return
	}
	h := cfg.History[idx-1]
	q := `query ($id: Int) {
	  Media(id: $id, type: ANIME) {
	    id episodes status averageScore season seasonYear
	    title { romaji english }
	    description(asHtml: false)
	    genres
	    nextAiringEpisode { episode }
	  }
	}`
	var data struct {
		Media AniListMedia `json:"Media"`
	}
	if err := anilistQuery(q, map[string]interface{}{"id": h.AnimeID}, &data); err != nil {
		fmt.Printf("%s Failed to fetch: %v\n", colored("[!]", colorRed), err)
		return
	}
	watchAnimeFlow(data.Media, cfg)
}

func flowContinue(cfg *Config) {
	if len(cfg.History) == 0 {
		fmt.Printf("\n%s No history yet.\n", colored("[i]", colorCyan))
		return
	}
	last := cfg.History[0]
	nextEp := strconv.Itoa(last.Episode + 1)
	fmt.Printf("\n%s Continue: %s -> Episode %s\n", colored("[>]", colorGreen), bold(last.Title), nextEp)
	if confirm := strings.TrimSpace(readLine(colored("  Press Enter to continue [q=cancel]: ", colorYellow))); confirm == "q" {
		return
	}
	q := `query ($id: Int) {
	  Media(id: $id, type: ANIME) {
	    id episodes status averageScore season seasonYear
	    title { romaji english }
	    description(asHtml: false)
	    genres
	    nextAiringEpisode { episode }
	  }
	}`
	var data struct {
		Media AniListMedia `json:"Media"`
	}
	if err := anilistQuery(q, map[string]interface{}{"id": last.AnimeID}, &data); err != nil {
		fmt.Printf("%s Fetch failed: %v\n", colored("[!]", colorRed), err)
		return
	}
	media := data.Media
	title := media.Title.English
	if title == "" {
		title = media.Title.Romaji
	}
	shows, err := allAnimeSearch(title, cfg.DefaultSub)
	if err != nil || len(shows) == 0 {
		fmt.Printf("%s Not found on AllAnime.\n", colored("[!]", colorRed))
		return
	}
	streams, err := allAnimeGetStreams(shows[0].ID, nextEp, cfg.DefaultSub)
	if err != nil || len(streams) == 0 {
		fmt.Printf("%s No streams found.\n", colored("[!]", colorRed))
		return
	}
	stream := streams[0]
	if !checkMPV() {
		fmt.Println(colored("[!] MPV not found. Stream URL:", colorRed))
		fmt.Println("  " + colored(stream.URL, colorCyan))
		return
	}
	fmt.Printf("%s Opening Episode %s in MPV...\n", colored("[>]", colorGreen), nextEp)
	if err := launchMPV(stream.URL, title, stream.SubtitleURL, nextEp); err != nil {
		fmt.Printf("%s MPV closed.\n", colored("[!]", colorYellow))
	}
	epNum, _ := strconv.Atoi(nextEp)
	addHistory(cfg, WatchEntry{
		AnimeID: media.ID, Title: title, Episode: epNum,
		Source: "allanime", Timestamp: time.Now().Format("2006-01-02 15:04"),
	})
}

func flowSettings(cfg *Config) {
	fmt.Println()
	fmt.Println(colored("  Settings", colorCyan))
	fmt.Printf("  1. Default type:    %s\n", colored(cfg.DefaultSub, colorYellow))
	fmt.Printf("  2. Download folder: %s\n", colored(cfg.DownloadDir, colorYellow))
	fmt.Printf("  3. Clear history    (%d entries)\n", len(cfg.History))
	fmt.Println("  0. Back")
	switch strings.TrimSpace(readLine(colored("\n  -> ", colorYellow))) {
	case "1":
		if t := strings.ToLower(strings.TrimSpace(readLine("  sub or dub? "))); t == "sub" || t == "dub" {
			cfg.DefaultSub = t
			saveConfig(*cfg)
			fmt.Printf("%s Default set to %s\n", colored("[OK]", colorGreen), t)
		}
	case "2":
		if d := strings.TrimSpace(readLine("  New download path: ")); d != "" {
			cfg.DownloadDir = d
			saveConfig(*cfg)
			fmt.Printf("%s Download folder updated.\n", colored("[OK]", colorGreen))
		}
	case "3":
		cfg.History = []WatchEntry{}
		saveConfig(*cfg)
		fmt.Printf("%s History cleared.\n", colored("[OK]", colorGreen))
	}
}

// ─── MAIN ─────────────────────────────────────────────────────────────────────

func main() {
	// Parse flags manually (no external deps)
	logPath := ""
	args := os.Args[1:]
	filtered := args[:0]
	for i := 0; i < len(args); i++ {
		if args[i] == "--debug" {
			debugMode = true
		} else if strings.HasPrefix(args[i], "--log=") {
			logPath = strings.TrimPrefix(args[i], "--log=")
			debugMode = true
		} else {
			filtered = append(filtered, args[i])
		}
	}
	_ = filtered

	if debugMode {
		if logPath == "" {
			home, _ := os.UserHomeDir()
			logPath = filepath.Join(home, ".animecli", "debug.log")
		}
		_ = os.MkdirAll(filepath.Dir(logPath), 0755)
		initDebug(logPath)
		dbg("=== animecli debug session started ===")
		dbg("OS: %s  ARCH: %s", runtime.GOOS, runtime.GOARCH)
		dbg("AllAnime API: %s", allAnimeAPI)
	}

	printBanner()
	cfg := loadConfig()

	if !checkMPV() {
		fmt.Printf("%s MPV not found. Install it to stream: https://mpv.io/installation/\n\n", colored("[!]", colorYellow))
	}

	for {
		printMenu()
		choice := strings.TrimSpace(readLine(colored("-> ", colorYellow)))
		fmt.Println()
		switch choice {
		case "1":
			flowSearch(&cfg)
		case "2":
			flowBrowse(&cfg)
		case "3":
			flowHistory(&cfg)
		case "4":
			flowContinue(&cfg)
		case "5":
			flowSettings(&cfg)
		case "0", "q", "quit", "exit":
			fmt.Println(colored("  Goodbye!", colorPurple))
			if debugFile != nil {
				dbg("=== session ended ===")
				debugFile.Close()
			}
			return
		default:
			fmt.Printf("%s Invalid choice.\n", colored("[!]", colorRed))
		}
		fmt.Println()
	}
}
