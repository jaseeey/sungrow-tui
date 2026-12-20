package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const working = "#!/bin/sh\necho sungrowctl v0.2.0\n"

func TestInstallReplacesTheProgram(t *testing.T) {
	path := installed(t)
	if err := serving(t, release(t, working), "").Install(t.Context(), "v0.2.0", path); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != working {
		t.Errorf("the program is %q, want the new one", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o750 {
		t.Errorf("its mode is %v, want that of the old one", info.Mode().Perm())
	}
	wantOnlyTheProgram(t, path)
}

func TestInstallKeepsTheProgramWhenSomethingIsWrong(t *testing.T) {
	good := release(t, working)
	for name, c := range map[string]*Client{
		"does not match":        serving(t, good, strings.Repeat("0", 64)+"  "+archiveName()+"\n"),
		"no download for":       serving(t, good, strings.Repeat("0", 64)+"  sungrow-tui-plan9-mips.tar.gz\n"),
		"does not have":         serving(t, archive(t, "sungrow-tui/README.md", "hello"), ""),
		"does not work":         serving(t, release(t, "#!/bin/sh\nexit 1\n"), ""),
		"says it is":            serving(t, release(t, "#!/bin/sh\necho sungrowctl v0.1.9\n"), ""),
		"GitHub answered 404":   {api: "unused", downloads: httptest.NewServer(http.NotFoundHandler()).URL, http: http.DefaultClient},
		"cannot reach GitHub: ": {api: "unused", downloads: "http://127.0.0.1:1", http: http.DefaultClient},
	} {
		path := installed(t)
		if err := c.Install(t.Context(), "v0.2.0", path); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error = %v, want %q in it", err, name)
		}
		if got, _ := os.ReadFile(path); string(got) != "old" {
			t.Errorf("%s: the program became %q", name, got)
		}
		wantOnlyTheProgram(t, path)
	}
}

func TestInstallCleansUpWhenItIsStopped(t *testing.T) {
	path := installed(t)
	ctx, stop := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		stop()
		<-r.Context().Done()
	}))
	defer server.Close()
	if err := (&Client{downloads: server.URL, http: server.Client()}).Install(ctx, "v0.2.0", path); err == nil {
		t.Error("want an error when it is stopped")
	}
	wantOnlyTheProgram(t, path)
}

func TestInstallSuggestsSudo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write anywhere")
	}
	path := installed(t)
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) }) // so that it can be deleted
	if err := serving(t, nil, "").Install(t.Context(), "v0.2.0", path); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Errorf("error = %v, want sudo suggested", err)
	}
}

func TestLatest(t *testing.T) {
	for reply, want := range map[string]string{
		`{"tag_name": "v0.2.0"}`:       "v0.2.0",
		`{"tag_name": "../../v0.2.0"}`: "",
		`{}`:                           "",
		`<html>`:                       "",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, reply) }))
		got, err := (&Client{api: server.URL, http: http.DefaultClient}).Latest(t.Context())
		server.Close()
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v, want %q", reply, got, err, want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	for _, pair := range [][2]string{{"v0.2.0", "v0.1.9"}, {"v0.10.0", "v0.9.0"}, {"v1.0.0", "v0.99.99"}, {"v0.1.10", "v0.1.9"}} {
		if !IsNewer(pair[0], pair[1]) || IsNewer(pair[1], pair[0]) || IsNewer(pair[0], pair[0]) {
			t.Errorf("want %s to be newer than %s, and not than itself", pair[0], pair[1])
		}
	}
}

// installed makes an old program in a folder of its own.
func installed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sungrowctl")
	if err := os.WriteFile(path, []byte("old"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o750); err != nil { // whatever the umask is
		t.Fatal(err)
	}
	return path
}

func wantOnlyTheProgram(t *testing.T, path string) {
	t.Helper()
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("the folder has %v, want only the program", files)
	}
}

// serving offers an archive as the release v0.2.0, with its own checksum unless others are given.
func serving(t *testing.T, archive []byte, sums string) *Client {
	t.Helper()
	if sums == "" {
		sums = fmt.Sprintf("%064d  other.tar.gz\n%x  %s\n", 0, sha256.Sum256(archive), archiveName())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v0.2.0/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, sums) })
	mux.HandleFunc("/v0.2.0/"+archiveName(), func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &Client{downloads: server.URL, http: server.Client()}
}

func release(t *testing.T, program string) []byte {
	t.Helper()
	return archive(t, "sungrow-tui/sungrowctl", program)
}

func archive(t *testing.T, name, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	zipped := gzip.NewWriter(&b)
	files := tar.NewWriter(zipped)
	for _, file := range [][2]string{{"sungrow-tui/LICENSE", "MIT"}, {name, content}} {
		header := &tar.Header{Name: file[0], Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(file[1]))}
		if err := files.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := files.Write([]byte(file[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func archiveName() string {
	return "sungrow-tui-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
}
