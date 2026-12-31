package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func newStubClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Client{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: srv.Client(),
	}
}

func TestGetFileReturnsFilePath(t *testing.T) {
	var gotPath string
	var gotBody map[string]interface{}
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"file_id":"abc","file_path":"photos/a.jpg"}}`))
	})

	resp, err := client.GetFile("abc")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Result.FilePath != "photos/a.jpg" || resp.Result.FileID != "abc" {
		t.Fatalf("unexpected result: %+v", resp.Result)
	}
	if gotPath != "/getFile" {
		t.Errorf("request path=%q want /getFile", gotPath)
	}
	if gotBody["file_id"] != "abc" {
		t.Errorf("request body file_id=%v want abc", gotBody["file_id"])
	}
}

func TestGetFileSurfacesAPIError(t *testing.T) {
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: invalid file_id"}`))
	})

	if _, err := client.GetFile("missing"); err == nil {
		t.Fatal("expected error for API failure")
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return fn(r)
}

func checkSafeError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("missing %q in %v", want, err)
	}
	var raw *url.Error
	if errors.As(err, &raw) {
		t.Error("request URL remains in error chain")
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if strings.Contains(e.Error(), "FIXTURE") || strings.Contains(e.Error(), "api.telegram.org") {
			t.Errorf("unsafe error: %v", e)
		}
	}
}

func TestTelegramTransportErrors(t *testing.T) {
	for _, download := range []bool{false, true} {
		method, path := "getFile", "/botFIXTURE_TOKEN/getFile"
		if download {
			method, path = "downloadFile", "/file/botFIXTURE_TOKEN/FIXTURE_PATH"
		}
		t.Run(method, func(t *testing.T) {
			client := New("FIXTURE_TOKEN")
			call := func() error {
				if download {
					_, err := client.DownloadFile("FIXTURE_PATH")
					return err
				}
				_, err := client.GetFile("FIXTURE_ID")
				return err
			}
			for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.New("FIXTURE_ERROR")} {
				client.httpClient.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path != path {
						t.Fatalf("unexpected path %s", r.URL.Path)
					}
					return nil, fmt.Errorf("FIXTURE_DETAIL: %w", cause)
				})
				err := call()
				checkSafeError(t, err, method+" transport")
				if errors.Is(err, cause) != (cause == context.Canceled || cause == context.DeadlineExceeded) {
					t.Errorf("wrong cause for %v", cause)
				}
			}
			client.httpClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(io.MultiReader(strings.NewReader("FIXTURE_PARTIAL"), failingReader{}))}, nil
			})
			checkSafeError(t, call(), method+" read")
		})
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("FIXTURE_READ") }

func TestTelegramTimeout(t *testing.T) {
	client := New("FIXTURE_TOKEN")
	client.httpClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return nil, os.ErrDeadlineExceeded
	})
	_, err := client.GetFile("file")
	checkSafeError(t, err, "getFile transport")
	if !os.IsTimeout(err) {
		t.Error("lost network timeout classification")
	}
}

func TestTelegramRequestErrors(t *testing.T) {
	client := New("FIXTURE_TOKEN%zz")
	checkSafeError(t, client.post("sendMessage", json.RawMessage("FIXTURE_JSON"), nil), "sendMessage encode")
	_, err := client.GetFile("file")
	checkSafeError(t, err, "getFile request")
	_, err = client.DownloadFile("FIXTURE_PATH")
	checkSafeError(t, err, "downloadFile request")
}

func TestTelegramResponseErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{502, "<html>FIXTURE_RAW</html>", "response (HTTP 502)"},
		{429, `{"ok":false,"error_code":429,"description":"FIXTURE_DESCRIPTION"}`, "api (HTTP 429, code 429)"},
		{200, `{"ok":false,"error_code":403,"description":"FIXTURE_DESCRIPTION"}`, "api (HTTP 200, code 403)"},
		{400, `{"ok":false,"error_code":987654321}`, "api (HTTP 400)"},
		{200, `{"ok":true,"result":{"message_id":987654321098765432109}}`, "result (HTTP 200)"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			_, err := client.SendMessage(42, "hello", "", 0, nil)
			checkSafeError(t, err, "sendMessage "+tc.want)
			if strings.Contains(fmt.Sprintf("%v %#v", err, err), "987654321") {
				t.Fatal("response value leaked")
			}
		})
	}
}

func TestTelegramPostKeepsAcknowledgedResult(t *testing.T) {
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7,"chat":{"id":42},"text":"hello"}}`)
	})
	msg, err := client.SendMessage(42, "hello", "", 0, nil)
	if err != nil || msg == nil || msg.MessageID != 7 || msg.Chat == nil || msg.Chat.ID != 42 || msg.Text != "hello" {
		t.Fatalf("unexpected send result: %+v, %v", msg, err)
	}
}

func TestTelegramDownloadStatus(t *testing.T) {
	client := New("FIXTURE_TOKEN")
	status := 404
	client.httpClient.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/file/botFIXTURE_TOKEN/photos/a.jpg" {
			t.Fatal("unexpected download request")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("FIXTURE_BYTES"))}, nil
	})
	data, err := client.DownloadFile("photos/a.jpg")
	checkSafeError(t, err, "downloadFile status (HTTP 404)")
	if data != nil {
		t.Error("returned error body as file")
	}
	status = 200
	data, err = client.DownloadFile("photos/a.jpg")
	if err != nil || string(data) != "FIXTURE_BYTES" {
		t.Fatalf("download after failure: %q, %v", data, err)
	}
}
