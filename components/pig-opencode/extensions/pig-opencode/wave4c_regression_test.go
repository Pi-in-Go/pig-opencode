package pigopencode

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelsDevFetchDisabledRespectsPigOffline(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	for _, envKey := range []string{"PIG_OFFLINE", "PI_OFFLINE", "OPENCODE_OFFLINE", "OPENCODE_DISABLE_MODELS_FETCH"} {
		t.Run(envKey, func(t *testing.T) {
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			t.Setenv("OPENCODE_MODELS_URL", srv.URL)
			t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "")
			t.Setenv("PIG_OFFLINE", "")
			t.Setenv("PI_OFFLINE", "")
			t.Setenv("OPENCODE_OFFLINE", "")
			t.Setenv(envKey, "1")

			if !modelsDevFetchDisabled() {
				t.Fatalf("expected modelsDevFetchDisabled()=true when %s=1", envKey)
			}
			services := LoadModelsDevServices(true)
			if len(services) == 0 {
				t.Fatalf("expected offline fallback services when %s=1", envKey)
			}
			time.Sleep(50 * time.Millisecond)
			if got := hits.Load(); got != 0 {
				t.Fatalf("expected 0 outbound models.dev fetches when %s=1, got %d", envKey, got)
			}
		})
	}
}

func TestPigletManifestAndGoModPiGv095Compatibility(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "..", "..", "piglets", "pig-opencode", "piglet.yaml")
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}
	manifest := string(rawManifest)
	for _, disallowed := range []string{
		"projectTrust:",
		"changelog:",
		"startupNoticeStyle:",
		"startupChangelogMode:",
		"autocompleteStyle:",
		"autocompleteMaxVisible:",
		"clearOnStart:",
	} {
		if strings.Contains(manifest, disallowed) {
			t.Fatalf("piglet.yaml contains field %q unsupported by PiG v0.9.5 schema", disallowed)
		}
	}

	goModRaw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if strings.Contains(string(goModRaw), "golang.org/x/text v0.45.") {
		t.Fatalf("go.mod raises golang.org/x/text above PiG v0.9.5's v0.44.0")
	}
}
