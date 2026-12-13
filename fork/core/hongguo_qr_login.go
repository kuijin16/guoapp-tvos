package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	hgWebBase      = "https://hongguoduanju.com"
	hgWebUA        = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	hgQrCommonArgs = "aid=513755&passport_jssdk_version=3.4.10&passport_jssdk_type=normal&account_sdk_source=web&is_from_ttaccountsdk=1&language=zh"
)

var hgLoginCookieNames = []string{
	"sessionid", "sessionid_ss", "sid_tt", "sid_guard",
	"uid_tt", "uid_tt_ss", "tt_sessionid", "sid_ucp_v1",
	"ssid_ucp_v1", "passport_auth_status", "passport_auth_status_ss",
}

type hgQrSession struct {
	mu        sync.Mutex
	jar       *cookiejar.Jar
	csrfToken string
	ttToken   string
	createdAt time.Time
}

var hgQrStore = struct {
	sync.Mutex
	sessions map[string]*hgQrSession
}{
	sessions: make(map[string]*hgQrSession),
}

func (downloader *Downloader) hongguoQrStart(ctx context.Context) (map[string]any, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	sess := &hgQrSession{jar: jar, createdAt: time.Now()}
	endpoint := hgWebBase + "/passport/web/get_qrcode/?next=" + url.QueryEscape(hgWebBase+"/") + "&" + hgQrCommonArgs
	payload, _, err := downloader.hgPassportJSON(ctx, sess, endpoint)
	if err != nil {
		return nil, err
	}
	data := mapValue(payload, "data")
	token := mapString(data, "token")
	qr := mapString(data, "qrcode")
	if token == "" || qr == "" {
		return nil, errors.New("获取红果登录二维码失败")
	}
	if idx := strings.Index(qr, ";base64,"); idx >= 0 {
		qr = qr[idx+len(";base64,"):]
	}
	expire := int(hgMapInt64(data, "expire_time"))
	if expire <= 0 {
		expire = 180
	}
	hgSaveQrSession(token, sess)
	return map[string]any{"token": token, "qrcodeBase64": qr, "expireSeconds": expire}, nil
}

func (downloader *Downloader) hongguoQrPoll(ctx context.Context, token string) (map[string]any, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("缺少二维码 token")
	}
	sess := hgLoadQrSession(token)
	if sess == nil {
		return map[string]any{"status": "expired"}, nil
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if !hgQrSessionExists(token, sess) {
		return map[string]any{"status": "expired"}, nil
	}
	endpoint := hgWebBase + "/passport/web/check_qrconnect/?next=" + url.QueryEscape(hgWebBase+"/") + "&token=" + url.QueryEscape(token) + "&" + hgQrCommonArgs
	payload, _, err := downloader.hgPassportJSON(ctx, sess, endpoint)
	if err != nil {
		return nil, err
	}
	data := mapValue(payload, "data")
	status := hgMapQrStatus(mapString(data, "status"))
	if status != "confirmed" {
		if status == "expired" || status == "cancelled" {
			hgDeleteQrSession(token)
		}
		return map[string]any{"status": status}, nil
	}
	hgDeleteQrSession(token)
	return downloader.hgFinishQrLogin(ctx, sess, mapString(data, "redirect_url"))
}

func (downloader *Downloader) hgFinishQrLogin(ctx context.Context, sess *hgQrSession, redirectURL string) (map[string]any, error) {
	if redirectURL != "" {
		if err := downloader.hgFollowRedirects(ctx, sess, redirectURL, 5); err != nil {
			return nil, err
		}
	}
	infoURL := hgWebBase + "/passport/account/info/v2/?aid=513755&account_sdk_source=web"
	infoPayload, _, err := downloader.hgPassportJSON(ctx, sess, infoURL)
	if err != nil {
		return nil, err
	}
	info := mapValue(infoPayload, "data")
	loginCookie := hgExtractLoginCookies(sess.jar)
	if loginCookie == "" {
		return nil, errors.New("登录成功但未获取到有效会话 Cookie")
	}
	deviceID, installID, deviceCookie, err := downloader.hgRegisterAccountDevice(ctx, loginCookie)
	if err != nil {
		return nil, err
	}
	account := map[string]any{
		"userId":       mapString(info, "user_id_str", "user_id"),
		"nickname":     mapString(info, "name", "screen_name"),
		"avatarUrl":    mapString(info, "avatar_url"),
		"cookie":       loginCookie,
		"ttToken":      sess.ttToken,
		"deviceId":     deviceID,
		"installId":    installID,
		"deviceCookie": deviceCookie,
	}
	return map[string]any{"status": "confirmed", "account": account}, nil
}

