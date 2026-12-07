package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// Responses handles OpenAI Responses API endpoint for Anthropic platform groups.
// POST /v1/responses
// This converts Responses API requests to Anthropic format, forwards to Anthropic
// upstream, and converts responses back to Responses format.
func (h *GatewayHandler) Responses(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.responsesErrorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.responsesErrorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	h.responsesForActor(c, customerTextActor(apiKey, subject))
}

func (h *GatewayHandler) responsesForActor(c *gin.Context, actor gatewayTextActor) {
	streamStarted := false

	requestStart := time.Now()

	apiKey, subject := actor.key, actor.subject
	groupID, group := actor.groupID, actor.group
	reqLog := requestLogger(
		c,
		"handler.gateway.responses",
		actor.logFields()...,
	)

	// Read request body
	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
	if err != nil {
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		h.responsesErrorResponse(c, status, "invalid_request_error", message)
		return
	}

	if len(body) == 0 {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	setOpsRequestContext(c, "", false)

	// Validate JSON
	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}

	// Extract model and stream using gjson (like OpenAI handler)
	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	reqModel := modelResult.String()
	bindRequestedReasoningEffort(c, body, reqModel)
	ensureCompositeTargetPlatformForGroup(c, group, reqModel)
	if !compositeTargetPlatformResolvedForGroup(c, group, reqModel) {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Model is not supported by composite groups")
		return
	}
	if rejectSystemOneOnlyPlatformForGroup(c, group, h.responsesErrorResponse) {
		return
	}
	if cappedBody, changed, err := applyOpenAIReasoningEffortPolicyForRequestForGroup(c, group, body); err != nil {
		respondOpenAIReasoningEffortPolicyError(c, err, h.responsesErrorResponse)
		return
	} else if changed {
		body = cappedBody
	}
	reqStream, ok := parseOpenAICompatibleStream(body)
	if !ok {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", invalidStreamFieldTypeMessage)
		return
	}
	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))

	setOpsRequestContext(c, reqModel, reqStream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))
	requestCtx := c.Request.Context()
	// 定价上下文无条件装配：/v1/responses 是 token 计费端点，声明生图工具的
	// 混合请求同样按 token 计费（外加图片部分），其 token 利润保护不因请求体
	// 里的任何工具声明（含 Codex 被动 image_gen namespace）而关闭。生图意图
	// 仅用于能力路由与图片计费；独立图片/视频端点才在利润门范围之外。
	requestCtx, pricingAt := service.WithGatewayTokenRequestPricing(requestCtx)
	// body 已在本函数开头用 gjson.ValidBytes 校验过，之后只经过 sjson 改写
	// （applyOpenAIReasoningEffortPolicyForRequest），合法性保持，因此走跳过校验的
	// 变体，避免对同一份字节再全量校验一次。
	if service.IsImageGenerationIntentForPlatformValidated("/v1/responses", reqModel, body, openAICompatibleRequestPlatformForGroup(c.Request.Context(), group)) {
		requestCtx = service.WithOpenAIImageGenerationIntent(requestCtx)
	}
	c.Request = c.Request.WithContext(requestCtx)

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(requestCtx, groupID, reqModel)

	// Claude Code only restriction: /v1/responses is never a Claude Code
	// endpoint. With a fallback group the request continues and account selection
	// (checkClaudeCodeRestriction) schedules it in the fallback group; without one
	// it is rejected here.
	if group != nil && group.ClaudeCodeOnly && group.FallbackGroupID == nil {
		h.responsesErrorResponse(c, http.StatusForbidden, "permission_error",
			"This group is restricted to Claude Code clients (/v1/messages only)")
		return
	}
	if geminiImageGenerationRejectedForGroup(c, group, nil, reqModel, channelMapping.MappedModel) {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", service.ImageGenerationPermissionMessage())
		return
	}

	if actor.probe != nil {
		if !actor.checkProbeAudit(c, h.securityAuditCoordinator, h.contentModerationService, reqModel) {
			h.responsesErrorResponse(c, http.StatusForbidden, "permission_error", groupProbeAuditUnavailableMessage)
			return
		}
	} else {
		if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, body); decision != nil && !decision.AllowNextStage {
			h.responsesSecurityAuditError(c, decision)
			return
		}
	}

	// Error passthrough binding
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	groupPlatform := effectiveAPIKeyPlatformForGroup(c, group)
	reservePerAttempt := actor.probe == nil && (groupPlatform == service.PlatformGemini || (group != nil && group.ClaudeCodeOnly && group.FallbackGroupID != nil))
	var attemptInflightRelease func()
	var prepared *service.GeminiResponsesPreparedRequest
	if actor.probe == nil && groupPlatform == service.PlatformGemini {
		service.SetOpenAIHTTPResponseOwner(c, subject.UserID, apiKey.ID)
	}
	responsesError := func(c *gin.Context, status int, code, message string) {
		if groupPlatform == service.PlatformGemini || (reservePerAttempt && (streamStarted || c.Writer.Written())) {
			h.writeGeminiResponsesError(c, &service.GeminiResponsesError{Status: status, Type: code, Code: code, Message: message}, streamStarted)
		} else {
			h.responsesErrorResponse(c, status, code, message)
		}
	}
	prepare := func() bool {
		if prepared != nil {
			return true
		}
		if h.geminiCompatService == nil {
			responsesError(c, http.StatusBadGateway, "upstream_error", "Gemini compatibility service is not configured")
			return false
		}
		var prepareErr error
		prepared, prepareErr = h.geminiCompatService.PrepareResponses(requestCtx, c, body)
		if prepareErr == nil {
			return true
		}
		if failoverClientGone(c) {
			return false
		}
		var responseErr *service.GeminiResponsesError
		if errors.As(prepareErr, &responseErr) {
			h.writeGeminiResponsesError(c, responseErr, streamStarted)
		} else {
			responsesError(c, http.StatusBadGateway, "upstream_error", "Failed to prepare Gemini response")
		}
		return false
	}

	writeFailoverExhausted := func(lastErr *service.UpstreamFailoverError) {
		if groupPlatform != service.PlatformGemini {
			h.handleResponsesFailoverExhausted(c, lastErr, streamStarted)
			return
		}
		status, code, message := responsesFailoverDetails(c, lastErr, h.cfg)
		h.writeGeminiResponsesError(c, &service.GeminiResponsesError{Status: status, Type: code, Code: code, Message: message}, streamStarted)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())

	if actor.probe == nil {
		userReleaseFunc, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, subject.UserID, subject.Concurrency, reqStream, &streamStarted)
		if err != nil {
			reqLog.Warn("gateway.responses.user_slot_acquire_failed", zap.Error(err))
			h.handleConcurrencyError(c, err, "user", streamStarted)
			return
		}
		userReleaseFunc = wrapReleaseOnDone(c.Request.Context(), userReleaseFunc)
		if userReleaseFunc != nil {
			defer userReleaseFunc()
		}

		// 2. Re-check billing
		if err := h.billingCacheService.CheckBillingEligibility(requestCtx, apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(requestCtx, apiKey)); err != nil {
			reqLog.Info("gateway.responses.billing_check_failed", zap.Error(err))
			status, code, message, retryAfter := billingErrorDetails(err)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			responsesError(c, status, code, message)
			return
		}

		if !reservePerAttempt {
			// 余额模式在途预留：防止并发请求在预检时看到同一份余额而集体透支。
			inflightRelease, err := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, body))
			if err != nil {
				reqLog.Info("gateway.responses.inflight_reservation_rejected", zap.Error(err))
				status, code, message, retryAfter := billingErrorDetails(err)
				if retryAfter > 0 {
					c.Header("Retry-After", strconv.Itoa(retryAfter))
				}
				responsesError(c, status, code, message)
				return
			}
			defer inflightRelease()
		}
	}

	// Register after the user-slot cleanup so the balance hold is returned
	// first; a subsequent request must not see a stale failed-attempt hold.
	defer func() {
		if attemptInflightRelease != nil {
			attemptInflightRelease()
		}
	}()

	// Parse request for session hash
	// body 已在本函数开头用 gjson.ValidBytes 校验过，之后只经过 sjson 改写
	// （applyOpenAIReasoningEffortPolicyForRequest），合法性保持，因此跳过重复校验。
	bodyRef := service.NewRequestBodyRef(body)
	parsedReq, _ := service.ParseGatewayRequestValidated(bodyRef, "responses")
	if parsedReq == nil {
		parsedReq = &service.ParsedRequest{Model: reqModel, Stream: reqStream, Body: bodyRef}
	}
	var sessionHash string
	if actor.probe != nil {
		parsedReq.SessionContext = &service.SessionContext{AdminProbeSession: actor.probe.session}
		sessionHash = actor.probe.session
		if !actor.checkProbeModel(c, reqModel, channelMapping.MappedModel) {
			responsesError(c, http.StatusBadRequest, "invalid_request_error", "The selected model is not an ordinary text model")
			return
		}
	} else {
		parsedReq.SessionContext = &service.SessionContext{
			ClientIP:  ip.GetClientIP(c),
			UserAgent: c.GetHeader("User-Agent"),
			APIKeyID:  apiKey.ID,
		}
		sessionHash = h.gatewayService.GenerateSessionHash(parsedReq)
	}

	if groupPlatform == service.PlatformGemini && sessionHash != "" {
		sessionHash = "gemini:" + sessionHash
	}

	// 3. Account selection + failover loop
	fs := NewFailoverState(h.maxAccountSwitches, false)
	if groupPlatform == service.PlatformGemini {
		fs = NewFailoverState(h.maxAccountSwitchesGemini, false)
	}

	for {
		// Failed attempts have no billable result. Release their reservation
		// before retrying so each account is admitted for its actual body.
		if attemptInflightRelease != nil {
			attemptInflightRelease()
			attemptInflightRelease = nil
		}
		if failoverClientGone(c) {
			return
		}
		selection, err := h.gatewayService.SelectAccountWithLoadAwareness(requestCtx, groupID, sessionHash, reqModel, fs.FailedAccountIDs, "", int64(0))
		if err != nil {
			if failoverClientGone(c) {
				reqLog.Info("gateway.responses.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			if len(fs.FailedAccountIDs) == 0 {
				cls := classifyNoAccountErrorFromGinForGroup(c, h.gatewayService, groupID, reqModel, reqModel, effectiveAPIKeyPlatformForGroup(c, group))
				cls = classifySelectionFailureError(err, cls)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				message := cls.Message
				if !cls.ModelNotFound {
					message = "No available accounts: " + err.Error()
				}
				responsesError(c, cls.Status, cls.ErrType, message)
				return
			}
			action := fs.HandleSelectionExhausted(requestCtx)
			switch action {
			case FailoverContinue:
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				if fs.LastFailoverErr != nil {
					writeFailoverExhausted(fs.LastFailoverErr)
				} else {
					responsesError(c, http.StatusBadGateway, "server_error", "All available accounts exhausted")
				}
				return
			}
		}
		account := selection.Account
		observeOpsSelectedAccount(c, account)

		// 4. Acquire account concurrency slot
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				markOpsRoutingCapacityLimited(c)
				responsesError(c, http.StatusServiceUnavailable, "api_error", "No available accounts")
				return
			}
			accountReleaseFunc, err = h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				reqStream,
				&streamStarted,
			)
			if err != nil {
				reqLog.Warn("gateway.responses.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				h.handleConcurrencyError(c, err, "account", streamStarted)
				return
			}
		}
		// 终检与准入后绑定必须使用选号结果携带的门：门安装在调度栈的局部
		// ctx 上（composite/fallback 还可能解析出与入口分组不同的门），直接用
		// requestCtx 会退化为空操作。
		admissionCtx := service.ContextWithSelectionProfitGate(requestCtx, selection)
		latest, vetoed, reason := h.gatewayService.GatewayProfitControlVetoLatest(admissionCtx, account)
		if vetoed {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			reqLog.Debug("gateway.responses.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			if fs.RecordProfitVeto(account.ID) == FailoverExhausted {
				reqLog.Warn("gateway.responses.profit_veto_attempts_exhausted", zap.Int("profit_veto_count", fs.ProfitVetoCount()))
				responsesError(c, http.StatusServiceUnavailable, "api_error", profitVetoExhaustedMessage)
				return
			}
			continue
		}
		account = latest
		selection.Account = latest
		if !actor.checkProbeDispatchGroup(c, h.securityAuditCoordinator, h.contentModerationService, reqModel) {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			if groupPlatform == service.PlatformGemini {
				responsesError(c, http.StatusForbidden, "permission_error", groupProbeAuditUnavailableMessage)
			} else {
				c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"type": "permission_error", "message": groupProbeAuditUnavailableMessage}})
			}
			return
		}
		if !actor.probeAccountSupported(account) {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			actor.rejectProbeAccount(c)
			return
		}
		if selection.ProfitGateActive() {
			if err := h.gatewayService.BindStickySessionAfterProfitAdmission(admissionCtx, groupID, sessionHash, account.ID); err != nil {
				reqLog.Warn("gateway.responses.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}
		accountReleaseFunc = wrapReleaseOnDone(c.Request.Context(), accountReleaseFunc)

		if account.Platform == service.PlatformGemini && !prepare() {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			return
		}
		if reservePerAttempt {
			estimateBody := body
			if account.Platform == service.PlatformGemini {
				estimateBody = prepared.Body
			}
			attemptInflightRelease, err = reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, estimateBody))
			if err != nil {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				status, code, message, retryAfter := billingErrorDetails(err)
				if retryAfter > 0 {
					c.Header("Retry-After", strconv.Itoa(retryAfter))
				}
				if account.Platform == service.PlatformGemini {
					h.writeGeminiResponsesError(c, &service.GeminiResponsesError{Status: status, Type: code, Code: code, Message: message}, streamStarted)
				} else {
					responsesError(c, status, code, message)
				}
				return
			}
		}

		// 5. Forward request
		if actor.probe != nil {
			actor.probe.trace.BeginForward(account)
		}
		writerSizeBeforeForward := c.Writer.Size()
		forwardBody := body
		if account.Platform == service.PlatformGemini {
			forwardBody = prepared.Body
		}
		if channelMapping.Mapped {
			forwardBody = h.gatewayService.ReplaceModelInBody(forwardBody, channelMapping.MappedModel)
		}
		var result *service.ForwardResult
		setActualUpstreamEndpoint(c, "")
		if account.Platform == service.PlatformGemini {
			setActualUpstreamEndpoint(c, EndpointGeminiModels)
			accountPrepared := *prepared
			accountPrepared.Body = forwardBody
			result, err = h.geminiCompatService.ForwardPreparedAsResponses(requestCtx, c, account, &accountPrepared)
		} else if shouldUseAntigravityCompat(account) {
			if h.antigravityGatewayService == nil {
				responsesError(c, http.StatusBadGateway, "upstream_error", "Antigravity compatibility service is not configured")
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				return
			}
			setActualUpstreamEndpoint(c, EndpointAntigravityGenerateContent)
			result, err = h.antigravityGatewayService.ForwardAsResponses(requestCtx, c, account, forwardBody, parsedReq)
		} else {
			result, err = h.gatewayService.ForwardAsResponses(requestCtx, c, account, forwardBody, parsedReq)
		}

		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}

		if actor.handleProbeLocalGuard(c, err) {
			return
		}

		if actor.probe != nil {
			actual := ""
			if result != nil {
				actual = result.UpstreamModel
			}
			actor.probe.trace.CompleteForward(account.ID, actual, err)
		}

		// 提交 usage 记录。成功路径与"流中断但 Forward 已观测到 usage 的部分结果"
		// 错误路径共用；failover 错误恒定 result=nil，不会重复计费。
		submitForwardUsage := func(result *service.ForwardResult) {
			if actor.probe != nil {
				h.gatewayService.CompleteGroupTextProbe(account, result)
				return
			}

			userAgent := c.GetHeader("User-Agent")
			clientIP := ip.GetClientIP(c)
			requestPayloadHash := service.HashUsageRequestPayload(body)
			inboundEndpoint := GetInboundEndpoint(c)
			upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)

			quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
			sessionID := service.ExtractClientSessionID(c)
			stampForwardRequestedReasoningEffort(result, service.RequestedReasoningEffortFromContext(c.Request.Context()))
			channelUsageFields := clientRequestedUsageFields(c, channelMapping, reqModel, result.UpstreamModel)
			h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
					Result:             result,
					QuotaPlatform:      quotaPlatform,
					APIKey:             apiKey,
					User:               apiKey.User,
					Account:            account,
					Subscription:       subscription,
					PricingAt:          pricingAt,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          userAgent,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					SessionID:          sessionID,
					ChannelUsageFields: channelUsageFields,
				}); err != nil {
					reqLog.Error("gateway.responses.record_usage_failed",
						zap.Int64("account_id", account.ID),
						zap.Error(err),
					)
				}
			})
		}

		if err != nil {
			var responseErr *service.GeminiResponsesError
			if errors.As(err, &responseErr) {
				if !failoverClientGone(c) {
					h.writeGeminiResponsesError(c, responseErr, streamStarted)
				}
				if result != nil {
					submitForwardUsage(result)
				}
				return
			}
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				// Can't failover if streaming content already sent
				if c.Writer.Size() != writerSizeBeforeForward {
					h.handleResponsesFailoverExhausted(c, failoverErr, true)
					return
				}
				action := fs.HandleFailoverError(requestCtx, h.gatewayService, account.ID, account.Platform, account.GetPoolModeRetryCount(), failoverErr)
				switch action {
				case FailoverContinue:
					continue
				case FailoverExhausted:
					writeFailoverExhausted(fs.LastFailoverErr)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			upstreamErrorAlreadyCommunicated := gatewayForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err)
			wroteFallback := false
			if !upstreamErrorAlreadyCommunicated {
				wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
			}
			reqLog.Error("gateway.responses.forward_failed",
				zap.Int64("account_id", account.ID),
				zap.Bool("fallback_error_response_written", wroteFallback),
				zap.Bool("upstream_error_response_already_written", upstreamErrorAlreadyCommunicated),
				zap.Error(err),
			)
			// The response is already committed, so the client retries; send that
			// retry through scheduling again instead of back to this account.
			h.gatewayService.ReleaseStickySessionAfterCommittedNoContent(context.WithoutCancel(requestCtx), groupID, sessionHash, account.ID, err)
			if result != nil {
				submitForwardUsage(result)
			}
			return
		}

		// 6. Record usage
		submitForwardUsage(result)
		return
	}
}

