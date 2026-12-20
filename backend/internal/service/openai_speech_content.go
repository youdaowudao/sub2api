package service

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"mime"
	"net/http"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// Determine the actual audio container from its existing supported signatures.
// A declaration is only needed for raw PCM, which has no framing.
func detectedOpenAISpeechAudio(format, contentType string, data []byte) string {
	if len(data) == 0 {
		return ""
	}
	actual := sniffSpeechAudio(data)
	// PCM has no file header. Keep the explicit request plus concrete or
	// generic MIME contract when a short signature could be raw samples.
	// A genuinely framed audio container still takes precedence.
	declared, _, _ := mime.ParseMediaType(contentType)
	if strings.EqualFold(strings.TrimSpace(format), "pcm") && (isExplicitPCMType(declared) || declared == "application/octet-stream") {
		if actual != "" && confirmedSpeechContainer(actual, data) {
			return actual
		}
		if validRawPCM(data) {
			return "audio/pcm"
		}
		return ""
	}
	return actual
}

func sniffSpeechAudio(data []byte) string {
	if bytes.HasPrefix(data, []byte("ID3")) ||
		(len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1]&0x06 == 0x02 && data[1]&0x18 != 0x08) {
		return "audio/mpeg"
	}
	if len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE")) {
		return "audio/wav"
	}
	if len(data) >= 28 && bytes.HasPrefix(data, []byte("OggS")) && data[4] == 0 && data[26] != 0 {
		offset := 27 + int(data[26])
		if len(data) >= offset+8 && bytes.Equal(data[offset:offset+8], []byte("OpusHead")) {
			return "audio/ogg"
		}
	}
	if len(data) >= 7 && data[0] == 0xff && data[1]&0xf6 == 0xf0 {
		return "audio/aac"
	}
	if bytes.HasPrefix(data, []byte("fLaC")) {
		return "audio/flac"
	}

	mediaType := mimetype.Detect(data).String()
	switch mediaType {
	case "audio/mpeg", "audio/aac", "audio/wav", "audio/flac":
		// These require the same format checks used above.
	case "audio/ogg":
		if len(data) >= 28 && bytes.HasPrefix(data, []byte("OggS")) && data[4] == 0 &&
			data[26] != 0 && len(data) > 27+int(data[26]) {
			return mediaType
		}
	default:
		if strings.HasPrefix(mediaType, "audio/") {
			return mediaType
		}
	}
	return ""
}

// Strong framing evidence distinguishes a returned file from coincidental
// magic bytes in raw PCM. The normal non-PCM path retains its original
// signature detection, including new formats recognized by the detector.
func confirmedSpeechContainer(kind string, data []byte) bool {
	switch kind {
	case "audio/wav":
		return completeWAVAudio(data)
	case "audio/x-m4a", "audio/mp4":
		return completeBMFFAudio(data)
	case "audio/mpeg":
		return completeMP3Frame(data)
	case "audio/ogg":
		if len(data) < 27 || !bytes.HasPrefix(data, []byte("OggS")) || data[4] != 0 {
			return false
		}
		segments := int(data[26])
		if segments == 0 || len(data) < 27+segments {
			return false
		}
		payload := 0
		for _, size := range data[27 : 27+segments] {
			payload += int(size)
		}
		return payload > 0 && 27+segments+payload <= len(data)
	case "audio/aac":
		if len(data) < 7 {
			return false
		}
		length := int(data[3]&3)<<11 | int(data[4])<<3 | int(data[5]>>5)
		return length > 7 && length <= len(data)
	case "audio/flac":
		return len(data) > 42 && bytes.HasPrefix(data, []byte("fLaC")) && data[4]&0x7f == 0 &&
			data[5] == 0 && data[6] == 0 && data[7] == 34
	default:
		// An unframed request plus a coincidental unknown signature remains PCM
		// until its actual container can be confirmed.
		return false
	}
}

func completeWAVAudio(data []byte) bool {
	if len(data) < 12 || !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WAVE")) {
		return false
	}
	size := uint64(binary.LittleEndian.Uint32(data[4:8])) + 8
	if size < 12 || size > uint64(len(data)) {
		return false
	}
	var format, payload bool
	for chunks := data[12:size]; len(chunks) > 0; {
		if len(chunks) < 8 {
			return false
		}
		n := uint64(binary.LittleEndian.Uint32(chunks[4:8]))
		padded := n + n%2
		if padded > uint64(len(chunks)-8) {
			return false
		}
		switch string(chunks[:4]) {
		case "fmt ":
			format = format || n >= 16
		case "data":
			payload = payload || n > 0
		}
		chunks = chunks[8+padded:]
	}
	return format && payload
}

func completeBMFFAudio(data []byte) bool {
	var fileType, media, metadata bool
	for len(data) > 0 {
		if len(data) < 8 {
			return false
		}
		size := uint64(binary.BigEndian.Uint32(data[:4]))
		header := 8
		switch size {
		case 0:
			size = uint64(len(data))
		case 1:
			if len(data) < 16 {
				return false
			}
			size = binary.BigEndian.Uint64(data[8:16])
			header = 16
		}
		if size < uint64(header) || size > uint64(len(data)) {
			return false
		}
		switch string(data[4:8]) {
		case "ftyp":
			fileType = size >= uint64(header+8)
		case "mdat":
			media = media || size > uint64(header)
		case "moov":
			metadata = metadata || size > uint64(header)
		}
		data = data[size:]
	}
	return fileType && media && metadata
}

func completeMP3Frame(data []byte) bool {
	if bytes.HasPrefix(data, []byte("ID3")) {
		if len(data) < 10 || data[3] < 2 || data[3] > 4 {
			return false
		}
		tag := 0
		for _, b := range data[6:10] {
			if b&0x80 != 0 {
				return false
			}
			tag = tag<<7 | int(b)
		}
		if data[3] == 4 && data[5]&0x10 != 0 {
			tag += 10
		}
		if tag > len(data)-10 {
			return false
		}
		data = data[10+tag:]
	}
	if len(data) < 4 || data[0] != 0xff || data[1]&0xe0 != 0xe0 || data[1]&0x06 != 2 {
		return false
	}
	version := (data[1] >> 3) & 3
	rateIndex := (data[2] >> 2) & 3
	bitrateIndex := data[2] >> 4
	if version == 1 || rateIndex == 3 || bitrateIndex == 0 || bitrateIndex == 15 {
		return false
	}
	rates := [3]int{44100, 48000, 32000}
	rate := rates[rateIndex]
	bitrates := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	coefficient := 144
	if version != 3 {
		bitrates = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
		coefficient = 72
		rate /= 2
		if version == 0 {
			rate /= 2
		}
	}
	length := coefficient*bitrates[bitrateIndex]*1000/rate + int((data[2]>>1)&1)
	return length >= 4 && length <= len(data)
}

func isExplicitPCMType(contentType string) bool {
	switch contentType {
	case "audio/pcm", "audio/x-pcm", "audio/raw", "audio/l16":
		return true
	default:
		return false
	}
}

func validRawPCM(data []byte) bool {
	return len(data)%2 == 0 && !json.Valid(data) && !strings.HasPrefix(http.DetectContentType(data), "text/html")
}
