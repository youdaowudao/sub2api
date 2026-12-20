package imagecontent

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectKnownOriginalFormats(t *testing.T) {
	for name, want := range map[string]string{
		"webp.webp": "image/webp", "bmp.bmp": "image/bmp", "ico.ico": "image/x-icon",
		"avif.avif": "image/avif", "avifsequence.avif": "image/avif",
		"tiff.tiff": "image/tiff", "jxl.jxl": "image/jxl",
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			f, err := Inspect(data)
			if err != nil || f.MIME != want {
				t.Fatalf("got %+v, %v, want %s", f, err, want)
			}
			if !IsExtension(f.Extension) {
				t.Fatal("missing extension")
			}
		})
	}
}
func TestInspectRejectsNonImagesAndTruncated(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("<html>error</html>"), []byte(`{"error":"denied"}`), []byte("\x89PNG\r\n\x1a\n"), []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")} {
		if _, err := Inspect(data); err == nil {
			t.Fatalf("accepted invalid image %q", data)
		}
	}
	for _, name := range []string{"avif.avif", "webp.webp", "bmp.bmp", "ico.ico"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Inspect(data[:len(data)/2]); err == nil {
			t.Fatalf("accepted truncated %s", name)
		}
	}
}

func TestImageExtensionsCoverDetectorFormats(t *testing.T) {
	for _, kind := range []string{
		"image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "image/bmp", "image/x-icon", "image/x-icns", "image/tiff", "image/jxl", "image/jp2", "image/jpx", "image/jpm", "image/jxs", "image/x-xpixmap", "image/bpg", "image/vnd.adobe.photoshop", "image/heic", "image/heif", "image/heic-sequence", "image/heif-sequence", "image/vnd.radiance", "image/avif",
	} {
		f, ok := ForMIME(kind)
		if !ok || !IsExtension(f.Extension) {
			t.Errorf("%s cannot be read or cleaned: %+v", kind, f)
		}
	}
	for _, ext := range []string{".db", ".json", ".txt", ".html", ".exe", ".foo"} {
		if IsExtension(ext) {
			t.Errorf("recognized unrelated file %s", ext)
		}
	}
}

func imageTestBox(kind string, payload []byte) []byte {
	out := make([]byte, 8, len(payload)+8)
	binary.BigEndian.PutUint32(out, uint32(len(payload)+8))
	copy(out[4:], kind)
	return append(out, payload...)
}

func TestImageBoxesRejectMissingActualImageEvidence(t *testing.T) {
	ftyp := imageTestBox("ftyp", []byte("avif\x00\x00\x00\x00avifmif1"))
	corruptMeta := append([]byte{0, 0, 0, 0}, imageTestBox("pitm", make([]byte, 6))...)
	corruptMeta = append(corruptMeta, imageTestBox("iinf", make([]byte, 9))...)
	corruptMeta = append(corruptMeta, imageTestBox("iloc", make([]byte, 9))...)
	fakeTrack := imageTestBox("moov", imageTestBox("trak", imageTestBox("mdia", []byte("x"))))
	for _, box := range [][]byte{imageTestBox("meta", corruptMeta), fakeTrack} {
		content := append(append([]byte(nil), ftyp...), box...)
		content = append(content, imageTestBox("mdat", []byte("x"))...)
		if _, err := Inspect(content); err == nil {
			t.Fatal("accepted container without real image item or track")
		}
	}
	data, err := os.ReadFile("testdata/avif.avif")
	if err != nil {
		t.Fatal(err)
	}
	copy(data[8:12], "mif1")
	if f, err := Inspect(data); err != nil || f.MIME != "image/avif" {
		t.Fatalf("compatible AVIF brand: %+v %v", f, err)
	}
}

func TestAVIFSequenceRequiresActualSampleTable(t *testing.T) {
	data, err := os.ReadFile("testdata/avifsequence.avif")
	if err != nil {
		t.Fatal(err)
	}
	// The real sequence remains recognizable from its actual track alone.
	copy(data[44:48], "free")
	if _, err := Inspect(data); err != nil {
		t.Fatalf("valid track: %v", err)
	}
	for _, offset := range []int{865, 1458, 913, 1506, 885, 1478} {
		copy(data[offset:offset+4], "free")
	}
	if _, err := Inspect(data); err == nil {
		t.Fatal("accepted AVIF sequence without actual sample table")
	}
	still, err := os.ReadFile("testdata/avif.avif")
	if err != nil {
		t.Fatal(err)
	}
	offset := bytes.Index(still, []byte("av01"))
	if offset < 0 {
		t.Fatal("fixture missing AV1 item")
	}
	copy(still[offset:offset+4], "junk")
	if _, err := Inspect(still); err == nil {
		t.Fatal("accepted AVIF with an invalid image item codec")
	}
}

