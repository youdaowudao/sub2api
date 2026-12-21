package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/tidwall/gjson"
)

// normalizeOpenAIWSCodexStringInput 把 WS response.create 里字符串形式的 input
// 转成 ChatGPT codex 后端要求的 message 列表。
//
// 标准 Responses API 允许 input 为字符串，但 chatgpt.com/backend-api/codex 只接受
// 列表，字符串会被上游以 "Input must be a list" 拒绝。HTTP 路径已在
// applyCodexOAuthTransform 中做同样的转换；WS 入口此前缺这一步，导致同一请求走 HTTP
// 成功、走 WS 失败（客户端随之把整个 provider 降级回 HTTP）。转换规则与 HTTP 路径
// 保持逐字一致：非空字符串 -> 单条 user message（content 为原字符串），空白 -> []。
func normalizeOpenAIWSCodexStringInput(payload []byte, mem *wsMaterializer) ([]byte, bool, error) {
	input := mem.get(payload, "input")
	if mem != nil && mem.err != nil {
		return nil, false, mem.err
	}
	if !input.Exists() || input.Type != gjson.String {
		return payload, false, nil
	}
	text := input.String()
	var value any = []any{}
	if strings.TrimSpace(text) != "" {
		value = []any{map[string]any{
			"type":    "message",
			"role":    "user",
			"content": text,
		}}
	}
	next, err := mem.set(payload, "input", value)
	if err != nil {
		return payload, false, err
	}
	return next, true, nil
}

// writeOpenAIWSIngressPayload owns only the copy sent upstream. Release that
// copy and its encoding workspace before relaying any upstream events.
func writeOpenAIWSIngressPayload(ctx context.Context, lease *openAIWSConnLease, payload []byte, codexProtocol bool, timeout time.Duration) error {
	upstreamPayload := payload
	if codexProtocol {
		next, owner, err := transformWSBody(ctx, payload, func(mem *wsMaterializer) ([]byte, error) {
			body, _, err := normalizeOpenAIWSCodexStringInput(payload, mem)
			return body, err
		})
		if err != nil {
			if errors.Is(err, pkghttputil.ErrRequestBodyMemoryBudget) {
				return err
			}
			return wrapOpenAIWSIngressTurnError("normalize_input", err, false)
		}
		defer owner.Drop()
		upstreamPayload = next
	}
	_, releaseEncoder, err := reserveWSJSONEncodingWork(ctx, json.RawMessage(upstreamPayload), true)
	if err != nil {
		return err
	}
	defer releaseEncoder()
	requestobservation.From(ctx).Attempt("ws", int64(len(upstreamPayload)))
	if err := lease.WriteJSONWithContextTimeout(ctx, json.RawMessage(upstreamPayload), timeout); err != nil {
		return wrapOpenAIWSIngressTurnError("write_upstream", fmt.Errorf("write upstream websocket request: %w", err), false)
	}
	return nil
}
