package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const openAISpeechRequestTimeout = 120 * time.Second
const openAISpeechStartKey = "_openai_speech_started"

// MarkOpenAISpeechStart is called only by the two speech route body-limit
// branches, before authentication and any body preread.
func MarkOpenAISpeechStart(c *gin.Context) {
	c.Set(openAISpeechStartKey, time.Now())
}

// Speech forwards one non-streaming generation through the original OpenAI
// admission, scheduling and usage pipeline. In particular, an endpoint failure
// is not a signal that a mixed-capability account is globally unhealthy.
func (h *OpenAIGatewayHandler) Speech(c *gin.Context) {
	requestStart := time.Now()
	if start, ok := c.Get(openAISpeechStartKey); ok {
		if captured, ok := start.(time.Time); ok {
			requestStart = captured
		}
	}
	clientCtx := c.Request.Context()
	ctx, cancel := context.WithDeadline(clientCtx, requestStart.Add(openAISpeechRequestTimeout))
	defer cancel()
	c.Request = c.Request.WithContext(ctx)

	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if apiKey.Group == nil || (apiKey.Group.Platform != service.PlatformOpenAI && apiKey.Group.Platform != service.PlatformComposite) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Speech requires an OpenAI or Composite group（语音合成仅支持 OpenAI 或组合分组）")
		return
	}
	if h.cfg != nil && h.cfg.RunMode != config.RunModeStandard {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Speech requires standard mode（语音合成仅支持标准运行模式）")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(c, "handler.openai_gateway.speech",
		zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", apiKey.ID), zap.Any("group_id", apiKey.GroupID))
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}
	if h.cfg == nil || apiKey.User == nil || apiKey.User.ID != subject.UserID ||
		apiKey.GroupID == nil || *apiKey.GroupID != apiKey.Group.ID || !service.IsGroupContextValid(apiKey.Group) {
		h.speechBillingError(c, service.ErrBillingServiceUnavailable)
		return
	}

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if h.speechDeadlineReached(c, clientCtx) || handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		h.errorResponse(c, status, "invalid_request_error", message)
		return
	}
	// Account and channel mappings leave the rest of the original JSON intact.
	// Bound the decoded strings held while validating the request. The
	// route's preread has already retained the original bytes.
	parseScope, releaseParse := pkghttputil.WithRequestBodyMemoryScope(c.Request.Context())
	defer releaseParse()
	if err := pkghttputil.ReserveRequestBodyMemory(parseScope, int64(len(body))); err != nil {
		middleware.RejectRequestBodyMemoryOverload(c, err)
		return
	}
	req, err := service.ParseOpenAISpeechRequest(body)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	// Only the model and requested format are needed after validation.
	reqModel, format := req.Model, req.Format
	req.Input, req.Voice = "", ""
	releaseParse()
	setOpsRequestContext(c, reqModel, false)
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))

	// Match Grok TTS's chat-message moderation adapter, with only the spoken
	// input and real public model. Reuse the original JSON string encoding to
	// avoid retaining an additional decoded/re-encoded copy of the text.
	if h.securityAuditCoordinator != nil || h.contentModerationService != nil {
		scope, release := pkghttputil.WithRequestBodyMemoryScope(c.Request.Context())
		defer release()
		if err := pkghttputil.ReserveRequestBodyMemory(scope, int64(len(body))); err != nil {
			release()
			middleware.RejectRequestBodyMemoryOverload(c, err)
			return
		}
		const prefix = `{"messages":[{"role":"user","content":`
		const suffix = `}]}`
		rawInput := gjson.GetBytes(body, "input").Raw
		n := len(prefix) + len(rawInput) + len(suffix)
		if err := pkghttputil.ReserveRequestBodyMemory(scope, int64(n)); err != nil {
			release()
			middleware.RejectRequestBodyMemoryOverload(c, err)
			return
		}
		auditBody := make([]byte, 0, n)
		auditBody = append(auditBody, prefix...)
		auditBody = append(auditBody, rawInput...)
		auditBody = append(auditBody, suffix...)
		decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIChat, reqModel, auditBody)
		release()
		if decision != nil && !decision.AllowNextStage {
			h.openAISecurityAuditError(c, decision)
			return
		}
	}
	if h.speechDeadlineReached(c, clientCtx) {
		return
	}
	subscription, _ := middleware.GetSubscriptionFromContext(c)
	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	streamStarted := false
	userRelease, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, reqLog, clientCtx)
	if !acquired {
		return
	}
	if userRelease != nil {
		defer userRelease()
	}
	quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
	if err = h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, quotaPlatform); err != nil {
		if !h.speechDeadlineReached(c, clientCtx) {
			h.speechBillingError(c, err)
		}
		return
	}
	pricingCtx, quote, err := h.gatewayService.PrepareOpenAISpeechQuote(c.Request.Context(), apiKey, reqModel, requestStart)
	if err != nil {
		if !h.speechDeadlineReached(c, clientCtx) {
			h.speechBillingError(c, err)
		}
		return
	}
	c.Request = c.Request.WithContext(pricingCtx)
	inflightDone, err := reserveSpeechInflightBalance(c, h.billingCacheService, apiKey, subscription, quote)
	if err != nil {
		if !h.speechDeadlineReached(c, clientCtx) {
			h.speechBillingError(c, err)
		}
		return
	}
	defer inflightDone()
	routeCtx, channelMapping := h.gatewayService.ResolveOpenAISpeechChannelMapping(c.Request.Context(), apiKey.GroupID, reqModel)
	c.Request = c.Request.WithContext(routeCtx)
	forwardModel := openAIChannelForwardModel(channelMapping, reqModel)
	forwardBody := body
	if forwardModel != reqModel {
		scope, release := pkghttputil.WithRequestBodyMemoryScope(c.Request.Context())
		defer release()
		// sjson can briefly keep both edited JSON representations.
		reserved := 2*int64(len(body)) + 12*int64(len(forwardModel)) + 64
		if err := pkghttputil.ReserveRequestBodyMemory(scope, reserved); err != nil {
			middleware.RejectRequestBodyMemoryOverload(c, err)
			return
		}
		forwardBody = h.gatewayService.ReplaceModelInBody(body, forwardModel)
		if gjson.GetBytes(forwardBody, "model").String() != forwardModel || int64(cap(forwardBody)) > reserved {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Invalid speech model mapping（语音模型映射无效）")
			return
		}
		pkghttputil.ReleaseRequestBodyMemory(scope, reserved-int64(cap(forwardBody)))
	}

	excluded := make(map[int64]struct{})
	profitVetoCount := 0
	var lastErr error
	maxSwitches := h.maxAccountSwitches
	if maxSwitches <= 0 {
		maxSwitches = 3
	}
	routingStart := time.Now()
	for attempt := 0; attempt <= maxSwitches; attempt++ {
		if h.speechDeadlineReached(c, clientCtx) {
			return
		}
		selection, _, selectErr := h.gatewayService.SelectAccountWithSchedulerForCapability(
			c.Request.Context(), apiKey.GroupID, "", "", forwardModel, excluded,
			service.OpenAIUpstreamTransportHTTPSSE, service.OpenAIEndpointCapabilityAudioSpeech,
			false, false, false,
		)
		if selectErr != nil || selection == nil || selection.Account == nil {
			if h.speechDeadlineReached(c, clientCtx) {
				return
			}
			if lastErr != nil {
				h.speechForwardError(c, lastErr)
			} else {
				markOpsRoutingCapacityLimited(c)
				h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "No available speech accounts（没有可用的语音合成账号）")
			}
			return
		}
		account := selection.Account
		observeOpsSelectedAccount(c, account)
		accountRelease, slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, "", selection, false, &streamStarted, reqLog)
		if slotResult == openAISlotAcquireProfitVetoed {
			if !recordOpenAIProfitVeto(excluded, account.ID, &profitVetoCount) {
				h.handleOpenAIProfitVetoExhausted(c, false, reqLog, profitVetoCount)
				return
			}
			continue
		}
		if slotResult != openAISlotAcquireOK {
			return
		}
		account = selection.Account // original admission can refresh the account
		if account == nil {
			if accountRelease != nil {
				accountRelease()
			}
			h.speechForwardError(c, nil)
			return
		}
		if h.speechDeadlineReached(c, clientCtx) {
			if accountRelease != nil {
				accountRelease()
			}
			return
		}
		if err := quote.ValidateAccount(account); err != nil || !service.OpenAISpeechAccountRoutingAllowed(c.Request.Context(), account, forwardModel) {
			if accountRelease != nil {
				accountRelease()
			}
			excluded[account.ID] = struct{}{}
			continue
		}
		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()
		response, err := func() (*service.OpenAISpeechResponse, error) {
			if accountRelease != nil {
				defer accountRelease()
			}
			return h.gatewayService.ForwardOpenAISpeech(c.Request.Context(), c, account, forwardBody, format)
		}()
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, time.Since(forwardStart).Milliseconds())
		if err != nil {
			if h.speechDeadlineReached(c, clientCtx) {
				return
			}
			if errors.Is(err, pkghttputil.ErrRequestBodyMemoryBudget) {
				middleware.RejectRequestBodyMemoryOverload(c, err)
				return
			}
			// No global account error, cooldown, rate-limit or health report.
			// Only a verified rejection/unsent attempt may switch candidates.
			var forwardErr *service.OpenAISpeechForwardError
			if errors.As(err, &forwardErr) && forwardErr.Retryable && attempt < maxSwitches {
				lastErr = err
				excluded[account.ID] = struct{}{}
				h.gatewayService.RecordOpenAIAccountSwitch()
				continue
			}
			h.speechForwardError(c, err)
			return
		}
		if response == nil {
			h.speechForwardError(c, nil)
			return
		}
		if response.Release != nil {
			defer response.Release()
		}
		if response.Result == nil {
			h.speechForwardError(c, nil)
			return
		}
		// Even a client disconnect after a complete upstream generation must not
		// discard its usage. Submit the mandatory task before sending audio; the
		// task retains its own in-flight reservation reference, not the audio.
		result := response.Result
		result.Model = reqModel
		setOpsEndpointContext(c, result.UpstreamModel, int16(service.RequestTypeSync))
		usageInput := &service.OpenAIRecordUsageInput{
			Result: result, APIKey: apiKey, User: apiKey.User, Account: account, Subscription: subscription,
			InboundEndpoint: EndpointAudioSpeech, UpstreamEndpoint: EndpointAudioSpeech,
			UserAgent: c.GetHeader("User-Agent"), IPAddress: ip.GetClientIP(c),
			APIKeyService: h.apiKeyService, QuotaPlatform: quotaPlatform, SessionID: service.ExtractClientSessionID(c),
			RequestPayloadHash: service.HashUsageRequestPayload(body), PricingAt: requestStart,
			ChannelUsageFields: clientRequestedUsageFields(c, channelMapping, reqModel, result.UpstreamModel),
			SpeechQuote:        quote,
		}
		h.submitMandatoryUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, usageInput); err != nil {
				logger.L().Error("openai_speech.record_usage_failed", zap.Int64("api_key_id", apiKey.ID), zap.Int64("account_id", account.ID))
			}
		})
		c.Header("Cache-Control", "private, no-store")
		c.Header("Content-Length", strconv.Itoa(len(response.Audio)))
		c.Data(http.StatusOK, response.ContentType, response.Audio)
		return
	}
	if lastErr != nil {
		h.speechForwardError(c, lastErr)
		return
	}
	markOpsRoutingCapacityLimited(c)
	h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "No available speech accounts（没有可用的语音合成账号）")
}

