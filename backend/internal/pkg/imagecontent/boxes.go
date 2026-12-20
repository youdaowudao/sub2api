package imagecontent

import (
	"bytes"
	"encoding/binary"
	"sort"
)

// boxHeader reads an ISO BMFF top-level or child box with bounded offsets.
func boxHeader(data []byte) (kind string, header, size int, ok bool) {
	if len(data) < 8 {
		return "", 0, 0, false
	}
	n := uint64(binary.BigEndian.Uint32(data[:4]))
	header = 8
	switch n {
	case 0:
		n = uint64(len(data))
	case 1:
		if len(data) < 16 {
			return "", 0, 0, false
		}
		header = 16
		n = binary.BigEndian.Uint64(data[8:16])
	}
	if n < uint64(header) || n > uint64(len(data)) {
		return "", 0, 0, false
	}
	return string(data[4:8]), header, int(n), true
}

func hasAVIFBrand(data []byte) bool {
	kind, header, size, ok := boxHeader(data)
	if !ok || kind != "ftyp" || size < header+8 {
		return false
	}
	brand := func(b []byte) bool {
		return bytes.Equal(b, []byte("avif")) || bytes.Equal(b, []byte("avis"))
	}
	if brand(data[header : header+4]) {
		return true
	}
	for i := header + 8; i+4 <= size; i += 4 {
		if brand(data[i : i+4]) {
			return true
		}
	}
	return false
}

func visitBoxes(data []byte, visit func(string, []byte)) bool {
	for len(data) != 0 {
		kind, header, size, ok := boxHeader(data)
		if !ok {
			return false
		}
		visit(kind, data[header:size])
		data = data[size:]
	}
	return true
}

// findBox returns a box payload after checking its containing box boundaries.
func findBox(data []byte, name string) []byte {
	var found []byte
	if !visitBoxes(data, func(kind string, body []byte) {
		if kind == name && found == nil {
			found = body
		}
	}) {
		return nil
	}
	return found
}

func validImageBoxes(data []byte, mimeType string, reserve func(int64) bool) bool {
	media := &imageMediaIndex{file: data, reserve: reserve}
	avif := mimeType == "image/avif"
	sequence := mimeType == "image/heic-sequence" || mimeType == "image/heif-sequence"
	var fileType, payload, metadata, track bool
	wellFormed := visitBoxes(data, func(kind string, body []byte) {
		switch kind {
		case "ftyp":
			fileType = len(body) >= 8
			sequence = sequence || fileType && string(body[:4]) == "avis"
		case "mdat":
			payload = payload || len(body) > 0
		case "meta":
			metadata = metadata || validImageMetadata(media, body, avif)
		case "moov":
			track = track || validImageTrack(media, body, avif)
		}
	})
	return wellFormed && fileType && (track && payload || !sequence && metadata)
}

// takeUint reads one of the variable-width, big-endian ISO BMFF fields.
func takeUint(data *[]byte, width int) (uint64, bool) {
	if width < 0 || width > 8 || len(*data) < width {
		return 0, false
	}
	var value uint64
	for _, b := range (*data)[:width] {
		value = value<<8 | uint64(b)
	}
	*data = (*data)[width:]
	return value, true
}

func validImageMetadata(media *imageMediaIndex, metadata []byte, avif bool) bool {
	if len(metadata) < 4 {
		return false
	}
	boxes := metadata[4:]
	primaryBox := findBox(boxes, "pitm")
	if len(primaryBox) < 6 || primaryBox[0] > 1 {
		return false
	}
	width := 2
	if primaryBox[0] == 1 {
		width = 4
	}
	field := primaryBox[4:]
	primary, ok := takeUint(&field, width)
	if !ok || primary == 0 {
		return false
	}
	info := findBox(boxes, "iinf")
	location := findBox(boxes, "iloc")
	inline := findBox(boxes, "idat")
	itemType := imageItemType(info, primary)
	if !imageItemCodec(itemType, avif) {
		return false
	}
	hasPayload := imageItemsHavePayload(media, inline, location, func(id uint64) bool { return id == primary })
	// Derived AVIF image items must identify embedded coded image data.
	// Identity items can have no extent of their own.
	switch itemType {
	case "iden", "grid", "iovl":
		return (itemType == "iden" || hasPayload) &&
			imageDerivedItemHasPayload(media, inline, location, info, findBox(boxes, "iref"), primary, avif)
	default:
		return hasPayload
	}
}

