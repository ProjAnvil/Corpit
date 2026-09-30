package uvbridge

// uv_cov1_test.go supplements uv_manager_test.go with branch-focused
// coverage for the download / checksum / extract pipeline and the
// exec-driven management surface. All tests are hermetic: downloads go
// through httptest.Server (never github.com), and the "uv" binary is a
// shell-script stub. New top-level identifiers carry the uv prefix.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uvErrTransport is an http.RoundTripper that always fails without touching
// the network. It lets tests exercise client.Do error branches hermetically.
type uvErrTransport struct{ err error }

func (t uvErrTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, t.err }

// uvErrClient returns an http.Client whose transport always fails.
func uvErrClient() *http.Client {
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: uvErrTransport{err: errors.New("stub transport failure")},
	}
}

// uvWriteFile writes data and returns the path.
func uvWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

// uvMakeZip builds a zip archive on disk with the given name→content entries.
func uvMakeZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range entries {
		fw, err := w.Create(name)
		require.NoError(t, err)
		_, err = fw.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	uvWriteFile(t, path, buf.Bytes())
}

// uvGzipFile writes a gzipped copy of data to path.
func uvGzipFile(t *testing.T, path string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	_, err := gw.Write(data)
	require.NoError(t, err)
	require.NoError(t, gw.Close())
	uvWriteFile(t, path, buf.Bytes())
}

// uvMakeTarGzWithoutUv builds a tar.gz whose only entry is NOT the uv binary
// (an unrelated README), so the extract walk reaches EOF without a match.
func uvMakeTarGzWithoutUv(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: "uv-" + uvVersion + "/README.md",
		Mode: 0o644,
		Size: int64(len("readme")),
	}))
	_, err := tw.Write([]byte("readme"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
	uvWriteFile(t, path, buf.Bytes())
}

// uvReleaseServer stands up a fake GitHub-release server serving the asset
// bytes at the expected URL path and the checksum sidecar at path+".sha256".
func uvReleaseServer(t *testing.T, assetName string, archive []byte, checksum string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(assetHandlerPath(assetName), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc(assetHandlerPath(assetName)+".sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s  %s", checksum, assetName)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// uvFakeUvScript writes a shell-script stub that imitates the subset of the
// uv CLI the manager drives. Behaviour knobs are env vars so tests can flip
// outcomes with t.Setenv:
//
//	UVFAKE_FAIL=1     → exit 1 with a stderr message (any subcommand)
//	UVFAKE_RUN_STDOUT → `run` prints this then exits 0
//	UVFAKE_RUN_EXIT   → `run` exits with this code
func uvFakeUvScript(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script uv stub is Unix-only")
	}
	path := filepath.Join(dir, uvBinaryName())
	script := `#!/bin/sh
if [ -n "$UVFAKE_FAIL" ]; then
  echo "fake uv simulated failure" >&2
  exit 1
fi
cmd="$1"
case "$cmd" in
  --version)
    echo "uv 0.11.28 (fake)"
    ;;
  venv)
    # /bin/mkdir: tests blank PATH, so the stub must not rely on PATH lookup.
    /bin/mkdir -p "$2"
    ;;
  run)
    if [ -n "$UVFAKE_RUN_STDOUT" ]; then printf '%s\n' "$UVFAKE_RUN_STDOUT"; fi
    if [ -n "$UVFAKE_RUN_EXIT" ]; then exit "$UVFAKE_RUN_EXIT"; fi
    ;;
  pip)
    if [ "$2" = "list" ]; then
      echo "Package          Version"
      echo "---------------- ---------"
      echo "httpx           0.27.0"
      echo "anyio           4.3.0"
    fi
    ;;
esac
exit 0
`
	require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	return path
}

// ---------------------------------------------------------------------------
// downloadFile
// ---------------------------------------------------------------------------

func TestUvDownloadFile_Branches(t *testing.T) {
	um := &UvManager{httpClient: http.DefaultClient}
	dest := filepath.Join(t.TempDir(), "asset")
	ctx := context.Background()

	t.Run("invalid url fails at request build", func(t *testing.T) {
		err := um.downloadFile(ctx, "http://127.0.0.1:1/\x00bad", dest)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid control character")
	})

	t.Run("transport error", func(t *testing.T) {
		um := &UvManager{httpClient: uvErrClient()}
		err := um.downloadFile(ctx, "http://release.invalid/uv.tar.gz", dest)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stub transport failure")
	})

	t.Run("non-200 status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		t.Cleanup(srv.Close)
		err := um.downloadFile(ctx, srv.URL+"/0.11.28/uv-x.tar.gz", dest)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unexpected status 404")
	})

	t.Run("dest create fails", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("payload"))
		}))
		t.Cleanup(srv.Close)
		missingDir := filepath.Join(t.TempDir(), "no-such-dir")
		err := um.downloadFile(ctx, srv.URL+"/a", filepath.Join(missingDir, "asset"))
		require.Error(t, err)
		assert.True(t, os.IsNotExist(err), "want create error, got %v", err)
	})

	t.Run("truncated body surfaces copy error", func(t *testing.T) {
		// Announce more bytes than the handler writes: the client's io.Copy
		// hits an unexpected EOF mid-body (deterministic connection break).
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1024")
			_, _ = w.Write([]byte("short"))
		}))
		t.Cleanup(srv.Close)
		err := um.downloadFile(ctx, srv.URL+"/a", dest)
		require.Error(t, err, "short body must surface an io.Copy error")
	})

	t.Run("success writes file", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("hello-asset"))
		}))
		t.Cleanup(srv.Close)
		require.NoError(t, um.downloadFile(ctx, srv.URL+"/a", dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		assert.Equal(t, "hello-asset", string(got))
	})
}

