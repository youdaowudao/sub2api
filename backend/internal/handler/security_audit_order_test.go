package handler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type promptAuditOrderCase struct {
	file           string
	function       string
	sharedFunction string
	auditToken     string
}

func TestPromptAuditGatePrecedesAccountBillingAndUpstreamSideEffects(t *testing.T) {
	const geminiPreparation = "prepareGeminiRequest"
	tests := []promptAuditOrderCase{
		{file: "gateway_handler.go", function: "Messages", sharedFunction: "messagesForActor", auditToken: "checkSecurityAudit"},
		{file: "gateway_handler_chat_completions.go", function: "ChatCompletions", sharedFunction: "chatCompletionsForActor", auditToken: "checkSecurityAudit"},
		{file: "gateway_handler_responses.go", function: "Responses", sharedFunction: "responsesForActor", auditToken: "checkSecurityAudit"},
		{file: "gemini_v1beta_handler.go", function: "GeminiV1BetaModels", sharedFunction: "geminiV1BetaModelsForActor", auditToken: geminiPreparation + "("},
		{file: "gemini_v1beta_handler.go", function: geminiPreparation, auditToken: "checkSecurityAudit"},
		{file: "image_task_gemini.go", function: "SubmitGemini", auditToken: geminiPreparation + "("},
		{file: "gemini_cached_contents_handler.go", function: "GeminiCachedContentsCreate", auditToken: "checkSecurityAudit"},
		{file: "openai_gateway_handler.go", function: "Responses", sharedFunction: "responsesForActor", auditToken: "checkSecurityAudit"},
		{file: "openai_gateway_handler.go", function: "Messages", sharedFunction: "messagesForActor", auditToken: "checkSecurityAudit"},
		{file: "openai_chat_completions.go", function: "ChatCompletions", sharedFunction: "chatCompletionsForActor", auditToken: "checkSecurityAudit"},
		{file: "openai_images.go", function: "Images", auditToken: "checkSecurityAudit"},
		{file: "grok_media.go", function: "handleGrokMedia", auditToken: "checkSecurityAudit"},
		{file: "openai_embeddings.go", function: "Embeddings", auditToken: "checkSecurityAudit"},
		{file: "openai_alpha_search.go", function: "AlphaSearch", auditToken: "checkSecurityAudit"},
		{file: "image_task_handler.go", function: "SubmitWithFrontendURL", auditToken: "checkSecurityAuditBeforeSubmit"},
		{file: "batch_image_handler.go", function: "Submit", auditToken: "checkSecurityAuditBeforeSubmit"},
	}
	sideEffectTokens := []string{
		"CheckBillingEligibility(", "SelectAccount", ".Forward", "acquireResponsesUserSlot(",
		"AcquireUserSlot", "TryAcquireUserSlot", "acquireImageGenerationSlot(",
		"h.tasks.Create(", "h.tasks.CreateBound(", "h.service.Submit(",
		"h.startTask(", "h.runGemini(", "h.executeGeminiRequest(", "return &preparedGeminiRequest{",
	}
	t.Run("async image wrapper delegates audited submit", func(t *testing.T) {
		wrapper := stripGoComments(goFunctionSource(t, "image_task_handler.go", "Submit"))
		require.Contains(t, wrapper, `h.SubmitWithFrontendURL(c, "")`)
		for _, sideEffect := range sideEffectTokens {
			require.NotContains(t, wrapper, sideEffect, "side effects must stay inside audited submit")
		}
	})
	for _, tt := range tests {
		t.Run(tt.file+"/"+tt.function, func(t *testing.T) {
			functionSource := stripGoComments(goFunctionSource(t, tt.file, tt.function))
			tokens := sideEffectTokens
			probeAuditIndex := -1
			if tt.sharedFunction != "" || tt.function == geminiPreparation {
				tokens = append(append([]string(nil), sideEffectTokens...),
					"reserveInflightBalance(", "IncrementUserWaitCount(", "AcquireAccountSlot", "TryAcquireAccountSlot",
					"acquireResponsesAccountSlot(", "BindStickySession")
			}
			if tt.sharedFunction != "" {
				// The public endpoint must construct its customer actor after
				// both original authentication checks and delegate to the real
				// shared core, without moving any side effect into the wrapper.
				dispatch := strings.Index(functionSource, "h."+tt.sharedFunction+"(c, customerTextActor(")
				require.NotEqual(t, -1, dispatch, "customer entry must dispatch to shared core")
				for _, token := range []string{"GetAPIKeyFromContext(", "GetAuthSubjectFromContext("} {
					index := strings.Index(functionSource, token)
					require.NotEqual(t, -1, index, "missing customer authentication")
					require.Less(t, index, dispatch)
				}
				for _, sideEffect := range tokens {
					require.NotContains(t, functionSource, sideEffect, "side effects must stay inside audited shared core")
				}
				functionSource = stripGoComments(goFunctionSource(t, tt.file, tt.sharedFunction))
			}
			if tt.function == geminiPreparation || (tt.sharedFunction != "" && tt.auditToken != geminiPreparation+"(") {
				probeAuditIndex = strings.Index(functionSource, "actor.checkProbeAudit(")
				require.NotEqual(t, -1, probeAuditIndex, "missing management probe audit applicability gate")
			}
			auditIndex := strings.Index(functionSource, tt.auditToken)
			require.NotEqual(t, -1, auditIndex, "missing Prompt Audit gate")
			foundSideEffect := false
			for _, sideEffect := range tokens {
				index := strings.Index(functionSource, sideEffect)
				if index < 0 {
					continue
				}
				foundSideEffect = true
				require.Lessf(t, auditIndex, index, "%s must run before %s", tt.auditToken, sideEffect)
				if probeAuditIndex >= 0 {
					require.Lessf(t, probeAuditIndex, index, "checkProbeAudit must run before %s", sideEffect)
				}
			}
			require.True(t, foundSideEffect, "coverage case must contain a downstream side effect")
		})
	}
}

func stripGoComments(source string) string {
	source = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(source, "")
	return regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(source, "")
}

func goFunctionSource(t *testing.T, filename, functionName string) string {
	t.Helper()
	raw, err := os.ReadFile(filename)
	require.NoError(t, err)
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, filename, raw, 0)
	require.NoError(t, err)
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != functionName || function.Body == nil {
			continue
		}
		start := files.Position(function.Pos()).Offset
		end := files.Position(function.End()).Offset
		require.Greater(t, end, start)
		return string(raw[start:end])
	}
	t.Fatalf("function %s not found in %s", functionName, filename)
	return ""
}
