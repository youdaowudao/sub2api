package service

import (
	"context"
	"encoding/json"
	"errors"
)

const SettingKeyRequestBodyFixes = "gateway_request_body_fixes"

var (
	ErrRequestBodyFixConflict = errors.New("request body settings changed; reload before saving")
	ErrInvalidRequestBodyFix  = errors.New("invalid request body fix or revision")
)

// RequestBodyFixes lives in its own settings row. Older servers validate the
// entire WS admission object and would reject unknown flags in that row.
type RequestBodyFixes struct {
	WSBridge  bool  `json:"ws_bridge_tool_detection"`
	HTTPTools bool  `json:"http_tool_rewrite"`
	Revision  int64 `json:"revision"`
}

const maxBodyFixRevision = 1<<53 - 1 // exact JS integer

func readRequestBodyFixes(values map[string]string) *RequestBodyFixes {
	raw, exists := values[SettingKeyRequestBodyFixes]
	if !exists {
		return &RequestBodyFixes{}
	}
	var fields struct {
		WSBridge  *bool `json:"ws_bridge_tool_detection"`
		HTTPTools *bool `json:"http_tool_rewrite"`
		Revision  int64 `json:"revision"`
	}
	if json.Unmarshal([]byte(raw), &fields) != nil || fields.Revision <= 0 || fields.Revision > maxBodyFixRevision || fields.WSBridge == nil || fields.HTTPTools == nil {
		return nil
	}
	return &RequestBodyFixes{WSBridge: *fields.WSBridge, HTTPTools: *fields.HTTPTools, Revision: fields.Revision}
}

type requestBodyFixWriter interface {
	CompareAndSetRequestBodyFixes(ctx context.Context, base int64, field string, enabled bool) (RequestBodyFixes, error)
}

func (s *SettingService) UpdateRequestBodyFix(ctx context.Context, base int64, field string, enabled bool) (RequestBodyFixes, error) {
	if base < 0 || base >= maxBodyFixRevision || (field != "ws_bridge_tool_detection" && field != "http_tool_rewrite") {
		return RequestBodyFixes{}, ErrInvalidRequestBodyFix
	}
	writer, ok := s.settingRepo.(requestBodyFixWriter)
	if !ok {
		return RequestBodyFixes{}, errors.New("request body settings storage unavailable")
	}
	return writer.CompareAndSetRequestBodyFixes(ctx, base, field, enabled)
}

func (s *OpsService) PublishRequestBodyFixes(next RequestBodyFixes) {
	if s == nil || s.openAIGatewayService == nil {
		return
	}
	snapshot := &s.openAIGatewayService.bodyFixes
	for {
		prev := snapshot.Load()
		if prev != nil && prev.Revision >= next.Revision {
			return
		}
		if snapshot.CompareAndSwap(prev, &next) {
			return
		}
	}
}

func (s *OpsService) EffectiveRequestBodyFixes() *RequestBodyFixes {
	if s == nil || s.openAIGatewayService == nil {
		return nil
	}
	return s.openAIGatewayService.bodyFixes.Load()
}

func (s *OpenAIGatewayService) requestBodyFixes() RequestBodyFixes {
	if s != nil {
		if fixes := s.bodyFixes.Load(); fixes != nil {
			return *fixes
		}
	}
	return RequestBodyFixes{}
}
