//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// Reflection keeps the RED tests executable against the pre-column contract.
func capturedVideoDiagnostic(v any) string {
	f := reflect.ValueOf(v).FieldByName("UpstreamDiagnostic")
	if f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

type diagnosticVideoStore struct {
	videoRelaySubmissionStore
	diagnostic                    string
	settlementDiagnostic          string
	writes, settlements, finishes int
	onWrite                       func(context.Context)
	settleErr                     error
	lastFinish                    VideoRelayTrackingFinish
}

func (r *diagnosticVideoStore) SaveSubmissionDiagnostic(ctx context.Context, _ *VideoRelayTask, raw string) error {
	if r.onWrite != nil {
		r.onWrite(ctx)
	}
	r.writes++
	r.diagnostic = raw
	return nil
}
func (r *diagnosticVideoStore) Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.settlements++
	r.diagnostic = capturedVideoDiagnostic(change)
	r.settlementDiagnostic = r.diagnostic
	if r.settleErr != nil {
		return nil, nil, r.settleErr
	}
	return r.videoRelaySubmissionStore.Settle(ctx, task, change)
}
func (r *diagnosticVideoStore) FinishClaim(_ context.Context, task *VideoRelayTask, change VideoRelayTrackingFinish) (*VideoRelayTask, error) {
	r.finishes++
	r.diagnostic = capturedVideoDiagnostic(change)
	r.lastFinish = change
	return task, nil
}
func diagnosticVideoFixture(t *testing.T, status int, body string) (*VideoRelayService, *diagnosticVideoStore, *videoRelayRoute) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Oneapi-Request-Id", "fixture-request")
		w.Header().Set("synthetic-long-secret", "credential-bearing header name")
		w.Header().Add("Set-Cookie", "uid=fixture-one; Path=/")
		w.Header().Add("Set-Cookie", "sid=fixture-two; Path=/")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	account := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": server.URL, "api_key": "synthetic-long-secret"}}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: &videoRelayIdentityAccounts{account: account}, httpUpstream: videoRelayTestTransport{client: server.Client()}}
	route, err := gateway.videoRelayRoute(account)
	require.NoError(t, err)
	now := time.Now()
	store := &diagnosticVideoStore{videoRelaySubmissionStore: videoRelaySubmissionStore{task: VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 7, APIKeyID: 31, AccountID: 21, SentAt: &now, CreatedAt: now, TrackingStartedAt: now, BillingState: VideoRelayHeld, UpstreamModel: "fixture-model", SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint}}}
	return NewVideoRelayService(store, gateway, nil), store, route
}
func TestVideoUpstreamDiagnosticSubmissionAndSafeHint(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 400, `{"error":{"message":"本模型不支持参考视频"}}`)
	got, err := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), strings.NewReader(`{}`))
	})
	require.Nil(t, err)
	require.Equal(t, VideoRelayRefunded, got.BillingState)
	require.Contains(t, VideoRelayTaskFailureMessage(got), "本次请求不支持参考视频")
	require.Contains(t, store.diagnostic, "本模型不支持参考视频")
	require.NotContains(t, store.diagnostic, "fixture-one")
	require.NotContains(t, store.diagnostic, "fixture-two")
	require.Equal(t, 1, store.settlements)
	require.Zero(t, store.writes)
}
func TestVideoUpstreamDiagnosticTrackerAndNoRescue(t *testing.T) {
	for _, status := range []int{502, 200} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			body := `{"id":"original","status":"failed","error":{"message":"本模型不支持参考音频"}}`
			if status == 502 {
				body = "map[Set-Cookie:[uid=fixture-one; sid=fixture-two]]\nnormal duration 720P synthetic-long-secret"
			}
			svc, store, _ := diagnosticVideoFixture(t, status, body)
			store.task.UpstreamTaskID = "original"
			NewVideoRelayTracker(svc).ProcessClaim(context.Background(), &store.task)
			require.NotEmpty(t, store.diagnostic)
			require.Zero(t, store.writes)
			require.NotContains(t, store.diagnostic, "fixture-one")
			require.NotContains(t, store.diagnostic, "fixture-two")
			require.NotContains(t, store.diagnostic, "synthetic-long-secret")
			if status == 502 {
				require.Equal(t, 1, store.finishes)
				require.Contains(t, store.diagnostic, "normal duration 720P")
			} else {
				require.Equal(t, 1, store.settlements)
				require.Contains(t, store.task.ErrorMessage, "不支持参考音频")
			}
		})
	}
}
func TestVideoUpstreamDiagnosticUncertainSubmission(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{{502, "ordinary reason", true}, {200, "{", true}, {200, `{"id":"accepted"}`, false}, {200, `{"id":"accepted","status":"queued"}`, false}} {
		t.Run(tc.body, func(t *testing.T) {
			svc, store, route := diagnosticVideoFixture(t, tc.status, tc.body)
			_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
				return route.request(ctx, http.MethodPost, route.collection.String(), nil)
			})
			require.Nil(t, failure)
			require.Zero(t, store.settlements)
			require.Equal(t, tc.want, store.diagnostic != "")
			if tc.want {
				require.Equal(t, 1, store.writes)
			} else {
				require.Zero(t, store.writes)
			}
		})
	}
}
func TestVideoUpstreamDiagnosticRealRefundState(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 400, `{"error":{"message":"不支持参考视频"}}`)
	store.settleErr = errors.New("database unavailable")
	got, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), nil)
	})
	require.Nil(t, failure)
	require.Equal(t, VideoRelayHeld, got.BillingState)
	require.NotContains(t, got.ErrorMessage, "已退回")
	require.Zero(t, store.writes)
}
func TestVideoUpstreamDiagnosticSanitizingThroughSubmission(t *testing.T) {
	raw := map[string]any{"message": "[模型] 正常原因 duration 1024 720P", "credential": "synthetic-long-secret", "nested": `{"Cookie":"uid=fixture-one; sid=fixture-two","reason":"normal reason"}`, "text": "map[Set-Cookie:[uid=fixture-one; sid=fixture-two]]\nnext reason", "url": "https://name:password@example.test/path?a=secret#fragment"}
	body, err := json.Marshal(raw)
	require.NoError(t, err)
	svc, store, route := diagnosticVideoFixture(t, 502, string(body))
	_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), nil)
	})
	require.Nil(t, failure)
	for _, v := range []string{"synthetic-long-secret", "fixture-one", "fixture-two", "password", "?a=secret", "#fragment"} {
		require.NotContains(t, store.diagnostic, v)
	}
	for _, v := range []string{"正常原因 duration 1024 720P", "normal reason", "next reason", "https://example.test/path"} {
		require.Contains(t, store.diagnostic, v)
	}
}

