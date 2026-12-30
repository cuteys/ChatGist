package og

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsPrivateIP(t *testing.T) {
	private := []string{"127.0.0.1", "::1", "0.0.0.0", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1", "fe80::1",
		"100.64.0.1", "100.127.255.254", "255.255.255.255", "224.0.0.1", "ff02::1"}
	for _, raw := range private {
		if !isPrivateIP(net.ParseIP(raw)) {
			t.Errorf("isPrivateIP(%s)=false want true", raw)
		}
	}
	public := []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"}
	for _, raw := range public {
		if isPrivateIP(net.ParseIP(raw)) {
			t.Errorf("isPrivateIP(%s)=true want false", raw)
		}
	}
}

func TestIsPrivateHost(t *testing.T) {
	cases := map[string]bool{
		"localhost":   true,
		"127.0.0.1":   true,
		"::1":         true,
		"0.0.0.0":     true,
		"10.0.0.1":    true,
		"8.8.8.8":     false,
		"example.com": false,
	}
	for host, want := range cases {
		if got := isPrivateHost(host); got != want {
			t.Errorf("isPrivateHost(%q)=%v want %v", host, got, want)
		}
	}
}

func TestExtractOGInfoSkipsPrivateTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>内网页面</title><meta property="og:title" content="内网"></head><body></body></html>`))
	}))
	defer srv.Close()

	if got := ExtractOGInfo(srv.URL); got != srv.URL {
		t.Fatalf("private target parsed: %q", got)
	}
	if got := ExtractOGInfo("http://localhost:1/x"); got != "http://localhost:1/x" {
		t.Fatalf("localhost target parsed: %q", got)
	}
}

func TestHTTPClientBlocksPrivateDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	resp, err := newHTTPClient().Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("dial to loopback should be blocked")
	}
}

func TestResolvePublicIPsRejectsLoopback(t *testing.T) {
	if _, err := resolvePublicIPs(context.Background(), "127.0.0.1"); err == nil {
		t.Fatal("expected error for loopback host")
	}
}

// 解析到回环地址的域名必须被拦下，这里替换解析结果避免依赖外部 DNS
func TestExtractOGInfoBlocksHostnameResolvingToLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>内网页面</title></head><body></body></html>`))
	}))
	defer srv.Close()

	original := lookupIPAddr
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	t.Cleanup(func() { lookupIPAddr = original })

	target := strings.Replace(srv.URL, "127.0.0.1", "internal.example", 1)
	if got := ExtractOGInfo(target); got != target {
		t.Fatalf("hostname resolving to loopback was fetched: %q", got)
	}
}
