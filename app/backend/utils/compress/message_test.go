package compress

import (
	"bytes"
	"errors"
	"testing"
)

func TestMessageDecompressionLimits(t *testing.T) {
	payload := bytes.Repeat([]byte("Kafka message\n"), 160)
	for _, codec := range []struct {
		name   string
		encode func([]byte) ([]byte, error)
		decode func([]byte, int) ([]byte, error)
	}{
		{"gzip", Gzip, gzipDecompress},
		{"lz4", Lz4, lz4Decompress},
		{"snappy", Snappy, snappyDecompress},
		{"zstd", Zstd, zstdDecompress},
	} {
		t.Run(codec.name, func(t *testing.T) {
			packed, err := codec.encode(payload)
			if err != nil {
				t.Fatal(err)
			}
			for _, limit := range []int{len(payload), len(payload) + 1} {
				got, err := codec.decode(packed, limit)
				if err != nil || !bytes.Equal(got, payload) {
					t.Fatalf("valid payload with limit %d: decoded %d bytes, err=%v", limit, len(got), err)
				}
			}
			if got, err := codec.decode(packed, len(payload)-1); got != nil || !errors.Is(err, errDecompressedSizeLimit) {
				t.Fatalf("one byte over the limit: decoded %d bytes, err=%v", len(got), err)
			}
			if got, err := codec.decode(packed[:len(packed)-1], len(payload)); got != nil || err == nil {
				t.Fatalf("truncated input must not produce a partial message: decoded %d bytes, err=%v", len(got), err)
			}
		})
	}
}

func TestGzipLimitIncludesAllMembers(t *testing.T) {
	first, err := Gzip([]byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Gzip([]byte("second"))
	if err != nil {
		t.Fatal(err)
	}
	packed := append(first, second...)
	if got, err := gzipDecompress(packed, 11); string(got) != "firstsecond" || err != nil {
		t.Fatalf("concatenated gzip: decoded %q, err=%v", got, err)
	}
	if got, err := gzipDecompress(packed, 10); got != nil || !errors.Is(err, errDecompressedSizeLimit) {
		t.Fatalf("combined size exceeds the limit: decoded %d bytes, err=%v", len(got), err)
	}
}