func TestVideoUpstreamDiagnosticCustomerMessageMatrix(t *testing.T) {
	const incident = "fixture-model 不支持参考视频，请删除 videos、video_urls 或 video_refs 后重试。该模型支持参考图和参考音频～（本次不扣费）"
	const copyright = "成片被判可能侵犯版权，请去掉品牌/影视/音乐等受版权保护的元素后重试"
	for _, tc := range []struct{ name, body, want string }{
		{"incident", `{"error":{"message":"` + incident + `"}}`, "本次请求不支持参考视频"},
		{"param and suffix", `{"error":{"message":"Reference images are not supported. (request id: fixture)","param":"input"}}`, "本次请求不支持参考图"},
		{"audio", `{"message":"Reference audio is not supported"}`, "本次请求不支持参考音频"},
		{"all fields agree", `{"message":"不支持参考图","detail":"本模型不支持参考图"}`, "本次请求不支持参考图"},
		{"old resolution wins", `{"error":{"message":"分辨率不支持，且不支持参考视频"}}`, "所请求的分辨率不受支持"},
		{"old nested JSON", `{"error":{"message":"{\"error\":{\"message\":\"resolution not supported\"}}"}}`, "所请求的分辨率不受支持"},
		{"unknown detail", `{"message":"This model does not support reference videos.","detail":"Reference videos are accepted up to 2 seconds."}`, ""},
		{"error detail", `{"error":{"message":"不支持参考视频","detail":"additional detail"}}`, ""},
		{"two types", `{"message":"不支持参考图","detail":"不支持参考视频"}`, ""},
		{"duration", `{"error":{"message":"超过15秒的参考视频不支持"}}`, ""},
		{"singular", `{"error":{"message":"This reference video is not supported"}}`, ""},
		{"quote", `{"error":{"message":"The prompt says: Reference videos are not supported"}}`, ""},
		{"wrong metadata shape", `{"error":{"message":"不支持参考视频","param":12}}`, ""},
		{"nested duplicates", `{"error":{"message":"不支持参考视频","message":"不支持参考视频"}}`, ""},
		{"data duplicates", `{"message":"不支持参考视频","data":{"fail_reason":"不支持参考视频","fail_reason":"不支持参考视频"}}`, ""},
		{"nested new JSON", `{"error":{"message":"{\"error\":{\"message\":\"不支持参考视频\"}}"}}`, ""},
		{"unknown tail", `{"error":{"message":"不支持参考视频，请删除第二个视频"}}`, ""},
		{"unicode folding rejected", `{"error":{"message":"Thiſ model does not support reference videos"}}`, ""},
		{"double period", `{"error":{"message":"不支持参考视频.。"}}`, ""},
		{"old conflict", `{"error":{"message":"resolution not supported; prompt rejected"},"message":"不支持参考视频"}`, ""},
		{"copyright plain", `{"error":{"message":"` + copyright + `"}}`, "上游审核提示成片可能涉及版权问题"},
		{"copyright no charge", `{"error":{"message":"` + copyright + `～（本次不扣费）"}}`, "上游审核提示成片可能涉及版权问题"},
		{"copyright pasted suffix", `{"data":{"fail_reason":"` + copyright + `～（本次不扣费"}}`, "上游审核提示成片可能涉及版权问题"},
		{"copyright request ID", `{"error":{"message":"` + copyright + `。 (request id: fixture)"}}`, "上游审核提示成片可能涉及版权问题"},
		{"copyright old priority", `{"message":"` + copyright + `","detail":"resolution not supported"}`, "所请求的分辨率不受支持"},
		{"copyright old conflict", `{"message":"` + copyright + `","detail":"resolution not supported; prompt rejected"}`, ""},
		{"copyright new conflict", `{"message":"` + copyright + `","detail":"不支持参考视频"}`, ""},
		{"copyright unknown detail", `{"message":"` + copyright + `","detail":"additional explanation"}`, ""},
		{"copyright quoted", `{"message":"提示词引用：` + copyright + `"}`, ""},
		{"copyright conditional", `{"message":"如果` + copyright + `"}`, ""},
		{"copyright unknown tail", `{"message":"` + copyright + `，请联系其他服务商"}`, ""},
		{"copyright keyword only", `{"message":"版权"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if !strings.Contains(body, `"error":`) {
				body = strings.Replace(body, `{`, `{"error":{"code":"fixture"},`, 1)
			}
			body = strings.Replace(body, `{`, `{"id":"original","status":"failed",`, 1)
			svc, store, route := diagnosticVideoFixture(t, 200, body)
			// The original failure branch is selected by the trusted task ID.
			// Bad error/data shapes must be rejected by the new classifier.
			got, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
				return route.request(ctx, http.MethodPost, route.collection.String(), nil)
			})
			require.Nil(t, failure)
			require.Equal(t, 1, store.settlements)
			require.Equal(t, VideoRelayRefunded, got.BillingState)
			if tc.want != "" {
				require.Contains(t, VideoRelayTaskFailureMessage(got), tc.want)
			} else {
				require.Equal(t, videoRelayFailedMessage, VideoRelayTaskFailureMessage(got))
			}

			require.NotContains(t, got.ErrorMessage, "fixture-model")
		})
	}
}

func TestVideoCopyrightFailureAcrossExistingPaths(t *testing.T) {
	const original = "成片被判可能侵犯版权，请去掉品牌/影视/音乐等受版权保护的元素后重试～（本次不扣费）"
	const safe = "The upstream review flagged possible copyright issues in the generated video. Check and remove the related brand, film, or music elements before retrying. 上游审核提示成片可能涉及版权问题，请检查并移除相关品牌、影视或音乐元素后重试。 The frozen amount was returned. 冻结金额已退回。"
	for _, path := range []string{"submit_failed", "async_rejected", "track_failed"} {
		for _, failSettlement := range []bool{false, true} {
			name := path + "/refunded"
			if failSettlement {
				name = path + "/settlement_failed"
			}
			t.Run(name, func(t *testing.T) {
				response := map[string]any{"error": map[string]any{"message": original}}
				status := http.StatusOK
				if path == "async_rejected" {
					status = http.StatusBadRequest
				} else {
					response["id"], response["status"] = "original", "failed"
				}
				body, err := json.Marshal(response)
				require.NoError(t, err)
				svc, store, route := diagnosticVideoFixture(t, status, string(body))
				if failSettlement {
					store.settleErr = errors.New("synthetic settlement failure")
				}
				switch path {
				case "submit_failed":
					_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
						return route.request(ctx, http.MethodPost, route.collection.String(), nil)
					})
					require.Nil(t, failure)
				case "async_rejected":
					sent := store.task
					releaseCtx := context.Background()
					svc.sendQueuePrepared(context.Background(), &sent, &sent, route, []byte(`{}`), &releaseCtx, func() {})
				case "track_failed":
					store.task.UpstreamTaskID = "original"
					NewVideoRelayTracker(svc).ProcessClaim(context.Background(), &store.task)
				}
				require.Equal(t, 1, store.settlements)
				require.Zero(t, store.writes)
				if failSettlement {
					require.Equal(t, VideoRelayHeld, store.task.BillingState)
					require.Empty(t, store.task.ErrorMessage)
					require.Empty(t, store.task.FailureReason)
					require.Contains(t, store.settlementDiagnostic, original)
					if path == "track_failed" {
						require.Equal(t, 1, store.finishes)
						require.True(t, store.lastFinish.Retry)
						require.Empty(t, capturedVideoDiagnostic(store.lastFinish))
					} else {
						require.Zero(t, store.finishes)
					}
					return
				}
				require.Equal(t, VideoRelayRefunded, store.task.BillingState)
				message := VideoRelayTaskFailureMessage(&store.task)
				require.Equal(t, safe, message)
				require.Contains(t, store.diagnostic, original)
				require.NotContains(t, message, "本次不扣费")
				changed := store.task
				changed.ErrorMessage += " extra upstream words"
				require.NotContains(t, VideoRelayTaskFailureMessage(&changed), "版权")
			})
		}
	}
}

func TestVideoDiagnosticAllReferencePhrases(t *testing.T) {
	for i, kind := range []string{"参考视频", "参考图", "参考音频"} {
		messages := []string{"不支持" + kind, "本次请求不支持" + kind, "本模型不支持" + kind, "该模型不支持" + kind, "当前模型不支持" + kind}
		english := []string{"videos", "images", "audio"}[i]
		messages = append(messages, "This model does not support reference "+english)
		if i == 2 {
			messages = append(messages, "Reference audio is not supported")
		} else {
			messages = append(messages, "Reference "+english+" are not supported")
		}
		for _, msg := range messages {
			t.Run(msg, func(t *testing.T) {
				raw, _ := json.Marshal(map[string]any{"id": "original", "status": "failed", "error": map[string]any{"message": msg}})
				svc, store, route := diagnosticVideoFixture(t, 200, string(raw))
				got, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
					return route.request(ctx, http.MethodPost, route.collection.String(), nil)
				})
				require.Nil(t, failure)
				require.Equal(t, 1, store.settlements)
				require.Equal(t, videoRelayFailureDetails[6+i]+videoRelayRefundSuffix, VideoRelayTaskFailureMessage(got))
			})
		}
	}
}

func TestVideoUpstreamDiagnosticRedactionMatrix(t *testing.T) {
	for _, tc := range []struct {
		name, body, override string
		keep, hide           []string
	}{
		{"PEM before short value", "reason\n-----BEGIN PRIVATE KEY-----\nprivate material\n-----END PRIVATE KEY-----\nnext reason", "PRIVATE", []string{"reason", "next reason"}, []string{"private material"}},
		{"Cookie marker precedes value", "Set-Cookie: uid=fixture-one; sid=fixture-two\nnext reason", "Set-Cookie", []string{"next reason"}, []string{"fixture-one", "fixture-two"}},
		{"data marker precedes value", "data:text/plain;base64,YWJj\nnormal reason", "data:text", []string{"normal reason"}, []string{"YWJj"}},
		{"structured override", `{"reordered":{"number":18,"string":"structured-fixture-secret"},"reason":"normal reason","code":1024}`, `{"string":"structured-fixture-secret","number":18}`, []string{"normal reason", "1024"}, []string{"structured-fixture-secret", `"number":18`}},
		{"long JWT", "reason aaa." + strings.Repeat("B", 72) + ".ccc done", "aaa." + strings.Repeat("B", 72) + ".ccc", []string{"reason", "done"}, []string{"aaa.", ".ccc"}},
		{"unicode text", `broken \u6b63\u5e38 Cookie: uid=fixture-one; sid=fixture-two`, "", []string{"正常"}, []string{"fixture-one", "fixture-two"}},
		{"known key", `{"synthetic-long-secret":"invisible","reason":"normal reason"}`, "", []string{"normal reason"}, []string{"invisible", "synthetic-long-secret"}},
		{"short scalar only", `{"short":"8","long":"18","number":8,"other":18,"reason":"8 is ordinary text"}`, "8", []string{`"other":18`, "8 is ordinary text"}, []string{`"short":"8"`, `"number":8`}},
		{"IPv6 URL", "reason https://[2001:db8::7]/clip?a=fixture-only#private", "", []string{"https://[2001:db8::7]/clip"}, []string{"a=fixture-only", "#private"}},
		{"parenthesis URL", "https://example.test/videos/(preview)?sig=fixture-only#part", "", []string{"/videos/(preview)"}, []string{"sig=fixture-only", "#part"}},
		{"empty structure scalar", `{"message":"{\"a\":{}}"}`, `{"a":{}}`, nil, []string{`{\"a\":{}}`}},
		{"boolean structure scalar", `{"message":"{\"enabled\":true}"}`, `{"enabled":true}`, nil, []string{"enabled"}},
		{"adjacent URL credentials", "https://a.example/x,https://fixture-user:fixture-pass@b.example/y", "", nil, []string{"fixture-user", "fixture-pass"}},
		{"encoded continuation", "payload: " + strings.Repeat("A", 70) + "\nshortEncodedTail\nnormal reason preserved", "", []string{"normal reason preserved"}, []string{"shortEncodedTail", strings.Repeat("A", 70)}},
		{"known encoded continuation", "payload: " + strings.Repeat("A", 70) + "\nshortEncodedTail\nnormal reason", strings.Repeat("A", 70), []string{"normal reason"}, []string{"shortEncodedTail"}},
		{"data encoded continuation", "data:text/plain;base64," + strings.Repeat("A", 70) + "\nshortEncodedTail\nnormal reason", "", []string{"normal reason"}, []string{"shortEncodedTail"}},
		{"unicode cookie boundary", "KSet-Cookie: uid=fixture-one; sid=fixture-two\nnormal reason", "", []string{"normal reason"}, []string{"fixture-one", "fixture-two"}},
		{"multiline known leaf", `{"message":"before fixture-first-segment\nfixture-second-segment after"}`, `{"leaf":"fixture-first-segment\nfixture-second-segment"}`, []string{"before", "after"}, []string{"fixture-first-segment", "fixture-second-segment"}},
		{"apostrophe URL", "https://fixture'user:fixture'pass@example.test/clip?ordinary=private#part", "", []string{"https://example.test/clip"}, []string{"fixture'user", "fixture'pass", "ordinary=private", "#part"}},
		{"PEM hyphen label", "ordinary reason\n-----BEGIN PROVIDER-PRIVATE KEY-----\nShortFixtureKey\n-----END PROVIDER-PRIVATE KEY-----\nnext reason", "", []string{"ordinary reason", "next reason"}, []string{"ShortFixtureKey", "PRIVATE KEY"}},
		{"PEM truncated label", "ordinary reason\n-----BEGIN PROVIDER-PRIVATE KEY-----\nShortFixtureKey", "", []string{"ordinary reason"}, []string{"ShortFixtureKey", "PRIVATE KEY"}},
		{"Unicode separators stay escaped", `broken \u2028 reason \u2029 tail`, "", []string{`\u2028`, `\u2029`}, []string{"\u2028", "\u2029"}},
		{"URL segments", "reason https://example.test/" + strings.Repeat("segment/", 15), "", []string{strings.Repeat("segment/", 15)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, route := diagnosticVideoFixture(t, 502, tc.body)
			if tc.override != "" {
				route.account.Credentials[credKeyHeaderOverrideEnabled] = true
				route.account.Credentials[credKeyHeaderOverrides] = map[string]any{"x-fixture-auth": tc.override}
			}
			_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
				return route.request(ctx, http.MethodPost, route.collection.String(), nil)
			})
			require.Nil(t, failure)
			var saved struct{ Body string }
			require.NoError(t, json.Unmarshal([]byte(store.diagnostic), &saved))
			for _, keep := range tc.keep {
				require.Contains(t, saved.Body, keep)
			}
			for _, hide := range tc.hide {
				require.NotContains(t, saved.Body, hide)
			}
		})
	}
}

type diagnosticBody struct {
	reader        io.Reader
	reads, closes int
	bytesRead     int
	fail          error
}

func (b *diagnosticBody) Read(p []byte) (int, error) {
	b.reads++
	n, e := b.reader.Read(p)
	b.bytesRead += n
	if e == io.EOF && b.fail != nil {
		return n, b.fail
	}
	return n, e
}
func (b *diagnosticBody) Close() error { b.closes++; return nil }

type diagnosticTransport struct {
	videoRelayTestTransport
	body   *diagnosticBody
	status int
	header http.Header
}

func (d diagnosticTransport) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	header := d.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: d.status, Header: header, Body: d.body}, nil
}
func TestVideoUpstreamDiagnosticReadContractAndExpiry(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "expired"}[expired], func(t *testing.T) {
			svc, store, _ := diagnosticVideoFixture(t, 502, "")
			store.task.UpstreamTaskID = "original"
			if expired {
				store.task.CreatedAt = time.Now().Add(-VideoRelayTrackingWindow - time.Minute)
			}
			body := &diagnosticBody{reader: strings.NewReader("normal reason incomplete"), fail: io.ErrUnexpectedEOF}
			svc.gateway.httpUpstream = diagnosticTransport{body: body, status: 502}
			NewVideoRelayTracker(svc).ProcessClaim(context.Background(), &store.task)
			require.Equal(t, 1, body.closes)
			if expired {
				require.Zero(t, body.reads)
				require.Empty(t, store.diagnostic)
				require.Equal(t, VideoRelayTrackingExpired, store.task.FailureReason)
			} else {
				require.Positive(t, body.reads)
				require.Contains(t, store.diagnostic, `"body_read":"read_error"`)
				require.Contains(t, store.diagnostic, "normal reason")
				require.Equal(t, 1, store.finishes)
			}
		})
	}
}

