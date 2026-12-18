package ui

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// NewStateProxy returns a read-only proxy for the dashboard state endpoints.
// The caller supplies the base URL of another Alwayson UI; only the fixed
// endpoints registered in Handler can reach it.
func NewStateProxy(rawURL string) (http.Handler, error) {
	base, err := url.ParseRequestURI(strings.TrimSpace(rawURL))
	if err != nil || base.Scheme == "" || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("invalid source URL %q", rawURL)
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, fmt.Errorf("source URL must be a bare base URL")
	}
	return stateProxy{
		base: base,
		client: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type stateProxy struct {
	base   *url.URL
	client *http.Client
}

func (p stateProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !isMirroredStatePath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	target := *p.base
	target.Path = r.URL.Path
	target.RawPath = ""
	target.RawQuery = r.URL.RawQuery
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "could not create dashboard state request"})
		return
	}
	res, err := p.client.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "dashboard state source is unavailable"})
		return
	}
	defer res.Body.Close()
	copyResponseHeader(w.Header(), res.Header, "Content-Type")
	copyResponseHeader(w.Header(), res.Header, "Cache-Control")
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

func isMirroredStatePath(path string) bool {
	for _, allowed := range mirroredStatePaths {
		if path == allowed {
			return true
		}
	}
	return false
}

func copyResponseHeader(dst, src http.Header, key string) {
	for _, value := range src.Values(key) {
		dst.Add(key, value)
	}
}
