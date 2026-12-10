//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDraftWhitelistBatchSeparatesSavedModelsAndSyncedProtocols(t *testing.T) {
	account := &Account{
		Platform: PlatformCommandCode, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key": "synthetic-test-key", "base_url": "https://fixture.invalid/v1",
			"model_mapping": map[string]any{"saved-model": "saved-model"},
		},
	}
	responses, unknown := APIProtocolResponses, ""
	rows := DraftWhitelistBatchModels(context.Background(), account, []ManualWhitelistModelInput{
		{Model: "candidate-model", PreviewProtocol: &responses},
		{Model: "unknown-model", PreviewProtocol: &unknown},
		{Model: "saved-model", PreviewProtocol: &responses},
		{Model: "manual-unsaved-model"},
		{Model: "candidate-model"},
	})
	require.Len(t, rows, 4)
	require.Equal(t, "candidate-model", rows[0].Model)
	require.Equal(t, "pending", rows[0].Status)
	require.Equal(t, &responses, rows[0].PreviewProtocol)
	require.Equal(t, "skipped", rows[1].Status)
	require.Equal(t, &unknown, rows[1].PreviewProtocol)
	require.ErrorContains(t, DraftWhitelistNoModelsError([]WhitelistModelResult{rows[1], rows[3]}), "unknown-model。未发起测试。无法确定上游协议")
	require.Equal(t, "pending", rows[2].Status)
	require.Nil(t, rows[2].PreviewProtocol)
	require.Equal(t, "skipped", rows[3].Status)
}

type manualPoolUnavailableUpstream struct {
	HTTPUpstream
	err   error
	calls *int
}

func (u manualPoolUnavailableUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	if u.calls != nil {
		*u.calls += 1
	}
	if u.err != nil {
		return nil, u.err
	}
	return nil, ErrAccountTestPoolUnavailable
}
func (u manualPoolUnavailableUpstream) DoWithTLS(r *http.Request, p string, id int64, c int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, c)
}

func TestTextTestAdaptersPreserveUnsentPoolMachineCode(t *testing.T) {
	for _, name := range []string{"adaptive-anthropic", "adaptive-responses", "anthropic", "typesafe"} {
		for _, pool := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/pool=%v", name, pool), func(t *testing.T) {
				a := adaptiveCNAccountTestAccount(301, PlatformZhipu)
				a.Credentials["base_url"] = "https://fixture.invalid"
				if name == "typesafe" {
					a.Platform = PlatformTypeSafe
				}
				s, _ := adaptiveCNAccountTestService(a)
				calls := 0
				transport := manualPoolUnavailableUpstream{calls: &calls}
				if !pool {
					transport.err = errors.New("dial fixture network unreachable")
				}
				s.httpUpstream = transport
				c, recorder := newTestContext()
				var probe func(*gin.Context, *Account, string, string) error
				switch name {
				case "adaptive-anthropic":
					probe = s.testCNProviderAdaptiveAnthropicConnection
				case "adaptive-responses":
					probe = s.testCNProviderAdaptiveResponsesConnection
				case "typesafe":
					probe = func(c *gin.Context, a *Account, _, _ string) error { return s.testTypeSafeAccountConnection(c, a, "") }
				default:
					probe = func(c *gin.Context, a *Account, model, _ string) error {
						return s.testCNProviderAnthropicConnection(c, a, model)
					}
				}
				require.Error(t, probe(c, a, "fixture-model", "synthetic-token"))
				require.Equal(t, 1, calls, "the expected platform adapter must reach its transport")
				if pool {
					require.Contains(t, recorder.Body.String(), `"code":"local_test_pool_unavailable"`)
				} else {
					require.Contains(t, recorder.Body.String(), "dial fixture network unreachable")
					require.NotContains(t, recorder.Body.String(), "local_test_pool_unavailable")
				}
			})
		}
	}
}

func TestManualWhitelistLegacy404RecognitionRemainsExactAndPeriodicUnchanged(t *testing.T) {
	const model = "gemini-fixture"
	message := fmt.Sprintf("Model %q is not supported by any configured account in this group", model)
	for _, tc := range []struct {
		name, body string
		periodic   bool
	}{
		{"other model", fmt.Sprintf(`{"error":{"code":404,"type":"upstream_error","message":%q}}`, `Model "other" is not supported by any configured account in this group`), false},
		{"generic JSON 404", `{"error":{"code":404,"type":"upstream_error","message":"endpoint not found"}}`, false},
		{"rounded fraction", fmt.Sprintf(`{"error":{"code":404.00000000000000000001,"type":"upstream_error","message":%q}}`, message), false},
		{"decimal alternate", fmt.Sprintf(`{"error":{"code":404.0,"type":"upstream_error","message":%q}}`, message), false},
		{"fractional code", fmt.Sprintf(`{"error":{"code":404.5,"type":"upstream_error","message":%q}}`, message), false},
		{"string code", fmt.Sprintf(`{"error":{"code":"404","type":"upstream_error","message":%q}}`, message), false},
		{"HTML 404", `<html>404 not found</html>`, false},
		{"periodic unchanged", fmt.Sprintf(`{"error":{"code":404,"type":"upstream_error","message":%q}}`, message), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{ID: 37, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "synthetic-key", "base_url": "https://fixture.invalid", "model_mapping": map[string]any{model: model}}, Extra: map[string]any{ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "scope"}}}
			u := &whitelistErrorRegressionUpstream{body: tc.body}
			svc := &AccountTestService{accountRepo: &whitelistErrorRegressionAccountRepo{account: a}, httpUpstream: u, cfg: &config.Config{}}
			probe := svc.RunWhitelistBackground
			if tc.periodic {
				probe = svc.RunPeriodicWhitelistBackground
			}
			attempt := probe(context.Background(), a.ID, model, "scope", WhitelistConnectionProof(a))
			require.Equal(t, "unknown", attempt.Status)
			require.Equal(t, 1, u.calls)
		})
	}
}
