package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagecontent"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/tidwall/gjson"
)

const defaultImageMaxDownloadBytes int64 = 200 << 20 // 200 MiB

// ImageStorage 把图片字节写入对象存储并返回可访问 URL。
//
// 这是对象存储的可插拔抽象：适配一个新的对象存储厂商，只需实现本接口
// （例如包一个厂商 SDK），无需改动任务/网关逻辑。仓库内自带一个 S3 兼容实现
// （repository.S3ImageStorage），适用于 AWS S3 / Cloudflare R2 / 阿里云 OSS / MinIO 等。
type ImageStorage interface {
	// Save 把 data 以 key 存入对象存储，返回可下载的 URL（公开直链或 presigned 临时链接）。
	// contentType 为图片 MIME 类型，如 "image/png"。
	Save(ctx context.Context, key, contentType string, data []byte) (url string, err error)
}

// ImageResultUploader 是 ImageStorage 的上层编排器（与具体厂商无关）：
// 把上游生图响应里的每张图片（b64_json 解码 / url 下载）转存到对象存储，
// 并把响应结果改写为只含短链接的紧凑 JSON，从而避免大 base64 落 Redis。
type ImageResultUploader struct {
	localStore       *LocalImageStore
	localDirectoryID string
	localBaseURL     string
	storage          ImageStorage
	httpClient       *http.Client
	prefix           string
	maxDownloadBytes int64
	accountDownload  imageOriginalDownloader
	requestHost      string
	frontendURL      string
}

// NewImageResultUploader 构造一个 uploader；storage 为 nil 时 Rewrite 直接透传。
func NewImageResultUploader(storage ImageStorage, prefix string, maxDownloadBytes int64, httpClient *http.Client) *ImageResultUploader {
	if httpClient == nil {
		httpClient = defaultImageDownloadHTTPClient()
	}
	if maxDownloadBytes <= 0 {
		maxDownloadBytes = defaultImageMaxDownloadBytes
	}
	return &ImageResultUploader{
		storage:          storage,
		httpClient:       httpClient,
		prefix:           prefix,
		maxDownloadBytes: maxDownloadBytes,
	}
}

// defaultImageDownloadHTTPClient 是进程内共享的图片下载客户端，复用连接池。
var defaultImageDownloadHTTPClient = sync.OnceValue(func() *http.Client {
	return newImageDownloadHTTPClient(http.ProxyFromEnvironment)
})

// newImageDownloadHTTPClient 返回只允许下载公网目的地的客户端。
// 图片 url 来自上游响应，是不可信输入：目的地为 localhost、回环、私网、链路本地、
// 云元数据等地址时一律拒绝，重定向的每一跳都经同一 RoundTrip 校验。
// 不经代理时在 socket 层校验真实连接 IP（防 DNS rebinding）；经环境代理时由代理解析目标，
// 只能在发出前校验本地解析结果。
func newImageDownloadHTTPClient(proxy func(*http.Request) (*url.URL, error)) *http.Client {
	direct := newImageDownloadBaseTransport(imageDownloadDialControl)
	proxied := newImageDownloadBaseTransport(nil)
	proxied.Proxy = proxy
	return &http.Client{
		Timeout:   60 * time.Second,
		Transport: &imageDownloadTransport{direct: direct, proxied: proxied, proxy: proxy, resolvesPrivate: isPrivateOrLoopbackHost},
	}
}

// newImageDownloadBaseTransport 返回与 http.DefaultTransport 参数一致、但不带代理的 Transport。
// control 非空时在每个 socket 连接前校验目标地址。
func newImageDownloadBaseTransport(control func(network, address string, c syscall.RawConn) error) *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// imageDownloadDialControl 拒绝连接到非公网 IP。address 是 DNS 解析后的真实连接地址，
// 多个解析结果时 Dialer 会跳过被拒地址继续尝试下一个。
func imageDownloadDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(stripIPv6Zone(host)); ip == nil || isPrivateIP(ip) {
		return &net.AddrError{Err: "address not allowed for image download", Addr: address}
	}
	return nil
}

