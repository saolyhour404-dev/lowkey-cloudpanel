package server

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/downloads"
)

func TestHandleAgentDownload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &Server{}
	r := gin.New()
	r.GET("/api/v1/agent/download/:arch", s.handleAgentDownload)

	// Unknown or unsupported architectures are always rejected.
	for _, arch := range []string{"mips", "386", "..", "amd64.exe", "arm"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/download/"+arch, nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("arch %q: status = %d, want 404", arch, w.Code)
		}
		if !strings.Contains(w.Body.String(), `"not_found"`) {
			t.Errorf("arch %q: body does not contain error code not_found: %s", arch, w.Body.String())
		}
	}

	// For each supported architecture: if the binary was embedded at build time
	// (scripts/build-release.sh copies it into downloads/files), it must be served
	// byte-for-byte with binary download headers; otherwise the handler must
	// respond 404 with a helpful message (never an empty 200).
	for _, arch := range []string{"amd64", "arm64"} {
		name := "lowkey-agent-linux-" + arch
		embedded, embedErr := fs.ReadFile(downloads.FS, "files/"+name)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/download/"+arch, nil)
		r.ServeHTTP(w, req)

		if embedErr != nil || len(embedded) == 0 {
			if w.Code != http.StatusNotFound {
				t.Errorf("%s not embedded: status = %d, want 404", arch, w.Code)
			}
			if !strings.Contains(w.Body.String(), "not bundled") {
				t.Errorf("%s not embedded: expected explanation, got %s", arch, w.Body.String())
			}
			continue
		}

		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", arch, w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("%s: Content-Type = %q", arch, got)
		}
		if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="`+name+`"` {
			t.Errorf("%s: Content-Disposition = %q", arch, got)
		}
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", arch, got)
		}
		if !bytes.Equal(w.Body.Bytes(), embedded) {
			t.Errorf("%s: served body differs from embedded binary (%d vs %d bytes)", arch, w.Body.Len(), len(embedded))
		}
		if len(embedded) >= 4 && string(embedded[:4]) != "\x7fELF" {
			t.Errorf("%s: embedded agent is not a Linux ELF binary", arch)
		}
	}
}
