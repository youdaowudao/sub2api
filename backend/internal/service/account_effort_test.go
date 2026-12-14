//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestEffortBaseline(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"x-high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"low"}}]}`)
	for _, rules := range [][]ReasoningEffortMapping{nil, {{From: "disabled", To: "high"}}} {
		out, changed, err := ApplyOpenAIReasoningEffortPolicy(body, "", rules, "")
		require.NoError(t, err)
		require.False(t, changed)
		require.Equal(t, body, out)
	}
	_, _, err := ApplyOpenAIReasoningEffortPolicy(body, "medium", nil, "deny")
	require.True(t, IsReasoningEffortPolicyDenied(err))
}

func TestAccountEffortIsolation(t *testing.T) {
	const model = "gpt-6.3-astra"
	raw := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"high"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"low"}},{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`)
	group := []ReasoningEffortMapping{{From: "high", To: "medium"}}
	base, _, err := ApplyOpenAIReasoningEffortPolicy(raw, "", group, "")
	require.NoError(t, err)
	a := &Account{Platform: PlatformOpenAI, Extra: map[string]any{OpenAIEffortKey: []ReasoningEffortMapping{{From: "disabled", To: "high"}, {From: "high", To: "low"}}}}
	b := &Account{Platform: PlatformOpenAI}
	p := openAIReasoningEffortPolicy{mappings: group}
	out, hit, err := mapSelectedEffort(raw, base, model, model, a, p, nil)
	require.NoError(t, err)
	require.Equal(t, "disabled", hit.from)
	require.Equal(t, "high", hit.to)
	require.Equal(t, "low", gjson.GetBytes(out, "reasoning.effort").String())
	for i, v := range []string{"high", "low", "high"} {
		require.Equal(t, v, gjson.GetBytes(out, "input").Array()[i].Get("reasoning.effort").String())
	}
	next, miss, err := mapSelectedEffort(raw, base, model, model, b, p, nil)
	require.NoError(t, err)
	require.Empty(t, miss.to)
	require.Equal(t, "medium", gjson.GetBytes(next, "reasoning.effort").String())
	require.Equal(t, "disabled", gjson.GetBytes(next, "input.2.reasoning.effort").String())
}

func TestAccountEffortStorage(t *testing.T) {
	rules := []ReasoningEffortMapping{{From: "disabled", To: "high"}, {From: "high", To: "medium"}}
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{7: {ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive}}}
	svc := &adminServiceImpl{accountRepo: repo}
	save := func(extra map[string]any) *Account {
		a, err := svc.UpdateAccount(context.Background(), 7, &UpdateAccountInput{Extra: extra})
		require.NoError(t, err)
		return a
	}
	a := save(map[string]any{OpenAIEffortKey: rules})
	require.Equal(t, rules, a.Extra[OpenAIEffortKey])
	require.NotContains(t, WithoutAccountEffort(a.Extra), OpenAIEffortKey)
	require.Contains(t, a.Extra, OpenAIEffortKey)
	require.Contains(t, duplicateAccountDiscardedExtraKeys, OpenAIEffortKey)
	require.Contains(t, save(map[string]any{"custom": true}).Extra, OpenAIEffortKey)
	for _, v := range []any{nil, "", []ReasoningEffortMapping{{From: "low", To: "disabled"}}, []ReasoningEffortMapping{{From: "high", To: "minimal", Model: "gpt-6.3-astra"}}} {
		_, err := svc.UpdateAccount(context.Background(), 7, &UpdateAccountInput{Extra: map[string]any{OpenAIEffortKey: v}})
		require.Error(t, err)
	}
	require.NotContains(t, save(map[string]any{OpenAIEffortKey: []any{}}).Extra, OpenAIEffortKey)
	for _, platform := range []string{PlatformOpenAI, PlatformComposite} {
		_, err := NormalizeReasoningEffortMappings(platform, rules)
		require.NoError(t, err)
	}
	_, err := NormalizeReasoningEffortMappings(PlatformAnthropic, rules)
	require.Error(t, err)
	require.Empty(t, NormalizeMaxReasoningEffort("disabled"))
	require.Equal(t, rules[1:], ordinaryEffortRules(rules))
}

func TestAccountEffortCapsAndHistory(t *testing.T) {
	const model = "gpt-6.3-astra"
	a := &Account{Platform: PlatformOpenAI, Extra: map[string]any{}}
	active := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`)
	history := []byte(`{"model":"gpt-6.3-astra","input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"low"}}]}`)
	p := openAIReasoningEffortPolicy{mappings: []ReasoningEffortMapping{{From: "disabled", To: "high"}, {From: "high", To: "medium"}}}
	out, hit, err := mapSelectedEffort(active, active, model, model, a, p, nil)
	require.NoError(t, err)
	require.Equal(t, "high", gjson.GetBytes(out, "reasoning.effort").Str)
	require.Equal(t, "high", hit.to)
	out, hit, err = mapSelectedEffort(history, history, model, model, a, p, nil)
	require.NoError(t, err)
	require.Equal(t, "high", gjson.GetBytes(out, "input.0.reasoning.effort").Str)
	require.Equal(t, "low", gjson.GetBytes(out, "input.1.reasoning.effort").Str)
	require.Empty(t, hit.to)
	a.Extra[OpenAIEffortKey] = []ReasoningEffortMapping{{From: "disabled", To: "max"}}
	p.maxEffort = "medium"
	_, hit, err = mapSelectedEffort(active, active, model, model, a, p, nil)
	require.NoError(t, err)
	require.Equal(t, "medium", hit.to)
	p.overLimit = "deny"
	_, _, err = mapSelectedEffort(active, active, model, model, a, p, nil)
	require.True(t, IsReasoningEffortPolicyDenied(err))
	p.maxEffort = ""
	p.mappings[0].To = "deny"
	require.True(t, IsReasoningEffortPolicyDenied(CheckOpenAIPersistentDenial(active, p.mappings)))
	require.NoError(t, CheckOpenAIPersistentDenial(history, p.mappings))
	_, _, err = mapSelectedEffort(active, active, model, model, a, p, nil)
	require.True(t, IsReasoningEffortPolicyDenied(err))
	for _, target := range []string{"deny", "minimal"} {
		a.Extra[OpenAIEffortKey] = []ReasoningEffortMapping{{From: "disabled", To: target}}
		out, _, err = mapSelectedEffort(history, history, model, model, a, openAIReasoningEffortPolicy{}, nil)
		require.NoError(t, err)
		require.Equal(t, history, out)
		_, _, err = mapSelectedEffort(active, active, model, model, a, openAIReasoningEffortPolicy{}, nil)
		require.Error(t, err)
	}
	raw := []byte(`{"reasoning":{"effort":"disabled","experimental":{"persistent":{"deadline":"24h"}}}}`)
	out, _, err = mapSelectedEffort(raw, raw, model, model, a, p, nil)
	require.NoError(t, err)
	require.Equal(t, raw, out)
}

