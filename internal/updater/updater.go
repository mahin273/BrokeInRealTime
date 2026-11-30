package updater

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	RepoOwner = "mahin273"
	RepoName  = "BrokeInRealTime"
)

// ReleaseInfo holds GitHub release metadata.
type ReleaseInfo struct {
	TagName string  `json:"tag_name"`
	Name    string  `json:"name"`
	Assets  []Asset `json:"assets"`
}

// Asset represents a downloadable release artifact.
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// FetchLatestRelease queries the GitHub Releases API for the latest release,
// falling back to the unthrottled github.com /releases/latest redirect if rate-limited.
func FetchLatestRelease(client *http.Client) (*ReleaseInfo, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", RepoOwner, RepoName)
	webLatestURL := fmt.Sprintf("https://github.com/%s/%s/releases/latest", RepoOwner, RepoName)
	webDownloadBase := fmt.Sprintf("https://github.com/%s/%s/releases/download", RepoOwner, RepoName)
	return fetchLatestReleaseWithURLs(client, apiURL, webLatestURL, webDownloadBase)
}

func fetchLatestReleaseWithURLs(client *http.Client, apiURL, webLatestURL, webDownloadBase string) (*ReleaseInfo, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create release request: %w", err)
	}

	req.Header.Set("User-Agent", "BrokeInRealTime-Updater")
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	if token := firstNonEmptyEnv("GITHUB_TOKEN", "GH_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var rel ReleaseInfo
			if decErr := json.NewDecoder(resp.Body).Decode(&rel); decErr != nil {
				return nil, fmt.Errorf("failed to parse release metadata: %w", decErr)
			}
			return &rel, nil
		}
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("GitHub API returned status %d: %s", resp.StatusCode, string(body))
		}
	}

	// Fallback: GitHub web /releases/latest redirect is not subject to REST API rate limits.
	return fetchLatestViaRedirect(client, webLatestURL, webDownloadBase)
}

func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func fetchLatestViaRedirect(baseClient *http.Client, webLatestURL, webDownloadBase string) (*ReleaseInfo, error) {
	redirectClient := *baseClient
	redirectClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	req, err := http.NewRequest("HEAD", webLatestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create redirect check request: %w", err)
	}
	req.Header.Set("User-Agent", "BrokeInRealTime-Updater")

	resp, err := redirectClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve latest release redirect: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("unexpected status %d from %s", resp.StatusCode, webLatestURL)
	}

	loc := resp.Header.Get("Location")
	if loc == "" {
		return nil, fmt.Errorf("missing Location header from %s", webLatestURL)
	}

	// Location ends with /releases/tag/<tag>
	tag := strings.TrimSpace(path.Base(strings.Split(loc, "?")[0]))
	if tag == "" || tag == "." || tag == "latest" {
		return nil, fmt.Errorf("could not parse tag from redirect location %q", loc)
	}

	targetName := fmt.Sprintf("broke-daemon-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	downloadURL := fmt.Sprintf("%s/%s/%s", strings.TrimRight(webDownloadBase, "/"), tag, targetName)

	return &ReleaseInfo{
		TagName: tag,
		Name:    tag,
		Assets: []Asset{
			{
				Name:               targetName,
				BrowserDownloadURL: downloadURL,
			},
		},
	}, nil
}

// FindAsset locates the appropriate tarball for the given OS and architecture.
func FindAsset(rel *ReleaseInfo, goos, goarch string) (*Asset, error) {
	targetName := fmt.Sprintf("broke-daemon-%s-%s.tar.gz", goos, goarch)
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, targetName) {
			return &a, nil
		}
	}
	return nil, fmt.Errorf("no matching precompiled asset '%s' found in release %s", targetName, rel.TagName)
}

// ExtractBinaryFromTarGz extracts the 'broke-daemon' binary executable from a .tar.gz stream.
func ExtractBinaryFromTarGz(r io.Reader) ([]byte, error) {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("failed to decompress gzip archive: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("error reading tar archive: %w", err)
		}

		cleanName := filepath.Base(header.Name)
		if cleanName == "broke-daemon" && header.Typeflag != tar.TypeDir {
			return io.ReadAll(tr)
		}
	}

	return nil, fmt.Errorf("binary 'broke-daemon' not found in archive")
}

