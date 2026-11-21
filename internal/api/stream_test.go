package api

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type fragmentReader struct{ fragments []string }

func (r *fragmentReader) Read(p []byte) (int, error) {
	if len(r.fragments) == 0 {
		return 0, io.EOF
	}
	text := r.fragments[0]
	n := copy(p, text)
	if n == len(text) {
		r.fragments = r.fragments[1:]
	} else {
		r.fragments[0] = text[n:]
	}
	return n, nil
}

func TestDefaultModelPreservesExtensionsAndStreamUsage(t *testing.T) {
	encoded, err := withDefaultModel([]byte(`{"messages":[{"role":"user","content":"hi"}],"temperature":0.2,"stream_options":{"include_usage":true}}`), "default")
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &object); err != nil || object["temperature"] == nil || object["stream_options"] == nil {
		t.Fatal("lost client extensions")
	}
	reader := &usageStreamReader{reader: &fragmentReader{[]string{"data: {\"us", "age\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\ndata: [DONE]\n\n"}}}
	if _, err := io.ReadAll(reader); err != nil {
		t.Fatal(err)
	}
	if !reader.reported || reader.usage.PromptTokens != 7 || reader.usage.CompletionTokens != 3 {
		t.Fatalf("usage=%+v", reader.usage)
	}
}
func TestStreamFlushesAndPreservesWireBytes(t *testing.T) {
	expected := "data: hello\n\ndata: [DONE]\n\n"
	recorder := httptest.NewRecorder()
	if err := forwardStream(recorder, &fragmentReader{[]string{"data: hello\n\n", "data: [DONE]\n\n"}}); err != nil {
		t.Fatal(err)
	}
	if !recorder.Flushed || recorder.Body.String() != expected {
		t.Fatalf("flushed=%v body=%q", recorder.Flushed, recorder.Body.String())
	}
}
func TestReadLimitedRejectsTruncationAndDecodeRejectsTrailingJSON(t *testing.T) {
	if _, err := readLimited(strings.NewReader("abcd"), 3); err == nil {
		t.Fatal("accepted oversized response")
	}
	if data, err := readLimited(strings.NewReader("abc"), 3); err != nil || string(data) != "abc" {
		t.Fatal("rejected exact response")
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", strings.NewReader(`{} {}`))
	var input map[string]any
	if decode(recorder, request, &input) {
		t.Fatal("accepted trailing JSON")
	}
}