func TestAccountEffortWSAndChatBridge(t *testing.T) {
	const model = "gpt-6.3-astra"
	a := passthroughArgsFallbackAccount()
	a.Extra = map[string]any{OpenAIEffortKey: []ReasoningEffortMapping{{From: "disabled", To: "high", Model: model}}}
	raw := []byte(`{"input":[{"role":"user","content":"hi"},{"type":"configuration_update","reasoning":{"effort":"disabled"}}],"reasoning":{"effort":"low"}}`)
	httpCtx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), pkghttputil.NewBodyMemoryBudget(1<<20))
	defer release()
	wsCtx, drop, err := pkghttputil.BeginWSRequestBodyMemory(httpCtx, 64)
	require.NoError(t, err)
	defer drop()
	exhausted := newWSMaterializer(wsCtx)
	_, err = exhausted.reserveText(2 << 20)
	require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
	_, _, err = applyWSSelectedEffort(raw, raw, model, model, a, nil, exhausted, true)
	require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
	exhausted.close()
	mem := newWSMaterializer(wsCtx)
	defer mem.close()
	out, hit, err := applyWSSelectedEffort(raw, raw, model, model, a, nil, mem, true)
	require.NoError(t, err)
	require.Equal(t, "high", gjson.GetBytes(out, "input.1.reasoning.effort").Str)
	require.Equal(t, "disabled", gjson.GetBytes(raw, "input.1.reasoning.effort").Str)
	result := &OpenAIForwardResult{}
	hit.stamp(result)
	require.Equal(t, "disabled", *result.RequestedReasoningEffort)
	require.Equal(t, "high", *result.ReasoningEffort)
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	captured := &httpUpstreamRecorder{err: errors.New("capture")}
	svc.httpUpstream = captured
	body := append([]byte(`{"model":"gpt-6.3-astra",`), raw[1:]...)
	a.Extra["openai_responses_supported"] = false
	c := adaptiveProtocolTestContext("/v1/responses", body)
	RememberOpenAIEffortRequest(c, body, nil)
	_, err = svc.Forward(context.Background(), c, a, body)
	require.Error(t, err)
	require.Equal(t, "high", gjson.GetBytes(captured.lastBody, "reasoning_effort").Str)
}

