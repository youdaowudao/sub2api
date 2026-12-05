//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type whitelistErrorRegressionAccountRepo struct {
	AccountRepository
	account *Account
}

func (r *whitelistErrorRegressionAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

type whitelistErrorRegressionUpstream struct {
	body  string
	calls int
}

func (u *whitelistErrorRegressionUpstream) Do(req *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	if err := ValidateWhitelistTestRequest(req, id, proxy); err != nil {
		return nil, err
	}
	u.calls++
	resp := &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(u.body))}
	ObserveWhitelistTestResponse(req, resp, id, proxy)
	return resp, nil
}

func (u *whitelistErrorRegressionUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func TestWhitelistBackgroundRecognizesExactLegacyModelUnavailable(t *testing.T) {
	model := "gemini-3.1-pro-preview"
	a := &Account{ID: 37, Platform: PlatformGemini, Type: AccountTypeAPIKey, Concurrency: 3,
		Credentials: map[string]any{"api_key": "synthetic-test-key", "base_url": "https://fixture.invalid", "model_mapping": map[string]any{model: model}},
		Extra:       map[string]any{ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "fixture-scope"}}}
	u := &whitelistErrorRegressionUpstream{body: fmt.Sprintf(`{"error":{"message":%q,"type":"upstream_error","param":"","code":404}}`, fmt.Sprintf("Model %q is not supported by any configured account in this group", model))}
	svc := &AccountTestService{accountRepo: &whitelistErrorRegressionAccountRepo{account: a}, httpUpstream: u, cfg: &config.Config{}}
	got := svc.RunWhitelistBackground(context.Background(), a.ID, model, "fixture-scope", WhitelistConnectionProof(a))
	require.Equal(t, 1, u.calls, "the real saved-target adapter must have produced an outbound request")
	require.Equal(t, "failure", got.Status)
	require.Equal(t, model, got.Model)
	require.NotEmpty(t, got.WireProof)
	require.Contains(t, got.Error, "is not supported by any configured account")
}
