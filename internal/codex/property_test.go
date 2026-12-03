package codex

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestWithModelRejectsNullJSON(t *testing.T) {
	if _, err := withModel([]byte("null"), "gpt-5"); err == nil {
		t.Fatalf("withModel(null) succeeded, want error")
	}
	if _, err := withModel([]byte("[]"), "gpt-5"); err == nil {
		t.Fatalf("withModel([]) succeeded, want error")
	}
}

func TestForVendorProperties(t *testing.T) {
	clean := []byte(`{"model":"p/m","input":[{"type":"message","content":"hi"}]}`)
	if got := forVendor(clean); !bytes.Equal(got, clean) {
		t.Fatalf("clean body modified: got=%s want=%s", got, clean)
	}

	dirty := []byte(`{
		"model":"p/m",
		"stream_options":{"reasoning_summary_delivery":"auto","include_usage":true},
		"input":[
			{"type":"configuration_update","data":1},
			{"type":"message","content":"hi","internal_chat_message_metadata_passthrough":{"a":1},"encrypted_function_args":"enc"}
		]
	}`)
	once := forVendor(dirty)
	twice := forVendor(once)
	if !bytes.Equal(once, twice) {
		t.Fatalf("forVendor not idempotent:\nonce:  %s\ntwice: %s", once, twice)
	}
	for _, forbidden := range [][]byte{
		[]byte(`"internal_chat_message_metadata_passthrough"`),
		[]byte(`"encrypted_function_args"`),
		[]byte(`"reasoning_summary_delivery"`),
		[]byte(`"configuration_update"`),
	} {
		if bytes.Contains(once, forbidden) {
			t.Errorf("forVendor leaked %s in %s", forbidden, once)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(once, &parsed); err != nil {
		t.Fatalf("forVendor produced invalid JSON: %v", err)
	}
	so, ok := parsed["stream_options"].(map[string]any)
	if !ok || so["include_usage"] != true {
		t.Fatalf("forVendor dropped non-OpenAI stream_options field: %v", parsed["stream_options"])
	}
}

func TestReadBodyEncodingRoundTripAndRestore(t *testing.T) {
	payload := []byte(`{"model":"openai/gpt-5","input":[{"type":"message","content":"hello"}]}`)

	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write(payload)
	_ = gz.Close()

	var zstdBuf bytes.Buffer
	zw, _ := zstd.NewWriter(&zstdBuf)
	_, _ = zw.Write(payload)
	_ = zw.Close()

	cases := []struct {
		enc string
		raw []byte
	}{
		{"", payload},
		{"identity", payload},
		{"gzip", gzBuf.Bytes()},
		{"zstd", zstdBuf.Bytes()},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(tc.raw))
		if tc.enc != "" {
			req.Header.Set("Content-Encoding", tc.enc)
		}
		raw, decoded, err := readBody(req)
		if err != nil {
			t.Fatalf("enc=%q readBody: %v", tc.enc, err)
		}
		if !bytes.Equal(raw, tc.raw) {
			t.Fatalf("enc=%q raw mismatch", tc.enc)
		}
		if !bytes.Equal(decoded, payload) {
			t.Fatalf("enc=%q decoded mismatch: %s", tc.enc, decoded)
		}
		restored, _ := io.ReadAll(req.Body)
		if !bytes.Equal(restored, tc.raw) {
			t.Fatalf("enc=%q body not restored", tc.enc)
		}
	}
}
