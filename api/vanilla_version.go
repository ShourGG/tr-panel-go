package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	vanillaCatalogURL                = "https://terraria.org/api/get/dedicated-servers-names"
	vanillaCatalogBodyLimit          = 64 * 1024
	vanillaCatalogTTL                = 15 * time.Minute
	vanillaCatalogRetry              = time.Minute
	vanillaUpdateNotAvailableMessage = "没有比已确认的当前原版服务端更新的版本"
)

var supportedVanillaVersionCodes = []string{
	"1462", "1461",
	"1458", "1457", "1456", "1455", "1454", "1453", "1452", "1451", "1450",
	"1449", "1448", "1447", "1446", "1445", "1444",
}

var (
	vanillaArchivePattern = regexp.MustCompile("^terraria-server-([0-9]{4})[.]zip$")
	vanillaVersionPattern = regexp.MustCompile("^[0-9]+([.][0-9]+){3}$")
	vanillaCatalogHTTP    = &http.Client{
		Timeout: 2500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	vanillaCatalog = &vanillaCatalogCache{
		now: time.Now,
		fetch: func(ctx context.Context) (string, error) {
			return fetchVanillaCatalog(ctx, vanillaCatalogHTTP)
		},
	}
)

type vanillaCatalogSnapshot struct {
	versions []VanillaVersionOption
	source   string
}

func (catalog vanillaCatalogSnapshot) resolve(code string) (VanillaVersionOption, bool) {
	code = strings.TrimSpace(code)
	for _, option := range catalog.versions {
		if (code == "" && option.Recommended) || option.Code == code || option.Version == code {
			return option, true
		}
	}
	return VanillaVersionOption{}, false
}

type vanillaCatalogCache struct {
	mu         sync.Mutex
	fetch      func(context.Context) (string, error)
	now        func() time.Time
	snapshot   vanillaCatalogSnapshot
	nextFetch  time.Time
	refreshing chan struct{}
}

func (cache *vanillaCatalogCache) current(ctx context.Context) vanillaCatalogSnapshot {
	cache.mu.Lock()
	if cache.now().Before(cache.nextFetch) {
		result := cache.snapshot
		cache.mu.Unlock()
		return result
	}
	if cache.refreshing != nil {
		if cache.snapshot.source == "official" || cache.snapshot.source == "cached" {
			result := cache.snapshot
			result.source = "cached"
			cache.mu.Unlock()
			return result
		}
		done := cache.refreshing
		cache.mu.Unlock()
		select {
		case <-done:
			cache.mu.Lock()
			defer cache.mu.Unlock()
			return cache.snapshot
		case <-ctx.Done():
			return buildVanillaCatalog("", "fallback")
		}
	}

	cache.refreshing = make(chan struct{})
	cache.mu.Unlock()
	// The shared refresh is bounded by the HTTP client timeout, independently
	// of any individual request that asked for this catalog.
	code, err := cache.fetch(context.WithoutCancel(ctx))
	cache.mu.Lock()
	defer cache.mu.Unlock()
	switch {
	case err == nil && code != "":
		cache.snapshot = buildVanillaCatalog(code, "official")
		cache.nextFetch = cache.now().Add(vanillaCatalogTTL)
	case cache.snapshot.source == "official" || cache.snapshot.source == "cached":
		cache.snapshot.source = "cached"
		cache.nextFetch = cache.now().Add(vanillaCatalogRetry)
	default:
		cache.snapshot = buildVanillaCatalog("", "fallback")
		cache.nextFetch = cache.now().Add(vanillaCatalogRetry)
	}
	close(cache.refreshing)
	cache.refreshing = nil
	return cache.snapshot
}

func fetchVanillaCatalog(ctx context.Context, client *http.Client) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, vanillaCatalogURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Terraria dedicated server catalog returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, vanillaCatalogBodyLimit+1))
	if err != nil {
		return "", err
	}
	if len(body) > vanillaCatalogBodyLimit {
		return "", fmt.Errorf("Terraria dedicated server catalog exceeds %d bytes", vanillaCatalogBodyLimit)
	}

	var filenames []string
	if err := json.Unmarshal(body, &filenames); err != nil {
		return "", fmt.Errorf("invalid Terraria dedicated server catalog: %w", err)
	}
	// The official download page uses index 0 for PC and index 1 for mobile.
	if len(filenames) > 0 {
		if match := vanillaArchivePattern.FindStringSubmatch(filenames[0]); match != nil {
			return match[1], nil
		}
	}
	return "", fmt.Errorf("Terraria dedicated server catalog has no recognized PC version")
}

func buildVanillaCatalog(officialCode, source string) vanillaCatalogSnapshot {
	recommended := officialCode
	if recommended == "" {
		recommended = supportedVanillaVersionCodes[0]
	}
	codes := make([]string, 0, len(supportedVanillaVersionCodes)+1)
	codes = append(codes, recommended)
	for _, code := range supportedVanillaVersionCodes {
		if code != recommended {
			codes = append(codes, code)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(codes)))
	versions := make([]VanillaVersionOption, 0, len(codes))
	for _, code := range codes {
		versions = append(versions, VanillaVersionOption{
			Code:        code,
			Version:     fmt.Sprintf("%c.%c.%c.%c", code[0], code[1], code[2], code[3]),
			DownloadURL: "https://terraria.org/api/download/pc-dedicated-server/terraria-server-" + code + ".zip",
			Recommended: code == recommended,
		})
	}
	return vanillaCatalogSnapshot{versions: versions, source: source}
}

func isVanillaUpdateAvailable(installedVersion, latestVersion string) bool {
	// A manual installation without trustworthy version metadata might already
	// be newer than the catalog, so require a known older version to update.
	return vanillaVersionPattern.MatchString(installedVersion) &&
		isGameUpdateAvailable(installedVersion, latestVersion)
}