// writeGeminiResponsesError owns HTTP delivery for the native Gemini Responses
// path, including failures after a concurrency-wait heartbeat.
func (h *GatewayHandler) writeGeminiResponsesError(c *gin.Context, err *service.GeminiResponsesError, streamStarted bool) {
	if service.IsResponseCommitted(c) {
		return
	}
	if streamStarted || c.Writer.Written() {
		h.handleStreamingAwareErrorWithCode(c, err.Status, err.Type, err.Code, err.Message, true)
	} else {
		body := gin.H{"type": err.Type, "code": err.Code, "message": err.Message}
		if err.Param != "" {
			body["param"] = err.Param
		}
		c.JSON(err.Status, gin.H{"error": body})
	}
	service.MarkResponseCommitted(c)
}

// responsesErrorResponse writes an error in OpenAI Responses API format.
func (h *GatewayHandler) responsesErrorResponse(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}

// handleResponsesFailoverExhausted writes a failover-exhausted error in Responses format.
func (h *GatewayHandler) handleResponsesFailoverExhausted(c *gin.Context, lastErr *service.UpstreamFailoverError, streamStarted bool) {
	status, code, message := responsesFailoverDetails(c, lastErr, h.cfg)
	if streamStarted {
		// A slot-wait heartbeat commits HTTP 200 before any upstream response.
		// In that case a terminal frame is still required; once any semantic or
		// official terminal bytes exist, preserve them without appending a second
		// generic response.failed.
		service.MarkOpsStreamError(c, code, message, status)
		if c != nil && c.Writer != nil && (c.Writer.Size() <= 0 || gatewayStreamHasOnlyHeartbeats(c)) {
			writeResponsesFailedSSE(c, code, "", message)
		}
		return
	}
	h.responsesErrorResponse(c, status, code, message)
}

