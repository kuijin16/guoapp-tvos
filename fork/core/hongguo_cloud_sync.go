package core

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	hgSyncBase        = "https://api5-normal-sinfonlinea.fqnovel.com"
	hgProgressPath    = "/reading/bookapi/read_progress/list/v1/"
	hgHistoryListPath = "/reading/bookapi/read_history/list/v1/"
	hgDetailPath      = "/reading/bookapi/multi-detail/v1/"
	hgUploadPath      = "/reading/bookapi/read_progress/upload/v1/"
	hgReportCooldown  = 60 * time.Second
	hgCircuitPeriod   = 24 * time.Hour
)

var errHongguoAuthExpired = errors.New("红果登录已过期，请重新扫码")

var hgActiveAccount = struct {
	sync.RWMutex
	input nativeInput
	set   bool
}{}

func hongguoSetAccount(input nativeInput) (map[string]any, error) {
	acct := nativeInput{
		Cookie:       strings.TrimSpace(input.Cookie),
		TTToken:      strings.TrimSpace(input.TTToken),
		DeviceID:     strings.TrimSpace(input.DeviceID),
		InstallID:    strings.TrimSpace(input.InstallID),
		DeviceCookie: strings.TrimSpace(input.DeviceCookie),
	}
	active := acct.Cookie != "" || acct.TTToken != "" || acct.DeviceID != "" || acct.InstallID != "" || acct.DeviceCookie != ""
	hgActiveAccount.Lock()
	if active {
		hgActiveAccount.input = acct
		hgActiveAccount.set = true
	} else {
		hgActiveAccount.input = nativeInput{}
		hgActiveAccount.set = false
	}
	hgActiveAccount.Unlock()
	return map[string]any{"active": active}, nil
}

func hgGetActiveAccount() (nativeInput, bool) {
	hgActiveAccount.RLock()
	defer hgActiveAccount.RUnlock()
	return hgActiveAccount.input, hgActiveAccount.set
}

var hgReportState = struct {
	sync.Mutex
	lastByBook   map[string]time.Time
	circuitUntil time.Time
}{lastByBook: make(map[string]time.Time)}

type hgCloudHistoryItem struct {
	BookID       string `json:"bookId"`
	Title        string `json:"title"`
	Cover        string `json:"cover"`
	VID          string `json:"vid"`
	EpisodeIndex int    `json:"episodeIndex"`
	PositionMS   int64  `json:"positionMs"`
	DurationMS   int64  `json:"durationMs"`
	EpisodeCount int    `json:"episodeCount"`
	UpdatedAtMS  int64  `json:"updatedAtMs"`
}

func (downloader *Downloader) hongguoCloudHistory(ctx context.Context, input nativeInput) (map[string]any, error) {
	if strings.TrimSpace(input.Cookie) == "" || strings.TrimSpace(input.DeviceID) == "" {
		return nil, errHongguoAuthExpired
	}
	progressItems, progressErr := downloader.hgFetchProgressList(ctx, input)
	if errors.Is(progressErr, errHongguoAuthExpired) {
		return nil, progressErr
	}
	historyItems, historyErr := downloader.hgFetchHistoryList(ctx, input)
	if errors.Is(historyErr, errHongguoAuthExpired) {
		return nil, historyErr
	}
	if progressErr != nil && historyErr != nil {
		return nil, historyErr
	}
	items := hgMergeHistoryItems(historyItems, progressItems)
	if len(items) > 0 {
		downloader.hgEnrichHistoryDetails(ctx, input, items)
	}
	return map[string]any{"items": items}, nil
}

func (downloader *Downloader) hgFetchProgressList(ctx context.Context, input nativeInput) ([]hgCloudHistoryItem, error) {
	extra := [][2]string{{"book_types", "2"}, {"limit", "50"}}
	payload, err := downloader.hgSignedJSON(ctx, http.MethodGet, hgProgressPath, extra, nil, input)
	if err != nil {
		return nil, err
	}
	return hgParseHistoryItems(payload), nil
}

