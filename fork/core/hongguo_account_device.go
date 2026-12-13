package core

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (downloader *Downloader) hgRegisterAccountDevice(ctx context.Context, loginCookie string) (string, string, string, error) {
	now := time.Now().UnixMilli()
	body, err := hgBuildDevicePayload(now)
	if err != nil {
		return "", "", "", err
	}
	compressed, err := hongguoGDGzip(body)
	if err != nil {
		return "", "", "", err
	}
	encrypted, err := hgTTEncrypt(compressed)
	if err != nil {
		return "", "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hongguoGDRegisterURL, bytes.NewReader(encrypted))
	if err != nil {
		return "", "", "", err
	}
	stub := md5.Sum(encrypted)
	req.Header.Set("User-Agent", hongguoGDRegisterUA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/octet-stream;tt-data=a")
	req.Header.Set("log-encode-type", "gzip")
	req.Header.Set("x-ss-dp", "8662")
	req.Header.Set("x-ss-req-ticket", fmt.Sprintf("%d", now))
	req.Header.Set("x-ss-stub", strings.ToUpper(hex.EncodeToString(stub[:])))
	req.Header.Set("Cookie", loginCookie)
	return downloader.hgExecuteDeviceRegister(req)
}

func (downloader *Downloader) hgExecuteDeviceRegister(req *http.Request) (string, string, string, error) {
	resp, err := downloader.doPreparedCatalogRequest(req, 20*time.Second, nil)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("红果设备注册 HTTP %d", resp.StatusCode)
	}
	var result map[string]any
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&result); err != nil {
		return "", "", "", errors.New("红果设备注册返回格式异常")
	}
	deviceID := mapString(result, "device_id_str", "device_id")
	installID := mapString(result, "install_id_str", "install_id")
	if !hongguoNumericID.MatchString(deviceID) || !hongguoNumericID.MatchString(installID) || deviceID == "0" || installID == "0" {
		return "", "", "", errors.New("红果设备注册未返回有效设备号")
	}
	return deviceID, installID, hgFormatCookies(resp.Cookies()), nil
}

func hgBuildDevicePayload(now int64) ([]byte, error) {
	header := map[string]any{
		"display_name": "红果免费短剧", "aid": 8662, "app_version": "7.3.9.32", "version_code": 73932,
		"manifest_version_code": 73932, "update_version_code": 73932, "channel": "update_64", "package": "com.phoenix.read",
		"app_version_minor": "7.3.9.32", "os": "Android", "os_version": "16", "os_api": 36, "device_model": "25053RT47C",
		"device_brand": "Redmi", "device_manufacturer": "Redmi", "cpu_abi": "arm64-v8a", "density_dpi": 520,
		"display_density": "mdpi", "resolution": "1280x2772", "language": "zh", "timezone": 8, "access": "wifi",
		"openudid": randomHex(8), "clientudid": uuidLike(), "cdid": uuidLike(), "req_id": uuidLike(),
		"region": "CN", "tz_name": "Asia/Shanghai", "tz_offset": 28800, "sim_region": "cn",
		"device_platform": "android", "not_request_sender": 0, "is_system_app": 0, "sdk_flavor": "china",
	}
	return json.Marshal(map[string]any{"magic_tag": "ss_app_log", "header": header, "_gen_time": now})
}

func hgTTEncrypt(compressed []byte) ([]byte, error) {
	salt, err := hex.DecodeString(hongguoPlayURLSalt)
	if err != nil {
		return nil, err
	}
	random := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, random); err != nil {
		return nil, err
	}
	inner := sha512.Sum512(random)
	derived := sha512.Sum512(append(inner[:], salt...))
	block, err := aes.NewCipher(derived[:16])
	if err != nil {
		return nil, err
	}
	digest := sha512.Sum512(compressed)
	plain := append(append([]byte{}, digest[:]...), compressed...)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	for i := 0; i < pad; i++ {
		plain = append(plain, byte(pad))
	}
	ciphertext := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, derived[16:32]).CryptBlocks(ciphertext, plain)
	prefix, err := hex.DecodeString("746305100000")
	if err != nil {
		return nil, err
	}
	return append(append(prefix, random...), ciphertext...), nil
}

func hgMergeCookies(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "; " + b
}

func hgBuildSyncCookie(input nativeInput) string {
	cookie := hgMergeCookies(input.Cookie, input.DeviceCookie)
	if iid := strings.TrimSpace(input.InstallID); iid != "" && !strings.Contains(cookie, "install_id=") {
		cookie = hgMergeCookies(cookie, "install_id="+iid)
	}
	return cookie
}

func hgMapInt64(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if m == nil {
			continue
		}
		switch v := m[k].(type) {
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return n
			}
		case float64:
			return int64(v)
		case int64:
			return v
		case int:
			return int64(v)
		case string:
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return n
			}
		}
	}
	return 0
}
