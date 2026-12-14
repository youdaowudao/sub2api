package service

import (
	"encoding/json"
	"errors"
	"strconv"
)

const (
	fitH3MaxSeconds = 15
	fitH3MaxImages  = 9
)

var (
	errFitH3Limits     = errors.New("FIT H3 请单独设置素材限制，只允许最多 9 张图片链接。本次未保存，请修改后重试。")
	errFitH3Seconds    = errors.New("FIT H3 请核对时长（1–15 秒）。本次未保存，请修改后重试。")
	errFitH3Resolution = errors.New("FIT H3 请核对分辨率（480p 或 768p）。本次未保存，请修改后重试。")
)

func fitH3Resolution(res string) bool {
	return res == "480p" || res == "768p"
}

func fitH3Orientation(aspect string) string {
	switch aspect {
	case "16:9":
		return "横"
	case "9:16":
		return "竖"
	default:
		return ""
	}
}

// Keep the resolution used for pricing and the task unchanged. Only the
// provider JSON combines it with the requested orientation.
func buildFitH3SubmitBody(input VideoRelayRequest, task *VideoRelayTask) ([]byte, error) {
	orientation := fitH3Orientation(input.AspectRatio)
	if orientation == "" || !fitH3Resolution(task.Resolution) || task.Seconds < 1 || task.Seconds > fitH3MaxSeconds ||
		len(input.Images) > fitH3MaxImages || len(input.Videos) != 0 || len(input.Audios) != 0 || input.FirstFrame != "" || input.LastFrame != "" {
		return nil, errors.New("invalid FIT H3 video submission")
	}
	body := map[string]any{"model": task.UpstreamModel, "prompt": input.Prompt, "duration": task.Seconds, "resolution": task.Resolution + orientation}
	for i, image := range input.Images {
		if _, ok := normalizeVideoRelayReferenceURL(image); !ok {
			return nil, errors.New("invalid FIT H3 image URL")
		}
		body["ref_image_"+strconv.Itoa(i)] = image
	}
	return json.Marshal(body)
}