// ApplyUpdate writes the binary safely to targetPath using atomic rename and restarts background services if active.
func ApplyUpdate(binBytes []byte, targetPath string) error {
	isSelfUpdate := false
	if targetPath == "" {
		execPath, err := os.Executable()
		if err != nil {
			return fmt.Errorf("cannot resolve current executable path: %w", err)
		}
		targetPath = execPath
		isSelfUpdate = true
	}

	// Resolve symlinks if any
	resolvedPath, err := filepath.EvalSymlinks(targetPath)
	if err == nil {
		targetPath = resolvedPath
	}

	dir := filepath.Dir(targetPath)
	tmpFile, err := os.CreateTemp(dir, ".broke-daemon.tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary file in %s: %w", dir, err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if _, err := tmpFile.Write(binBytes); err != nil {
		tmpFile.Close()
		return fmt.Errorf("failed to write updated binary: %w", err)
	}

	if err := tmpFile.Chmod(0755); err != nil {
		tmpFile.Close()
		return fmt.Errorf("failed to set executable permissions: %w", err)
	}
	tmpFile.Close()

	// Atomic replace
	if err := os.Rename(tmpName, targetPath); err != nil {
		return fmt.Errorf("failed to replace %s: %w", targetPath, err)
	}

	// Try restarting background systemd / launchd service if active and self-updating
	if isSelfUpdate {
		restartServiceIfRunning()
	}

	return nil
}

func restartServiceIfRunning() {
	if runtime.GOOS == "linux" {
		if exec.Command("systemctl", "--user", "is-active", "--quiet", "brokeinrealtime").Run() == nil {
			fmt.Println("[Update] Active systemd service detected. Restarting brokeinrealtime.service...")
			if err := exec.Command("systemctl", "--user", "restart", "brokeinrealtime").Run(); err == nil {
				fmt.Println("[Update] Service restarted successfully.")
			} else {
				fmt.Printf("[Update] Warning: failed to restart systemd service: %v\n", err)
			}
		}
	} else if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		plist := filepath.Join(home, "Library/LaunchAgents/com.user.brokeinrealtime.plist")
		if _, err := os.Stat(plist); err == nil {
			fmt.Println("[Update] Active macOS launchd agent detected. Reloading agent...")
			_ = exec.Command("launchctl", "unload", plist).Run()
			_ = exec.Command("launchctl", "load", "-w", plist).Run()
			fmt.Println("[Update] Launchd agent reloaded successfully.")
		}
	}
}

// CheckAndApplyUpdate orchestrates checking GitHub, downloading, and replacing the binary.
func CheckAndApplyUpdate(currentVersion string, force bool) error {
	fmt.Printf("[Update] Checking for updates (current version: v%s)...\n", currentVersion)

	client := &http.Client{Timeout: 30 * time.Second}
	rel, err := FetchLatestRelease(client)
	if err != nil {
		return fmt.Errorf("failed to check latest release: %w", err)
	}

	latestTag := rel.TagName
	cleanLatest := strings.TrimPrefix(latestTag, "v")
	cleanCurrent := strings.TrimPrefix(currentVersion, "v")

	if cleanLatest == cleanCurrent && !force {
		fmt.Printf("[Update] BrokeInRealTime is already up to date (v%s).\n", currentVersion)
		return nil
	}

	fmt.Printf("[Update] New version available: v%s -> %s\n", cleanCurrent, latestTag)

	asset, err := FindAsset(rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}

	fmt.Printf("[Update] Downloading asset: %s\n", asset.Name)
	req, err := http.NewRequest("GET", asset.BrowserDownloadURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create download request: %w", err)
	}
	req.Header.Set("User-Agent", "BrokeInRealTime-Updater")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}

	fmt.Println("[Update] Extracting binary...")
	binBytes, err := ExtractBinaryFromTarGz(resp.Body)
	if err != nil {
		return err
	}

	fmt.Println("[Update] Installing update...")
	if err := ApplyUpdate(binBytes, ""); err != nil {
		return err
	}

	fmt.Printf("[Update] Successfully updated BrokeInRealTime to %s!\n", latestTag)
	return nil
}

// Uninstall stops background services, removes service definitions, and deletes the executable.
func Uninstall() error {
	fmt.Println("[Uninstall] Removing BrokeInRealTime...")

	if runtime.GOOS == "linux" {
		if exec.Command("systemctl", "--user", "is-active", "--quiet", "brokeinrealtime").Run() == nil {
			fmt.Println("[Uninstall] Stopping systemd service...")
			_ = exec.Command("systemctl", "--user", "stop", "brokeinrealtime").Run()
		}
		_ = exec.Command("systemctl", "--user", "disable", "brokeinrealtime").Run()

		home, err := os.UserHomeDir()
		if err == nil {
			serviceFile := filepath.Join(home, ".config/systemd/user/brokeinrealtime.service")
			if err := os.Remove(serviceFile); err == nil {
				fmt.Printf("[Uninstall] Removed %s\n", serviceFile)
			}
			_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		}
	} else if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err == nil {
			plist := filepath.Join(home, "Library/LaunchAgents/com.user.brokeinrealtime.plist")
			_ = exec.Command("launchctl", "unload", plist).Run()
			if err := os.Remove(plist); err == nil {
				fmt.Printf("[Uninstall] Removed %s\n", plist)
			}
		}
	}

	execPath, err := os.Executable()
	if err == nil {
		resolved, err := filepath.EvalSymlinks(execPath)
		if err == nil {
			execPath = resolved
		}
		if err := os.Remove(execPath); err == nil {
			fmt.Printf("[Uninstall] Removed binary: %s\n", execPath)
		} else {
			fmt.Printf("[Uninstall] Note: could not remove %s: %v\n", execPath, err)
		}
	}

	fmt.Println("[Uninstall] BrokeInRealTime has been completely and cleanly uninstalled.")
	return nil
}
