package core

import (
	"bytes"
	"encoding/json"
	"testing"
)

func decodeJSONMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	return m
}

func TestHgParseHistoryItems_ReadProgressVideoData(t *testing.T) {
	payload := decodeJSONMap(t, `{
		"code": 0,
		"data": {
			"video_data": [
				{
					"series_id": "741234567890",
					"vid": "741234567899",
					"vid_index": 12,
					"current_play_time": 45000,
					"current_total_time": 120000,
					"last_watch_time": 1734000000,
					"episode_count": 60
				}
			]
		}
	}`)
	items := hgParseHistoryItems(payload)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	got := items[0]
	if got.BookID != "741234567890" || got.VID != "741234567899" {
		t.Fatalf("unexpected ids: %+v", got)
	}
	if got.EpisodeIndex != 12 || got.PositionMS != 45000 || got.DurationMS != 120000 || got.EpisodeCount != 60 {
		t.Fatalf("unexpected progress fields: %+v", got)
	}
	if got.UpdatedAtMS != 1734000000000 {
		t.Fatalf("expected ms timestamp, got %d", got.UpdatedAtMS)
	}
}

func TestHgParseHistoryItems_ReadHistoryDataList(t *testing.T) {
	payload := decodeJSONMap(t, `{
		"code": 0,
		"data": {
			"has_more": false,
			"data_list": [
				{
					"book_id": "742000000001",
					"book_name": "测试短剧",
					"thumb_url": "https://example.com/a.jpg",
					"item_id": "742000000010",
					"vid_index": 5,
					"current_play_position": 18000,
					"duration": 90000,
					"read_timestamp_ms": 1734001234000,
					"serial_count": 80,
					"is_delete": false
				},
				{
					"book_id": "742000000002",
					"book_name": "已删除短剧",
					"is_delete": true
				}
			]
		}
	}`)
	items := hgParseHistoryItems(payload)
	if len(items) != 1 {
		t.Fatalf("expected 1 non-deleted item, got %d", len(items))
	}
	got := items[0]
	if got.BookID != "742000000001" || got.Title != "测试短剧" || got.Cover != "https://example.com/a.jpg" {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if got.EpisodeIndex != 5 || got.PositionMS != 18000 || got.DurationMS != 90000 || got.EpisodeCount != 80 {
		t.Fatalf("unexpected progress: %+v", got)
	}
}

func TestHgMergeHistoryItems_PrefersNewerAndFillsMetadata(t *testing.T) {
	history := []hgCloudHistoryItem{{
		BookID: "1001", Title: "剧名A", Cover: "https://example.com/c.jpg",
		EpisodeIndex: 3, PositionMS: 10000, EpisodeCount: 50, UpdatedAtMS: 1000,
	}}
	progress := []hgCloudHistoryItem{{
		BookID: "1001", VID: "9001",
		EpisodeIndex: 5, PositionMS: 22000, DurationMS: 60000, UpdatedAtMS: 2000,
	}}
	merged := hgMergeHistoryItems(history, progress)
	if len(merged) != 1 {
		t.Fatalf("expected 1 merged item, got %d", len(merged))
	}
	got := merged[0]
	if got.EpisodeIndex != 5 || got.PositionMS != 22000 || got.Title != "剧名A" || got.Cover != "https://example.com/c.jpg" || got.EpisodeCount != 50 {
		t.Fatalf("unexpected merged item: %+v", got)
	}
}

func TestHongguoSetAccount_SetAndClear(t *testing.T) {
	t.Cleanup(func() { _, _ = hongguoSetAccount(nativeInput{}) })

	res, err := hongguoSetAccount(nativeInput{
		Cookie:       " sessionid=abc ",
		TTToken:      " tok-123 ",
		DeviceID:     "111",
		InstallID:    "222",
		DeviceCookie: "dev=1",
	})
	if err != nil {
		t.Fatalf("set account error: %v", err)
	}
	if res["active"] != true {
		t.Fatalf("expected active=true, got %+v", res)
	}
	acct, ok := hgGetActiveAccount()
	if !ok || acct.Cookie != "sessionid=abc" || acct.TTToken != "tok-123" || acct.DeviceID != "111" || acct.InstallID != "222" {
		t.Fatalf("unexpected active account: ok=%v acct=%+v", ok, acct)
	}

	res, err = hongguoSetAccount(nativeInput{})
	if err != nil {
		t.Fatalf("clear account error: %v", err)
	}
	if res["active"] != false {
		t.Fatalf("expected active=false, got %+v", res)
	}
	if _, ok := hgGetActiveAccount(); ok {
		t.Fatal("expected active account cleared")
	}
}
