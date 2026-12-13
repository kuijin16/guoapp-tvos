package core

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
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

func hgClearActiveAccount(expected nativeInput) {
	hgActiveAccount.Lock()
	defer hgActiveAccount.Unlock()
	current := hgActiveAccount.input
	if hgActiveAccount.set && current.Cookie == expected.Cookie && current.DeviceID == expected.DeviceID && current.InstallID == expected.InstallID && current.TTToken == expected.TTToken {
		hgActiveAccount.input = nativeInput{}
		hgActiveAccount.set = false
	}
}

func isHongguoAuthFailure(code string, payload map[string]any) bool {
	if code == "401" || code == "403" || code == "10002" || code == "10003" || code == "10008" || code == "100001" {
		return true
	}
	msg := strings.ToLower(mapString(payload, "message", "msg", "prompts"))
	return strings.Contains(msg, "未登录") || strings.Contains(msg, "登录") || strings.Contains(msg, "session") || strings.Contains(msg, "expired") || strings.Contains(msg, "auth")
}

func hgAccountReportKey(input nativeInput, bookID string) string {
	sum := sha256.Sum256([]byte(input.Cookie + ":" + input.DeviceID))
	return fmt.Sprintf("%x:%s", sum[:8], strings.TrimSpace(bookID))
}

var hgReportState = struct {
	sync.Mutex
	lastByBook   map[string]time.Time
	inFlight     map[string]bool
	circuitUntil time.Time
}{lastByBook: make(map[string]time.Time)}

func (downloader *Downloader) hongguoReportProgress(ctx context.Context, input nativeInput) (map[string]any, error) {
	if strings.TrimSpace(input.Cookie) == "" || strings.TrimSpace(input.DeviceID) == "" {
		return nil, errHongguoAuthExpired
	}
	if strings.TrimSpace(input.BookID) == "" {
		return nil, errors.New("缺少剧集 bookId")
	}
	key := hgAccountReportKey(input, input.BookID)
	if hgCheckReportThrottled(key) {
		return map[string]any{"throttled": true}, nil
	}
	defer hgFinishReport(key, false)
	body, err := json.Marshal(map[string]any{"books": []map[string]any{{
		"book_id": input.BookID, "vid": input.VID, "episode_index": input.EpisodeIndex,
		"position_ms": input.PositionMS, "duration_ms": input.DurationMS,
		"episode_count": input.EpisodeCount, "read_time": time.Now().Unix(),
	}}, "write_mode": 1})
	if err != nil {
		return nil, err
	}
	if hgReportCircuitOpen() {
		return map[string]any{"throttled": true}, nil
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
	hgFinishReport(key, true)
	return map[string]any{"throttled": false}, nil
}

type hgSyncCodeError struct{ code, msg string }

func (e hgSyncCodeError) Error() string {
	return fmt.Sprintf("红果同步接口 code=%s %s", e.code, e.msg)
}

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
	if method == http.MethodPost && path == hgUploadPath && hgReportCircuitOpen() {
		return nil, hgSyncCodeError{code: "101144", msg: "同步熔断中"}
	}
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
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, errHongguoAuthExpired
		}
		return nil, fmt.Errorf("红果同步接口返回异常 (HTTP %d)", resp.StatusCode)
	}
	if err := hgCheckSyncResponse(payload); err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, errHongguoAuthExpired
		}
		return nil, fmt.Errorf("红果同步接口 HTTP %d", resp.StatusCode)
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

func hgCheckReportThrottled(bookID string) bool {
	hgReportState.Lock()
	defer hgReportState.Unlock()
	now := time.Now()
	if now.Before(hgReportState.circuitUntil) {
		return true
	}
	if hgReportState.inFlight == nil {
		hgReportState.inFlight = make(map[string]bool)
	}
	if hgReportState.inFlight[bookID] {
		return true
	}
	if last, ok := hgReportState.lastByBook[bookID]; ok && now.Sub(last) < hgReportCooldown {
		return true
	}
	hgReportState.inFlight[bookID] = true
	return false
}

func hgFinishReport(key string, success bool) {
	hgReportState.Lock()
	defer hgReportState.Unlock()
	delete(hgReportState.inFlight, key)
	if success {
		hgReportState.lastByBook[key] = time.Now()
	}
}

func hgReportCircuitOpen() bool {
	hgReportState.Lock()
	defer hgReportState.Unlock()
	return time.Now().Before(hgReportState.circuitUntil)
}

func hgTripReportCircuit() {
	hgReportState.Lock()
	hgReportState.circuitUntil = time.Now().Add(hgCircuitPeriod)
	hgReportState.Unlock()
}