// AVIF's registered coded image item is AV1. The registered derived image
// items are shared with HEIF. Other HEIF coding types are not enumerated;
// their image metadata and embedded data provide the container evidence.
func imageItemCodec(kind string, avif bool) bool {
	if !avif {
		return kind != ""
	}
	switch kind {
	case "av01", "grid", "iovl", "iden":
		return true
	default:
		return false
	}
}

func imageItemType(info []byte, target uint64) string {
	var selected string
	if !visitImageItemTypes(info, func(id uint64, kind string) {
		if id == target {
			selected = kind
		}
	}) {
		return ""
	}
	return selected
}

func visitImageItemTypes(info []byte, visit func(uint64, string)) bool {
	if len(info) < 6 {
		return false
	}
	countWidth := 2
	if info[0] != 0 {
		countWidth = 4
	}
	children := info[4:]
	count, ok := takeUint(&children, countWidth)
	if !ok || count == 0 {
		return false
	}
	var seen uint64
	valid := visitBoxes(children, func(name string, entry []byte) {
		if name != "infe" || len(entry) < 8 {
			return
		}
		seen++
		fields := entry[4:]
		idWidth := 2
		if entry[0] == 3 {
			idWidth = 4
		}
		id, ok := takeUint(&fields, idWidth)
		if !ok || len(fields) < 2 {
			return
		}
		fields = fields[2:]
		if entry[0] < 2 {
			_, content, present := bytes.Cut(fields, []byte{0})
			if present && bytes.HasPrefix(content, []byte("image/")) {
				visit(id, "mime")
			}
			return
		}
		if entry[0] > 3 || len(fields) < 5 {
			return
		}
		typ := string(fields[:4])
		if typ == "Exif" || typ == "uri " || bytes.Equal(fields[:4], []byte{0, 0, 0, 0}) {
			return
		}
		if typ == "mime" {
			_, content, present := bytes.Cut(fields[4:], []byte{0})
			if !present || !bytes.HasPrefix(content, []byte("image/")) {
				return
			}
		}
		visit(id, typ)
	})
	return valid && seen == count
}

// imageItemHasPayload requires a location for the selected item and at least
// one nonempty extent within the embedded image payload, without decoding it.
func imageItemsHavePayload(media *imageMediaIndex, inline, location []byte, selected func(uint64) bool) bool {
	file := media.file
	if len(location) < 8 || location[0] > 2 {
		return false
	}
	version := location[0]
	offsetWidth, lengthWidth := int(location[4]>>4), int(location[4]&15)
	baseWidth, indexWidth := int(location[5]>>4), int(location[5]&15)
	if version == 0 {
		indexWidth = 0
	}
	fields := location[6:]
	idWidth := 2
	if version == 2 {
		idWidth = 4
	}
	count, ok := takeUint(&fields, idWidth)
	if !ok || count == 0 {
		return false
	}
	for range count {
		id, idOK := takeUint(&fields, idWidth)
		var method uint64
		if version != 0 {
			method, ok = takeUint(&fields, 2)
			if !ok {
				return false
			}
			method &= 15
		}
		reference, referenceOK := takeUint(&fields, 2)
		base, baseOK := takeUint(&fields, baseWidth)
		extents, extentOK := takeUint(&fields, 2)
		if !idOK || !referenceOK || !baseOK || !extentOK {
			return false
		}
		extentWidth := indexWidth + offsetWidth + lengthWidth
		if extentWidth != 0 && extents > uint64(len(fields)/extentWidth) {
			return false
		}
		if !selected(id) || reference != 0 {
			fields = fields[int(extents)*extentWidth:]
			continue
		}
		if extentWidth == 0 && extents > 1 {
			extents = 1
		}
		matched, valid := false, true
		for range extents {
			_, indexOK := takeUint(&fields, indexWidth)
			offset, offsetOK := takeUint(&fields, offsetWidth)
			length, lengthOK := takeUint(&fields, lengthWidth)
			if !indexOK || !offsetOK || !lengthOK {
				return false
			}
			start := base + offset
			if start < base {
				valid = false
				continue
			}
			switch method {
			case 0:
				if !validImageExtent(uint64(len(file)), start, length, lengthWidth) {
					valid = false
					continue
				}
				if !matched {
					matched = media.contains(start, length, lengthWidth)
				}
				// ftyp is container identification, never an image item.
				_, _, firstSize, firstOK := boxHeader(file)
				if firstOK && string(file[4:8]) == "ftyp" && start < uint64(firstSize) {
					valid = false
				}
			case 1:
				if !validImageExtent(uint64(len(inline)), start, length, lengthWidth) {
					valid = false
					continue
				}
				matched = true
			}
		}
		if matched && valid {
			return true
		}
	}
	return false
}

