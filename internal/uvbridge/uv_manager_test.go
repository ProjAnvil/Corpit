package uvbridge

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- helpers ---

// newTestUvManager builds a UvManager whose bin/uv points at a temp dir,
// so GetOrInstallUv tests never touch the real ~/.corpit. It also blanks
// PATH so DetectSystemUv cannot pick up the developer's real uv install —
// tier-2 of ResolveUvBinary must be deterministic in tests.
func newTestUvManager(t *testing.T) (*UvManager, func()) {
	t.Helper()
	tmp, err := os.MkdirTemp("", "corpit-uv-")
	require.NoError(t, err)
	cleanup := func() { _ = os.RemoveAll(tmp) }

	prevHome := os.Getenv("CORPIT_HOME")
	require.NoError(t, os.Setenv("CORPIT_HOME", tmp))
	// Blank PATH so exec.LookPath("uv") never finds the dev machine's uv.
	emptyPathDir := t.TempDir()
	t.Setenv("PATH", emptyPathDir)
	t.Cleanup(func() { _ = os.Setenv("CORPIT_HOME", prevHome) })

	um := NewUvManager()
	// Sanity: BinDir must now live under tmp.
	require.Contains(t, um.binDir, tmp)
	return um, cleanup
}

// makeUvArchiveBytes returns a tar.gz (Unix) or zip (Windows) archive whose
// only interesting entry is the uv binary containing the given payload bytes.
func makeUvArchiveBytes(t *testing.T, payload []byte) []byte {
	t.Helper()
	binName := uvBinaryName()
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		w := zip.NewWriter(&buf)
		fw, err := w.Create(binName)
		require.NoError(t, err)
		_, err = fw.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		return buf.Bytes()
	}
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: "uv-" + uvVersion + "/dir/" + binName, // mimic upstream nested layout
		Mode: 0o755,
		Size: int64(len(payload)),
	}))
	_, err := tw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
	return buf.Bytes()
}

// assetHandlerPath returns the URL path that installUv constructs for the
// given asset name: "<version>/<asset>". Tests register mux handlers at this
// path so the base-URL injection lines up with installUv's URL builder.
func assetHandlerPath(assetName string) string {
	return "/" + uvVersion + "/" + assetName
}

// sha256Hex returns the lowercase hex SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// --- detectPlatformAsset ---

func TestDetectPlatformAsset_currentOS(t *testing.T) {
	um := &UvManager{}
	asset, err := um.detectPlatformAsset()
	require.NoError(t, err)
	switch runtime.GOOS {
	case "windows":
		assert.True(t, strings.HasSuffix(asset, ".zip"), "Windows asset must be zip; got %s", asset)
		assert.Contains(t, asset, "windows", "Windows asset should mention windows: %s", asset)
	case "darwin":
		assert.True(t, strings.HasSuffix(asset, ".tar.gz"), "Darwin asset must be tar.gz; got %s", asset)
		assert.Contains(t, asset, "apple-darwin", "Darwin asset should mention apple-darwin: %s", asset)
	case "linux":
		assert.True(t, strings.HasSuffix(asset, ".tar.gz"), "Linux asset must be tar.gz; got %s", asset)
		assert.Contains(t, asset, "linux-gnu", "Linux asset should mention linux-gnu: %s", asset)
	default:
		t.Skipf("unsupported OS %s — verify manually", runtime.GOOS)
	}
	assert.Contains(t, asset, "uv-", "asset name should be prefixed with uv-")
}

// --- parsePipList (real uv 0.11.28 output sample) ---

func TestParsePipList_RealSample(t *testing.T) {
	// Sample from `uv pip list` on uv 0.11.28 — includes the dashed
	// separator that some pip versions (and uv) emit between header and
	// data rows.
	sample := `Package          Version
---------------- ---------
annotated-types  0.7.0
anyio            4.3.0
certifi          2024.2.2
httpcore         1.0.5
httpx            0.27.0
idna             3.6
sniffio          1.3.0
`
	packages := parsePipList(sample)
	require.Len(t, packages, 7)
	assert.Equal(t, PipPackage{Name: "annotated-types", Version: "0.7.0"}, packages[0])
	assert.Equal(t, PipPackage{Name: "httpx", Version: "0.27.0"}, packages[4])
	assert.Equal(t, PipPackage{Name: "sniffio", Version: "1.3.0"}, packages[6])
}