func (downloader *Downloader) hgPassportClient(jar *cookiejar.Jar) *http.Client {
	client := *downloader.client
	client.Jar = jar
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client
}

func (downloader *Downloader) hgPassportDo(ctx context.Context, sess *hgQrSession, rawURL string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", hgWebUA)
	req.Header.Set("Referer", hgWebBase+"/")
	req.Header.Set("Origin", hgWebBase)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if sess.csrfToken != "" {
		req.Header.Set("x-tt-passport-csrf-token", sess.csrfToken)
	}
	resp, err := downloader.hgPassportClient(sess.jar).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if csrf := strings.TrimSpace(resp.Header.Get("x-tt-passport-csrf-token")); csrf != "" {
		sess.csrfToken = csrf
	}
	if tok := strings.TrimSpace(resp.Header.Get("x-tt-token")); tok != "" {
		sess.ttToken = tok
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp, body, err
}

func (downloader *Downloader) hgPassportJSON(ctx context.Context, sess *hgQrSession, rawURL string) (map[string]any, *http.Response, error) {
	resp, body, err := downloader.hgPassportDo(ctx, sess, rawURL)
	if err != nil {
		return nil, nil, err
	}
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, resp, fmt.Errorf("红果登录接口返回异常 (HTTP %d)", resp.StatusCode)
	}
	return payload, resp, nil
}

func (downloader *Downloader) hgFollowRedirects(ctx context.Context, sess *hgQrSession, target string, maxHops int) error {
	base, _ := url.Parse(hgWebBase)
	cur := target
	for i := 0; i < maxHops && cur != ""; i++ {
		parsed, err := url.Parse(cur)
		if err != nil {
			return err
		}
		if !parsed.IsAbs() && base != nil {
			parsed = base.ResolveReference(parsed)
		}
		resp, _, err := downloader.hgPassportDo(ctx, sess, parsed.String())
		if err != nil {
			return err
		}
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return nil
		}
		cur = strings.TrimSpace(resp.Header.Get("Location"))
	}
	return nil
}

func hgMapQrStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "new", "init", "pending":
		return "pending"
	case "2", "scanned":
		return "scanned"
	case "3", "confirmed":
		return "confirmed"
	case "5", "6", "cancel", "cancelled":
		return "cancelled"
	case "4", "expired":
		return "expired"
	default:
		return "pending"
	}
}

func hgExtractLoginCookies(jar *cookiejar.Jar) string {
	u, _ := url.Parse(hgWebBase)
	found := make(map[string]string)
	for _, c := range jar.Cookies(u) {
		if c.Value != "" {
			found[c.Name] = c.Value
		}
	}
	var parts []string
	for _, name := range hgLoginCookieNames {
		if val := found[name]; val != "" {
			parts = append(parts, name+"="+val)
		}
	}
	return strings.Join(parts, "; ")
}

func hgFormatCookies(cookies []*http.Cookie) string {
	var parts []string
	for _, c := range cookies {
		if c.Name != "" && c.Value != "" {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

func hgSaveQrSession(token string, sess *hgQrSession) {
	hgQrStore.Lock()
	defer hgQrStore.Unlock()
	cutoff := time.Now().Add(-10 * time.Minute)
	for k, v := range hgQrStore.sessions {
		if v.createdAt.Before(cutoff) {
			delete(hgQrStore.sessions, k)
		}
	}
	hgQrStore.sessions[token] = sess
}

func hgLoadQrSession(token string) *hgQrSession {
	hgQrStore.Lock()
	defer hgQrStore.Unlock()
	sess := hgQrStore.sessions[token]
	if sess != nil && time.Since(sess.createdAt) > 10*time.Minute {
		delete(hgQrStore.sessions, token)
		return nil
	}
	return sess
}

func hgQrSessionExists(token string, sess *hgQrSession) bool {
	hgQrStore.Lock()
	defer hgQrStore.Unlock()
	return hgQrStore.sessions[token] == sess && time.Since(sess.createdAt) <= 10*time.Minute
}

func hgDeleteQrSession(token string) {
	hgQrStore.Lock()
	defer hgQrStore.Unlock()
	delete(hgQrStore.sessions, token)
}
