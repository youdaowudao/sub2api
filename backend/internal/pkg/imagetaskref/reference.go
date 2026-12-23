// Package imagetaskref parses the opt-in wire format of asynchronous image edits.
package imagetaskref

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"mime/multipart"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	Multipart = "multipart/vnd.usegoodai.task-image"
	JSON      = "application/vnd.usegoodai.task-image+json"
)

var (
	ErrInvalid      = errors.New("invalid image task reference")
	ErrTooLarge     = errors.New("restored image request exceeds the request body limit")
	ErrPartTooLarge = errors.New("restored image exceeds the multipart part limit")
)

// MediaType recognizes the two opt-in types, including malformed parameters so
// routing can reject those requests before ordinary handlers see them.
func MediaType(contentType string) string {
	name, _, _ := strings.Cut(contentType, ";")
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, Multipart) {
		return Multipart
	}
	if strings.EqualFold(name, JSON) {
		return JSON
	}
	return ""
}

func ValidContentType(header, kind string) bool {
	if kind == Multipart {
		return MultipartBoundary(header) != ""
	}
	mediaType, _, err := mime.ParseMediaType(header)
	return err == nil && mediaType == kind
}

// MultipartBoundary preserves the exact MIME boundary for all stages that read
// the reference form. Spaces are valid except at the end.
func MultipartBoundary(header string) string {
	mediaType, params, err := mime.ParseMediaType(header)
	if err != nil || mediaType != Multipart {
		return ""
	}
	boundary := params["boundary"]
	if err := (&multipart.Writer{}).SetBoundary(boundary); err != nil {
		return ""
	}
	return boundary
}

type Key struct {
	TaskID string `json:"task_id"`
	Index  int    `json:"index"`
}

type Reference struct {
	Key
	Digest    [sha256.Size]byte
	HasDigest bool
}

func parseReference(value gjson.Result) (Reference, bool) {
	var ref Reference
	if !value.IsObject() {
		return ref, false
	}
	const (
		taskID = 1 << iota
		index
		digest
	)
	var seen int
	valid := true
	value.ForEach(func(key, field gjson.Result) bool {
		var bit int
		switch key.String() {
		case "task_id":
			bit = taskID
			ref.TaskID = field.String()
			valid = field.Type == gjson.String && validTaskID(ref.TaskID)
		case "index":
			bit = index
			var err error
			ref.Index, err = strconv.Atoi(field.Raw)
			valid = field.Type == gjson.Number && err == nil && ref.Index >= 0 && strconv.Itoa(ref.Index) == field.Raw
		case "sha256":
			bit = digest
			ref.HasDigest = true
			text := field.String()
			if field.Type != gjson.String || len(text) != hex.EncodedLen(len(ref.Digest)) {
				valid = false
			} else {
				_, err := hex.Decode(ref.Digest[:], []byte(text))
				valid = err == nil
			}
		default:
			valid = false
		}
		if seen&bit != 0 {
			valid = false
		}
		seen |= bit
		return valid
	})
	return ref, valid && seen&(taskID|index) == taskID|index
}

func validTaskID(id string) bool {
	if !strings.HasPrefix(id, "imgtask_") || len(id) != len("imgtask_")+32 {
		return false
	}
	for _, digit := range id[len("imgtask_"):] {
		if !(digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f') {
			return false
		}
	}
	return true
}