func TestParsePipList_Empty(t *testing.T) {
	assert.Nil(t, parsePipList(""))
}

func TestParsePipList_HeaderOnly(t *testing.T) {
	assert.Nil(t, parsePipList("Package    Version\n--------------- -------\n"))
}

func TestParsePipList_SkipsMalformedLines(t *testing.T) {
	// Lines with fewer than 2 whitespace-separated fields are dropped.
	sample := "Package Version\n------ -------\nstandalone\nhttpx 0.27.0\n"
	packages := parsePipList(sample)
	require.Len(t, packages, 1)
	assert.Equal(t, "httpx", packages[0].Name)
}

// --- ResolveUvBinary three-tier ---

func TestResolveUvBinary_NotFoundReadOnlyNoDownload(t *testing.T) {
	// Use a fresh CORPIT_HOME so neither tier-1 (explicit), tier-2 (PATH)
	// nor tier-3 (Corpit-managed) can possibly resolve. allowDownload=false
	// must short-circuit any download attempt.
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	// Stub the network: if installUv were ever called, this would fail the
	// test rather than silently hit GitHub.
	um.httpClient = &http.Client{Timeout: 1 * time.Millisecond}

	res, err := um.ResolveUvBinary(context.Background(), "", false)
	require.NoError(t, err, "read-only not-found is not an error")
	assert.Equal(t, "not-found", res.Source)
	assert.Empty(t, res.Path)
	assert.NotNil(t, res.SystemUv)
}

func TestResolveUvBinary_Tier3StatReadOnly(t *testing.T) {
	// Pre-place a fake uv binary in BinDir so tier-3 read-only stat hits.
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	require.NoError(t, os.MkdirAll(um.binDir, 0o755))
	require.NoError(t, os.WriteFile(um.uvPath, []byte("#!/bin/sh\n"), 0o755))

	res, err := um.ResolveUvBinary(context.Background(), "", false)
	require.NoError(t, err)
	assert.Equal(t, "corpit-managed", res.Source)
	assert.Equal(t, um.uvPath, res.Path)
	// Version stays empty because the fake binary does not answer --version.
	assert.Empty(t, res.Version)
}