func (downloader *Downloader) hgFetchHistoryList(ctx context.Context, input nativeInput) ([]hgCloudHistoryItem, error) {
	extra := [][2]string{
		{"limit", "50"}, {"offset", "0"}, {"book_type", "2"},
		{"full_field", "true"}, {"query_soft_deleted", "false"},
		{"last_min_read_timestamp_ms", "0"}, {"is_first_load", "true"},
	}
	payload, err := downloader.hgSignedJSON(ctx, http.MethodGet, hgHistoryListPath, extra, nil, input)
	if err != nil {
		return nil, err
	}
	return hgParseHistoryItems(payload), nil
}

func (downloader *Downloader) hongguoReportProgress(ctx context.Context, input nativeInput) (map[string]any, error) {
	if strings.TrimSpace(input.Cookie) == "" || strings.TrimSpace(input.DeviceID) == "" {
		return nil, errHongguoAuthExpired
	}
	if strings.TrimSpace(input.BookID) == "" {
		return nil, errors.New("缺少剧集 bookId")
	}
	if hgCheckReportThrottled(input.BookID) {
		return map[string]any{"throttled": true}, nil
	}
	body, err := json.Marshal(map[string]any{
		"books": []map[string]any{{
			"book_id": input.BookID, "vid": input.VID,
			"episode_index": input.EpisodeIndex, "position_ms": input.PositionMS,
			"duration_ms": input.DurationMS, "episode_count": input.EpisodeCount,
			"read_time": time.Now().Unix(),
		}},
		"write_mode": 1,
	})
	if err != nil {
		return nil, err
	}
	payload, err := downloader.hgSignedJSON(ctx, http.MethodPost, hgUploadPath, nil, body, input)
	if err != nil {
		var codeErr hgSyncCodeError
		if errors.As(err, &codeErr) && codeErr.code == "101144" {
			hgTripReportCircuit()
			return map[string]any{"throttled": true}, nil
		}
		return nil, err
	}
	_ = payload
	return map[string]any{"throttled": false}, nil
}

type hgSyncCodeError struct{ code, msg string }

func (e hgSyncCodeError) Error() string { return fmt.Sprintf("红果同步接口 code=%s %s", e.code, e.msg) }

func (downloader *Downloader) hgSignedJSON(ctx context.Context, method, path string, extra [][2]string, body []byte, input nativeInput) (map[string]any, error) {
	pairs := hongguoPurePairs(hongguoPureIdentity{
		DeviceID: input.DeviceID, InstallID: input.InstallID,
		CDID: uuidLike(), OpenUDID: randomHex(8),
	})
	pairs = append(pairs, extra...)
	nowMs := downloader.hongguoPureSigningMillis(ctx)
	query, headers, err := hgCurSign(pairs, nowMs, input.DeviceID, hongguoPureVersionName, body, nil)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, hgSyncBase+path+"?"+query, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hgApplySyncHeaders(req, headers, body, input)
	return downloader.hgDoSyncRequest(req)
}