func responsesFailoverDetails(c *gin.Context, lastErr *service.UpstreamFailoverError, cfg *config.Config) (int, string, string) {
	if lastErr != nil {
		applyRateLimitRetryAfter(c, lastErr, cfg)
	}
	statusCode := http.StatusBadGateway
	if lastErr != nil && lastErr.StatusCode > 0 {
		statusCode = lastErr.StatusCode
	}
	status, code, message := statusCode, "server_error", "All available accounts exhausted"
	if lastErr != nil && lastErr.IsCredentialFailure() {
		status, message = credentialFailoverClientResponse(lastErr)
	} else if lastErr != nil && lastErr.IsOpenAICapacityShed() && strings.TrimSpace(lastErr.ClientMessage) != "" {
		status = lastErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusServiceUnavailable
		}
		message = lastErr.ClientMessage
	} else if lastErr != nil && service.IsOpenAISilentRefusalErrorBody(lastErr.ResponseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.OpenAISilentRefusalClientMessage(), "")
		status, code, message = http.StatusBadGateway, "upstream_error", service.OpenAISilentRefusalClientMessage()
	} else if lastErr != nil && statusCode == http.StatusTooManyRequests {
		status, code, message = http.StatusTooManyRequests, "rate_limit_error", "All available accounts are currently rate-limited. Please retry later."
	}
	return status, code, message
}