// imageDownloadTransport 按请求是否走环境代理分派到对应 Transport，并在发出前拒绝非公网目的地。
type imageDownloadTransport struct {
	direct  http.RoundTripper
	proxied http.RoundTripper
	proxy   func(*http.Request) (*url.URL, error)
	// resolvesPrivate 报告 host 的本地解析结果是否含非公网地址，仅用于经代理的请求。
	resolvesPrivate func(ctx context.Context, host string) (bool, error)
}

func (t *imageDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	next, err := t.route(req)
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	return next.RoundTrip(req)
}

func (t *imageDownloadTransport) route(req *http.Request) (http.RoundTripper, error) {
	if req.URL == nil {
		return nil, errors.New("image url is empty")
	}
	host := req.URL.Hostname()
	if isBlockedImageDownloadHost(host) {
		return nil, fmt.Errorf("image url host is not allowed: %s", host)
	}
	var proxyURL *url.URL
	if t.proxy != nil {
		var err error
		if proxyURL, err = t.proxy(req); err != nil {
			return nil, err
		}
	}
	if proxyURL == nil {
		return t.direct, nil
	}
	if t.resolvesPrivate == nil {
		return nil, errors.New("image download proxy host check is not configured")
	}
	blocked, err := t.resolvesPrivate(req.Context(), host)
	if err != nil {
		return nil, fmt.Errorf("resolve image url host: %w", err)
	}
	if blocked {
		return nil, fmt.Errorf("image url host is not allowed: %s", host)
	}
	return t.proxied, nil
}

// isBlockedImageDownloadHost 报告 host 是否为空、被拒绝的主机名，或非公网 IP 字面量。
// 域名的解析结果由 socket 层或代理分支再校验。
func isBlockedImageDownloadHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if urlvalidator.IsBlockedHost(host) || isBlockedHostname(host) {
		return true
	}
	if ip := net.ParseIP(stripIPv6Zone(host)); ip != nil {
		return isPrivateIP(ip)
	}
	return false
}

// stripIPv6Zone 去掉 IPv6 字面量的 zone（如 fe80::1%eth0），使其可被 net.ParseIP 解析。
func stripIPv6Zone(host string) string {
	if i := strings.LastIndexByte(host, '%'); i >= 0 {
		return host[:i]
	}
	return host
}