func TestSVGRootRecognitionUsesBoundedMemory(t *testing.T) {
	svg := "<!--" + strings.Repeat("p", 10000) + "-->" + "<svg xmlns=\"http://www.w3.org/2000/svg\"><path/></svg>"
	for _, data := range []string{
		svg,
		"<svg xmlns=\"http://www.w3.org/2000/svg\" data-long=\"" + strings.Repeat("p", 6000) + "\"><path/></svg>",
		"<?xml version=\"1.0\"?>" + svg,
	} {
		if !DetectSVGRoot(strings.NewReader(data)) {
			t.Fatal("valid SVG root not detected")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(data))
		folded := encoded[:100] + strings.Repeat("\r\n", 6000) + encoded[100:]
		if f, ok := DetectBase64(folded); !ok || f.MIME != SVG {
			t.Fatalf("folded SVG root: %+v", f)
		}
	}
	for _, invalid := range []string{"<html>error</html>", "<!--" + strings.Repeat("p", 9000) + "--><html/>", "<!DOCTYPE svg><svg/>", "<svg xmlns=\"wrong\"/>", "<svgish/>"} {
		if DetectSVGRoot(strings.NewReader(invalid)) {
			t.Fatalf("accepted non-SVG root %q", invalid[:min(len(invalid), 30)])
		}
	}
}

func TestDerivedAVIFRequiresReachableCodedImage(t *testing.T) {
	makeItem := func(id uint16, kind string) []byte {
		item := []byte{2, 0, 0, 0}
		item = binary.BigEndian.AppendUint16(item, id)
		item = binary.BigEndian.AppendUint16(item, 0)
		item = append(item, kind...)
		return imageTestBox("infe", append(item, 0))
	}
	makeLocation := func(id uint16, offset uint32) []byte {
		item := binary.BigEndian.AppendUint16(nil, id)
		item = binary.BigEndian.AppendUint16(item, 1)
		item = binary.BigEndian.AppendUint16(item, 0)
		item = binary.BigEndian.AppendUint16(item, 1)
		item = binary.BigEndian.AppendUint32(item, offset)
		return binary.BigEndian.AppendUint32(item, 1)
	}
	makeRef := func(from, to uint16) []byte {
		data := binary.BigEndian.AppendUint16(nil, from)
		data = binary.BigEndian.AppendUint16(data, 1)
		return imageTestBox("dimg", binary.BigEndian.AppendUint16(data, to))
	}
	fixture := func(coded, cycle bool) []byte {
		count := uint16(2)
		if coded {
			count = 3
		}
		info := binary.BigEndian.AppendUint16([]byte{0, 0, 0, 0}, count)
		info = append(info, makeItem(1, "grid")...)
		info = append(info, makeItem(2, "grid")...)
		location := binary.BigEndian.AppendUint16([]byte{1, 0, 0, 0, 0x44, 0}, count)
		location = append(location, makeLocation(1, 0)...)
		location = append(location, makeLocation(2, 1)...)
		refs := append([]byte{0, 0, 0, 0}, makeRef(1, 2)...)
		if coded {
			info = append(info, makeItem(3, "av01")...)
			location = append(location, makeLocation(3, 2)...)
			refs = append(refs, makeRef(2, 3)...)
		} else if cycle {
			refs = append(refs, makeRef(2, 1)...)
		}
		metadata := append([]byte{0, 0, 0, 0}, imageTestBox("pitm", []byte{0, 0, 0, 0, 0, 1})...)
		metadata = append(metadata, imageTestBox("iinf", info)...)
		metadata = append(metadata, imageTestBox("iloc", location)...)
		metadata = append(metadata, imageTestBox("iref", refs)...)
		metadata = append(metadata, imageTestBox("idat", []byte{1, 2, 3})...)
		return append(imageTestBox("ftyp", []byte("avif\x00\x00\x00\x00avif")), imageTestBox("meta", metadata)...)
	}
	for _, cycle := range []bool{false, true} {
		if _, err := Inspect(fixture(false, cycle)); err == nil {
			t.Fatal("accepted derived graph with no coded image")
		}
	}
	if _, err := Inspect(fixture(true, false)); err != nil {
		t.Fatalf("nested graph with reachable AV1 payload: %v", err)
	}
	wantErr := errors.New("synthetic workspace exhausted")
	var requested int64
	if _, err := InspectWithWorkspace(fixture(true, false), func(size int64) error {
		requested += size
		return wantErr
	}); !errors.Is(err, wantErr) || requested <= 0 {
		t.Fatalf("graph workspace reservation: requested %d, err %v", requested, err)
	}
}

func TestImageLocationTableVisitsEachSelectedItemOnce(t *testing.T) {
	const count = 8192
	location := binary.BigEndian.AppendUint16([]byte{1, 0, 0, 0, 0x44, 0}, count)
	for i := 1; i <= count; i++ {
		location = binary.BigEndian.AppendUint16(location, uint16(i))
		location = binary.BigEndian.AppendUint16(location, 1) // idat offsets
		location = binary.BigEndian.AppendUint16(location, 0)
		location = binary.BigEndian.AppendUint16(location, 1)
		offset := uint32(2)
		if i == count {
			offset = 0
		}
		location = binary.BigEndian.AppendUint32(location, offset)
		location = binary.BigEndian.AppendUint32(location, 1)
	}
	visits := 0
	media := &imageMediaIndex{reserve: func(int64) bool { return true }}
	if !imageItemsHavePayload(media, []byte{1}, location, func(uint64) bool { visits++; return true }) || visits != count {
		t.Fatalf("selected location visits = %d (want %d)", visits, count)
	}
}