type diagnosticSerialStore struct {
	*diagnosticVideoStore
	pending    []*VideoRelayTask
	claimTimes []time.Time
	reasons    []string
}

func (s *diagnosticSerialStore) ClaimDue(context.Context) (*VideoRelayTask, error) {
	if len(s.pending) == 0 {
		return nil, nil
	}
	task := s.pending[0]
	s.pending = s.pending[1:]
	task.TrackingStartedAt = time.Now()
	s.claimTimes = append(s.claimTimes, task.TrackingStartedAt)
	return task, nil
}
func (s *diagnosticSerialStore) ClaimTrackingLookup(_ context.Context, task *VideoRelayTask) (*VideoRelayTask, bool, error) {
	copy := *task
	now := time.Now()
	copy.LastLookupAt = &now
	return &copy, true, nil
}
func (s *diagnosticSerialStore) Settle(_ context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	s.reasons = append(s.reasons, change.FailureReason)
	return task, &UsageBillingApplyResult{Applied: true}, nil
}

type diagnosticDelayedTransport struct {
	videoRelayTestTransport
	delay   time.Duration
	started chan struct{}
	closes  *atomic.Int32
}

func (d diagnosticDelayedTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if strings.Contains(req.URL.Path, "/videos/") {
		return &http.Response{StatusCode: 502, Header: http.Header{}, Body: &diagnosticDelayedBody{delay: d.delay, ctx: req.Context(), started: d.started, closes: d.closes}}, nil
	}
	return nil, errors.New("synthetic final confirmation lookup failed")
}