func (h *OpenAIGatewayHandler) speechDeadlineReached(c *gin.Context, clientCtx context.Context) bool {
	if clientCtx.Err() != nil {
		return failoverClientGone(c)
	}
	if c.Request.Context().Err() != nil {
		h.errorResponse(c, http.StatusGatewayTimeout, "upstream_error", "Speech request timed out; retry later（语音请求超时，请稍后重试）")
		return true
	}
	return false
}

func (h *OpenAIGatewayHandler) speechBillingError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrOpenAISpeechPricingUnavailable) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Speech requires a valid fixed per-request model price（语音模型须配置有效的按次售价）")
		return
	}
	status, code, message, retryAfter := billingErrorDetails(err)
	if retryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	h.errorResponse(c, status, code, message)
}

func (h *OpenAIGatewayHandler) speechForwardError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	message := "Speech upstream request failed; retry later（上游语音合成失败，请稍后重试）"
	var forwardErr *service.OpenAISpeechForwardError
	if errors.As(err, &forwardErr) {
		if forwardErr.StatusCode >= 400 && forwardErr.StatusCode <= 599 {
			status = forwardErr.StatusCode
		}
		message = forwardErr.Error()
		if forwardErr.RetryAfter != "" {
			c.Header("Retry-After", forwardErr.RetryAfter)
		}
	}
	errType := "upstream_error"
	if status == http.StatusTooManyRequests {
		errType = "rate_limit_error"
	}
	h.errorResponse(c, status, errType, message)
}
