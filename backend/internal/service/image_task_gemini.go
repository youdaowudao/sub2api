package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
	"github.com/tidwall/gjson"
)

func (b ImageTaskBinding) IsGemini() bool { return b.gemini }

// ForGemini pins a checked download destination without connecting to storage.
func (b ImageTaskBinding) ForGemini(ctx context.Context, requestHost, frontendURL string, svg bool) (ImageTaskBinding, error) {
	b.gemini = true
	b.requestHost, b.frontendURL = requestHost, frontendURL
	if b.IsLocal() {
		return b, nil
	}
	if b.uploader == nil {
		return b, ErrImageTaskUnavailable
	}
	storage, ok := b.uploader.storage.(interface {
		DownloadURL(ctx context.Context, key string) (string, error)
	})
	if !ok {
		return b, ErrImageTaskUnavailable
	}
	address, err := storage.DownloadURL(ctx, b.uploader.buildKey("imgtask_00000000000000000000000000000000", 0, ImageSVGContentType))
	if err != nil {
		return b, ErrImageTaskUnavailable
	}
	b.downloadHost = geminiImageDownloadHost(address)
	if b.downloadHost == "" {
		return b, ErrImageTaskUnavailable
	}
	if svg && !safeImageSVGHost(b.downloadHost, requestHost, frontendURL) {
		return b, ErrGeminiSVGDownloadUnavailable
	}

	return b, nil
}

func safeImageSVGHost(downloadHost, requestHost, frontendURL string) bool {
	frontend, err := url.Parse(frontendURL)
	if err != nil || frontend == nil || (frontend.Scheme != "https" && frontend.Scheme != "http") || frontend.User != nil || frontend.Hostname() == "" {
		return false
	}
	frontendHost := imageTaskHostname(frontend.Hostname())
	return downloadHost != "" && frontendHost != "" && downloadHost != frontendHost && downloadHost != imageTaskHostname(requestHost)
}

func checkImageSVGStorage(ctx context.Context, storage ImageStorage, key, requestHost, frontendURL string) error {
	linker, ok := storage.(interface {
		DownloadURL(context.Context, string) (string, error)
	})
	if !ok {
		return ErrGeminiSVGDownloadUnavailable
	}
	address, err := linker.DownloadURL(ctx, key)
	if err != nil || !safeImageSVGHost(geminiImageDownloadHost(address), requestHost, frontendURL) {
		return ErrGeminiSVGDownloadUnavailable
	}
	return nil
}

func imageTaskHostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if net.ParseIP(host) != nil {
		return net.ParseIP(host).String()
	}
	ascii, err := localImageDomainProfile.ToASCII(host)
	if err != nil {
		return ""
	}
	return ascii
}

func geminiImageDownloadHost(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Hostname() == "" {
		return ""
	}
	return imageTaskHostname(u.Hostname())
}

type geminiImageTaskOutput struct {
	URL string `json:"url"`
}