type diagnosticDelayedBody struct {
	delay   time.Duration
	ctx     context.Context
	done    bool
	started chan struct{}
	closes  *atomic.Int32
}

func (d *diagnosticDelayedBody) Read(p []byte) (int, error) {
	if d.done {
		return 0, io.EOF
	}
	d.done = true
	if d.started != nil {
		close(d.started)
	}
	select {
	case <-time.After(d.delay):
		return copy(p, "normal error reason"), io.EOF
	case <-d.ctx.Done():
		return 0, d.ctx.Err()
	}
}
func (d *diagnosticDelayedBody) Close() error {
	if d.closes != nil {
		d.closes.Add(1)
	}
	return nil
}
func TestVideoDiagnosticSlowBodyDelaysOriginalConfirmation(t *testing.T) {
	svc, base, _ := diagnosticVideoFixture(t, 502, "")
	known := base.task
	known.UpstreamTaskID = "original"
	unknown := base.task
	unknown.TaskID = "video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sent := time.Now().Add(-VideoRelayConfirmationWindow + time.Second)
	unknown.SentAt = &sent
	store := &diagnosticSerialStore{diagnosticVideoStore: base, pending: []*VideoRelayTask{&known, &unknown}}
	svc.repo = store
	svc.gateway.httpUpstream = diagnosticDelayedTransport{delay: 1200 * time.Millisecond}
	tracker := NewVideoRelayTracker(svc)
	tracker.runRound(context.Background())
	require.Len(t, store.claimTimes, 2)
	require.GreaterOrEqual(t, store.claimTimes[1].Sub(store.claimTimes[0]), time.Second)
	require.Equal(t, []string{VideoRelayUnconfirmed}, store.reasons, "the original confirmation cutoff and failed final lookup can refund the delayed task")
}
func TestVideoDiagnosticBodyDeadlineClosesOriginalResponse(t *testing.T) {
	svc, store, _ := diagnosticVideoFixture(t, 502, "")
	store.task.UpstreamTaskID = "original"
	started := make(chan struct{})
	var closes atomic.Int32
	svc.gateway.httpUpstream = diagnosticDelayedTransport{delay: time.Second, started: started, closes: &closes}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { NewVideoRelayTracker(svc).ProcessClaim(ctx, &store.task); close(done) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("body read never started")
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("body cancellation did not finish")
	}
	require.Less(t, time.Since(start), time.Second)
	require.EqualValues(t, 1, closes.Load())
	require.Zero(t, store.writes)
	require.Zero(t, store.settlements)
	require.Zero(t, store.finishes)
}

