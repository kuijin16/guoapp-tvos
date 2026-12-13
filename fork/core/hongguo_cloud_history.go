package core

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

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
		item, ok := hgParseHistoryItem(entry)
		if !ok {
			continue
		}
		items = append(items, item)
	}
	return items
}

func hgParseHistoryItem(entry map[string]any) (hgCloudHistoryItem, bool) {
	if deleted, ok := entry["is_delete"].(bool); ok && deleted {
		return hgCloudHistoryItem{}, false
	}
	nested := mapValue(entry, "video_data")
	if nested == nil {
		nested = mapValue(entry, "book_data")
	}
	bookID := hgHistoryBookID(entry, nested)
	if bookID == "" {
		return hgCloudHistoryItem{}, false
	}
	return hgBuildHistoryItem(entry, nested, bookID), true
}

func hgHistoryBookID(entry, nested map[string]any) string {
	return firstNonEmpty(mapString(entry, "book_id_str", "series_id_str", "book_id", "series_id"),
		mapString(nested, "book_id_str", "series_id_str", "book_id", "series_id"))
}

func hgBuildHistoryItem(entry, nested map[string]any, bookID string) hgCloudHistoryItem {
	updated := hgMapInt64(entry, "read_timestamp_ms", "last_watch_time", "updated_at_ms", "update_time", "read_time")
	if updated > 0 && updated < 1_000_000_000_000 {
		updated *= 1000
	}
	index := int(hgMapInt64(entry, "vid_index", "episode_number", "episode_index", "chapter_index", "serial_number", "order"))
	if index <= 0 {
		index = 1
	}
	return hgCloudHistoryItem{
		BookID: bookID, Title: firstNonEmpty(mapString(entry, "book_name", "series_title", "title", "series_name"), mapString(nested, "book_name", "series_title", "title", "series_name")),
		Cover:        firstNonEmpty(mapString(entry, "thumb_url", "series_cover_url", "cover_url", "cover", "series_cover"), mapString(nested, "thumb_url", "series_cover_url", "cover_url", "cover", "series_cover")),
		VID:          firstNonEmpty(mapString(entry, "vid_str", "item_id_str", "vid", "video_id", "item_id"), mapString(nested, "vid_str", "item_id_str", "vid", "video_id", "item_id")),
		EpisodeIndex: index, PositionMS: hgMapInt64(entry, "current_play_position", "current_play_time", "position_ms", "progress_ms", "read_progress"),
		DurationMS: hgMapInt64(entry, "duration", "current_total_time", "duration_ms"), EpisodeCount: hgHistoryEpisodeCount(entry, nested), UpdatedAtMS: updated,
	}
}

func hgHistoryEpisodeCount(entry, nested map[string]any) int {
	count := int(hgMapInt64(entry, "episode_count", "serial_count", "total_episode"))
	if count == 0 {
		count = int(hgMapInt64(nested, "episode_count", "serial_count", "total_episode"))
	}
	return count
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
	return hgMapEntries(raw)
}

func hgMapEntries(raw []any) []map[string]any {
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if entry, ok := v.(map[string]any); ok {
			out = append(out, entry)
		}
	}
	return out
}

func hgMergeHistoryItems(groups ...[]hgCloudHistoryItem) []hgCloudHistoryItem {
	byBook := make(map[string]hgCloudHistoryItem)
	order := make([]string, 0)
	for _, g := range groups {
		for _, it := range g {
			order = hgMergeHistoryItem(byBook, order, it)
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

func hgMergeHistoryItem(byBook map[string]hgCloudHistoryItem, order []string, item hgCloudHistoryItem) []string {
	if item.BookID == "" {
		return order
	}
	previous, exists := byBook[item.BookID]
	if !exists {
		byBook[item.BookID] = item
		return append(order, item.BookID)
	}
	winner, loser := previous, item
	if hgItemNewer(item, previous) {
		winner, loser = item, previous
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
	byBook[item.BookID] = winner
	return order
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
