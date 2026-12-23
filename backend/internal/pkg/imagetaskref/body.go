package imagetaskref

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/tidwall/gjson"
)

// Plan holds offsets into the original body and one entry per distinct source.
// The caller releases its parsing scope after the restored body is produced.
type Plan struct {
	body        []byte
	contentType string
	boundary    string
	sources     []Reference
	copies      []int64
	positions   []position
	byKey       map[Key]int
	plainBytes  int64
}

type position struct {
	slot       int
	part       int
	start, end int
}

type Image struct {
	Data      []byte
	MIME      string
	Extension string
}

func Parse(ctx context.Context, contentType string, body []byte) (*Plan, error) {
	p := &Plan{body: body, byKey: make(map[Key]int)}
	var err error
	switch MediaType(contentType) {
	case Multipart:
		err = p.parseMultipart(ctx, contentType)
	case JSON:
		err = p.parseJSON(ctx)
	default:
		err = ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if len(p.sources) == 0 {
		return nil, ErrInvalid
	}
	p.byKey = nil
	return p, nil
}

func (p *Plan) Sources() []Reference { return p.sources }

func (p *Plan) add(ctx context.Context, source Reference, at position) error {
	// Cover slice growth, map entry and the task identifier before retaining it.
	if err := httputil.ReserveRequestBodyMemory(ctx, 512); err != nil {
		return err
	}
	slot, exists := p.byKey[source.Key]
	if exists {
		current := &p.sources[slot]
		if source.HasDigest {
			if current.HasDigest && current.Digest != source.Digest {
				return ErrInvalid
			}
			current.Digest, current.HasDigest = source.Digest, true
		}
	} else {
		slot = len(p.sources)
		source.TaskID = strings.Clone(source.TaskID)
		p.byKey[source.Key] = slot
		p.sources = append(p.sources, source)
		p.copies = append(p.copies, 0)
	}
	at.slot = slot
	p.positions = append(p.positions, at)
	p.copies[slot]++
	return nil
}

func (p *Plan) parseMultipart(ctx context.Context, contentType string) error {
	release, err := p.reserveMultipartWorkspace(ctx)
	if err != nil {
		return err
	}
	defer release()
	p.boundary = MultipartBoundary(contentType)
	if p.boundary == "" {
		return ErrInvalid
	}
	reader := multipart.NewReader(bytes.NewReader(p.body), p.boundary)
	for index := 0; ; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrInvalid
		}
		isReference := false
		for _, field := range part.Header.Values("Content-Type") {
			isReference = isReference || MediaType(field) != ""
		}
		if !isReference {
			size, err := io.Copy(io.Discard, part)
			if err != nil {
				return ErrInvalid
			}
			p.plainBytes += size
			continue
		}
		if err := p.parseReferencePart(ctx, part, index); err != nil {
			return err
		}
	}
}

func (p *Plan) parseReferencePart(ctx context.Context, part *multipart.Part, index int) error {
	dispositions := part.Header.Values("Content-Disposition")
	contentTypes := part.Header.Values("Content-Type")
	if len(part.Header) != 2 || len(dispositions) != 1 || len(contentTypes) != 1 || !ValidContentType(contentTypes[0], JSON) {
		return ErrInvalid
	}
	disposition, params, err := mime.ParseMediaType(dispositions[0])
	_, hasFilename := params["filename"]
	if err != nil || disposition != "form-data" || hasFilename || !imageField(params["name"]) {
		return ErrInvalid
	}
	scope, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	raw, err := httputil.ReadBoundedBodyWithMemoryBudget(scope, part, -1, int64(len(p.body)))
	if err != nil {
		return err
	}
	if !gjson.ValidBytes(raw) {
		return ErrInvalid
	}
	if err := httputil.ReserveRequestBodyMemory(scope, 2*int64(len(raw))); err != nil {
		return err
	}
	ref, ok := parseReference(gjson.ParseBytes(raw))
	if !ok {
		return ErrInvalid
	}
	return p.add(ctx, ref, position{part: index})
}