// Rewrite 将 result（上游生图响应 JSON）里的每张图片转存到对象存储，
// 返回改写后的紧凑结果（data[i].url 指向对象存储，b64_json 被移除）。
// 任一图片转存失败即返回 error（调用方据此将任务标记为失败，绝不把大 blob 落 Redis）。
func (u *ImageResultUploader) Rewrite(ctx context.Context, taskID string, result json.RawMessage) (json.RawMessage, error) {
	if u == nil || u.storage == nil {
		return result, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(result, &top); err != nil {
		return nil, fmt.Errorf("parse image response: %w", err)
	}
	if u.localStore != nil {
		if rawError := top["error"]; len(rawError) != 0 && string(rawError) != "null" {
			return nil, errors.New("image response contains an upstream error")
		}
	}
	rawData, ok := top["data"]
	if !ok {
		if u.localStore != nil {
			return nil, errors.New("image response has no data array")
		}
		// 没有 data 数组（结构不符合预期），保持原样返回，交由上层决定。
		return result, nil
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(rawData, &items); err != nil {
		return nil, fmt.Errorf("parse image response data: %w", err)
	}
	if len(items) == 0 {
		if u.localStore != nil {
			return nil, errors.New("image response has an empty data array")
		}
		return result, nil
	}
	for i, item := range items {
		imageCtx, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
		address, err := u.saveOriginal(imageCtx, taskID, i, item)
		release()
		if err != nil {
			return nil, fmt.Errorf("image %d: %w", i, err)
		}
		urlRaw, err := json.Marshal(address)
		if err != nil {
			return nil, fmt.Errorf("image %d: encode url: %w", i, err)
		}
		item["url"] = urlRaw
		delete(item, "b64_json")
		items[i] = item
	}
	newData, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode image response data: %w", err)
	}
	top["data"] = newData
	out, err := json.Marshal(top)
	if err != nil {
		return nil, fmt.Errorf("encode image response: %w", err)
	}
	return out, nil
}

// imageOriginalDownloader is the already selected account's HTTP download path.
// It is scoped to one async task and never stores image payloads.
type imageOriginalDownloader func(context.Context, string, int64) ([]byte, error)

type imageTaskDownloadStrategy struct {
	fetch imageOriginalDownloader
}

type imageTaskDownloadContextKey struct{}

func (u *ImageResultUploader) saveOriginal(ctx context.Context, taskID string, index int, item map[string]json.RawMessage) (string, error) {
	data, contentType, err := u.fetchImageBytes(ctx, item)
	if err != nil {
		return "", err
	}
	key := u.buildKey(taskID, index, contentType)
	if writer, ok := u.storage.(*localImageWriter); ok {
		return writer.saveValidated(ctx, contentType, data)
	}
	if contentType == ImageSVGContentType {
		if err := checkImageSVGStorage(ctx, u.storage, key, u.requestHost, u.frontendURL); err != nil {
			return "", err
		}
	}
	address, err := u.storage.Save(ctx, key, contentType, data)
	if err != nil {
		return "", fmt.Errorf("upload generated image to object storage: %w", err)
	}
	if contentType == ImageSVGContentType && !safeImageSVGHost(geminiImageDownloadHost(address), u.requestHost, u.frontendURL) {
		return "", ErrGeminiSVGDownloadUnavailable
	}
	return address, nil
}

func (u *ImageResultUploader) fetchImageBytes(ctx context.Context, item map[string]json.RawMessage) ([]byte, string, error) {
	var data []byte
	var err error
	var b64 string
	if raw, ok := item["b64_json"]; ok {
		_ = json.Unmarshal(raw, &b64)
	}
	if b64 = strings.TrimSpace(b64); b64 != "" {
		data, err = decodeImageOriginalBase64(ctx, b64, 0)
	} else {
		var rawURL string
		_ = json.Unmarshal(item["url"], &rawURL)
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			return nil, "", errors.New("image item has neither b64_json nor url")
		}
		accountDownload := u.accountDownload != nil && strings.TrimSpace(gjson.ParseBytes(item["b64_json"]).String()) == ""
		if len(rawURL) >= len("data:") && strings.EqualFold(rawURL[:len("data:")], "data:") {
			limit := u.maxDownloadBytes
			if accountDownload {
				// Previously this source was returned as b64_json by the account
				// backfill and bounded by the upstream response instead.
				limit = 0
			}
			data, err = decodeImageDataURL(ctx, rawURL, limit)
		} else if accountDownload {
			data, err = u.accountDownload(ctx, rawURL, u.maxDownloadBytes)
		} else {
			data, err = u.downloadBytes(ctx, rawURL)
		}
	}
	if err != nil {
		return nil, "", err
	}
	return inspectImageOriginal(ctx, data, defaultImageMaxDownloadBytes)
}

func decodeImageOriginalBase64(ctx context.Context, payload string, limit int64) ([]byte, error) {
	payload = strings.TrimSpace(payload)
	encoding := base64.StdEncoding
	if !strings.HasSuffix(payload, "=") {
		encoding = base64.RawStdEncoding
	}
	maxDecoded := int64(encoding.DecodedLen(len(payload)))
	if limit > 0 && maxDecoded > limit {
		data, err := pkghttputil.ReadBoundedBodyWithMemoryBudget(ctx, base64.NewDecoder(encoding, strings.NewReader(payload)), -1, limit)
		if err != nil {
			return nil, fmt.Errorf("decode image base64 (limit %d bytes): %w", limit, err)
		}
		return data, nil
	}
	if err := pkghttputil.ReserveRequestBodyMemory(ctx, maxDecoded); err != nil {
		return nil, err
	}
	data, err := encoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("decode image base64: %w", err)
	}
	return data, nil
}