// ---------------------------------------------------------------------------
// downloadChecksum
// ---------------------------------------------------------------------------

func TestUvDownloadChecksum_Branches(t *testing.T) {
	um := &UvManager{httpClient: http.DefaultClient}
	ctx := context.Background()

	t.Run("invalid url fails at request build", func(t *testing.T) {
		_, err := um.downloadChecksum(ctx, "http://127.0.0.1:1/\x00bad")
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		um := &UvManager{httpClient: uvErrClient()}
		_, err := um.downloadChecksum(ctx, "http://release.invalid/x.sha256")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stub transport failure")
	})

	t.Run("non-200 status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)
		_, err := um.downloadChecksum(ctx, srv.URL+"/x.sha256")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unexpected status 403")
	})

	t.Run("truncated body surfaces read error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "64")
			_, _ = w.Write([]byte("abc"))
		}))
		t.Cleanup(srv.Close)
		_, err := um.downloadChecksum(ctx, srv.URL+"/x.sha256")
		require.Error(t, err, "short checksum body must error")
	})

	t.Run("whitespace-only body is empty checksum", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("   \n\t"))
		}))
		t.Cleanup(srv.Close)
		_, err := um.downloadChecksum(ctx, srv.URL+"/x.sha256")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty checksum file")
	})

	t.Run("success returns first token only", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "ABCDEF01  uv-x.tar.gz\n")
		}))
		t.Cleanup(srv.Close)
		got, err := um.downloadChecksum(ctx, srv.URL+"/x.sha256")
		require.NoError(t, err)
		assert.Equal(t, "ABCDEF01", got)
	})
}

// ---------------------------------------------------------------------------
// verifyChecksum
// ---------------------------------------------------------------------------

func TestUvVerifyChecksum_Branches(t *testing.T) {
	um := &UvManager{}
	dir := t.TempDir()
	path := filepath.Join(dir, "asset")
	uvWriteFile(t, path, []byte("payload"))

	t.Run("missing file errors on open", func(t *testing.T) {
		err := um.verifyChecksum(filepath.Join(dir, "absent"), "x")
		require.Error(t, err)
		assert.True(t, os.IsNotExist(err))
	})

	t.Run("uppercase expected hex still matches", func(t *testing.T) {
		sum := sha256Hex([]byte("payload"))
		require.NoError(t, um.verifyChecksum(path, strings.ToUpper(sum)))
	})
}

// ---------------------------------------------------------------------------
// extractUvFromTarGz / extractUvFromZip / extractArchive
// ---------------------------------------------------------------------------