func imageField(name string) bool {
	if name == "image" || name == "image[]" {
		return true
	}
	digits, ok := strings.CutPrefix(name, "image[")
	if !ok || !strings.HasSuffix(digits, "]") || len(digits) <= 1 {
		return false
	}
	for _, digit := range digits[:len(digits)-1] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (p *Plan) parseJSON(ctx context.Context) error {
	if !gjson.ValidBytes(p.body) {
		return ErrInvalid
	}
	scope, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	if err := httputil.ReserveRequestBodyMemory(scope, 2*int64(len(p.body))); err != nil {
		return err
	}
	p.contentType = "application/json"
	p.plainBytes = int64(len(p.body))
	root := gjson.ParseBytes(p.body)
	if !root.IsObject() {
		return ErrInvalid
	}
	var err error
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "contents":
			if !value.IsArray() {
				err = ErrInvalid
				return false
			}
			value.ForEach(func(_, content gjson.Result) bool {
				if !content.IsObject() {
					err = ErrInvalid
					return false
				}
				err = p.parseGeminiContent(ctx, content, true)
				return err == nil
			})
		case "systemInstruction", "system_instruction":
			if value.IsObject() {
				err = p.parseGeminiContent(ctx, value, false)
			}
		case "taskImage", "task_image":
			err = ErrInvalid
		}
		return err == nil
	})
	return err
}

func (p *Plan) parseGeminiContent(ctx context.Context, content gjson.Result, allowReference bool) error {
	var err error
	content.ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "parts":
			if !value.IsArray() {
				if allowReference {
					err = ErrInvalid
				}
				return err == nil
			}
			value.ForEach(func(_, part gjson.Result) bool {
				err = p.parseGeminiPart(ctx, part, allowReference)
				return err == nil
			})
		case "taskImage", "task_image":
			err = ErrInvalid
		}
		return err == nil
	})
	return err
}

func (p *Plan) parseGeminiPart(ctx context.Context, part gjson.Result, allowReference bool) error {
	if !part.IsObject() {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var replacement position
	var source Reference
	hasImage, hasContent, invalid := false, false, false
	part.ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "taskImage":
			if hasImage || !allowReference {
				invalid = true
				return false
			}
			hasImage = true
			var valid bool
			source, valid = parseReference(value)
			replacement = position{start: key.Index, end: value.Index + len(value.Raw)}
			invalid = !valid
		case "task_image":
			invalid = true
		case "text", "inlineData", "inline_data", "fileData", "file_data", "functionCall", "function_call",
			"functionResponse", "function_response", "executableCode", "executable_code", "codeExecutionResult", "code_execution_result":
			hasContent = true
		}
		return !invalid
	})
	if invalid || hasImage && hasContent {
		return ErrInvalid
	}
	if !hasImage {
		return nil
	}
	p.plainBytes -= int64(replacement.end - replacement.start)
	return p.add(ctx, source, replacement)
}

