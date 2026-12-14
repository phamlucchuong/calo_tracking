package telegram

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubServer dựng fake Chat Completions trả về đúng chuỗi responses đã cho.
func stubServer(t *testing.T, bodies []string) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls-1 < len(bodies) {
			_, _ = fmt.Fprint(w, bodies[calls-1])
			return
		}
		_, _ = fmt.Fprint(w, bodies[len(bodies)-1])
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

const lengthCutoffBody = `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"length","message":{"role":"assistant","content":null}}]}`

// Model reasoning đôi khi đốt hết budget cho reasoning mã hoá rồi dừng ở
// finish_reason=length với content=null (tái hiện thật với model reasoning).
// Client phải retry 1 lần với budget gấp đôi thay vì báo rỗng ngay.
func TestDecideRetriesWhenLengthCutoff(t *testing.T) {
	srv, calls := stubServer(t, []string{
		lengthCutoffBody,
		`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{\"scope\":\"in_scope\",\"tool\":\"chat\",\"reply\":\"ok mày\"}"}}]}`,
	})
	asst := NewOpencodeAssistant(srv.URL, "test-key", "test-model")
	dec, err := asst.Decide(context.Background(), "tg:1", "xin chào")
	if err != nil {
		t.Fatalf("decide must succeed after retry: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("expected 1 retry (2 calls), got %d", *calls)
	}
	if dec.Reply != "ok mày" {
		t.Fatalf("unexpected reply: %+v", dec)
	}
}

// Hết retry mà vẫn rỗng: lỗi phải nêu finish_reason + snippet để chat dev
// đọc được nguyên nhân thay vì mỗi chữ "trả về rỗng".
func TestDecideEmptyReportsFinishReason(t *testing.T) {
	srv, calls := stubServer(t, []string{lengthCutoffBody})
	asst := NewOpencodeAssistant(srv.URL, "test-key", "test-model")
	_, err := asst.Decide(context.Background(), "tg:1", "xin chào")
	if err == nil {
		t.Fatal("persistent empty must error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "length") {
		t.Fatalf("error must mention finish_reason, got: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("expected 2 attempts, got %d", *calls)
	}
}

// content_filter thì retry cũng vô ích: chỉ gọi 1 lần rồi báo lỗi ngay.
func TestCompleteNoRetryOnContentFilter(t *testing.T) {
	body := `{"choices":[{"finish_reason":"content_filter","message":{"role":"assistant","content":null}}]}`
	srv, calls := stubServer(t, []string{body})
	asst := NewOpencodeAssistant(srv.URL, "test-key", "test-model")
	_, err := asst.Answer(context.Background(), "tg:1", "xin chào")
	if err == nil {
		t.Fatal("content_filter must error")
	}
	if !strings.Contains(err.Error(), "content_filter") {
		t.Fatalf("error must mention content_filter, got: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("content_filter must not retry, got %d calls", *calls)
	}
}

func TestContentTextNestedValue(t *testing.T) {
	got := contentText([]any{
		map[string]any{"type": "output_text", "text": map[string]any{"value": "chào mày"}},
	})
	if got != "chào mày" {
		t.Fatalf("nested text.value must be extracted, got %q", got)
	}
	got = contentText([]any{map[string]any{"type": "text", "text": "ok"}})
	if got != "ok" {
		t.Fatalf("plain text part must be extracted, got %q", got)
	}
	if contentText(nil) != "" {
		t.Fatal("null content must map to empty string")
	}
}