func TestResolveUvBinary_Tier3WritesDownloads(t *testing.T) {
	// allowDownload=true with an absent binary should attempt a download.
	// We stand up a fake release server and verify that GetOrInstallUv
	// hits it.
	payload := []byte("#!/bin/sh\necho fake-uv\n")
	archive := makeUvArchiveBytes(t, payload)
	checksum := sha256Hex(archive)

	mux := http.NewServeMux()
	assetName, err := (&UvManager{}).detectPlatformAsset()
	require.NoError(t, err)
	mux.HandleFunc(assetHandlerPath(assetName), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc(assetHandlerPath(assetName)+".sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s  %s", checksum, assetName)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	um, cleanup := newTestUvManager(t)
	defer cleanup()

	// Point baseURL at the fake release server instead of github.com.
	um.baseURL = srv.URL
	um.httpClient = srv.Client()

	path, err := um.GetOrInstallUv(context.Background())
	require.NoError(t, err)
	assert.Equal(t, um.uvPath, path)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Greater(t, info.Size(), int64(0))

	// Idempotent: second call must not re-download (would be detected by
	// counting hits, but here we just assert it still works).
	path2, err := um.GetOrInstallUv(context.Background())
	require.NoError(t, err)
	assert.Equal(t, path, path2)
}

// ResolveUvBinary_Tier1Explicit takes priority over PATH and Corpit-managed.
func TestResolveUvBinary_Tier1ExplicitWins(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	// Place a fake binary somewhere and ask for it explicitly.
	tmpBin := filepath.Join(t.TempDir(), "fakeuv")
	if runtime.GOOS == "windows" {
		tmpBin += ".exe"
	}
	require.NoError(t, os.WriteFile(tmpBin, []byte("fake"), 0o755))

	res, err := um.ResolveUvBinary(context.Background(), tmpBin, false)
	require.NoError(t, err)
	assert.Equal(t, "explicit", res.Source)
	assert.Equal(t, tmpBin, res.Path)
	assert.Equal(t, tmpBin, res.ExplicitPath)
}

func TestResolveUvBinary_ExplicitInvalidFallsThrough(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()

	// Explicit path that does not exist. Tier-2/3 are also missing in the
	// temp CORPIT_HOME, so we expect not-found.
	res, err := um.ResolveUvBinary(context.Background(),
		filepath.Join(t.TempDir(), "does-not-exist"), false)
	require.NoError(t, err)
	assert.Equal(t, "not-found", res.Source)
	// ExplicitPath must still be surfaced so the UI can prompt to fix it.
	assert.NotEmpty(t, res.ExplicitPath)
}

// --- PersistentEnvExists / CreatePersistentEnv ---

func TestPersistentEnvExists_FalseByDefault(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	// newTestUvManager swaps CORPIT_HOME; config.CorpUvEnvPython honors it
	// because CorpDir chains HomeDir.
	_ = config.CorpUvEnvDir("test-corp")
	assert.False(t, um.PersistentEnvExists("test-corp"))
}

func TestPersistentEnvExists_TrueWhenPythonPresent(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	pythonPath := config.CorpUvEnvPython("test-corp")
	require.NoError(t, os.MkdirAll(filepath.Dir(pythonPath), 0o755))
	require.NoError(t, os.WriteFile(pythonPath, []byte("#!/bin/sh\n"), 0o755))
	assert.True(t, um.PersistentEnvExists("test-corp"))
}

// --- CorpLock serialization ---

// TestCorpLock_SerializesSameCorp proves the per-corp mutex makes
// concurrent lock-holders run strictly in sequence, while a *different* corp
// does not block.
func TestCorpLock_SerializesSameCorp(t *testing.T) {
	um, _ := newTestUvManager(t)

	var inCritical int32
	var maxConcurrent int32
	var observed int32

	run := func(corpName string, hold time.Duration) {
		unlock := um.CorpLock(corpName)
		defer unlock()
		cur := atomic.AddInt32(&inCritical, 1)
		// Track the high-water mark of concurrent critical sections.
		for {
			max := atomic.LoadInt32(&maxConcurrent)
			if cur <= max || atomic.CompareAndSwapInt32(&maxConcurrent, max, cur) {
				break
			}
		}
		time.Sleep(hold)
		atomic.AddInt32(&inCritical, -1)
		atomic.AddInt32(&observed, 1)
	}

	const n = 8
	var wg sync.WaitGroup
	wg.Add(n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			<-start
			run("same-corp", 5*time.Millisecond)
		}()
	}
	close(start)
	wg.Wait()

	// Within a single corp, only one critical section runs at a time, so
	// the observed max concurrency is 1.
	assert.Equal(t, int32(1), atomic.LoadInt32(&maxConcurrent),
		"per-corp lock must serialize same-corp writes")
	assert.Equal(t, int32(n), atomic.LoadInt32(&observed))
}

