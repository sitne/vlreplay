package hudocr

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestNewCharsetAddsBlankAndSpace(t *testing.T) {
	charset, err := NewCharset([]string{"A", "B", "1"})
	if err != nil {
		t.Fatalf("NewCharset: %v", err)
	}
	if got, want := charset.Len(), 5; got != want {
		t.Fatalf("Len = %d, want %d", got, want)
	}
	if charset.chars[0] != "" {
		t.Fatalf("class 0 = %q, want the CTC blank", charset.chars[0])
	}
	if charset.chars[len(charset.chars)-1] != " " {
		t.Fatalf("last class = %q, want the PP-OCR space", charset.chars[len(charset.chars)-1])
	}
}

func TestNewCharsetRejectsInvalidLists(t *testing.T) {
	if _, err := NewCharset(nil); !errors.Is(err, ErrCharsetInvalid) {
		t.Fatalf("nil list error = %v, want ErrCharsetInvalid", err)
	}
	if _, err := NewCharset([]string{"A"}); !errors.Is(err, ErrCharsetInvalid) {
		t.Fatalf("one-entry list error = %v, want ErrCharsetInvalid", err)
	}
	if _, err := NewCharset([]string{"A", ""}); !errors.Is(err, ErrCharsetInvalid) {
		t.Fatalf("empty-entry list error = %v, want ErrCharsetInvalid", err)
	}
}

func TestLoadCharsetReadsModelMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.onnx")
	proto := testModelProto(t, map[string]string{"character": "A\nB\n1\n:,"}, 4096)
	if err := os.WriteFile(path, proto, 0o644); err != nil {
		t.Fatal(err)
	}
	charset, err := LoadCharset(path)
	if err != nil {
		t.Fatalf("LoadCharset: %v", err)
	}
	if got, want := charset.Len(), 6; got != want {
		t.Fatalf("Len = %d, want %d (blank + 4 chars + space)", got, want)
	}
	if charset.chars[1] != "A" || charset.chars[2] != "B" || charset.chars[3] != "1" {
		t.Fatalf("unexpected classes: %q", charset.chars)
	}
}

func TestLoadCharsetHandlesCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.onnx")
	proto := testModelProto(t, map[string]string{"character": "A\r\nB\r\n1\r\n"}, 0)
	if err := os.WriteFile(path, proto, 0o644); err != nil {
		t.Fatal(err)
	}
	charset, err := LoadCharset(path)
	if err != nil {
		t.Fatalf("LoadCharset: %v", err)
	}
	if got, want := charset.Len(), 5; got != want {
		t.Fatalf("Len = %d, want %d", got, want)
	}
	if charset.chars[1] != "A" || charset.chars[2] != "B" || charset.chars[3] != "1" {
		t.Fatalf("unexpected classes: %q", charset.chars)
	}
}

func TestLoadCharsetMissingMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.onnx")
	if err := os.WriteFile(path, testModelProto(t, nil, 128), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadCharset(path)
	if !errors.Is(err, ErrCharsetMissing) {
		t.Fatalf("error = %v, want ErrCharsetMissing", err)
	}
}

func TestLoadCharsetMalformedModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.onnx")
	if err := os.WriteFile(path, []byte{0x72, 0x05}, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadCharset(path)
	if err == nil || errors.Is(err, ErrCharsetMissing) {
		t.Fatalf("error = %v, want a parse error", err)
	}
}

func TestLoadCharsetMissingFile(t *testing.T) {
	_, err := LoadCharset(filepath.Join(t.TempDir(), "missing.onnx"))
	if err == nil {
		t.Fatal("LoadCharset on a missing file succeeded")
	}
}

func TestParseModelMetadataSkipsLargeFields(t *testing.T) {
	proto := testModelProto(t, map[string]string{"character": "A\nB", "other": "value"}, 64<<10)
	meta, err := parseModelMetadata(proto)
	if err != nil {
		t.Fatalf("parseModelMetadata: %v", err)
	}
	if meta["character"] != "A\nB" {
		t.Fatalf("character = %q", meta["character"])
	}
	if meta["other"] != "value" {
		t.Fatalf("other = %q", meta["other"])
	}
}

func TestParseModelMetadataRejectsTruncation(t *testing.T) {
	if _, err := parseModelMetadata([]byte{0x0f}); err == nil {
		t.Fatal("truncated varint was accepted")
	}
	if _, err := parseModelMetadata([]byte{0x0a, 0x05, 0x01}); err == nil {
		t.Fatal("length past the end of the buffer was accepted")
	}
}

// testModelProto builds a minimal ModelProto: an optional graph field followed
// by metadata_props entries. Keys are sorted so failures are reproducible.
func testModelProto(t testing.TB, meta map[string]string, graphBytes int) []byte {
	t.Helper()
	var proto []byte
	if graphBytes > 0 {
		proto = appendBytesField(proto, 7, make([]byte, graphBytes))
	}
	keys := make([]string, 0, len(meta))
	for key := range meta {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		var entry []byte
		entry = appendBytesField(entry, metadataFieldKey, []byte(key))
		entry = appendBytesField(entry, metadataFieldValue, []byte(meta[key]))
		proto = appendBytesField(proto, metadataFieldModelProto, entry)
	}
	return proto
}

func appendBytesField(dst []byte, field uint64, payload []byte) []byte {
	dst = appendUvarint(dst, field<<3|2)
	dst = appendUvarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func appendUvarint(dst []byte, value uint64) []byte {
	for value >= 0x80 {
		dst = append(dst, byte(value)|0x80)
		value >>= 7
	}
	return append(dst, byte(value))
}

func TestModelProtoHelperIsWellFormed(t *testing.T) {
	proto := testModelProto(t, map[string]string{"character": "x"}, 0)
	meta, err := parseModelMetadata(proto)
	if err != nil {
		t.Fatalf("parse own helper output: %v", err)
	}
	if strings.TrimSpace(meta["character"]) != "x" {
		t.Fatalf("character = %q", meta["character"])
	}
}
