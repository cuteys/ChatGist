package telegram

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
