package agent

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zipTestEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func makeTestZip(t *testing.T, entries []zipTestEntry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "source.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatalf("create entry %q: %v", e.name, err)
		}
		if _, err := w.Write([]byte(e.content)); err != nil {
			t.Fatalf("write entry %q: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return p
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func assertDir(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if !st.IsDir() {
		t.Fatalf("%s is not a directory (mode %s)", path, st.Mode())
	}
}

// A Next.js static export zipped by tools that store folder markers as plain
// zero-byte entries (no trailing slash) used to fail with
// "mkdir .../_next/data: not a directory". Both marker orders must work.
func TestExtractZipFolderMarkersWithoutTrailingSlash(t *testing.T) {
	z := makeTestZip(t, []zipTestEntry{
		{name: "portfolio/_next/data", content: ""},
		{name: "portfolio/_next/data/build123/index.json", content: `{"page":"/"}`},
		{name: "portfolio/_next/data/build123/404.json", content: `{"page":"/404"}`},
		{name: "portfolio/_next/static/chunks/main.js", content: "console.log('main')"},
		{name: "portfolio/_next/static", content: ""}, // marker after its children
		{name: "portfolio/index.html", content: "<h1>portfolio</h1>"},
	})
	dest := t.TempDir()
	if err := extractZip(z, dest); err != nil {
		t.Fatalf("extractZip: %v", err)
	}
	assertDir(t, filepath.Join(dest, "portfolio", "_next", "data"))
	assertDir(t, filepath.Join(dest, "portfolio", "_next", "static"))
	if got := readFileString(t, filepath.Join(dest, "portfolio", "_next", "data", "build123", "index.json")); got != `{"page":"/"}` {
		t.Errorf("index.json = %q", got)
	}
	if got := readFileString(t, filepath.Join(dest, "portfolio", "_next", "static", "chunks", "main.js")); got != "console.log('main')" {
		t.Errorf("main.js = %q", got)
	}
	if got := readFileString(t, filepath.Join(dest, "portfolio", "index.html")); got != "<h1>portfolio</h1>" {
		t.Errorf("index.html = %q", got)
	}
}

func TestExtractZipExplicitDirsAndEmptyFiles(t *testing.T) {
	z := makeTestZip(t, []zipTestEntry{
		{name: "site/", mode: os.ModeDir | 0o755},
		{name: "site/css/", mode: os.ModeDir | 0o755},
		{name: "site/css/app.css", content: "body{}"},
		{name: "site/.env", content: ""}, // a real empty file must stay a file
	})
	dest := t.TempDir()
	if err := extractZip(z, dest); err != nil {
		t.Fatalf("extractZip: %v", err)
	}
	assertDir(t, filepath.Join(dest, "site", "css"))
	if got := readFileString(t, filepath.Join(dest, "site", "css", "app.css")); got != "body{}" {
		t.Errorf("app.css = %q", got)
	}
	st, err := os.Stat(filepath.Join(dest, "site", ".env"))
	if err != nil {
		t.Fatalf("stat .env: %v", err)
	}
	if st.IsDir() {
		t.Error(".env must remain a regular file")
	}
}

func TestExtractZipRejectsFileDirectoryConflict(t *testing.T) {
	for _, entries := range [][]zipTestEntry{
		{
			{name: "app/foo", content: "real data"},
			{name: "app/foo/bar.txt", content: "x"},
		},
		{
			{name: "app/foo/bar.txt", content: "x"},
			{name: "app/foo", content: "real data"},
		},
	} {
		z := makeTestZip(t, entries)
		err := extractZip(z, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "both a file and a directory") {
			t.Errorf("extractZip error = %v, want file/directory conflict", err)
		}
	}
}

func TestExtractZipRejectsUnsafeEntries(t *testing.T) {
	for _, name := range []string{"../evil.txt", "a/../../evil.txt", `..\..\evil.txt`, "C:\\evil.txt", "/etc/evil"} {
		z := makeTestZip(t, []zipTestEntry{{name: name, content: "x"}})
		if err := extractZip(z, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unsafe path") {
			t.Errorf("entry %q: error = %v, want unsafe path", name, err)
		}
	}
	z := makeTestZip(t, []zipTestEntry{{name: "link", content: "/etc/passwd", mode: os.ModeSymlink | 0o777}})
	if err := extractZip(z, t.TempDir()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("symlink entry: error = %v, want symbolic link rejection", err)
	}
}