func validImageExtent(size, offset, length uint64, lengthWidth int) bool {
	return offset < size && length <= size-offset && (length > 0 || lengthWidth == 0)
}

type imagePayloadRange struct{ start, end uint64 }

// Index file-relative payload ranges once, only if an embedded item or
// sequence needs them. Reserve the actual index size before allocation.
type imageMediaIndex struct {
	file        []byte
	reserve     func(int64) bool
	ranges      []imagePayloadRange
	initialized bool
	usable      bool
}

func (m *imageMediaIndex) scan(visit func(imagePayloadRange)) bool {
	file := m.file
	position := uint64(0)
	for len(file) != 0 {
		kind, header, size, ok := boxHeader(file)
		if !ok {
			return false
		}
		if kind == "mdat" && size > header {
			visit(imagePayloadRange{position + uint64(header), position + uint64(size)})
		}
		position += uint64(size)
		file = file[size:]
	}
	return true
}
func (m *imageMediaIndex) contains(offset, length uint64, lengthWidth int) bool {
	if !m.initialized {
		m.initialized = true
		count := 0
		if !m.scan(func(imagePayloadRange) { count++ }) || count == 0 || !m.reserve(int64(count)*16) {
			return false
		}
		m.ranges = make([]imagePayloadRange, 0, count)
		m.usable = m.scan(func(span imagePayloadRange) { m.ranges = append(m.ranges, span) })
	}
	if !m.usable {
		return false
	}
	i := sort.Search(len(m.ranges), func(i int) bool { return m.ranges[i].end > offset })
	if i == len(m.ranges) || offset < m.ranges[i].start {
		return false
	}
	span := m.ranges[i]
	return validImageExtent(span.end-span.start, offset-span.start, length, lengthWidth)
}

// Follow the derived image reference graph until it reaches a coded image
// payload. Retain slices into the already read metadata, and visit each item
// once so a nested graph or cycle cannot cause repeated recursive traversal.
func imageDerivedItemHasPayload(media *imageMediaIndex, inline, location, info, references []byte, primary uint64, avif bool) bool {
	if len(references) < 4 || references[0] > 1 {
		return false
	}
	width := 2
	if references[0] == 1 {
		width = 4
	}
	// The item/reference records are already in the original. Account for
	// map entries, slice views and the traversal queue from actual metadata.
	if !media.reserve((int64(len(info)) + int64(len(references))) * 8) {
		return false
	}
	types := make(map[uint64]string)
	if !visitImageItemTypes(info, func(id uint64, kind string) { types[id] = kind }) {
		return false
	}
	links := make(map[uint64][][]byte)
	if !visitBoxes(references[4:], func(kind string, fields []byte) {
		if kind != "dimg" {
			return
		}
		from, ok := takeUint(&fields, width)
		count, countOK := takeUint(&fields, 2)
		if !ok || !countOK || count == 0 || count > uint64(len(fields)/width) {
			return
		}
		links[from] = append(links[from], fields[:int(count)*width])
	}) {
		return false
	}
	seen := map[uint64]bool{primary: true}
	coded := make(map[uint64]bool)
	pending := []uint64{primary}
	for len(pending) != 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		kind := types[current]
		if !imageItemCodec(kind, avif) {
			continue
		}
		switch kind {
		case "iden", "grid", "iovl":
			for _, fields := range links[current] {
				for len(fields) != 0 {
					next, _ := takeUint(&fields, width)
					if !seen[next] && types[next] != "" {
						seen[next] = true
						pending = append(pending, next)
					}
				}
			}
		default:
			coded[current] = true
		}
	}
	return len(coded) != 0 && imageItemsHavePayload(media, inline, location, func(id uint64) bool { return coded[id] })
}

