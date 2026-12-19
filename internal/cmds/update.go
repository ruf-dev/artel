package cmds

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const updateCacheTTL = 24 * time.Hour

var releasesAPI = "https://api.github.com/repos/ruf-dev/artel/releases/latest"

type releaseInfo struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

type updateCache struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
	URL       string    `json:"url"`
}

func updateCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".artel", "update_check.json")
}

// latestRelease returns the newest published release, consulting a 24h disk
// cache for passive update checks. SelfUpgrade must use fetchLatestRelease so
// an explicit upgrade never follows a stale cached tag.
func latestRelease() updateCache {
	path := updateCachePath()
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var c updateCache
			if json.Unmarshal(raw, &c) == nil && time.Since(c.CheckedAt) < updateCacheTTL && c.Latest != "" {
				return c
			}
		}
	}
	c, err := fetchLatestRelease()
	if err != nil {
		return updateCache{}
	}
	return c
}

func fetchLatestRelease() (updateCache, error) {
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequest(http.MethodGet, releasesAPI, nil)
	if err != nil {
		return updateCache{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "artel-cli")
	resp, err := client.Do(req)
	if err != nil {
		return updateCache{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return updateCache{}, fmt.Errorf("GET %s: %s", releasesAPI, resp.Status)
	}
	var rel releaseInfo
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil || rel.TagName == "" {
		return updateCache{}, fmt.Errorf("decode latest release response: %w", err)
	}

	c := updateCache{CheckedAt: time.Now(), Latest: rel.TagName, URL: rel.HTMLURL}
	if path := updateCachePath(); path != "" {
		if raw, err := json.Marshal(c); err == nil {
			_ = os.WriteFile(path, raw, 0o600)
		}
	}
	return c, nil
}

// versionNewer reports whether tag (like "v1.2.3") is strictly newer than
// current (same shape). Unparseable values compare false.
func versionNewer(tag, current string) bool {
	parse := func(v string) []int {
		parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
		out := make([]int, len(parts))
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil
			}
			out[i] = n
		}
		return out
	}
	a, b := parse(tag), parse(current)
	if a == nil || b == nil {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// MaybeWarnUpdate prints a one-line stderr notice when a newer release exists.
// It never fails: offline, cached, and dev builds are all silent.
func MaybeWarnUpdate() {
	if Version == "" || Version == "dev" {
		return
	}
	latest := latestRelease()
	if latest.Latest == "" || !versionNewer(latest.Latest, Version) {
		return
	}
	url := latest.URL
	if url == "" {
		url = "https://github.com/ruf-dev/artel/releases"
	}
	fmt.Fprintf(os.Stderr, "\x1b[33martel %s is available (you have %s) — upgrade with `artel self-upgrade`: %s\x1b[0m\n",
		latest.Latest, Version, url)
}

// SelfUpgrade downloads the latest release binary for this platform, verifies
// it against the release's checksums.txt, and replaces the running executable.
func SelfUpgrade(_ []string) error {
	latest, err := fetchLatestRelease()
	if err != nil {
		return fmt.Errorf("could not reach GitHub to check for releases (%w); try again later", err)
	}
	if Version != "" && Version != "dev" && !versionNewer(latest.Latest, Version) {
		fmt.Printf("artel %s is already up to date (latest: %s)\n", Version, latest.Latest)
		return nil
	}

	assetBase := fmt.Sprintf("artel_%s_%s_%s.tar.gz", strings.TrimPrefix(latest.Latest, "v"), runtime.GOOS, runtime.GOARCH)
	archiveURL := fmt.Sprintf("https://github.com/ruf-dev/artel/releases/download/%s/%s", latest.Latest, assetBase)
	checksumURL := fmt.Sprintf("https://github.com/ruf-dev/artel/releases/download/%s/checksums.txt", latest.Latest)

	client := &http.Client{Timeout: 60 * time.Second}
	download := func(url string) ([]byte, error) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "artel-cli")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
		}
		return io.ReadAll(resp.Body)
	}

	fmt.Printf("Downloading %s ...\n", archiveURL)
	archive, err := download(archiveURL)
	if err != nil {
		return fmt.Errorf("download release: %w", err)
	}
	checksums, err := download(checksumURL)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	want := ""
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == assetBase {
			want = fields[0]
			break
		}
	}
	if want == "" {
		return fmt.Errorf("checksums.txt has no entry for %s", assetBase)
	}
	sum := sha256.Sum256(archive)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, want) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", assetBase, got, want)
	}

	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer gz.Close()
	binary, err := extractBinary(tar.NewReader(gz))
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate running executable: %w", err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".artel-upgrade-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(binary); err != nil {
		tmp.Close()
		return fmt.Errorf("write new binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write new binary: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpName, 0o755); err != nil {
			return fmt.Errorf("chmod new binary: %w", err)
		}
	}
	if err := os.Rename(tmpName, exe); err != nil {
		if runtime.GOOS == "windows" {
			return fmt.Errorf("replace %s: %w (Windows cannot replace a running binary — rename the file manually)", exe, err)
		}
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	fmt.Printf("Upgraded artel %s -> %s (%s)\n", Version, latest.Latest, exe)
	return nil
}

// extractBinary pulls the "artel" member out of the release tarball.
func extractBinary(tr *tar.Reader) ([]byte, error) {
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("archive has no artel binary")
		}
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if filepath.Base(hdr.Name) != "artel" {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("read binary from archive: %w", err)
		}
		return data, nil
	}
}
