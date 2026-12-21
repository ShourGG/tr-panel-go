package utils

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// endlessServer sends chunk every interval until the client goes away: with a
// short interval it is never idle long enough for an idle timeout.
func endlessServer(t *testing.T, chunk []byte, interval time.Duration) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		flusher := w.(http.Flusher)
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			flusher.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(interval):
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDownloadOnceGivesUpAtTheDeadlineOnATrickle(t *testing.T) {
	server := endlessServer(t, []byte{0x7f}, 10*time.Millisecond)
	output := filepath.Join(t.TempDir(), "download")

	start := time.Now()
	err := DownloadOnce(server.URL, output, DownloadLimits{IdleTimeout: time.Second, Deadline: 200 * time.Millisecond})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a download that never ends was accepted")
	}
	if !strings.Contains(err.Error(), "did not finish within 200ms") {
		t.Fatalf("error = %q, want it to name the deadline", err.Error())
	}
	// Generous: the point is that it ends at all, not how precisely.
	if elapsed > 10*time.Second {
		t.Fatalf("DownloadOnce returned after %s, want soon after the 200ms deadline", elapsed)
	}
}

func TestDownloadOnceRefusesABodyLargerThanMaxBytes(t *testing.T) {
	const maxBytes = 64 * 1024
	t.Run("declared length", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(maxBytes+1))
			_, _ = w.Write(bytes.Repeat([]byte{0x7f}, maxBytes+1))
		}))
		t.Cleanup(server.Close)
		output := filepath.Join(t.TempDir(), "download")

		err := DownloadOnce(server.URL, output, DownloadLimits{IdleTimeout: time.Second, MaxBytes: maxBytes})
		if err == nil || !strings.Contains(err.Error(), "exceeds the limit of 65536 bytes") {
			t.Fatalf("error = %v, want the declared size refused", err)
		}
		if _, statErr := os.Stat(output); !os.IsNotExist(statErr) {
			t.Fatalf("a download refused for its declared size wrote %s: %v", output, statErr)
		}
	})
	t.Run("endless body without a length", func(t *testing.T) {
		server := endlessServer(t, bytes.Repeat([]byte{0x7f}, 16*1024), time.Millisecond)
		output := filepath.Join(t.TempDir(), "download")

		err := DownloadOnce(server.URL, output, DownloadLimits{IdleTimeout: time.Second, Deadline: time.Minute, MaxBytes: maxBytes})
		if err == nil || !strings.Contains(err.Error(), "body exceeds the limit of 65536 bytes") {
			t.Fatalf("error = %v, want the body refused at the limit", err)
		}
		info, statErr := os.Stat(output)
		if statErr != nil {
			t.Fatalf("stat %s: %v", output, statErr)
		}
		if info.Size() > maxBytes {
			t.Fatalf("wrote %d bytes, more than the limit of %d", info.Size(), maxBytes)
		}
	})
}

func TestDownloadOnceWithinItsLimits(t *testing.T) {
	body := append([]byte("\x7fELF"), bytes.Repeat([]byte{0x01}, 4096)...)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	output := filepath.Join(t.TempDir(), "download")

	if err := DownloadOnce(server.URL, output, DownloadLimits{IdleTimeout: time.Second, Deadline: time.Minute, MaxBytes: int64(len(body))}); err != nil {
		t.Fatalf("DownloadOnce: %v", err)
	}
	got, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("downloaded %d bytes (%v), want the %d-byte body", len(got), err, len(body))
	}
}