func TestCorpLock_DifferentCorpsRunConcurrently(t *testing.T) {
	um, _ := newTestUvManager(t)

	var inCritical int32
	var maxConcurrent int32
	run := func(corpName string) {
		unlock := um.CorpLock(corpName)
		defer unlock()
		cur := atomic.AddInt32(&inCritical, 1)
		for {
			max := atomic.LoadInt32(&maxConcurrent)
			if cur <= max || atomic.CompareAndSwapInt32(&maxConcurrent, max, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&inCritical, -1)
	}

	var wg sync.WaitGroup
	wg.Add(3)
	for _, c := range []string{"corpA", "corpB", "corpC"} {
		go func(name string) {
			defer wg.Done()
			run(name)
		}(c)
	}
	wg.Wait()

	assert.GreaterOrEqual(t, atomic.LoadInt32(&maxConcurrent), int32(2),
		"different corps should NOT serialize on each other")
}

func TestCorpLock_ReturnsUnlockThatReleases(t *testing.T) {
	um, _ := newTestUvManager(t)
	unlock := um.CorpLock("single")
	unlock()
	// Re-acquire immediately — would block forever if unlock was a no-op.
	done := make(chan struct{})
	go func() {
		u2 := um.CorpLock("single")
		u2()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("CorpLock unlock did not release the mutex")
	}
}

// --- PipInstall / PipUninstall error on missing env ---

func TestPipList_NotInitialized(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	_, err := um.PipList(context.Background(), "/bin/uv", "never-created")
	assert.ErrorIs(t, err, ErrEnvNotInitialized)
}

func TestPipInstall_NotInitialized(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	err := um.PipInstall(context.Background(), "/bin/uv", "never-created", []string{"httpx"})
	assert.ErrorIs(t, err, ErrEnvNotInitialized)
}

func TestPipInstall_NoPackages(t *testing.T) {
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	// Stub PersistentEnvExists to true so we get past the env check.
	pythonPath := config.CorpUvEnvPython("stub-corp")
	require.NoError(t, os.MkdirAll(filepath.Dir(pythonPath), 0o755))
	require.NoError(t, os.WriteFile(pythonPath, []byte{}, 0o644))
	err := um.PipInstall(context.Background(), "/bin/uv", "stub-corp", nil)
	assert.ErrorContains(t, err, "no packages specified")
}

// --- GetOrInstallUv checksum verification ---

// TestInstallUv_RejectsTamperedArchive drives installUv end-to-end with a
// real archive whose checksum does NOT match the published digest. The
// partially-downloaded archive must be removed and the failure surfaced.
func TestInstallUv_RejectsTamperedArchive(t *testing.T) {
	payload := []byte("tampered-uv")
	archive := makeUvArchiveBytes(t, payload)

	mux := http.NewServeMux()
	assetName, err := (&UvManager{}).detectPlatformAsset()
	require.NoError(t, err)
	mux.HandleFunc(assetHandlerPath(assetName), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc(assetHandlerPath(assetName)+".sha256", func(w http.ResponseWriter, r *http.Request) {
		// Wrong checksum on purpose.
		_, _ = fmt.Fprintf(w, "%s  %s", strings.Repeat("0", 64), assetName)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	um, cleanup := newTestUvManager(t)
	defer cleanup()
	um.baseURL = srv.URL
	um.httpClient = srv.Client()

	_, err = um.installUv(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "checksum verification failed")
	// Archive must have been cleaned up.
	_, statErr := os.Stat(filepath.Join(um.binDir, assetName))
	assert.Error(t, statErr, "tampered archive should be removed")
	// Binary must NOT have been extracted.
	_, statErr = os.Stat(um.uvPath)
	assert.Error(t, statErr, "tampered binary should not be written")
}

// --- getUvVersion ---

func TestGetUvVersion_MissingBinary(t *testing.T) {
	um, _ := newTestUvManager(t)
	got := um.getUvVersion(context.Background(), "/nonexistent/uv")
	assert.Empty(t, got)
}

// --- DetectSystemUv ---

func TestDetectSystemUv_NotOnPath(t *testing.T) {
	// Force PATH to a tiny dir that contains no uv.
	um, _ := newTestUvManager(t)
	emptyDir := t.TempDir()
	prev := os.Getenv("PATH")
	t.Setenv("PATH", emptyDir)
	defer func() { _ = os.Setenv("PATH", prev) }()

	det := um.DetectSystemUv(context.Background())
	assert.False(t, det.Found)
}

// --- ErrEnvNotInitialized exposed ---

func TestErrEnvNotInitialized_Message(t *testing.T) {
	// Lock the message in: handlers rely on it for the 412 error body.
	assert.NotEmpty(t, ErrEnvNotInitialized.Error())
}

// --- Validate sentinel error plumbing ---

func TestPipErrors_Wrapped(t *testing.T) {
	// All pip errors should wrap rather than swallow the underlying cause.
	um, cleanup := newTestUvManager(t)
	defer cleanup()
	_, err := um.PipList(context.Background(), "/bin/uv", "missing")
	assert.True(t, errors.Is(err, ErrEnvNotInitialized),
		"PipList must return ErrEnvNotInitialized unwrapped-or-wrapped")
}