func TestVideoDiagnosticAsyncSenderReleasesNetworkBeforeWrite(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 502, "ordinary error reason")
	released := false
	store.onWrite = func(ctx context.Context) {
		require.True(t, released)
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), postUsageBillingTimeout)
	}
	releaseCtx := context.Background()
	sent := store.task
	svc.sendQueuePrepared(context.Background(), &sent, &sent, route, []byte(`{}`), &releaseCtx, func() { released = true })
	require.True(t, released)
	require.Equal(t, 1, store.writes)
	require.Contains(t, store.diagnostic, "ordinary error reason")
	require.Equal(t, VideoRelayHeld, store.task.BillingState)
}

func TestVideoDiagnosticHeadersAreBoundedAsWholeEntries(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 502, "")
	body := &diagnosticBody{reader: strings.NewReader("normal reason")}
	svc.gateway.httpUpstream = diagnosticTransport{body: body, status: 502, header: http.Header{
		"Set-Cookie":            {"a=fixture-one", "b=fixture-two"},
		"X-Link":                {"https://[2001:db8::7]/clip?sig=fixture#part", "https://example.test/path(preview)?sig=fixture", "https://fixture'user:fixture'pass@example.test/quoted?ordinary=private"},
		"X-Adjacent":            {"https://a.example/x,https://fixture-user:fixture-pass@b.example/y"},
		"X-Huge":                {strings.Repeat("ordinary reason ", 3000)},
		"synthetic-long-secret": {"discard this whole property"},
	}}
	_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), nil)
	})
	require.Nil(t, failure)
	var saved struct {
		Headers   map[string][]string `json:"headers"`
		Truncated bool                `json:"headers_truncated"`
	}
	require.NoError(t, json.Unmarshal([]byte(store.diagnostic), &saved))
	require.True(t, saved.Truncated)
	require.Equal(t, []string{"REDACTED"}, saved.Headers["X-Adjacent"])
	require.NotContains(t, saved.Headers, "X-Huge")
	require.NotContains(t, saved.Headers, "synthetic-long-secret")
	require.Equal(t, []string{"REDACTED", "REDACTED"}, saved.Headers["Set-Cookie"])
	require.Equal(t, []string{"https://[2001:db8::7]/clip", "https://example.test/path(preview)", "https://example.test/quoted"}, saved.Headers["X-Link"])
}