func TestUvExtractUvFromTarGz_Branches(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(dest, 0o755))

	t.Run("missing archive errors on open", func(t *testing.T) {
		err := extractUvFromTarGz(filepath.Join(dir, "absent.tar.gz"), dest, "uv")
		require.Error(t, err)
		assert.True(t, os.IsNotExist(err))
	})

	t.Run("non-gzip payload errors at gzip reader", func(t *testing.T) {
		p := filepath.Join(dir, "plain.tar.gz")
		uvWriteFile(t, p, []byte("this is not gzip"))
		err := extractUvFromTarGz(p, dest, "uv")
		require.Error(t, err)
	})

	t.Run("gzip of non-tar errors at tar reader", func(t *testing.T) {
		p := filepath.Join(dir, "faketar.tar.gz")
		uvGzipFile(t, p, []byte("definitely not a tar stream"))
		err := extractUvFromTarGz(p, dest, "uv")
		require.Error(t, err)
	})

	t.Run("archive without uv entry is not-found", func(t *testing.T) {
		// Only an unrelated entry: the walk reaches EOF, breaks, and reports
		// the missing target.
		p := filepath.Join(dir, "other.tar.gz")
		uvMakeTarGzWithoutUv(t, p)
		err := extractUvFromTarGz(p, dest, "uv")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found in archive")
	})

	t.Run("dest dir missing errors at create", func(t *testing.T) {
		p := filepath.Join(dir, "good.tar.gz")
		uvWriteFile(t, p, makeUvArchiveBytes(t, []byte("#!/bin/sh\n")))
		err := extractUvFromTarGz(p, filepath.Join(dir, "missing-out"), "uv")
		require.Error(t, err)
		assert.True(t, os.IsNotExist(err), "want create error, got %v", err)
	})

	t.Run("success extracts payload", func(t *testing.T) {
		p := filepath.Join(dir, "ok.tar.gz")
		uvWriteFile(t, p, makeUvArchiveBytes(t, []byte("binary-bytes")))
		require.NoError(t, extractUvFromTarGz(p, dest, uvBinaryName()))
		got, err := os.ReadFile(filepath.Join(dest, uvBinaryName()))
		require.NoError(t, err)
		assert.Equal(t, "binary-bytes", string(got))
	})
}

func TestUvExtractUvFromZip_Branches(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(dest, 0o755))

	t.Run("non-zip payload errors at open reader", func(t *testing.T) {
		p := filepath.Join(dir, "plain.zip")
		uvWriteFile(t, p, []byte("not a zip"))
		err := extractUvFromZip(p, dest, "uv.exe")
		require.Error(t, err)
	})

	t.Run("missing archive errors at open reader", func(t *testing.T) {
		err := extractUvFromZip(filepath.Join(dir, "absent.zip"), dest, "uv.exe")
		require.Error(t, err)
	})

	t.Run("archive without target entry is not-found", func(t *testing.T) {
		p := filepath.Join(dir, "other.zip")
		uvMakeZip(t, p, map[string][]byte{"folder/readme.txt": []byte("hi")})
		err := extractUvFromZip(p, dest, "uv.exe")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found in archive")
	})

	t.Run("dest dir missing errors at create", func(t *testing.T) {
		p := filepath.Join(dir, "good.zip")
		uvMakeZip(t, p, map[string][]byte{"pkg/uv.exe": []byte("bin")})
		err := extractUvFromZip(p, filepath.Join(dir, "missing-out"), "uv.exe")
		require.Error(t, err)
		assert.True(t, os.IsNotExist(err), "want create error, got %v", err)
	})

	t.Run("success extracts payload", func(t *testing.T) {
		p := filepath.Join(dir, "ok.zip")
		uvMakeZip(t, p, map[string][]byte{"uv-0.11.28/dir/uv.exe": []byte("zip-bytes")})
		require.NoError(t, extractUvFromZip(p, dest, "uv.exe"))
		got, err := os.ReadFile(filepath.Join(dest, "uv.exe"))
		require.NoError(t, err)
		assert.Equal(t, "zip-bytes", string(got))
	})
}

// TestUvExtractArchive_SelectsZipBySuffix verifies the suffix dispatch inside
// extractArchive: a .zip path routes to the zip walker even on Unix.
func TestUvExtractArchive_SelectsZipBySuffix(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	require.NoError(t, os.MkdirAll(dest, 0o755))

	p := filepath.Join(dir, "uv-x86_64-pc-windows-msvc.zip")
	uvMakeZip(t, p, map[string][]byte{"nested/" + uvBinaryName(): []byte("payload-zip")})

	um := &UvManager{}
	require.NoError(t, um.extractArchive(p, dest))
	got, err := os.ReadFile(filepath.Join(dest, uvBinaryName()))
	require.NoError(t, err)
	assert.Equal(t, "payload-zip", string(got))
}

// ---------------------------------------------------------------------------
// installUv error paths (via the injection points the struct exposes)
// ---------------------------------------------------------------------------