func hgApplySyncHeaders(req *http.Request, signed map[string]string, body []byte, input nativeInput) {
	for k, v := range signed {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	stub := md5.Sum(body)
	req.Header.Set("X-SS-STUB", strings.ToUpper(hex.EncodeToString(stub[:])))
	req.Header.Set("User-Agent", hongguoPureUA)
	req.Header.Set("x-ss-dp", "8662")
	req.Header.Set("lc", "101")
	if cookie := hgBuildSyncCookie(input); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if tok := strings.TrimSpace(input.TTToken); tok != "" {
		req.Header.Set("X-Tt-Token", tok)
	}
}

func (downloader *Downloader) hgDoSyncRequest(req *http.Request) (map[string]any, error) {
	resp, err := downloader.doPreparedCatalogRequest(req, 20*time.Second, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errHongguoAuthExpired
	}
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("红果同步接口返回异常 (HTTP %d)", resp.StatusCode)
	}
	if err := hgCheckSyncResponse(payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func hgCheckSyncResponse(payload map[string]any) error {
	code := mapString(payload, "code", "err_no", "status_code")
	if code == "" || code == "0" {
		return nil
	}
	msg := mapString(payload, "message", "msg", "prompts")
	lower := strings.ToLower(msg)
	switch code {
	case "1", "401", "10002", "10003", "10008", "100001":
		return errHongguoAuthExpired
	}
	if strings.Contains(msg, "未登录") || strings.Contains(msg, "登录") || strings.Contains(lower, "session") || strings.Contains(lower, "expired") || strings.Contains(lower, "auth") {
		return errHongguoAuthExpired
	}
	return hgSyncCodeError{code: code, msg: msg}
}

func (downloader *Downloader) hgEnrichHistoryDetails(ctx context.Context, input nativeInput, items []hgCloudHistoryItem) {
	seen, ids := make(map[string]bool), make([]string, 0, len(items))
	for _, it := range items {
		if it.BookID != "" && (it.Title == "" || it.Cover == "") && !seen[it.BookID] {
			seen[it.BookID] = true
			ids = append(ids, it.BookID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if len(ids) > 50 {
		ids = ids[:50]
	}
	payload, err := downloader.hgSignedJSON(ctx, http.MethodGet, hgDetailPath, [][2]string{{"book_id", strings.Join(ids, ",")}, {"book_type", "2"}}, nil, input)
	if err != nil {
		return
	}
	details := hgExtractDetailMap(payload)
	for i := range items {
		if d := details[items[i].BookID]; d != nil {
			items[i].Title = firstNonEmpty(mapString(d, "book_name", "title", "series_name"), items[i].Title)
			items[i].Cover = firstNonEmpty(mapString(d, "thumb_url", "cover", "series_cover"), items[i].Cover)
			if cnt := int(hgMapInt64(d, "serial_count", "episode_count", "chapter_count")); cnt > 0 {
				items[i].EpisodeCount = cnt
			}
		}
	}
}

func hgParseHistoryItems(payload map[string]any) []hgCloudHistoryItem {
	rawList := hgExtractEntryList(payload)
	items := make([]hgCloudHistoryItem, 0, len(rawList))
	for _, entry := range rawList {
		if isDel, ok := entry["is_delete"].(bool); ok && isDel {
			continue
		}
		nested := mapValue(entry, "video_data")
		if nested == nil {
			nested = mapValue(entry, "book_data")
		}
		bookID := firstNonEmpty(
			mapString(entry, "book_id_str", "series_id_str", "book_id", "series_id"),
			mapString(nested, "book_id_str", "series_id_str", "book_id", "series_id"),
		)
		if bookID == "" {
			continue
		}
		updated := hgMapInt64(entry, "read_timestamp_ms", "last_watch_time", "updated_at_ms", "update_time", "read_time")
		if updated > 0 && updated < 1_000_000_000_000 {
			updated *= 1000
		}
		epIdx := int(hgMapInt64(entry, "vid_index", "episode_number", "episode_index", "chapter_index", "serial_number", "order"))
		if epIdx <= 0 {
			epIdx = 1
		}
		epCount := int(hgMapInt64(entry, "episode_count", "serial_count", "total_episode"))
		if epCount == 0 && nested != nil {
			epCount = int(hgMapInt64(nested, "episode_count", "serial_count", "total_episode"))
		}
		items = append(items, hgCloudHistoryItem{
			BookID: bookID,
			Title: firstNonEmpty(
				mapString(entry, "book_name", "series_title", "title", "series_name"),
				mapString(nested, "book_name", "series_title", "title", "series_name"),
			),
			Cover: firstNonEmpty(
				mapString(entry, "thumb_url", "series_cover_url", "cover_url", "cover", "series_cover"),
				mapString(nested, "thumb_url", "series_cover_url", "cover_url", "cover", "series_cover"),
			),
			VID: firstNonEmpty(
				mapString(entry, "vid_str", "item_id_str", "vid", "video_id", "item_id"),
				mapString(nested, "vid_str", "item_id_str", "vid", "video_id", "item_id"),
			),
			EpisodeIndex: epIdx,
			PositionMS:   hgMapInt64(entry, "current_play_position", "current_play_time", "position_ms", "progress_ms", "read_progress"),
			DurationMS:   hgMapInt64(entry, "duration", "current_total_time", "duration_ms"),
			EpisodeCount: epCount,
			UpdatedAtMS:  updated,
		})
	}
	return items
}

func hgExtractEntryList(payload map[string]any) []map[string]any {
	var raw []any
	if data := mapValue(payload, "data"); data != nil {
		for _, k := range []string{"video_data", "data_list", "list", "items", "read_progress_list", "books"} {
			if arr, ok := data[k].([]any); ok {
				raw = arr
				break
			}
		}
	}
	if raw == nil {
		for _, k := range []string{"video_data", "data_list", "data"} {
			if arr, ok := payload[k].([]any); ok {
				raw = arr
				break
			}
		}
	}
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func hgMergeHistoryItems(groups ...[]hgCloudHistoryItem) []hgCloudHistoryItem {
	byBook := make(map[string]hgCloudHistoryItem)
	order := make([]string, 0)
	for _, g := range groups {
		for _, it := range g {
			if it.BookID == "" {
				continue
			}
			prev, exists := byBook[it.BookID]
			if !exists {
				byBook[it.BookID] = it
				order = append(order, it.BookID)
				continue
			}
			winner, loser := prev, it
			if hgItemNewer(it, prev) {
				winner, loser = it, prev
			}
			winner.Title = firstNonEmpty(winner.Title, loser.Title)
			winner.Cover = firstNonEmpty(winner.Cover, loser.Cover)
			winner.VID = firstNonEmpty(winner.VID, loser.VID)
			if winner.DurationMS == 0 {
				winner.DurationMS = loser.DurationMS
			}
			if winner.EpisodeCount == 0 {
				winner.EpisodeCount = loser.EpisodeCount
			}
			byBook[it.BookID] = winner
		}
	}
	out := make([]hgCloudHistoryItem, 0, len(order))
	for _, id := range order {
		out = append(out, byBook[id])
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].UpdatedAtMS > out[j-1].UpdatedAtMS; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func hgItemNewer(a, b hgCloudHistoryItem) bool {
	if a.UpdatedAtMS != b.UpdatedAtMS {
		return a.UpdatedAtMS > b.UpdatedAtMS
	}
	if a.EpisodeIndex != b.EpisodeIndex {
		return a.EpisodeIndex > b.EpisodeIndex
	}
	return a.PositionMS > b.PositionMS
}

func hgExtractDetailMap(payload map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any)
	if arr, ok := payload["data"].([]any); ok {
		for _, v := range arr {
			if m, ok := v.(map[string]any); ok {
				if id := mapString(m, "book_id", "series_id"); id != "" {
					out[id] = m
				}
			}
		}
		return out
	}
	for k, v := range mapValue(payload, "data") {
		if m, ok := v.(map[string]any); ok {
			out[k] = m
		}
	}
	return out
}

func hgCheckReportThrottled(bookID string) bool {
	hgReportState.Lock()
	defer hgReportState.Unlock()
	now := time.Now()
	if now.Before(hgReportState.circuitUntil) {
		return true
	}
	if last, ok := hgReportState.lastByBook[bookID]; ok && now.Sub(last) < hgReportCooldown {
		return true
	}
	hgReportState.lastByBook[bookID] = now
	return false
}

func hgTripReportCircuit() {
	hgReportState.Lock()
	hgReportState.circuitUntil = time.Now().Add(hgCircuitPeriod)
	hgReportState.Unlock()
}