// This context pauses at the first cancellation checkpoint after diagnostic
// construction has started, so the test never relies on processor timing.
type diagnosticCheckpointContext struct {
	context.Context
	checks  atomic.Int32
	entered chan struct{}
	resume  chan struct{}
}

func (c *diagnosticCheckpointContext) Err() error {
	if c.checks.Add(1) == 2 {
		close(c.entered)
		<-c.resume
	}
	return c.Context.Err()
}
func TestVideoDiagnosticCancellationDuringConstructionKeepsOriginalRetry(t *testing.T) {
	svc, store, _ := diagnosticVideoFixture(t, 200, `{"id":"original","status":"failed","error":{"message":"resolution not supported"}}`)
	store.task.UpstreamTaskID = "original"
	lease := time.Now().Add(time.Minute)
	store.task.NextCheckAt = &lease
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	checkpoint := &diagnosticCheckpointContext{Context: parent, entered: make(chan struct{}), resume: make(chan struct{})}
	work := context.WithValue(checkpoint, videoRelayTrackingContextKey{}, true)
	done := make(chan struct{})
	go func() {
		NewVideoRelayTracker(svc).trackKnown(work, context.Background(), context.Background(), &store.task)
		close(done)
	}()
	select {
	case <-checkpoint.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("diagnostic construction never started")
	}
	cancel()
	close(checkpoint.resume)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("diagnostic construction did not cancel")
	}
	require.Zero(t, store.settlements)
	require.Zero(t, store.writes)
	require.Equal(t, VideoRelayHeld, store.task.BillingState)
	require.Equal(t, &lease, store.task.NextCheckAt)
	// A subsequent original tracking attempt may still settle the same task.
	NewVideoRelayTracker(svc).ProcessClaim(context.Background(), &store.task)
	require.Equal(t, 1, store.settlements)
	require.NotEmpty(t, store.diagnostic)
}