func TestUvInstallUv_ErrorPaths(t *testing.T) {
	assetName, err := (&UvManager{}).detectPlatformAsset()
	require.NoError(t, err)

	t.Run("bin dir creation fails", func(t *testing.T) {
		um, cleanup := newTestUvManager(t)
		defer cleanup()
		// Occupy the bin dir path with a regular file so MkdirAll fails.
		uvWriteFile(t, um.binDir, []byte("occupied"))
		_, err := um.installUv(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create bin dir")
	})

	t.Run("asset 404 fails download", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		t.Cleanup(srv.Close)

		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.baseURL = srv.URL
		um.httpClient = srv.Client()

		_, err := um.installUv(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "download uv failed")
	})

	t.Run("checksum 404 removes archive", func(t *testing.T) {
		archive := makeUvArchiveBytes(t, []byte("#!/bin/sh\n"))
		mux := http.NewServeMux()
		mux.HandleFunc(assetHandlerPath(assetName), func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive)
		})
		mux.HandleFunc(assetHandlerPath(assetName)+".sha256", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.baseURL = srv.URL
		um.httpClient = srv.Client()

		_, err := um.installUv(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "download checksum failed")
		_, statErr := os.Stat(filepath.Join(um.binDir, assetName))
		assert.Error(t, statErr, "archive must be cleaned up after checksum failure")
	})

	t.Run("corrupt archive fails extract and removes archive", func(t *testing.T) {
		// Serve garbage whose checksum is internally consistent — extraction
		// is what fails.
		garbage := []byte("garbage-not-an-archive")
		srv := uvReleaseServer(t, assetName, garbage, sha256Hex(garbage))

		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.baseURL = srv.URL
		um.httpClient = srv.Client()

		_, err := um.installUv(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "extract failed")
		_, statErr := os.Stat(filepath.Join(um.binDir, assetName))
		assert.Error(t, statErr, "archive must be cleaned up after extract failure")
	})

	t.Run("empty base url uses production root with stub transport", func(t *testing.T) {
		// baseURL stays empty so the uvBaseURL constant branch runs; the stub
		// transport aborts before any packet leaves the process.
		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.httpClient = uvErrClient()

		_, err := um.installUv(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "download uv failed")
	})
}

// TestUvGetOrInstallUv_UvPathIsDirReinstalls verifies the IsDir guard: a
// directory at the uv path does not count as an installed binary.
func TestUvGetOrInstallUv_UvPathIsDirReinstalls(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	require.NoError(t, os.MkdirAll(um.uvPath, 0o755))
	um.httpClient = uvErrClient() // install attempt fails fast, hermetically

	_, err := um.GetOrInstallUv(context.Background())
	require.Error(t, err, "directory at uvPath must trigger a fresh install")
}

// ---------------------------------------------------------------------------
// ResolveUvBinary / DetectSystemUv remaining tiers
// ---------------------------------------------------------------------------

// TestUvResolveUvBinary_Tier2SystemUv pins tier 2: a uv found on PATH wins
// when no explicit path is configured, and its version is probed.
func TestUvResolveUvBinary_Tier2SystemUv(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	binDir := t.TempDir()
	uvFakeUvScript(t, binDir) // writes ./uv printing "uv 0.11.28 (fake)"
	t.Setenv("PATH", binDir)

	res, err := um.ResolveUvBinary(context.Background(), "", false)
	require.NoError(t, err)
	assert.Equal(t, "system", res.Source)
	assert.Equal(t, filepath.Join(binDir, uvBinaryName()), res.Path)
	assert.Equal(t, "uv 0.11.28 (fake)", res.Version)
	assert.True(t, res.SystemUv.Found)
}

// TestUvResolveUvBinary_WritePathDownloadsAndFails covers both allowDownload
// outcomes: a dead server returns not-found plus an error; a working fake
// release server resolves corpit-managed.
func TestUvResolveUvBinary_WritePathDownloadsAndFails(t *testing.T) {
	assetName, err := (&UvManager{}).detectPlatformAsset()
	require.NoError(t, err)

	t.Run("download failure yields not-found plus error", func(t *testing.T) {
		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.httpClient = uvErrClient() // install attempt fails hermetically

		res, err := um.ResolveUvBinary(context.Background(), "", true)
		require.Error(t, err)
		assert.Equal(t, "not-found", res.Source)
		assert.Empty(t, res.Path)
	})

	t.Run("successful download resolves corpit-managed", func(t *testing.T) {
		archive := makeUvArchiveBytes(t, []byte("#!/bin/sh\necho uv\n"))
		srv := uvReleaseServer(t, assetName, archive, sha256Hex(archive))

		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.baseURL = srv.URL
		um.httpClient = srv.Client()

		res, err := um.ResolveUvBinary(context.Background(), "", true)
		require.NoError(t, err)
		assert.Equal(t, "corpit-managed", res.Source)
		assert.Equal(t, um.uvPath, res.Path)
		assert.False(t, res.SystemUv.Found, "PATH is blanked in tests")
	})
}