func TestAccountEffortMessagesGroupDeny(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Extra: map[string]any{OpenAIEffortKey: []ReasoningEffortMapping{{From: "high", To: "low", Model: "public"}}}}
	raw := []byte(`{"model":"public","output_config":{"effort":"high"}}`)
	body := []byte(`{"model":"gpt-6.1-sol","reasoning_effort":"high"}`)
	for _, to := range []string{"deny", "medium"} {
		ctx := WithOpenAIReasoningEffortPolicyForMessages(context.Background(), raw, "", []ReasoningEffortMapping{{From: "high", To: to, Model: "gpt-6.1-sol"}}, "")
		out, _, _, err := applyMessagesEffort(ctx, nil, a, raw, body, "gpt-6.1-sol", "reasoning_effort")
		if to == "deny" {
			require.True(t, IsReasoningEffortPolicyDenied(err))
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "low", gjson.GetBytes(out, "reasoning_effort").Str)
	}
}

func TestAccountEffortPassthroughPricing(t *testing.T) {
	a := rawChatCompletionsTestAccount()
	a.Extra = map[string]any{"openai_passthrough": true, OpenAIEffortKey: []ReasoningEffortMapping{{From: "disabled", To: "max"}}}
	a.Credentials["model_mapping"] = map[string]any{"gpt-6.3-astra": "gpt-5.4"}
	body := []byte(`{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"disabled"}}`)
	resp := newJSONResponse(http.StatusOK, `{"id":"resp_effort","object":"response","status":"completed","model":"gpt-6.3-astra","output":[],"usage":{"input_tokens":1000000,"output_tokens":2,"total_tokens":1000002}}`)
	resp.Header.Set("Content-Type", "application/json")
	upstream := &httpUpstreamRecorder{resp: resp}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	c := adaptiveProtocolTestContext("/v1/responses", body)
	RememberOpenAIEffortRequest(c, body, nil)
	result, err := svc.Forward(context.Background(), c, a, body)
	require.NoError(t, err)
	require.Equal(t, "gpt-6.3-astra", gjson.GetBytes(upstream.lastBody, "model").Str)
	require.Equal(t, "max", gjson.GetBytes(upstream.lastBody, "reasoning.effort").Str)
	require.Equal(t, "disabled", optionalStringValue(result.RequestedReasoningEffort))
	require.Equal(t, "max", optionalStringValue(result.ReasoningEffort))
	result.BillingModel = firstNonEmpty(result.BillingModel, result.Model)
	assertConvertedReasoningPrice(t, result, 3)
}

func TestAccountEffortChatRejection(t *testing.T) {
	defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
	upstream := &httpUpstreamRecorder{err: errors.New("unexpected dispatch")}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService("true"), httpUpstream: upstream}
	require.NotNil(t, svc.getOpenAIAccountScheduler(context.Background()))
	a := rawChatCompletionsTestAccount()
	body := []byte(`{"model":"gpt-6.3-astra","reasoning_effort":"high","stream":true,"messages":[]}`)
	for to, status := range map[string]int{"deny": 403, "minimal": 400} {
		a.Extra = map[string]any{OpenAIEffortKey: []ReasoningEffortMapping{{From: "high", To: to}}}
		for _, started := range []bool{false, true} {
			c, w := newTestContext()
			c.Request.URL.Path = "/v1/chat/completions"
			RememberOpenAIEffortRequest(c, body, nil)
			if started {
				c.Writer.Header().Set("Content-Type", "text/event-stream")
				_, err := c.Writer.WriteString(": ping\n\n")
				require.NoError(t, err)
			}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, a, body, "", "")
			require.Error(t, err)
			if started {
				require.Contains(t, w.Body.String(), "event: error\ndata: ")
				require.NotContains(t, w.Body.String(), "response.failed")
			} else {
				require.Equal(t, status, w.Code)
			}
			for _, observed := range []error{err, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, err.Error(), err)} {
				svc.ReportOpenAIAccountScheduleResult(a, "gpt-6.3-astra", false, nil, observed)
				rate, _, _ := svc.openaiAccountStats.snapshot(a.ID)
				require.Zero(t, rate)
			}
		}
	}
	require.Empty(t, upstream.requests)
}

