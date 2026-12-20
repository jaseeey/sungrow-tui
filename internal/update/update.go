// Package update replaces this program with a release from GitHub.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/build"
)

const (
	programInArchive = "sungrow-tui/sungrowctl"
	mostBytes        = 100 << 20
)

// Client gets releases from GitHub.
type Client struct {
	api, downloads string
	http           *http.Client
}

// NewClient returns a client for this project's releases.
func NewClient() *Client {
	return &Client{
		api:       "https://api.github.com/repos/jaseeey/sungrow-tui/releases/latest",
		downloads: "https://github.com/jaseeey/sungrow-tui/releases/download",
		http:      &http.Client{Timeout: 5 * time.Minute},
	}
}

// Latest returns the version of the latest release.
func (c *Client) Latest(ctx context.Context) (string, error) {
	body, err := c.get(ctx, c.api)
	if err != nil {
		return "", err
	}
	var reply struct {
		Version string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &reply); err != nil || !build.IsRelease(reply.Version) {
		return "", errors.New("cannot read GitHub's answer about the latest release")
	}
	return reply.Version, nil
}

// IsNewer compares two releases.
func IsNewer(version, than string) bool {
	parts := func(version string) (p [3]int) {
		_, _ = fmt.Sscanf(version, "v%d.%d.%d", &p[0], &p[1], &p[2])
		return p
	}
	a, b := parts(version), parts(than)
	return slices.Compare(a[:], b[:]) > 0
}

// Install puts a release in place of the program at path, which stays as it is when anything goes wrong.
func (c *Client) Install(ctx context.Context, version, path string) error {
	old, err := os.Stat(path)
	if err != nil {
		return err
	}
	// It starts beside the program, as only a rename within a folder is sure to replace it in one step.
	file, err := os.CreateTemp(filepath.Dir(path), ".sungrowctl-*")
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("you may not replace %s; try again with sudo", path)
	}
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	program, err := c.download(ctx, version)
	if err != nil {
		return err
	}
	if _, err := file.Write(program); err != nil {
		return err
	}
	if err := errors.Join(keepOwner(file, old), file.Chmod(old.Mode().Perm()), file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := check(ctx, file.Name(), version); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// download returns the program of a release for this computer, after comparing the archive with its checksum.
func (c *Client) download(ctx context.Context, version string) ([]byte, error) {
	name := fmt.Sprintf("sungrow-tui-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sums, err := c.get(ctx, c.downloads+"/"+version+"/SHA256SUMS")
	if err != nil {
		return nil, err
	}
	want := ""
	for line := range strings.Lines(string(sums)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == name {
			want = fields[0]
		}
	}
	if want == "" {
		return nil, fmt.Errorf("%s has no download for %s on %s", version, runtime.GOOS, runtime.GOARCH)
	}
	archive, err := c.get(ctx, c.downloads+"/"+version+"/"+name)
	if err != nil {
		return nil, err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(archive)); got != want {
		return nil, fmt.Errorf("the download of %s does not match its checksum; try again", version)
	}
	return extract(archive)
}

func (c *Client) get(ctx context.Context, address string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, mostBytes))
	if err != nil {
		return nil, fmt.Errorf("the download from GitHub stopped: %w", err)
	}
	return body, nil
}

func extract(archive []byte) ([]byte, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("cannot read the download: %w", err)
	}
	files := tar.NewReader(unzipped)
	for {
		header, err := files.Next()
		if err == io.EOF {
			return nil, errors.New("the download does not have the program in it")
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the download: %w", err)
		}
		if header.Name == programInArchive {
			return io.ReadAll(io.LimitReader(files, mostBytes))
		}
	}
}

// check runs a downloaded program, which has to start on this computer and be the version it should.
func check(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return fmt.Errorf("the downloaded program does not work on this computer: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != "sungrowctl "+version {
		return fmt.Errorf("the downloaded program says it is %q, not %s", got, version)
	}
	return nil
}