func TestVideoDiagnosticCanonicalHTTPHeaderNames(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 502, "ordinary reason")
	_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), nil)
	})
	require.Nil(t, failure)
	require.NotEmpty(t, store.diagnostic)
	require.NotContains(t, strings.ToLower(store.diagnostic), "synthetic-long-secret")
}

type diagnosticClosingBody struct {
	io.ReadCloser
	closed func()
}

func (b diagnosticClosingBody) Close() error { err := b.ReadCloser.Close(); b.closed(); return err }

type diagnosticLateNormalTransport struct {
	videoRelayTestTransport
	status string
	cancel context.CancelFunc
}

func (d diagnosticLateNormalTransport) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: diagnosticClosingBody{io.NopCloser(strings.NewReader(`{"id":"original","status":"` + d.status + `"}`)), d.cancel}}, nil
}
func TestVideoDiagnosticLateNormalResponseDoesNotReplaceError(t *testing.T) {
	for _, status := range []string{"queued", "in_progress", "completed"} {
		t.Run(status, func(t *testing.T) {
			svc, store, _ := diagnosticVideoFixture(t, 200, "")
			store.task.UpstreamTaskID = "original"
			work := context.WithValue(context.Background(), videoRelayTrackingContextKey{}, true)
			upstream, cancel := context.WithCancel(work)
			defer cancel()
			svc.gateway.httpUpstream = diagnosticLateNormalTransport{status: status, cancel: cancel}
			NewVideoRelayTracker(svc).trackKnown(work, upstream, context.Background(), &store.task)
			require.Equal(t, 1, store.finishes)
			require.Empty(t, store.diagnostic)
			require.Zero(t, store.settlements)
		})
	}
}