func (s *ImageTaskService) CompleteGeminiBound(ctx context.Context, id string, response *GeminiImageTaskResponse, binding ImageTaskBinding) error {
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	fail := func(status int, code, message string) error {
		failCtx := ctx
		if code == "image_result_unavailable" {
			failCtx = WithImageTaskFailureStage(ctx, "delivery")
		}
		return s.finishRecord(failCtx, task, ImageTaskStatusFailed, status, nil, imageTaskErrorJSON(code, message), time.Now().UTC(), nil, "", true)
	}
	if signal, ok := detectGeminiResponseObjectSignal(response.body); ok {
		switch signal.Kind {
		case geminiSignalPromptBlocked:
			return fail(signal.Status, "content_policy_violation", RedactGeminiImageTaskError(signal.Message))
		case geminiSignalError:
			return fail(signal.Status, "upstream_error", RedactGeminiImageTaskError(signal.Message))
		}
	}

	claim, err := s.claimUpload(ctx, task)
	if claim == nil || err != nil {
		return err
	}
	task = claim
	uploader := binding.uploader
	var local *localImageWriter
	if binding.IsLocal() {
		local = &localImageWriter{store: uploader.localStore, id: id, baseURL: uploader.localBaseURL}
		defer local.end()
	}
	var delivered []geminiImageTaskOutput
	var haveOriginal, storageFailed bool
	var rejection string
	index := 0
	response.body.Get("candidates").ForEach(func(_, candidate gjson.Result) bool {
		if reason := strings.ToUpper(strings.TrimSpace(candidate.Get("finishReason").String())); isGeminiContentFilterFinishReason(reason) {
			if rejection == "" {
				rejection = geminiFinishReasonText(reason)
			}
			return ctx.Err() == nil
		}
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			if ctx.Err() != nil {
				return false
			}
			data, contentType := geminiTaskOriginal(ctx, part, response.SVG, response.originalMax)
			if len(data) == 0 {
				return true
			}
			var address string
			var err error
			if local != nil {
				address, err = local.saveValidated(ctx, contentType, data)
			} else {
				if contentType == ImageSVGContentType && !safeImageSVGHost(binding.downloadHost, binding.requestHost, binding.frontendURL) {
					storageFailed = true
					return ctx.Err() == nil
				}
				address, err = uploader.storage.Save(ctx, uploader.buildKey(id, index, contentType), contentType, data)
			}
			index++
			host := geminiImageDownloadHost(address)
			if err != nil || host == "" || (local == nil && host != binding.downloadHost) {
				storageFailed = true
				return ctx.Err() == nil
			}
			delivered = append(delivered, geminiImageTaskOutput{URL: address})
			haveOriginal = haveOriginal || !response.SVG || contentType == ImageSVGContentType
			return true
		})
		return ctx.Err() == nil
	})
	if err := ctx.Err(); err != nil {
		ReportImageTaskFailure(ctx, id, http.StatusGatewayTimeout, imageTaskErrorJSON("result_unknown", "The original image delivery timed out."), "delivery")
		return err
	}
	if !haveOriginal {
		switch {
		case storageFailed:
			return fail(http.StatusBadGateway, "image_result_unavailable", "The original image could not be saved. Do not resubmit the generation.")
		case rejection != "":
			return fail(http.StatusBadRequest, "content_policy_violation", rejection)
		case response.SVG:
			return fail(http.StatusBadGateway, "result_unknown", "Gemini did not return a usable SVG original. Do not resubmit the generation.")
		default:
			return fail(http.StatusBadGateway, "result_unknown", "Gemini did not return a usable image original. Do not resubmit the generation.")
		}
	}
	out, err := json.Marshal(struct {
		Data []geminiImageTaskOutput `json:"data"`
	}{Data: delivered})
	if err != nil {
		return err
	}
	at := time.Now().UTC().Truncate(time.Second)
	if local == nil {
		return s.finishRecord(ctx, task, ImageTaskStatusCompleted, response.status, out, nil, at, nil, "", true)
	}
	if err := local.complete(at); err != nil {
		return fail(http.StatusBadGateway, "image_result_unavailable", "The generated images could not be finalized in local storage. Do not resubmit the generation.")
	}
	return s.finishRecord(ctx, task, ImageTaskStatusCompleted, response.status, out, nil, at, local.refs, uploader.localDirectoryID, true)
}

var (
	geminiImageTaskErrorURL      = regexp.MustCompile(`(?i)\b(?:https?://|data:)[^\s"'<>]+`)
	geminiImageTaskAuthorization = regexp.MustCompile(`(?i)\b(?:Bearer|Basic)[ \t]+[^\s,;"'<>]+`)
	geminiImageTaskLongValue     = regexp.MustCompile(`[A-Za-z0-9+/=_-]{96,}`)
)

// RedactGeminiImageTaskError keeps a short upstream reason without publishing
// its download links, data URLs, or credentials in the persistent task record.
func RedactGeminiImageTaskError(message string) string {
	message = truncateString(message, 2048)
	lower := strings.ToLower(message)
	if strings.Contains(lower, "inlinedata") || strings.Contains(lower, "inline_data") || strings.Contains(lower, "b64_json") {
		return "Gemini returned an image payload as part of an error"
	}
	message = geminiImageTaskErrorURL.ReplaceAllString(message, "[redacted URL]")
	message = geminiImageTaskAuthorization.ReplaceAllString(message, "[redacted authorization]")
	message = geminiImageTaskLongValue.ReplaceAllString(message, "[redacted value]")
	return truncateString(logredact.RedactText(sanitizeUpstreamErrorMessage(message), "token", "api_key", "authorization", "secret_access_key"), 512)
}