func decodeImageDataURL(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	header, payload, ok := strings.Cut(rawURL[len("data:"):], ",")
	if !ok {
		return nil, errors.New("decode image data URL: missing comma separator")
	}
	lastSeparator := strings.LastIndexByte(header, ';')
	if lastSeparator < 0 || !strings.EqualFold(strings.TrimSpace(header[lastSeparator+1:]), "base64") {
		if strings.Contains(strings.ToLower(header), ";base64;") {
			return nil, errors.New("decode image data URL: base64 marker must be the final header token")
		}
		return nil, errors.New("decode image data URL: payload is not base64 encoded")
	}
	mediaHeader := strings.TrimSpace(header[:lastSeparator])
	if mediaHeader != "" {
		// A missing media type with parameters has the RFC 2397 text/plain default.
		if strings.HasPrefix(mediaHeader, ";") {
			mediaHeader = "text/plain" + mediaHeader
		}
		if _, _, err := mime.ParseMediaType(mediaHeader); err != nil {
			for _, token := range strings.Split(mediaHeader, ";") {
				if strings.EqualFold(strings.TrimSpace(token), "base64") {
					return nil, errors.New("decode image data URL: duplicate base64 marker")
				}
			}
			return nil, errors.New("decode image data URL: invalid media type")
		}
	}
	return decodeImageOriginalBase64(ctx, payload, limit)
}

func (u *ImageResultUploader) downloadBytes(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("build image download request failed")
	}
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download image: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return readImageDownload(ctx, resp, u.maxDownloadBytes)
}

func readImageDownload(ctx context.Context, resp *http.Response, limit int64) ([]byte, error) {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("download image: unexpected status %d", resp.StatusCode)
	}
	if limit <= 0 {
		limit = defaultImageMaxDownloadBytes
	}
	data, err := pkghttputil.ReadBoundedBodyWithMemoryBudget(ctx, resp.Body, -1, limit)
	if err != nil {
		return nil, fmt.Errorf("read image body (limit %d bytes): %w", limit, err)
	}
	return data, nil
}

func inspectImageStructure(ctx context.Context, data []byte) (imagecontent.Format, error) {
	scope, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	return imagecontent.InspectWithWorkspace(data, func(size int64) error {
		return pkghttputil.ReserveRequestBodyMemory(scope, size)
	})
}

func inspectImageOriginal(ctx context.Context, data []byte, workspace int64) ([]byte, string, error) {
	f, err := inspectImageStructure(ctx, data)
	if err != nil && !bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})), []byte("<")) {
		return nil, "", err
	}
	if err != nil || f.MIME == ImageSVGContentType {
		if workspace <= 0 {
			workspace = defaultImageMaxDownloadBytes
		}
		workspace = imageSVGWorkspace(len(data), workspace)
		scope, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
		defer release()
		if err := pkghttputil.ReserveRequestBodyMemory(scope, workspace); err != nil {
			return nil, "", err
		}
		if !validGeminiSVG(data, workspace) {
			return nil, "", errors.New("content is not a valid image or SVG")
		}
		return data, ImageSVGContentType, nil
	}
	return data, f.MIME, nil
}

func (u *ImageResultUploader) buildKey(taskID string, index int, contentType string) string {
	return u.prefix + taskID + "-" + strconv.Itoa(index) + extensionForContentType(contentType)
}

func detectedImageContentType(data []byte) string {
	if f, ok := imagecontent.Detect(data); ok {
		return f.MIME
	}
	if imagecontent.DetectSVGRoot(bytes.NewReader(data)) {
		return ImageSVGContentType
	}
	return ""
}

func extensionForContentType(ct string) string {
	if f, ok := imagecontent.ForMIME(ct); ok {
		return f.Extension
	}
	return ""
}