// Materialize charges the restored body's exact allocation to owner, leaving
// the source buffers on ctx's temporary scope. load is called at most once per
// source and is given a hard bound before it starts reading bytes.
func (p *Plan) Materialize(ctx, owner context.Context, bodyLimit, partLimit int64, load func(context.Context, int, int64) (Image, error)) ([]byte, string, error) {
	remaining := bodyLimit - p.plainBytes
	images := make([]Image, len(p.sources))
	for slot, copies := range p.copies {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		limit := remaining / copies
		if p.contentType == "application/json" {
			limit = limit / 4 * 3
		}
		limitedByPart := partLimit > 0 && partLimit < limit
		if limitedByPart {
			limit = partLimit
		}
		if limit <= 0 {
			return nil, "", ErrTooLarge
		}
		image, err := load(ctx, slot, limit)
		if err != nil {
			var maxBytes *http.MaxBytesError
			if errors.As(err, &maxBytes) {
				if limitedByPart {
					return nil, "", ErrPartTooLarge
				}
				return nil, "", ErrTooLarge
			}
			return nil, "", err
		}
		images[slot] = image
		size := int64(len(image.Data))
		if size > limit {
			return nil, "", ErrTooLarge
		}
		if p.contentType == "application/json" {
			size = (size + 2) / 3 * 4
		}
		remaining -= size * copies
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	boundary := ""
	if p.boundary != "" {
		boundary = multipart.NewWriter(io.Discard).Boundary()
		p.contentType = mime.FormatMediaType("multipart/form-data", map[string]string{"boundary": boundary})
	}
	size := &boundedCount{limit: bodyLimit}
	if err := p.write(ctx, size, images, boundary); err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if err := httputil.ReserveRequestBodyMemory(owner, size.n); err != nil {
		return nil, "", err
	}
	body := make([]byte, int(size.n))
	out := &fixedBuffer{data: body}
	if err := p.write(ctx, out, images, boundary); err != nil {
		httputil.ReleaseRequestBodyMemory(owner, size.n)
		return nil, "", err
	}
	if out.n != len(body) {
		httputil.ReleaseRequestBodyMemory(owner, size.n)
		return nil, "", io.ErrShortWrite
	}
	return body, p.contentType, nil
}

func (p *Plan) write(ctx context.Context, out io.Writer, images []Image, boundary string) error {
	if p.boundary != "" {
		return p.writeMultipart(ctx, out, images, boundary)
	}
	end := 0
	for _, item := range p.positions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := out.Write(p.body[end:item.start]); err != nil {
			return err
		}
		image := images[item.slot]
		if _, err := fmt.Fprintf(out, `"inlineData":{"mimeType":%q,"data":"`, image.MIME); err != nil {
			return err
		}
		if counter, ok := out.(*boundedCount); ok {
			if err := counter.add((int64(len(image.Data)) + 2) / 3 * 4); err != nil {
				return err
			}
		} else {
			encoder := base64.NewEncoder(base64.StdEncoding, out)
			if _, err := encoder.Write(image.Data); err != nil {
				return err
			}
			if err := encoder.Close(); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(out, `"}`); err != nil {
			return err
		}
		end = item.end
	}
	_, err := out.Write(p.body[end:])
	return err
}

func (p *Plan) writeMultipart(ctx context.Context, out io.Writer, images []Image, boundary string) error {
	release, err := p.reserveMultipartWorkspace(ctx)
	if err != nil {
		return err
	}
	defer release()
	writer := multipart.NewWriter(out)
	if err := writer.SetBoundary(boundary); err != nil {
		return err
	}
	reader := multipart.NewReader(bytes.NewReader(p.body), p.boundary)
	ref := 0
	for index := 0; ; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return writer.Close()
		}
		if err != nil {
			return err
		}
		headers := part.Header
		var data io.Reader = part
		if ref < len(p.positions) && p.positions[ref].part == index {
			image := images[p.positions[ref].slot]
			headers = make(textproto.MIMEHeader, 2)
			headers.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{
				"name": part.FormName(), "filename": fmt.Sprintf("reference-%d%s", ref, image.Extension),
			}))
			headers.Set("Content-Type", image.MIME)
			data = bytes.NewReader(image.Data)
			ref++
		}
		dst, err := writer.CreatePart(headers)
		if err != nil {
			return err
		}
		if _, err := io.Copy(dst, data); err != nil {
			return err
		}
	}
}

// multipart.Reader streams file data, but buffers MIME headers. The
// standard library caps each part's headers at 10 MiB. Allow for its map and
// the writer's serialized header copy, both scoped to the current pass.
func (p *Plan) reserveMultipartWorkspace(ctx context.Context) (func(), error) {
	scope, release := httputil.WithRequestBodyMemoryScope(ctx)
	const copyBuffer = 32 << 10
	workspace := 4*min(int64(len(p.body)), 10<<20) + copyBuffer
	if err := httputil.ReserveRequestBodyMemory(scope, workspace); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

type boundedCount struct{ n, limit int64 }

func (b *boundedCount) add(n int64) error {
	if n < 0 || n > b.limit-b.n {
		return ErrTooLarge
	}
	b.n += n
	return nil
}

func (b *boundedCount) Write(data []byte) (int, error) {
	if err := b.add(int64(len(data))); err != nil {
		return 0, err
	}
	return len(data), nil
}

type fixedBuffer struct {
	data []byte
	n    int
}

func (b *fixedBuffer) Write(data []byte) (int, error) {
	n := copy(b.data[b.n:], data)
	b.n += n
	if n != len(data) {
		return n, io.ErrShortWrite
	}
	return n, nil
}