func geminiTaskOriginal(ctx context.Context, part gjson.Result, svg bool, maxOriginal int64) ([]byte, string) {
	if part.Get("thought").Bool() {
		return nil, ""
	}
	for _, field := range []string{"inlineData", "inline_data"} {
		item := part.Get(field)
		encoded := item.Get("data")
		if encoded.Type != gjson.String || encoded.Str == "" || int64(len(encoded.Str)) > (maxOriginal+2)/3*4 {
			continue
		}
		decoded := decodeGeminiTaskOriginal(encoded.Str, maxOriginal)
		if len(decoded) == 0 {
			continue
		}
		f, err := inspectImageStructure(ctx, decoded)
		if err == nil && f.MIME != ImageSVGContentType {
			return decoded, f.MIME
		}
		// The XML root, not an upstream MIME declaration, decides whether
		// an SVG original can be delivered.
		if err != nil && !bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(decoded, []byte{0xef, 0xbb, 0xbf})), []byte("<")) {
			continue
		}
		scope, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
		workspace := maxOriginal
		if !svg {
			workspace = imageSVGWorkspace(len(decoded), maxOriginal)
			if pkghttputil.ReserveRequestBodyMemory(scope, workspace) != nil {
				release()
				continue
			}
		}
		valid := validGeminiSVG(decoded, workspace)
		release()
		if valid {
			return decoded, ImageSVGContentType
		}
	}
	return nil, ""
}

func decodeGeminiTaskOriginal(encoded string, maxOriginal int64) []byte {
	decoded := make([]byte, min(int64(base64.StdEncoding.DecodedLen(len(encoded))), maxOriginal))
	reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
	n := 0
	for n < len(decoded) {
		count, err := reader.Read(decoded[n:])
		n += count
		if err == io.EOF {
			return decoded[:n]
		}
		if err != nil {
			return nil
		}
	}
	var probe [1]byte
	if _, err := io.ReadFull(reader, probe[:]); err != io.EOF {
		return nil
	}
	return decoded
}

// An XML decoder may allocate several representations of the current token
// and retain open elements and namespace attributes until their close tags.
// Read one byte at a time to enforce a per-token input allowance before these
// allocations, and account for the open elements separately.
type geminiSVGReader struct {
	*bytes.Reader
	tokenBytes int64
}

func (r *geminiSVGReader) ReadByte() (byte, error) {
	if r.Len() == 0 {
		return 0, io.EOF
	}
	if r.tokenBytes <= 0 {
		return 0, errors.New("SVG exceeds the XML validation workspace")
	}
	r.tokenBytes--
	return r.Reader.ReadByte()
}

// Size the existing token and open-element budgets from actual source bytes.
// Include the decoder's token allocation and worst-case retained stack
// (short nested elements). The configured resource bound remains the maximum.
func imageSVGWorkspace(size int, limit int64) int64 {
	const workspaceFactor = 512
	if int64(size) >= limit/workspaceFactor {
		return limit
	}
	return min(limit, max(1<<20, int64(size)*workspaceFactor))
}

// validGeminiSVG validates without resolving external entities or altering the
// original. It budgets generously for token attributes, string copies and the
// decoder stack. A bounded XML failure discards only this image.
func validGeminiSVG(data []byte, workspace int64) bool {
	const (
		tokenAllocationFactor = 32
		elementOverhead       = 256
	)
	reader := &geminiSVGReader{Reader: bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))}
	decoder := xml.NewDecoder(reader)
	var elementCharges []int64
	var stackCharge int64
	root := false
	for {
		// The decoder's token buffer can retain capacity from an earlier token.
		// The token budget includes temporary copies and the decoder's retained
		// scratch buffer. Open elements have a separate quarter of the workspace.
		reader.tokenBytes = (workspace - workspace/4) / tokenAllocationFactor
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return root && len(elementCharges) == 0
		}
		if err != nil {
			return false
		}
		switch tok := token.(type) {
		case xml.Directive:
			return false
		case xml.StartElement:
			if len(elementCharges) == 0 {
				if root || tok.Name.Local != "svg" || (tok.Name.Space != "" && tok.Name.Space != "http://www.w3.org/2000/svg") {
					return false
				}
				root = true
			}
			charge := int64(elementOverhead + 4*(len(tok.Name.Local)+len(tok.Name.Space)))
			for _, attr := range tok.Attr {
				if attr.Name.Space == "xmlns" || attr.Name.Local == "xmlns" {
					charge += int64(elementOverhead + 4*(len(attr.Name.Local)+len(attr.Value)))
				}
			}
			if charge > workspace/4-stackCharge {
				return false
			}
			stackCharge += charge
			elementCharges = append(elementCharges, charge)
		case xml.EndElement:
			last := len(elementCharges) - 1
			if last < 0 {
				return false
			}
			stackCharge -= elementCharges[last]
			elementCharges = elementCharges[:last]
		case xml.CharData:
			if len(elementCharges) == 0 && len(bytes.TrimSpace(tok)) != 0 {
				return false
			}
		}
	}
}
