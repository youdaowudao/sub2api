package service

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Called only after the original failure/timeout/identity decision. The six
// existing categories (including their conflicts) retain precedence.
func videoRelayCustomerFailureDetail(body []byte, model string) string {
	object, err := decodeVideoRelayObject(body)
	if err != nil {
		return ""
	}
	for _, msg := range videoRelayFailureMessages(object) {
		category, _ := videoRelayFailureCategory(msg)
		if category != -1 {
			return classifyVideoRelayFailureObject(object)
		}
	}
	var messages []string
	add := func(raw json.RawMessage) bool {
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return true
		}
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		if strings.TrimSpace(value) != "" {
			messages = append(messages, value)
		}
		return true
	}
	if raw := bytes.TrimSpace(object["error"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if raw[0] == '{' {
			fields, e := decodeVideoRelayObject(raw)
			if e != nil {
				return ""
			}
			for key := range fields {
				if key != "message" && key != "code" && key != "type" && key != "param" {
					return ""
				}
			}
			if param := fields["param"]; len(param) > 0 && !bytes.Equal(bytes.TrimSpace(param), []byte("null")) {
				var value string
				if json.Unmarshal(param, &value) != nil {
					return ""
				}
			}
			if !add(fields["message"]) {
				return ""
			}
		} else if !add(raw) {
			return ""
		}
	}
	for _, key := range []string{"message", "detail", "fail_reason"} {
		if !add(object[key]) {
			return ""
		}
	}
	if raw := bytes.TrimSpace(object["data"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		fields, e := decodeVideoRelayObject(raw)
		if e != nil {
			return ""
		}
		for key := range fields {
			if key != "fail_reason" {
				return ""
			}
		}
		if !add(fields["fail_reason"]) {
			return ""
		}
	}
	category := -1
	for _, msg := range messages {
		msg = balanceRequestIDSuffix.ReplaceAllString(strings.TrimSpace(msg), "")
		if strings.HasSuffix(msg, "。") {
			msg = strings.TrimSuffix(msg, "。")
		} else {
			msg = strings.TrimSuffix(msg, ".")
		}
		found := -1
		for i, kind := range []string{"参考视频", "参考图", "参考音频"} {
			for _, prefix := range []string{"不支持", "本次请求不支持", "本模型不支持", "该模型不支持", "当前模型不支持"} {
				if msg == prefix+kind {
					found = i
				}
			}
			english := []string{"videos", "images", "audio"}[i]
			for _, candidate := range []string{"This model does not support reference " + english, "Reference " + english + " are not supported"} {
				if i == 2 && strings.HasPrefix(candidate, "Reference ") {
					candidate = "Reference audio is not supported"
				}
				if videoRelayASCIIEqual(msg, candidate) {
					found = i
				}
			}
		}
		const incident = "不支持参考视频，请删除 videos、video_urls 或 video_refs 后重试。该模型支持参考图和参考音频～（本次不扣费）"
		if model != "" && msg == model+" "+incident {
			found = 0
		}
		const copyright = "成片被判可能侵犯版权，请去掉品牌/影视/音乐等受版权保护的元素后重试"
		if msg == copyright || msg == copyright+"～（本次不扣费）" || msg == copyright+"～（本次不扣费" {
			found = 3
		}
		if found < 0 || category >= 0 && found != category {
			return ""
		}
		category = found
	}
	if category < 0 {
		return ""
	}
	return videoRelayFailureDetails[6+category]
}

func videoRelayASCIIEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