func validImageTrack(mediaIndex *imageMediaIndex, movie []byte, avif bool) bool {
	found := false
	valid := visitBoxes(movie, func(kind string, content []byte) {
		if kind != "trak" || found {
			return
		}
		media := findBox(content, "mdia")
		handler := findBox(media, "hdlr")
		if len(handler) < 12 || string(handler[8:12]) != "pict" && string(handler[8:12]) != "vide" {
			return
		}
		table := findBox(findBox(media, "minf"), "stbl")
		description := findBox(table, "stsd")
		chunkMap := findBox(table, "stsc")
		if len(description) < 8 || len(chunkMap) < 20 || binary.BigEndian.Uint32(chunkMap[4:8]) == 0 ||
			binary.BigEndian.Uint32(chunkMap[8:12]) != 1 || binary.BigEndian.Uint32(chunkMap[12:16]) == 0 {
			return
		}
		descriptionIndex := binary.BigEndian.Uint32(chunkMap[16:20])
		if descriptionIndex == 0 || descriptionIndex > binary.BigEndian.Uint32(description[4:8]) {
			return
		}
		var index uint32
		var entryValid bool
		validEntries := visitBoxes(description[8:], func(codec string, entry []byte) {
			index++
			if index == descriptionIndex && (!avif || codec == "av01") && len(entry) >= 78 &&
				binary.BigEndian.Uint16(entry[24:26]) != 0 && binary.BigEndian.Uint16(entry[26:28]) != 0 {
				entryValid = true
			}
		})
		if !validEntries || !entryValid {
			return
		}
		offset, offsetOK := firstImageSampleOffset(table)
		size, sizeOK := firstImageSampleSize(table)
		found = offsetOK && sizeOK && mediaIndex.contains(offset, size, 4)
	})
	return valid && found
}

func firstImageSampleOffset(table []byte) (uint64, bool) {
	offsets := findBox(table, "stco")
	width := 4
	if offsets == nil {
		offsets = findBox(table, "co64")
		width = 8
	}
	if len(offsets) < 8 {
		return 0, false
	}
	count := uint64(binary.BigEndian.Uint32(offsets[4:8]))
	fields := offsets[8:]
	if count == 0 || count > uint64(len(fields)/width) {
		return 0, false
	}
	return takeUint(&fields, width)
}

func firstImageSampleSize(table []byte) (uint64, bool) {
	sizes := findBox(table, "stsz")
	if sizes != nil {
		if len(sizes) < 12 {
			return 0, false
		}
		value := uint64(binary.BigEndian.Uint32(sizes[4:8]))
		count := uint64(binary.BigEndian.Uint32(sizes[8:12]))
		if count == 0 {
			return 0, false
		}
		if value != 0 {
			return value, true
		}
		if count > uint64((len(sizes)-12)/4) {
			return 0, false
		}
		value = uint64(binary.BigEndian.Uint32(sizes[12:16]))
		return value, value > 0
	}
	// Compact sample sizes are also legal in ISO BMFF sample tables.
	sizes = findBox(table, "stz2")
	if len(sizes) < 13 {
		return 0, false
	}
	count := uint64(binary.BigEndian.Uint32(sizes[8:12]))
	width := uint64(sizes[7])
	if count == 0 || (width != 4 && width != 8 && width != 16) || count*width > uint64(len(sizes)-12)*8 {
		return 0, false
	}
	var value uint64
	switch width {
	case 4:
		value = uint64(sizes[12] >> 4)
	case 8:
		value = uint64(sizes[12])
	case 16:
		value = uint64(binary.BigEndian.Uint16(sizes[12:14]))
	}
	return value, value > 0
}
