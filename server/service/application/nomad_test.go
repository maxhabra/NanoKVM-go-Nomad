package application

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const stableNomad = `{"tag_name":"v0.2.7-nomad.12","prerelease":false,"draft":false,"body":"NanoKVM Go+ offline update for firmware v1.0.10.\r\n\r\nChanges","assets":[{"browser_download_url":"https://example.invalid/bundle.tar.gz"}]}`

func TestNomadReleaseMetadata(t *testing.T) {
	release, err := parseNomadRelease([]byte(stableNomad))
	if err != nil || *release != (nomadRelease{Version: "0.2.7", Build: 12, Firmware: "v1.0.10"}) {
		t.Fatalf("release = %+v, err = %v", release, err)
	}
	unknown, err := parseNomadRelease([]byte(strings.Replace(stableNomad, "NanoKVM Go+", "Fixes for", 1)))
	if err != nil || unknown.Firmware != "" {
		t.Fatalf("inferred a requirement from prose: %+v, %v", unknown, err)
	}
	for _, invalid := range []string{
		strings.Replace(stableNomad, "draft\":false", "draft\":true", 1),
		strings.Replace(stableNomad, "prerelease\":false", "prerelease\":true", 1),
		strings.Replace(stableNomad, "nomad.12", "nomad.12-beta", 1),
		strings.Replace(stableNomad, "nomad.12", "nomad.01", 1),
		strings.Replace(stableNomad, "0.2.7", "0.02.7", 1),
		`{"tag_name":"v0.2.7-nomad.3"}`, "invalid",
	} {
		if _, err := parseNomadRelease([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestNomadCheckOnlyReadsReleaseMetadata(t *testing.T) {
	calls := 0
	cache := nomadReleaseCache{transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.String() != nomadLatestURL {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		}
		if _, ok := req.Context().Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		switch calls {
		case 1:
			redirect := latestHTTPResponse(req, 302, http.NoBody)
			redirect.Header = http.Header{"Location": {"https://example.invalid/archive.tar.gz"}}
			return redirect, nil
		case 2:
			return latestHTTPResponse(req, 200, io.NopCloser(strings.NewReader(stableNomad+strings.Repeat(" ", 256<<10)))), nil
		case 3:
			return latestHTTPResponse(req, 200, io.NopCloser(strings.NewReader(stableNomad))), nil
		default:
			return latestHTTPResponse(req, 403, http.NoBody), nil
		}
	})}
	for i := 0; i < 2; i++ {
		if _, err := cache.latest(context.Background()); err == nil {
			t.Fatal("accepted redirect or oversized metadata")
		}
	}
	for i := 0; i < 2; i++ {
		if release, err := cache.latest(context.Background()); err != nil || release.Build != 12 {
			t.Fatalf("metadata unavailable: %+v, %v", release, err)
		}
	}
	if calls != 3 {
		t.Fatalf("got %d requests including cache hit", calls)
	}
	cache.expires = time.Now().Add(-time.Second)
	if release, err := cache.latest(context.Background()); err == nil || release != nil {
		t.Fatal("served stale release after failed refresh")
	}
}
