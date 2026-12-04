package hudocr

import (
	"errors"
	"fmt"
	"os"
)

const (
	// metadataFieldModelProto is ModelProto.metadata_props in onnx.proto
	// (repeated StringStringEntryProto metadata_props = 14).
	metadataFieldModelProto = 14

	// metadataFieldKey and metadataFieldValue are the fields of
	// StringStringEntryProto.
	metadataFieldKey   = 1
	metadataFieldValue = 2

	// metadataKeyCharacter is the key PaddleOCR/RapidOCR models use for the
	// newline-separated recognition dictionary.
	metadataKeyCharacter = "character"

	// maxMetadataValueBytes caps one metadata value. PP-OCRv4's character list
	// is about 26 KiB.
	maxMetadataValueBytes = 1 << 20
)

// readModelMetadata returns ModelProto.metadata_props as a map. Only the
// top-level fields are walked: the huge graph field is skipped by length, so
// the model is never decoded or validated beyond its protobuf framing.
func readModelMetadata(path string) (map[string]string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("hudocr: stat model %s: %w", path, err)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("hudocr: model %s is a directory", path)
	}
	if st.Size() > maxModelBytes {
		return nil, fmt.Errorf("hudocr: model %s is %d bytes, larger than the %d-byte limit", path, st.Size(), int64(maxModelBytes))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("hudocr: read model %s: %w", path, err)
	}
	meta, err := parseModelMetadata(data)
	if err != nil {
		return nil, fmt.Errorf("hudocr: parse model metadata %s: %w", path, err)
	}
	return meta, nil
}

// parseModelMetadata walks a ModelProto's top-level protobuf fields and
// collects metadata_props entries. Length-delimited fields other than
// metadata_props (notably graph) are skipped without being parsed.
func parseModelMetadata(data []byte) (map[string]string, error) {
	meta := make(map[string]string)
	for len(data) > 0 {
		tag, n, err := consumeUvarint(data)
		if err != nil {
			return nil, fmt.Errorf("read field tag: %w", err)
		}
		data = data[n:]

		field := tag >> 3
		wireType := tag & 7
		if field == 0 {
			return nil, errors.New("field number 0 is invalid")
		}
		switch wireType {
		case 0: // varint
			_, n, err := consumeUvarint(data)
			if err != nil {
				return nil, fmt.Errorf("field %d: %w", field, err)
			}
			data = data[n:]
		case 1: // fixed64
			if len(data) < 8 {
				return nil, fmt.Errorf("field %d: truncated fixed64", field)
			}
			data = data[8:]
		case 2: // length-delimited
			size, n, err := consumeUvarint(data)
			if err != nil {
				return nil, fmt.Errorf("field %d: %w", field, err)
			}
			data = data[n:]
			if size > uint64(len(data)) {
				return nil, fmt.Errorf("field %d: length %d exceeds %d remaining bytes", field, size, len(data))
			}
			chunk := data[:int(size)]
			data = data[int(size):]
			if field == metadataFieldModelProto {
				key, value, err := parseStringStringEntry(chunk)
				if err != nil {
					return nil, fmt.Errorf("metadata_props: %w", err)
				}
				if key != "" {
					meta[key] = value
				}
			}
		case 5: // fixed32
			if len(data) < 4 {
				return nil, fmt.Errorf("field %d: truncated fixed32", field)
			}
			data = data[4:]
		default:
			return nil, fmt.Errorf("field %d: unsupported wire type %d", field, wireType)
		}
	}
	return meta, nil
}

// parseStringStringEntry decodes one StringStringEntryProto.
func parseStringStringEntry(entry []byte) (string, string, error) {
	var key, value string
	for len(entry) > 0 {
		tag, n, err := consumeUvarint(entry)
		if err != nil {
			return "", "", fmt.Errorf("read field tag: %w", err)
		}
		entry = entry[n:]

		field := tag >> 3
		if tag&7 != 2 {
			return "", "", fmt.Errorf("field %d has wire type %d, want length-delimited", field, tag&7)
		}
		size, n, err := consumeUvarint(entry)
		if err != nil {
			return "", "", fmt.Errorf("field %d: %w", field, err)
		}
		entry = entry[n:]
		if size > uint64(len(entry)) || size > maxMetadataValueBytes {
			return "", "", fmt.Errorf("field %d: length %d is invalid", field, size)
		}
		chunk := entry[:int(size)]
		entry = entry[int(size):]

		switch field {
		case metadataFieldKey:
			key = string(chunk)
		case metadataFieldValue:
			value = string(chunk)
		}
	}
	return key, value, nil
}

// consumeUvarint decodes a base-128 varint and returns the value and the number
// of bytes consumed. It rejects values that do not fit in 64 bits.
func consumeUvarint(data []byte) (uint64, int, error) {
	var value uint64
	for i := 0; i < len(data) && i < 10; i++ {
		b := data[i]
		if i == 9 && b > 1 {
			return 0, 0, errors.New("varint overflows 64 bits")
		}
		value |= uint64(b&0x7f) << (7 * uint(i))
		if b < 0x80 {
			return value, i + 1, nil
		}
	}
	return 0, 0, errors.New("truncated varint")
}
