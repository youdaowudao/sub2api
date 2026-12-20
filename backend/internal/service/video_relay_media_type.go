package service

import (
	"bufio"
	"encoding/binary"
	"net/http"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// Check the first ftyp without consuming bytes from the returned stream.
// Complete replies cannot contain a provably truncated ftyp. A genuine
// partial Range may end within this box and retains the trusted MIME rule.
func checkVideoRelayMP4(reader *bufio.Reader, status int, length int64, declaredMP4 bool) bool {
	prefix, err := reader.Peek(12)
	if err != nil || string(prefix[4:8]) != "ftyp" {
		return false
	}
	size := uint64(binary.BigEndian.Uint32(prefix[:4]))
	header := 8
	if size == 1 {
		header = 16
		if status == http.StatusPartialContent && length < 24 {
			return declaredMP4
		}
		prefix, err = reader.Peek(24)
		if err != nil {
			return false
		}
		size = binary.BigEndian.Uint64(prefix[8:16])
	}
	if size < uint64(header+8) || (size-uint64(header))%4 != 0 {
		return false
	}
	if status == http.StatusOK && length >= 0 && size > uint64(length) {
		return false
	}
	completeTypeBox := size <= 4096 && (length < 0 || size <= uint64(length))
	if completeTypeBox {
		prefix, err = reader.Peek(int(size))
		if err != nil {
			return false
		}
	}
	if !completeTypeBox && !declaredMP4 {
		return false
	}
	return videoRelayMP4Prefix(prefix, header, completeTypeBox, declaredMP4)
}

func videoRelayMP4Prefix(prefix []byte, header int, complete, declared bool) bool {
	brandType := func(brand []byte) string {
		// Reuse the pinned container detector for major and compatible brands.
		var probe [16]byte
		probe[3] = 16
		copy(probe[4:8], "ftyp")
		copy(probe[8:12], brand)
		result := mimetype.Detect(probe[:]).String()
		if result == "application/octet-stream" && len(brand) == 4 &&
			string(brand[:3]) == "iso" && brand[3] >= '2' && brand[3] <= '9' {
			return "video/mp4"
		}
		return result
	}
	major := brandType(prefix[header : header+4])
	if strings.HasPrefix(major, "image/") || strings.HasPrefix(major, "audio/") {
		return false
	}
	isMP4 := major == "video/mp4"
	if complete {
		for offset := header + 8; offset+4 <= len(prefix); offset += 4 {
			typ := brandType(prefix[offset : offset+4])
			if strings.HasPrefix(typ, "image/") || strings.HasPrefix(typ, "audio/") {
				return false
			}
			isMP4 = isMP4 || typ == "video/mp4"
		}
	}
	// A previously trusted MP4 header plus an unknown brand continues to
	// work, provided the available bytes contain no contradictory evidence.
	return isMP4 || declared && !strings.HasPrefix(major, "video/")
}