func TestVideoDiagnosticOversizedResponseKeepsOriginalReadFailure(t *testing.T) {
	const prefix = `{"id":"original","status":"failed","message":"normal reason"}`
	const incomplete = "incompleteTail"
	for _, tc := range []struct{ name, source string }{
		{"truncated_token", prefix + strings.Repeat(" ", videoRelayResponseLimit-len(prefix)-len(incomplete)) + incomplete + "more-overflow"},
		{"valid_json_at_limit", prefix + strings.Repeat(" ", videoRelayResponseLimit-len(prefix)) + " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, route := diagnosticVideoFixture(t, 200, "")
			body := &diagnosticBody{reader: strings.NewReader(tc.source)}
			svc.gateway.httpUpstream = diagnosticTransport{body: body, status: 200}
			_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
				return route.request(ctx, http.MethodPost, "https://fixture.invalid/v1/videos", nil)
			})
			require.Nil(t, failure)
			require.Equal(t, videoRelayResponseLimit+1, body.bytesRead)
			require.Equal(t, 1, body.closes)
			require.Equal(t, 1, store.writes)
			require.Zero(t, store.settlements)
			require.Equal(t, VideoRelayHeld, store.task.BillingState)
			require.Empty(t, store.task.UpstreamTaskID, "even a complete failed JSON at the byte limit must not authorize a task")
			var saved struct {
				Body string `json:"body"`
				Read string `json:"body_read"`
			}
			require.NoError(t, json.Unmarshal([]byte(store.diagnostic), &saved))
			require.Equal(t, "too_large", saved.Read)
			require.Contains(t, saved.Body, "normal reason")
			require.NotContains(t, saved.Body, incomplete)
		})
	}
}