// TestUvResolveUvBinary_ExplicitDirFallsThrough pins that an explicit path
// pointing at a DIRECTORY is not a usable binary and falls through.
func TestUvResolveUvBinary_ExplicitDirFallsThrough(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	res, err := um.ResolveUvBinary(context.Background(), t.TempDir(), false)
	require.NoError(t, err)
	assert.Equal(t, "not-found", res.Source)
	assert.NotEmpty(t, res.ExplicitPath, "bad explicit path must still surface")
}

// TestUvDetectSystemUv_FoundVersion covers the found path incl. the version
// probe.
func TestUvDetectSystemUv_FoundVersion(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	binDir := t.TempDir()
	uvFakeUvScript(t, binDir)
	t.Setenv("PATH", binDir)

	det := um.DetectSystemUv(context.Background())
	assert.True(t, det.Found)
	assert.Equal(t, "uv 0.11.28 (fake)", det.Version)
	assert.NotEmpty(t, det.Path)
}

// ---------------------------------------------------------------------------
// CreatePersistentEnv / pip wrappers via the fake uv
// ---------------------------------------------------------------------------

func TestUvCreatePersistentEnv_Branches(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	ctx := context.Background()

	fake := uvFakeUvScript(t, t.TempDir())

	t.Run("success creates venv dir", func(t *testing.T) {
		require.NoError(t, um.CreatePersistentEnv(ctx, fake, "corp-ok"))
		info, err := os.Stat(config.CorpUvEnvDir("corp-ok"))
		require.NoError(t, err)
		assert.True(t, info.IsDir())
	})

	t.Run("uv failure surfaces combined output", func(t *testing.T) {
		t.Setenv("UVFAKE_FAIL", "1")
		err := um.CreatePersistentEnv(ctx, fake, "corp-bad")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uv venv failed")
		assert.Contains(t, err.Error(), "fake uv simulated failure")
	})

	t.Run("env parent dir creation failure", func(t *testing.T) {
		// Occupy the corp dir with a regular file so MkdirAll of the env
		// parent dir fails before any exec.
		uvWriteFile(t, filepath.Dir(config.CorpUvEnvDir("corp-blocked")), []byte("occupied"))
		err := um.CreatePersistentEnv(ctx, fake, "corp-blocked")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create env parent dir")
	})
}

func TestUvPipList_SuccessAndFailure(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	ctx := context.Background()
	fake := uvFakeUvScript(t, t.TempDir())

	// Persistent env must exist: pre-create the python interpreter file.
	pythonPath := config.CorpUvEnvPython("corp-pip")
	require.NoError(t, os.MkdirAll(filepath.Dir(pythonPath), 0o755))
	uvWriteFile(t, pythonPath, []byte("#!/bin/sh\n"))

	t.Run("parses fake uv pip list output", func(t *testing.T) {
		pkgs, err := um.PipList(ctx, fake, "corp-pip")
		require.NoError(t, err)
		require.Len(t, pkgs, 2)
		assert.Equal(t, PipPackage{Name: "httpx", Version: "0.27.0"}, pkgs[0])
		assert.Equal(t, PipPackage{Name: "anyio", Version: "4.3.0"}, pkgs[1])
	})

	t.Run("uv failure wraps error", func(t *testing.T) {
		t.Setenv("UVFAKE_FAIL", "1")
		_, err := um.PipList(ctx, fake, "corp-pip")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uv pip list failed")
	})
}