func TestAccountEffortWSPassthroughTurns(t *testing.T) {
	control, cancel := context.WithCancelCause(context.Background())
	defer cancel(context.Canceled)
	upstream := newStagedPassthroughConn()
	a := passthroughLifecycleAccount()
	a.Extra[OpenAIEffortKey] = []ReasoningEffortMapping{{From: "high", To: "low", Model: "gpt-5.1"}}
	server, _ := startPassthroughHookRecordingServer(t, control, newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream), a, &OpenAIWSIngressHooks{})
	defer server.Close()
	client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5.1","reasoning":{"effort":"high"}}`)
	defer func() { _ = client.CloseNow() }()
	for i, id := range []string{"resp_first", "resp_next"} {
		if i > 0 {
			ctx, stop := context.WithTimeout(context.Background(), time.Second)
			err := client.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","reasoning":{"effort":"high"}}`))
			stop()
			require.NoError(t, err)
		}
		require.Equal(t, "low", gjson.GetBytes(requirePassthroughUpstreamWrite(t, upstream, 3*time.Second), "reasoning.effort").Str)
		upstream.Send(`{"type":"response.completed","response":{"id":"` + id + `","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
		event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
		require.NoError(t, err)
		require.Equal(t, id, gjson.GetBytes(event, "response.id").Str)
	}
}

func TestAccountEffortBridgeCappedReplacement(t *testing.T) {
	testBridgeLaterTurnReplacement(t, true, func(hooks *OpenAIWSIngressHooks, err error) {
		hooks.InitialRetryEffort = OpenAIWSRetryEffortFromError(err)
	})
}

func TestAccountEffortBridgeOnlyReplacementConfigured(t *testing.T) {
	hooks := &OpenAIWSIngressHooks{MaxReasoningEffort: "medium"}
	a := passthroughLifecycleAccount()
	a.Extra[OpenAIEffortKey] = []ReasoningEffortMapping{{From: "disabled", To: "deny"}}
	const model = "gpt-6.3-astra"
	for _, raw := range []string{
		`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`,
		`{"model":"gpt-6.3-astra","input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`,
	} {
		source, err := wsRetrySource(context.Background(), []byte(raw), hooks)
		require.NoError(t, err)
		hooks.InitialRetryEffort = source
		replay, err := applyOpenAIWSReasoningEffortPolicy([]byte(raw), hooks)
		require.NoError(t, err)
		require.NotContains(t, string(replay), "disabled")
		_, _, err = applyWSSelectedEffort(replay, replay, model, model, a, hooks, nil, true)
		require.True(t, IsReasoningEffortPolicyDenied(err))
		out, _, err := applyWSSelectedEffort(replay, replay, model, model, a, hooks, nil, false)
		require.NoError(t, err)
		require.JSONEq(t, string(replay), string(out))
	}
}

func TestAccountEffortBridgeNativePersistent(t *testing.T) {
	const model = "gpt-6.3-astra"
	hooks := &OpenAIWSIngressHooks{MaxReasoningEffort: "medium"}
	b := passthroughLifecycleAccount()
	b.Extra[OpenAIEffortKey] = []ReasoningEffortMapping{{From: "medium", To: "deny"}, {From: "disabled", To: "deny"}}
	for _, node := range []string{
		`{"experimental":{"persistent":{"deadline":"24h"}}}`,
		`{"effort":"disabled","experimental":{"persistent":{"deadline":"24h"}}}`,
	} {
		raw := []byte(`{"model":"gpt-6.3-astra","reasoning":` + node + `}`)
		source, err := wsRetrySource(context.Background(), raw, hooks)
		require.NoError(t, err)
		require.NotNil(t, source)
		hooks.InitialRetryEffort = source
		replay, err := applyOpenAIWSReasoningEffortPolicy(raw, hooks)
		require.NoError(t, err)
		require.Equal(t, "medium", gjson.GetBytes(replay, "reasoning.effort").Str)
		require.False(t, gjson.GetBytes(replay, "reasoning.experimental.persistent").Exists())
		out, hit, err := applyWSSelectedEffort(replay, replay, model, model, b, hooks, nil, true)
		require.NoError(t, err)
		require.Empty(t, hit.to)
		require.JSONEq(t, string(replay), string(out))
		// The exact same JSON on a new client turn is an explicit medium.
		_, _, err = applyWSSelectedEffort(replay, replay, model, model, b, hooks, nil, false)
		require.True(t, IsReasoningEffortPolicyDenied(err))
	}
}
