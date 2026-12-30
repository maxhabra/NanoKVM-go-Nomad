package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"NanoKVM-Server/proto"

	"github.com/gin-gonic/gin"
)

const nomadLatestURL = "https://api.github.com/repos/maxhabra/NanoKVM-go-Nomad/releases/latest"

var (
	nomadTag = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)-nomad\.([1-9][0-9]*)$`)
	// Only accept an explicit requirement in the release header, never a
	// version mentioned in the changelog or upgrade instructions.
	nomadFirmware = regexp.MustCompile(`(?i)^(?:NanoKVM[- ]Go\+ (?:Nomad )?offline update for firmware |(?:compatible )?firmware: *)v?([0-9]+\.[0-9]+\.[0-9]+)\.?$`)
)

type nomadRelease struct {
	Version  string `json:"version"`
	Build    uint64 `json:"build"`
	Firmware string `json:"firmware,omitempty"`
}

func parseNomadRelease(body []byte) (*nomadRelease, error) {
	var metadata struct {
		Tag        string `json:"tag_name"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
		Body       string `json:"body"`
	}
	if err := json.Unmarshal(body, &metadata); err != nil {
		return nil, err
	}
	tag := nomadTag.FindStringSubmatch(metadata.Tag)
	if metadata.Draft == nil || *metadata.Draft || metadata.Prerelease == nil || *metadata.Prerelease ||
		tag == nil || validateLatestVersion(tag[1]) != nil {
		return nil, errors.New("expected a stable Nomad release")
	}
	build, err := strconv.ParseUint(tag[2], 10, 32)
	if err != nil {
		return nil, err
	}
	release := &nomadRelease{Version: tag[1], Build: build}
	header, _, _ := strings.Cut(strings.TrimSpace(metadata.Body), "\n")
	if match := nomadFirmware.FindStringSubmatch(strings.TrimSpace(header)); match != nil && validateLatestVersion(match[1]) == nil {
		release.Firmware = "v" + match[1]
	}
	return release, nil
}

// Share a successful lookup across dashboard sessions and the settings panel.
// This client only reads GitHub metadata. Never follow links to release assets.
type nomadReleaseCache struct {
	mu        sync.Mutex
	release   *nomadRelease
	expires   time.Time
	transport http.RoundTripper
}

func (cache *nomadReleaseCache) latest(ctx context.Context) (*nomadRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if time.Now().Before(cache.expires) {
		return cache.release, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nomadLatestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "NanoKVM-Go-Nomad")
	client := http.Client{
		Transport:     cache.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("Nomad release unavailable")
	}
	const limit = 256 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("invalid Nomad release metadata")
	}
	release, err := parseNomadRelease(body)
	if err != nil {
		return nil, err
	}
	cache.release = release
	cache.expires = time.Now().Add(5 * time.Minute)
	return release, nil
}

func (s *Service) GetNomadRelease(c *gin.Context) {
	var rsp proto.Response
	release, err := s.nomad.latest(c.Request.Context())
	if err != nil {
		rsp.ErrRsp(c, -1, "failed to get latest Nomad release")
		return
	}
	rsp.OkRspWithData(c, release)
}