func TestUvPipInstall_SuccessAndFailure(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	ctx := context.Background()
	fake := uvFakeUvScript(t, t.TempDir())

	pythonPath := config.CorpUvEnvPython("corp-inst")
	require.NoError(t, os.MkdirAll(filepath.Dir(pythonPath), 0o755))
	uvWriteFile(t, pythonPath, []byte("#!/bin/sh\n"))

	t.Run("success", func(t *testing.T) {
		require.NoError(t, um.PipInstall(ctx, fake, "corp-inst", []string{"httpx", "anyio"}))
	})

	t.Run("uv failure wraps stderr", func(t *testing.T) {
		t.Setenv("UVFAKE_FAIL", "1")
		err := um.PipInstall(ctx, fake, "corp-inst", []string{"httpx"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uv pip install failed")
		assert.Contains(t, err.Error(), "fake uv simulated failure")
	})
}

func TestUvPipUninstall_Branches(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	ctx := context.Background()
	fake := uvFakeUvScript(t, t.TempDir())

	t.Run("not initialized", func(t *testing.T) {
		err := um.PipUninstall(ctx, fake, "never-created", "httpx")
		assert.ErrorIs(t, err, ErrEnvNotInitialized)
	})

	pythonPath := config.CorpUvEnvPython("corp-uninst")
	require.NoError(t, os.MkdirAll(filepath.Dir(pythonPath), 0o755))
	uvWriteFile(t, pythonPath, []byte("#!/bin/sh\n"))

	t.Run("success", func(t *testing.T) {
		require.NoError(t, um.PipUninstall(ctx, fake, "corp-uninst", "httpx"))
	})

	t.Run("uv failure wraps stderr", func(t *testing.T) {
		t.Setenv("UVFAKE_FAIL", "1")
		err := um.PipUninstall(ctx, fake, "corp-uninst", "httpx")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uv pip uninstall failed")
	})
}

// ---------------------------------------------------------------------------
// RunScript via the fake uv
// ---------------------------------------------------------------------------

func TestUvRunScript_Branches(t *testing.T) {
	ctx := context.Background()

	// PyscriptsDir is CWD-relative (internal/mcp/pyscripts). Pin the
	// process working directory to a per-test temp dir FIRST so every
	// script fixture below resolves to a path unique to this test run.
	// Writing into the shared <pkgdir>/internal tree instead raced across
	// concurrent `go test` processes on this package (one process's
	// RemoveAll cleanup deleted the other's demo.py mid-test) and broke
	// when a leftover tree from a crashed run already existed.
	t.Chdir(t.TempDir())

	t.Run("uv bootstrap failure surfaces", func(t *testing.T) {
		um, cleanup := newTestUvManager(t)
		defer cleanup()
		um.httpClient = uvErrClient() // install attempt fails hermetically

		_, err := um.RunScript(ctx, "anything", "{}")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "download uv failed")
	})

	um, cleanup := newTestUvManager(t)
	defer cleanup()

	t.Run("missing script errors", func(t *testing.T) {
		// Fake uv in place so GetOrInstallUv short-circuits.
		require.NoError(t, os.MkdirAll(um.binDir, 0o755))
		uvFakeUvScript(t, um.binDir)

		_, err := um.RunScript(ctx, "no-such-script", "{}")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "script not found")
	})

	// Register a real script file under PyscriptsDir. The CWD was pinned
	// to a per-test temp dir above, so this lands in a unique path and the
	// testing framework reclaims it automatically.
	scriptsDir := config.PyscriptsDir()
	require.NoError(t, os.MkdirAll(scriptsDir, 0o755))
	uvWriteFile(t, filepath.Join(scriptsDir, "demo.py"), []byte("# PEP 723 stub\n"))

	t.Run("json stdout is parsed into Result", func(t *testing.T) {
		t.Setenv("UVFAKE_RUN_STDOUT", `{"answer": 42}`)
		res, err := um.RunScript(ctx, "demo", `{"q":1}`)
		require.NoError(t, err)
		assert.Equal(t, 0, res.ExitCode)
		require.NotNil(t, res.Result)
		assert.Equal(t, float64(42), res.Result["answer"])
	})

	t.Run("plain stdout leaves Result nil", func(t *testing.T) {
		t.Setenv("UVFAKE_RUN_STDOUT", "plain text output")
		res, err := um.RunScript(ctx, "demo", "{}")
		require.NoError(t, err)
		assert.Nil(t, res.Result)
		assert.Equal(t, "plain text output\n", res.Stdout)
	})

	t.Run("nonzero exit is captured not errored", func(t *testing.T) {
		t.Setenv("UVFAKE_RUN_EXIT", "7")
		res, err := um.RunScript(ctx, "demo", "{}")
		require.NoError(t, err)
		assert.Equal(t, 7, res.ExitCode)
		assert.Nil(t, res.Result)
	})

	t.Run("non-exit exec failure errors", func(t *testing.T) {
		// Replace the stub with a non-executable file: GetOrInstallUv's stat
		// still succeeds, but exec fails with a permission error (not an
		// ExitError).
		uvWriteFile(t, um.uvPath, []byte("not executable"))
		_, err := um.RunScript(ctx, "demo", "{}")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "run script demo")
	})
}
