package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

type NativeVideoFailure struct {
	TaskID            string
	State             string
	Model             string
	Code              string
	Message           string
	HTTPStatus        int
	RequestID         string
	At                time.Time
	ContentDispatched bool
}

type nativeVideoFailureKey struct{}

func WithNativeVideoFailure(ctx context.Context, observe func(*NativeVideoFailure)) context.Context {
	return context.WithValue(ctx, nativeVideoFailureKey{}, observe)
}

func observeNativeVideoFailure(ctx context.Context, resp *http.Response, body []byte, id, model, requestID string) *NativeVideoFailure {
	observe, _ := ctx.Value(nativeVideoFailureKey{}).(func(*NativeVideoFailure))
	if observe == nil || resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	state := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "status").String()))
	if state != "failed" && state != "expired" {
		return nil
	}
	if id == "" {
		id = extractGrokMediaVideoRequestID(body)
	}
	if id == "" {
		return nil
	}
	message := ExtractUpstreamErrorMessage(body)
	if message == "" {
		message = gjson.GetBytes(body, "error.message").String()
	}
	if message == "" {
		message = "Upstream video task reported " + state
	}
	code := gjson.GetBytes(body, "error.code").String()
	if code == "" {
		code = state
	}
	failure := &NativeVideoFailure{TaskID: id, State: state, Model: firstNonEmpty(gjson.GetBytes(body, "model").String(), model), Code: code, Message: SafeAsyncTaskReason(message), HTTPStatus: resp.StatusCode, RequestID: requestID, At: time.Now()}
	observe(failure)
	return failure
}
