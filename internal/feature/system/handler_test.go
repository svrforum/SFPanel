package system

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/release"
)

// TestMain neutralises the supervisor-less restart's os.Exit call for the
// duration of all tests in this package. Without this, every RestoreBackup
// happy-path test (and every RunUpdate that falls into the no-systemd
// branch) would queue a 2-second-delayed os.Exit(0) and the entire test
// binary would terminate mid-suite once the timer fired. The override lets
// us still assert the exit *was scheduled* via an atomic counter.
//
// We also pin isSystemdActive to false by default so tests are deterministic
// regardless of whether the host has /run/systemd/system (a dev workstation
// running `go test` against a systemd Linux box would otherwise take the
// systemctl branch and skip the supervisor-less code paths these tests
// exist to exercise). Tests that need the systemd-active branch override it
// per-test via withSystemdActive(true).
var exitCount atomic.Int32

// restartWG tracks the detached restart goroutines so a test can wait for them
// to finish — without this, a goroutine that sleeps restartFlushDelay and then
// calls exitProcess() can fire during a *later* test and corrupt exitCount.
var restartWG sync.WaitGroup

func TestMain(m *testing.M) {
	prevExit := exitProcess
	exitProcess = func() { exitCount.Add(1) }
	defer func() { exitProcess = prevExit }()

	restartGoroutineStarted = func() { restartWG.Add(1) }
	restartGoroutineFinished = func() { restartWG.Done() }

	prevSystemd := isSystemdActive
	isSystemdActive = func() bool { return false }
	defer func() { isSystemdActive = prevSystemd }()

	// The test host cannot create scopes: a watchdog starts as a plain child.
	inOwnScope = func(_ string, argv []string) []string { return argv }

	os.Exit(m.Run())
}

// withSystemdActive flips isSystemdActive for the duration of a single test
// (cleaned up via t.Cleanup). Tests using this must not call t.Parallel —
// the override is a package-level var and would race across goroutines.
func withSystemdActive(t *testing.T, v bool) {
	t.Helper()
	prev := isSystemdActive
	isSystemdActive = func() bool { return v }
	t.Cleanup(func() { isSystemdActive = prev })
}

// newHandler wires a Handler against the fake release server. We reach into
// it by setting the GitHub URL via a substitute http.RoundTripper would be
// cleaner long-term, but RunUpdate hard-codes the URL, so for these tests
// we exercise the easier paths: TryLock contention and the downgrade guard.
// Both kick in *before* the GitHub call.
func newHandler(version string) *Handler {
	return &Handler{
		Version:    version,
		DBPath:     "/tmp/test.db",
		ConfigPath: "/tmp/test.yaml",
		Cmd:        commonExec.NewMockCommander(),
	}
}

// TestRunUpdateConcurrentLock proves a second concurrent caller is rejected
// with HTTP 409 / UPDATE_IN_PROGRESS rather than racing into the download.
func TestRunUpdateConcurrentLock(t *testing.T) {
	h := newHandler("0.11.1")

	// Take the lock manually to simulate an in-flight update.
	updateMu.Lock()
	defer updateMu.Unlock()

	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "UPDATE_IN_PROGRESS") {
		t.Errorf("expected UPDATE_IN_PROGRESS error code, got body: %s", rec.Body.String())
	}
}

// TestRunUpdateLockReleased verifies the lock is released after the handler
// returns so subsequent updates aren't permanently blocked. We can't drive
// a successful end-to-end update in a unit test (it would actually swap the
// binary), so we drive the lock semantics through TryLock directly.
func TestRunUpdateLockReleased(t *testing.T) {
	if !updateMu.TryLock() {
		t.Fatal("expected lock to be free at test start")
	}
	updateMu.Unlock()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !updateMu.TryLock() {
			t.Error("second goroutine could not acquire lock after release")
			return
		}
		updateMu.Unlock()
	}()
	wg.Wait()
}

// ---------------------------------------------------------------------------
// Update flow: downgrade + up-to-date guards (hits the GitHub call, served
// from a local httptest server via the release.LatestURL test seam).
// ---------------------------------------------------------------------------

// withReleaseAPI temporarily points the package-level release.LatestURL at u for
// the duration of a single test.
func withReleaseAPI(t *testing.T, u string) {
	t.Helper()
	prev := release.LatestURL
	release.LatestURL = u
	t.Cleanup(func() { release.LatestURL = prev })
}

// withExecutable temporarily overrides osExecutable so RunUpdate stages its
// .bak/.new files under a controlled path instead of the real test binary.
func withExecutable(t *testing.T, path string) {
	t.Helper()
	prev := osExecutable
	osExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { osExecutable = prev })
}

// fakeReleaseServer returns an httptest.Server that responds with a minimal
// GitHub Releases JSON document — enough for CheckUpdate / RunUpdate to
// decode and run version comparison.
func fakeReleaseServer(t *testing.T, tag string, assets []release.Asset) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName:     tag,
			Body:        "test release",
			PublishedAt: "2026-05-17T00:00:00Z",
			Assets:      assets,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRunUpdateDowngradeBlocked confirms that when the upstream advertises a
// version older than what we're running, RunUpdate refuses with the
// UPDATE_DOWNGRADE_BLOCKED error code. This is a defence-in-depth check
// against a compromised release page that points to a known-vulnerable older
// tag — without this guard the binary would silently roll backwards.
func TestRunUpdateDowngradeBlocked(t *testing.T) {
	srv := fakeReleaseServer(t, "v0.10.0", nil)
	withReleaseAPI(t, srv.URL)

	h := newHandler("0.13.10")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "UPDATE_DOWNGRADE_BLOCKED") {
		t.Errorf("expected UPDATE_DOWNGRADE_BLOCKED error code, got body: %s", rec.Body.String())
	}
}

// TestRunUpdateUpToDateShortCircuits confirms the handler returns the
// up_to_date status without falling through to the downgrade/SSE branches
// when current == latest.
func TestRunUpdateUpToDateShortCircuits(t *testing.T) {
	srv := fakeReleaseServer(t, "v0.13.10", nil)
	withReleaseAPI(t, srv.URL)

	h := newHandler("0.13.10")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "up_to_date") {
		t.Errorf("expected up_to_date status, got body: %s", rec.Body.String())
	}
}

// TestCheckUpdateForwardAvailable proves that when upstream is newer,
// CheckUpdate flags UpdateAvailable=true. Belt-and-braces for the
// API-side regression that would mask available updates from the UI.
func TestCheckUpdateForwardAvailable(t *testing.T) {
	srv := fakeReleaseServer(t, "v0.14.0", nil)
	withReleaseAPI(t, srv.URL)

	h := newHandler("0.13.10")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/update/check", nil)
	ctx := e.NewContext(req, rec)

	if err := h.CheckUpdate(ctx); err != nil {
		t.Fatalf("CheckUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	var env struct {
		Success bool                `json:"success"`
		Data    UpdateCheckResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if !env.Data.UpdateAvailable {
		t.Errorf("expected UpdateAvailable=true for 0.13.10 -> 0.14.0")
	}
	if env.Data.LatestVersion != "0.14.0" || env.Data.CurrentVersion != "0.13.10" {
		t.Errorf("version fields wrong: %+v", env.Data)
	}
}

// A dev build whose version string differs from the latest release tag but is
// actually newer (or equal) must NOT report an update — string `!=` used to
// flag this falsely.
func TestCheckUpdateDevBuildNotAvailable(t *testing.T) {
	srv := fakeReleaseServer(t, "v0.40.0", nil)
	withReleaseAPI(t, srv.URL)

	h := newHandler("0.40.0-15-g331fd47")
	e := echo.New()
	rec := httptest.NewRecorder()
	ctx := e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/system/update-check", nil), rec)

	if err := h.CheckUpdate(ctx); err != nil {
		t.Fatalf("CheckUpdate returned error: %v", err)
	}
	var env struct {
		Data UpdateCheckResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if env.Data.UpdateAvailable {
		t.Errorf("dev build 0.40.0-15 vs release 0.40.0 must NOT report an update; got %+v", env.Data)
	}
}

// ---------------------------------------------------------------------------
// Update flow: SHA-256 mismatch rejection. Drives the full RunUpdate path
// against a local server that serves a binary whose hash does not match the
// checksums.txt — the handler should emit an SSE 'error' event and never
// touch the binary on disk.
// ---------------------------------------------------------------------------

// TestRunUpdateRejectsChecksumMismatch builds a fake release server that
// returns a tarball whose SHA-256 doesn't match the published checksum.
// The handler should emit an SSE 'error' event and bail before any rename.
func TestRunUpdateRejectsChecksumMismatch(t *testing.T) {
	// Build a tiny valid-looking tar.gz with a "sfpanel" entry. The actual
	// bytes don't matter — we'll lie about its checksum.
	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	body := []byte("fake binary payload")
	_ = tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(body)), Mode: 0755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gw.Close()

	// Choose an obviously-wrong expected hash so the mismatch is unambiguous.
	wrongHash := strings.Repeat("0", 64)
	// Real hash, for the parallel sanity check at the end.
	realHash := sha256.Sum256(archiveBuf.Bytes())

	// Pre-cutoff target (< release.SignatureRequiredSince) so this test
	// exercises the pure SHA-only path. Post-cutoff targets without
	// sig/pem are now refused before the hash check runs — that's
	// TestRunUpdate_RejectsMissingSignatureForRecentTarget's job.
	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)
	checksumsBody := fmt.Sprintf("%s  %s\n", wrongHash, archiveName)

	mux := http.NewServeMux()
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		// /api is bound below as the rewrite of release.LatestURL.
	})

	var srv *httptest.Server
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Serve the GitHub release JSON at root.
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	// Skip on architectures we don't have an asset fixture for. RunUpdate
	// asks for sfpanel_<ver>_linux_<runtime.GOARCH>.tar.gz; if the host
	// arch doesn't match the asset name we generated above, the handler
	// would correctly bail with "Release asset not found" — which is a
	// real bug to test elsewhere, just not the path this test exercises.
	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	// Current version must be < releaseTag so the downgrade guard doesn't
	// fire — we want the SHA-256 mismatch to be what stops the update.
	h := newHandler("0.12.4")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}

	// SSE 'error' event must mention the checksum failure. RunUpdate writes
	// a literal "Checksum verification failed" string when hashes diverge.
	body2 := rec.Body.String()
	if !strings.Contains(body2, "Checksum verification failed") {
		t.Errorf("expected SSE error event for checksum mismatch, got body:\n%s", body2)
	}
	// Sanity: the bytes we actually served hashed to realHash; this is just
	// to keep the test honest if someone refactors the fixture builder.
	if hex.EncodeToString(realHash[:]) == wrongHash {
		t.Fatalf("fixture programming error: real hash collides with wrongHash")
	}
}

// TestRunUpdate_RejectsMissingSignatureForRecentTarget pins C3: a release
// at v0.13.0 or later that omits checksums.txt.sig / checksums.txt.pem must
// be refused, not silently fall through to SHA-256-only verification. Before
// the fix an attacker who controlled the GitHub Release page could bypass
// cosign verification by deleting the two signature assets.
func TestRunUpdate_RejectsMissingSignatureForRecentTarget(t *testing.T) {
	// Build a tiny valid-looking tar.gz with a "sfpanel" entry. The actual
	// bytes don't matter — we expect the handler to refuse before extracting.
	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	body := []byte("fake binary payload")
	_ = tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(body)), Mode: 0755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gw.Close()

	realHash := sha256.Sum256(archiveBuf.Bytes())

	const (
		archiveName   = "sfpanel_0.15.4_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
	)
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Release manifest declares v0.15.4 (post-cutoff) with archive +
		// checksums but deliberately NO checksums.txt.sig / .pem. That's
		// the supply-chain-downgrade shape we want to refuse.
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: "v0.15.4",
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	h := newHandler("0.13.10")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("SSE handler returns 200 first then emits error events; got status=%d", rec.Code)
	}
	body2 := rec.Body.String()
	if !strings.Contains(body2, `"step":"error"`) {
		t.Errorf("expected step:error in SSE body, got %q", body2)
	}
	if !strings.Contains(body2, "Signature required") {
		t.Errorf("expected refusal message mentioning 'Signature required', got %q", body2)
	}
	// And: the old fallback message must NOT appear — that's the bypass shape.
	if strings.Contains(body2, "predates Sigstore") {
		t.Errorf("post-cutoff release fell through to SHA-256-only path: %s", body2)
	}
}

// TestRunUpdate_BadBundleRefusedWithoutLegacyFallback: when a release
// publishes checksums.txt.sigstore.json, that bundle is the only accepted
// proof — a bundle that parses fine but fails the cryptographic checks must
// abort the update even though valid-looking .sig/.pem assets sit right next
// to it, and the legacy assets must never even be fetched. Falling back to
// the legacy pair on a bad bundle would let corruption be "retried" through
// a second path.
func TestRunUpdate_BadBundleRefusedWithoutLegacyFallback(t *testing.T) {
	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	body := []byte("fake binary payload")
	_ = tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(body)), Mode: 0755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gw.Close()

	realHash := sha256.Sum256(archiveBuf.Bytes())
	const archiveName = "sfpanel_0.56.1_linux_amd64.tar.gz"
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	// A structurally valid v0.3 bundle: correct media type, correct digest
	// over checksumsBody, a real (but self-issued, untrusted) certificate —
	// so it survives every parse-stage check and dies at chain verification.
	// This pins the crypto stage, not just the cheap shape checks.
	rogueKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("rogue key: %v", err)
	}
	certTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "rogue-signer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	rogueDER, err := x509.CreateCertificate(rand.Reader, certTmpl, certTmpl, &rogueKey.PublicKey, rogueKey)
	if err != nil {
		t.Fatalf("rogue cert: %v", err)
	}
	checksumDigest := sha256.Sum256([]byte(checksumsBody))
	rogueSig, _ := ecdsa.SignASN1(rand.Reader, rogueKey, checksumDigest[:])
	bundleJSON, err := json.Marshal(map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{
			"certificate": map[string]any{"rawBytes": base64.StdEncoding.EncodeToString(rogueDER)},
		},
		"messageSignature": map[string]any{
			"messageDigest": map[string]any{
				"algorithm": "SHA2_256",
				"digest":    base64.StdEncoding.EncodeToString(checksumDigest[:]),
			},
			"signature": base64.StdEncoding.EncodeToString(rogueSig),
		},
	})
	if err != nil {
		t.Fatalf("bundle json: %v", err)
	}

	var legacyAssetHits atomic.Int32
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/bundle", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bundleJSON)
	})
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) {
		legacyAssetHits.Add(1)
		_, _ = io.WriteString(w, "bm90IGEgcmVhbCBzaWc=")
	})
	mux.HandleFunc("/cert", func(w http.ResponseWriter, r *http.Request) {
		legacyAssetHits.Add(1)
		_, _ = io.WriteString(w, "-----BEGIN CERTIFICATE-----\nnope\n-----END CERTIFICATE-----\n")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: "v0.56.1",
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/checksums"},
				{Name: "checksums.txt.sigstore.json", BrowserDownloadURL: srv.URL + "/bundle"},
				{Name: "checksums.txt.sig", BrowserDownloadURL: srv.URL + "/sig"},
				{Name: "checksums.txt.pem", BrowserDownloadURL: srv.URL + "/cert"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	h := newHandler("0.55.0")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	sse := rec.Body.String()
	if !strings.Contains(sse, `"step":"error"`) {
		t.Errorf("expected step:error in SSE body, got %q", sse)
	}
	if !strings.Contains(sse, "Signature verification failed") {
		t.Errorf("expected bundle verification failure, got %q", sse)
	}
	if !strings.Contains(sse, "chain verification failed") {
		t.Errorf("expected the CRYPTO stage (untrusted chain) to reject, got %q", sse)
	}
	// Structural proof that the legacy path was never attempted: the fake
	// .sig/.pem assets were never even fetched (string checks alone would
	// silently rot if the sendEvent wording changed).
	if hits := legacyAssetHits.Load(); hits != 0 {
		t.Errorf("legacy .sig/.pem assets were fetched %d times — bad bundle fell back to the legacy path", hits)
	}
	if strings.Contains(sse, "Sigstore keyless") {
		t.Errorf("bad bundle fell back to the legacy .sig/.pem path: %s", sse)
	}
}

// ---------------------------------------------------------------------------
// Backup restore: tar validation paths. The handler accepts a tar.gz upload
// and must:
//   - reject symlink / hardlink / non-regular entries (no exotic typeflags)
//   - reject path-traversal entries (".." or absolute paths)
//   - silently drop entries outside the {sfpanel.db, config.yaml, compose/*}
//     allowlist
//   - require sfpanel.db to be present
//   - atomically rename .new → final on success
// ---------------------------------------------------------------------------

// tarEntry is a single archive member used by buildTarGz fixtures.
type tarEntry struct {
	name     string
	typeflag byte
	body     []byte
	linkname string // for symlink/hardlink entries
	mode     int64
}

func buildTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0644
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Mode:     mode,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if e.typeflag != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar.WriteHeader(%s): %v", e.name, err)
		}
		if e.typeflag == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("tar.Write(%s): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar.Close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip.Close: %v", err)
	}
	return buf.Bytes()
}

// validSQLiteDBBytes returns the bytes of a minimal valid SQLite database.
// Restore fixtures must carry a real database now that RestoreBackup runs
// PRAGMA quick_check on the staged upload before swapping it in.
func validSQLiteDBBytes(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "valid.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE restore_probe (id INTEGER PRIMARY KEY)`); err != nil {
		db.Close()
		t.Fatalf("create fixture table: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close fixture db: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture db: %v", err)
	}
	return data
}

// newRestoreRequest packages the supplied tar.gz bytes as a multipart upload
// against the RestoreBackup handler.
func newRestoreRequest(t *testing.T, archive []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	w, err := mw.CreateFormFile("backup", "backup.tar.gz")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := w.Write(archive); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/restore", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// restoreHandler wires a Handler against per-test temp paths so each
// RestoreBackup invocation operates in its own sandbox. The Cmd mock has no
// outputs configured, so it returns the zero MockResult (empty string, nil
// err); that means `systemctl is-active` *succeeds* by default. The reason
// the restart side-effect doesn't fire in most tests is that TestMain pins
// isSystemdActive to false — the handler short-circuits before reaching the
// systemctl call. Tests that flip isSystemdActive to true and want the
// supervisor-less branch must explicitly SetOutput an error for systemctl.
func restoreHandler(t *testing.T) (*Handler, string) {
	t.Helper()
	dir := t.TempDir()
	composeDir := filepath.Join(dir, "compose")
	if err := os.MkdirAll(composeDir, 0755); err != nil {
		t.Fatal(err)
	}
	h := &Handler{
		DBPath:      filepath.Join(dir, "sfpanel.db"),
		ConfigPath:  filepath.Join(dir, "config.yaml"),
		ComposePath: composeDir,
		Cmd:         commonExec.NewMockCommander(),
	}
	// Seed plausible existing files so the backup-of-current path runs.
	_ = os.WriteFile(h.DBPath, []byte("old-db"), 0600)
	_ = os.WriteFile(h.ConfigPath, []byte("old: config\n"), 0600)
	return h, dir
}

func runRestore(t *testing.T, h *Handler, archive []byte) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	rec := httptest.NewRecorder()
	ctx := e.NewContext(newRestoreRequest(t, archive), rec)
	if err := h.RestoreBackup(ctx); err != nil {
		t.Fatalf("RestoreBackup returned error: %v", err)
	}
	return rec
}

// TestRestoreBackup_HappyPath confirms a valid archive containing
// sfpanel.db + config.yaml + a compose stack file is restored atomically:
// destination files contain the new contents and no .new temp file is left
// behind.
func TestRestoreBackup_HappyPath(t *testing.T) {
	h, _ := restoreHandler(t)
	newDB := validSQLiteDBBytes(t)
	const newCfg = "server:\n  port: 3628\n"
	const composeBody = "services:\n  test:\n    image: nginx\n"
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: newDB},
		{name: "config.yaml", typeflag: tar.TypeReg, body: []byte(newCfg)},
		{name: "compose/app/docker-compose.yml", typeflag: tar.TypeReg, body: []byte(composeBody)},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	got, _ := os.ReadFile(h.DBPath)
	if !bytes.Equal(got, newDB) {
		t.Errorf("DB not replaced: got %d bytes, want the %d-byte fixture db", len(got), len(newDB))
	}
	gotCfg, _ := os.ReadFile(h.ConfigPath)
	if string(gotCfg) != newCfg {
		t.Errorf("config not replaced: got %q want %q", gotCfg, newCfg)
	}
	gotCompose, err := os.ReadFile(filepath.Join(h.ComposePath, "app", "docker-compose.yml"))
	if err != nil {
		t.Fatalf("compose file not restored: %v", err)
	}
	if string(gotCompose) != composeBody {
		t.Errorf("compose body wrong: got %q want %q", gotCompose, composeBody)
	}
	// No .new temp files left behind.
	for _, leftover := range []string{h.DBPath + ".new", h.ConfigPath + ".new"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Errorf("temp file %q was not renamed away", leftover)
		}
	}
}

// TestRestoreBackup_SymlinkEntryDropped confirms the handler discards
// symlink entries even when their name looks legitimate. A crafted archive
// containing `compose/app/docker-compose.yml -> /etc/cron.d/evil` must not
// reach disk.
func TestRestoreBackup_SymlinkEntryDropped(t *testing.T) {
	h, _ := restoreHandler(t)
	archive := buildTarGz(t, []tarEntry{
		// Required entry so the handler doesn't 400 on missing sfpanel.db.
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		// Hostile symlink entry: name passes the allowlist prefix check.
		{name: "compose/app/docker-compose.yml", typeflag: tar.TypeSymlink, linkname: "/etc/cron.d/evil"},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	// The symlink must not have materialised under ComposePath.
	dest := filepath.Join(h.ComposePath, "app", "docker-compose.yml")
	if _, err := os.Stat(dest); err == nil {
		t.Errorf("symlink entry was materialised at %s — guard failed", dest)
	}
}

// TestRestoreBackup_PathTraversalDropped confirms entries with ".." in the
// archive name are dropped, so a crafted archive cannot write outside the
// allowed roots.
func TestRestoreBackup_PathTraversalDropped(t *testing.T) {
	h, _ := restoreHandler(t)
	// Place a sentinel file one directory above ComposePath. If the guard
	// is broken, "compose/../sentinel" would rewrite it.
	parent := filepath.Dir(h.ComposePath)
	sentinel := filepath.Join(parent, "sentinel")
	if err := os.WriteFile(sentinel, []byte("ORIGINAL"), 0644); err != nil {
		t.Fatal(err)
	}

	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		// Path traversal: filepath.Clean("compose/../sentinel") == "sentinel".
		// Since "sentinel" doesn't start with "compose/", the allowlist also
		// drops it — belt-and-braces guard verification.
		{name: "compose/../sentinel", typeflag: tar.TypeReg, body: []byte("PWNED")},
		// Explicit ".." prefix — caught by the strings.HasPrefix(clean, "..") check.
		{name: "../etc/passwd", typeflag: tar.TypeReg, body: []byte("PWNED")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	got, _ := os.ReadFile(sentinel)
	if string(got) != "ORIGINAL" {
		t.Errorf("sentinel file was overwritten: got %q — traversal guard failed", got)
	}
}

// TestRestoreBackup_AbsolutePathDropped confirms entries with absolute paths
// (`/etc/passwd`) are dropped — neither the allowlist prefix match nor the
// IsAbs check should let them through.
func TestRestoreBackup_AbsolutePathDropped(t *testing.T) {
	h, _ := restoreHandler(t)
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		{name: "/tmp/sfpanel-absolute-evil", typeflag: tar.TypeReg, body: []byte("PWNED")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat("/tmp/sfpanel-absolute-evil"); err == nil {
		_ = os.Remove("/tmp/sfpanel-absolute-evil")
		t.Errorf("absolute-path entry was materialised — IsAbs guard failed")
	}
}

// TestRestoreBackup_UnknownFileSilentlyDropped confirms files outside the
// {sfpanel.db, config.yaml, compose/**} allowlist are silently dropped: they
// don't reach disk and they don't cause an error response either.
func TestRestoreBackup_UnknownFileSilentlyDropped(t *testing.T) {
	h, dir := restoreHandler(t)
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		{name: "secrets.txt", typeflag: tar.TypeReg, body: []byte("nope")},
		{name: "etc/passwd", typeflag: tar.TypeReg, body: []byte("nope")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{"secrets.txt", "etc/passwd"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			t.Errorf("non-allowlisted entry %q was materialised", name)
		}
	}
}

// TestRestoreBackup_MissingDBRejected confirms an archive that lacks
// sfpanel.db is rejected with 400 / RESTORE_FAILED before any file is
// touched.
func TestRestoreBackup_MissingDBRejected(t *testing.T) {
	h, _ := restoreHandler(t)
	originalDB, _ := os.ReadFile(h.DBPath)

	archive := buildTarGz(t, []tarEntry{
		{name: "config.yaml", typeflag: tar.TypeReg, body: []byte("only: cfg\n")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "RESTORE_FAILED") {
		t.Errorf("expected RESTORE_FAILED error code, body: %s", rec.Body.String())
	}
	got, _ := os.ReadFile(h.DBPath)
	if !bytes.Equal(got, originalDB) {
		t.Errorf("DB was modified despite missing-sfpanel.db rejection: got %q want %q", got, originalDB)
	}
}

// TestRestoreBackup_InvalidGzipRejected exercises the "uploaded a random
// file" case: the first read of gzip.NewReader fails and the handler
// returns 400 / RESTORE_FAILED with a recognisable message.
func TestRestoreBackup_InvalidGzipRejected(t *testing.T) {
	h, _ := restoreHandler(t)
	rec := runRestore(t, h, []byte("this is not a gzip archive"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Invalid gzip file") {
		t.Errorf("expected gzip-rejection message, body: %s", rec.Body.String())
	}
}

// TestRestoreBackup_NoSystemdEmitsSupervisorMessage verifies the
// no-supervisor branch: when lifecycle.IsSystemdActive() returns false
// (the test environment lacks /run/systemd/system; even if it didn't, the
// mock Commander returns an error from `systemctl is-active`), the response
// message tells the operator that the process is exiting and an external
// supervisor must restart sfpanel. Also confirms exitProcess was scheduled
// (via the TestMain hook) so the panel really does come down rather than
// keeping a stale DB handle open.
func TestRestoreBackup_NoSystemdEmitsSupervisorMessage(t *testing.T) {
	before := exitCount.Load()

	h, _ := restoreHandler(t)
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"process is exiting", "supervisor"} {
		if !strings.Contains(body, want) {
			t.Errorf("response missing %q in supervisor-less mode: %s", want, body)
		}
	}

	// The exit goroutine sleeps 2 s before calling exitProcess. Wait up to
	// 3 s for it to fire — if it doesn't, the restart side-effect was lost
	// and the panel would keep serving with a stale DB.
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if exitCount.Load() > before {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("expected exitProcess to be scheduled in no-systemd branch (before=%d, now=%d)", before, exitCount.Load())
		case <-tick.C:
		}
	}
}

// TestRestoreBackup_SystemdPresentButUnitInactive verifies the fall-through
// branch: systemd is up but `systemctl is-active sfpanel` returns non-zero
// (renamed unit, dev `go run` on a systemd host, etc.). The handler must
// emit the supervisor-less message rather than silently claim a restart was
// scheduled — otherwise the operator sees "Service restarting..." and waits
// forever for a service that won't come back.
func TestRestoreBackup_SystemdPresentButUnitInactive(t *testing.T) {
	withSystemdActive(t, true)
	before := exitCount.Load()

	h, _ := restoreHandler(t)
	// Make `systemctl is-active --quiet sfpanel` fail (renamed unit, not
	// installed, etc.) to exercise the systemd-present-but-unit-inactive
	// fall-through into the supervisor-less branch.
	h.Cmd.(*commonExec.MockCommander).SetOutput("systemctl", "", errors.New("inactive"))
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"process is exiting", "supervisor"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected supervisor-less message when unit inactive, got: %s", body)
		}
	}

	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if exitCount.Load() > before {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("expected exitProcess to be scheduled when systemd unit inactive (before=%d, now=%d)", before, exitCount.Load())
		case <-tick.C:
		}
	}
}

// TestRestoreBackup_RefusesConcurrentInvocations confirms restoreMu rejects
// a second restore while one is in flight. We take the lock manually from
// the test (simulating an in-flight restore) and expect the next caller to
// receive 409 / RESTORE_FAILED with the "Another restore is in progress"
// body, without touching any files on disk.
//
// This is the load-bearing safety property of Fix 1: without the lock, two
// concurrent restores would race on h.DBPath+".new" and h.DBPath+".bak" and
// produce a hybrid DB.
func TestRestoreBackup_RefusesConcurrentInvocations(t *testing.T) {
	h, _ := restoreHandler(t)
	originalDB, _ := os.ReadFile(h.DBPath)

	// Hold the lock for the duration of the request. The handler should
	// TryLock, fail, and return 409 before any disk operations.
	restoreMu.Lock()
	defer restoreMu.Unlock()

	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: []byte("new-db")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Another restore is in progress") {
		t.Errorf("expected lock-conflict message, body: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "RESTORE_FAILED") {
		t.Errorf("expected RESTORE_FAILED error code, body: %s", rec.Body.String())
	}
	// DB must not have been touched.
	got, _ := os.ReadFile(h.DBPath)
	if !bytes.Equal(got, originalDB) {
		t.Errorf("DB was modified despite 409: got %q want %q", got, originalDB)
	}
	// No staging or .bak/.new files should have been created either.
	for _, leftover := range []string{h.DBPath + ".new", h.DBPath + ".bak"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Errorf("file %q was created despite 409 short-circuit", leftover)
		}
	}
}

// TestRestoreBackup_PreservesEnvFilePermissions confirms Fix 3: a `.env`
// file inside the archive lands at 0o600 on disk, not the old hard-coded
// 0o644. The header carries explicit mode bits, and the handler is
// expected to honour them (with a 0o600 default for secret-bearing files
// when the header omits the mode).
//
// We assert mode 0o600 specifically because .env files in backups contain
// compose-stack secrets and must not become world-readable on restore.
func TestRestoreBackup_PreservesEnvFilePermissions(t *testing.T) {
	h, _ := restoreHandler(t)
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		// Explicit 0o600 in the header. Without Fix 3, the handler would
		// write at 0o644 and lose the protection.
		{name: "compose/app/.env", typeflag: tar.TypeReg, mode: 0o600, body: []byte("SECRET=hunter2\n")},
	})

	rec := runRestore(t, h, archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	dest := filepath.Join(h.ComposePath, "app", ".env")
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf(".env not restored at %s: %v", dest, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf(".env restored at mode %o, want 0600 (secret protection stripped)", perm)
	}
}

// TestRestoreBackup_CorruptDBRejected confirms the quick_check gate: an
// archive whose sfpanel.db is not a valid SQLite database — or is a torn,
// truncated copy like the ones the pre-fix plain-copy backup could produce —
// is rejected with 400 / RESTORE_FAILED before the live DB or its .bak are
// touched.
func TestRestoreBackup_CorruptDBRejected(t *testing.T) {
	valid := validSQLiteDBBytes(t)
	cases := map[string][]byte{
		"not-a-database": []byte("definitely not a sqlite database, padded out past the 100-byte header"),
		"truncated-copy": valid[:len(valid)/2],
	}
	for label, body := range cases {
		t.Run(label, func(t *testing.T) {
			h, _ := restoreHandler(t)
			originalDB, _ := os.ReadFile(h.DBPath)
			archive := buildTarGz(t, []tarEntry{
				{name: "sfpanel.db", typeflag: tar.TypeReg, body: body},
			})

			rec := runRestore(t, h, archive)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "RESTORE_FAILED") {
				t.Errorf("expected RESTORE_FAILED error code, body: %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "integrity check") {
				t.Errorf("expected integrity-check message, body: %s", rec.Body.String())
			}
			got, _ := os.ReadFile(h.DBPath)
			if !bytes.Equal(got, originalDB) {
				t.Errorf("live DB modified despite corrupt upload")
			}
			// quick_check runs before the .bak/.new side effects.
			for _, leftover := range []string{h.DBPath + ".bak", h.DBPath + ".new"} {
				if _, err := os.Stat(leftover); err == nil {
					t.Errorf("file %q created despite rejection", leftover)
				}
			}
		})
	}
}

// TestCreateBackup_WALRowsIncluded pins the HTTP download path against the
// WAL-consistency defect (same property as TestCreateBackupFile_WALRowsIncluded
// for the scheduled path): rows committed to a live WAL-mode database still
// sitting in the -wal sidecar must appear in the downloaded archive.
func TestCreateBackup_WALRowsIncluded(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sfpanel.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("cfg"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sfdb.Open(dbPath)
	if err != nil {
		t.Fatalf("open WAL db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE wal_probe (id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	const rows = 5
	for i := 0; i < rows; i++ {
		if _, err := db.Exec(`INSERT INTO wal_probe (v) VALUES (?)`, fmt.Sprintf("row-%d", i)); err != nil {
			t.Fatalf("insert probe row: %v", err)
		}
	}
	if info, err := os.Stat(dbPath + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty -wal sidecar (precondition), info=%v err=%v", info, err)
	}

	h := &Handler{DB: db, DBPath: dbPath, ConfigPath: cfgPath, Cmd: commonExec.NewMockCommander()}
	e := echo.New()
	rec := httptest.NewRecorder()
	ctx := e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/system/backup", nil), rec)
	if err := h.CreateBackup(ctx); err != nil {
		t.Fatalf("CreateBackup returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	archivePath := filepath.Join(t.TempDir(), "download.tar.gz")
	if err := os.WriteFile(archivePath, rec.Body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	extracted := extractDBFromArchive(t, archivePath)
	check, err := sql.Open("sqlite", extracted)
	if err != nil {
		t.Fatalf("open extracted db: %v", err)
	}
	defer check.Close()
	var n int
	if err := check.QueryRow(`SELECT COUNT(*) FROM wal_probe`).Scan(&n); err != nil {
		t.Fatalf("backup is missing the wal_probe table (stale pre-WAL copy?): %v", err)
	}
	if n != rows {
		t.Errorf("backup contains %d probe rows, want %d (WAL content lost)", n, rows)
	}
}

// TestCreateBackup_SnapshotFailureIsJSONError pins the ordering contract: the
// VACUUM INTO snapshot is taken before WriteHeader(200), so a snapshot
// failure surfaces as a 500 / BACKUP_FAILED JSON body instead of a truncated
// 200 gzip stream the client would save as a corrupt archive.
func TestCreateBackup_SnapshotFailureIsJSONError(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sfpanel.db")
	db, err := sfdb.Open(dbPath)
	if err != nil {
		t.Fatalf("open WAL db: %v", err)
	}
	// Closed handle: VACUUM INTO fails before any response bytes go out.
	db.Close()

	h := &Handler{DB: db, DBPath: dbPath, ConfigPath: filepath.Join(dir, "config.yaml"), Cmd: commonExec.NewMockCommander()}
	e := echo.New()
	rec := httptest.NewRecorder()
	ctx := e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/system/backup", nil), rec)
	if err := h.CreateBackup(ctx); err != nil {
		t.Fatalf("CreateBackup returned error: %v", err)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "BACKUP_FAILED") {
		t.Errorf("expected BACKUP_FAILED error code, body: %s", rec.Body.String())
	}
}

// TestRunUpdate_CancelAbortsDownload pins Task 3.1: the asset download must
// be bound to the request context so cancelling it (operator navigates away,
// or the server begins shutdown) unwinds the handler instead of leaving a
// multi-minute download running detached.
//
// The fake release server's /archive handler blocks until its own request
// context is done — i.e. it never returns a body on its own. With the GET
// built via http.NewRequestWithContext(c.Request().Context(), ...), cancelling
// the echo request's context propagates to the server-side request, the
// client's dlClient.Do(dlReq) returns a context error, and RunUpdate emits an
// SSE error and returns. Without the context threading, the download would
// hang until dlClient's 5-minute timeout and the test would hit its deadline.
func TestRunUpdate_CancelAbortsDownload(t *testing.T) {
	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)

	// Signal so the test knows the blocking download handler was actually
	// reached (otherwise a passing test could be a false negative if the flow
	// bailed earlier).
	reached := make(chan struct{})
	var reachedOnce sync.Once

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		reachedOnce.Do(func() { close(reached) })
		// Block until the request context is cancelled. If context threading
		// is missing this never unblocks within the test window and the
		// client only gives up at its 5-minute timeout.
		<-r.Context().Done()
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), archiveName))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	h := newHandler("0.12.4")
	e := echo.New()
	rec := httptest.NewRecorder()
	cancelCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil).WithContext(cancelCtx)
	ctx := e.NewContext(req, rec)

	done := make(chan error, 1)
	go func() { done <- h.RunUpdate(ctx) }()

	// Wait until the blocking download handler is actually entered, then
	// cancel the request context.
	select {
	case <-reached:
	case <-time.After(3 * time.Second):
		t.Fatal("download handler was never reached; flow bailed before the asset GET")
	}
	cancel()

	// The handler must unwind promptly once the context is cancelled —
	// well before dlClient's 5-minute timeout.
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunUpdate returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunUpdate did not return within 2s of context cancel — download not bound to request context")
	}
}

// TestRunUpdate_AbortsWhenWatchdogDies pins Task 3.2: after the binary swap,
// the auto-rollback watchdog is spawned from the BACKUP binary. watchdogCmd.Start()
// returning nil only means fork/exec succeeded — the watchdog can immediately exit
// (crash, or a bad backup binary), leaving the operator with FALSE rollback
// confidence while the restart proceeds into an unprotected binary. The handler
// now liveness-probes the watchdog ~200ms after Start(); if it's gone, the update
// is aborted (binary restored, error event) rather than restarted.
//
// We force the Start()-succeeds-but-dies shape by pointing osExecutable at a COPY
// of /bin/false. The backup step copies it to <execPath>.bak (= /bin/false). The
// swap writes the new binary to execPath. The watchdog then execs
// <execPath>.bak ("watchdog-update" ...) → /bin/false ignores the args and exits
// immediately → the probe finds it gone → abort.
//
// Pre-cutoff target (0.12.5) so the post-v0.13.0 signature requirement doesn't
// refuse the release before the swap+watchdog step runs.
func TestRunUpdate_AbortsWhenWatchdogDies(t *testing.T) {
	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)

	// A small, valid tarball with a real "sfpanel" entry that passes the
	// checksum and size-cap checks so execution reaches the swap + watchdog.
	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	newBinary := []byte("NEW sfpanel binary payload (no watchdog support)")
	_ = tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(newBinary)), Mode: 0755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(newBinary)
	_ = tw.Close()
	_ = gw.Close()

	realHash := sha256.Sum256(archiveBuf.Bytes())
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	// A real, fast-exiting executable used as the "current" binary. The backup
	// step copies it to <execPath>.bak, which the watchdog then execs — so the
	// watchdog process exits immediately and the liveness probe must fail.
	fastExit := "/bin/false"
	if _, err := os.Stat(fastExit); err != nil {
		// Fall back to a tiny shell script that exits immediately.
		fastExit = filepath.Join(t.TempDir(), "fastexit")
		if werr := os.WriteFile(fastExit, []byte("#!/bin/sh\nexit 0\n"), 0755); werr != nil {
			t.Fatalf("writing fallback fast-exit script: %v", werr)
		}
	}
	originalBinary, err := os.ReadFile(fastExit)
	if err != nil {
		t.Fatalf("reading fast-exit binary %s: %v", fastExit, err)
	}

	dir := t.TempDir()
	execPath := filepath.Join(dir, "sfpanel")
	if err := os.WriteFile(execPath, originalBinary, 0755); err != nil {
		t.Fatalf("staging fake current binary: %v", err)
	}
	withExecutable(t, execPath)

	h := newHandler("0.12.4")
	// h.Port > 0 so the watchdog block runs. /bin/false won't actually serve;
	// it exits before the watchdog could ever poll the health URL.
	h.Port = 65000
	h.DBPath = filepath.Join(dir, "sfpanel.db")
	h.ConfigPath = filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(h.DBPath, []byte("db"), 0600); err != nil {
		t.Fatalf("staging db: %v", err)
	}
	if err := os.WriteFile(h.ConfigPath, []byte("cfg"), 0600); err != nil {
		t.Fatalf("staging config: %v", err)
	}

	// Earlier tests (every RestoreBackup that succeeds) leave restart
	// goroutines behind that call exitProcess after restartFlushDelay. On a
	// loaded machine those landed inside this test's window and failed it.
	// Drain them, so only this test can move the counter.
	restartWG.Wait()
	before := exitCount.Load()

	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("SSE handler returns 200 first then emits error events; got status=%d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `"step":"error"`) {
		t.Errorf("expected step:error in SSE body, got %q", body)
	}
	if !strings.Contains(strings.ToLower(body), "watchdog") {
		t.Errorf("expected error message mentioning the watchdog, got %q", body)
	}
	// The update must NOT have completed — a dead watchdog means no rollback
	// protection, so we abort rather than restart.
	if strings.Contains(body, `"step":"complete"`) {
		t.Errorf("update completed despite dead watchdog — restarted into an unprotected binary: %q", body)
	}

	// The self-exit / restart must NOT have been scheduled. A restart
	// goroutine sleeps restartFlushDelay before calling exitProcess, longer
	// than the fixed 300ms this used to wait, so a wrongly scheduled restart
	// went unseen. Join it instead: if one was started, the counter moves.
	restartWG.Wait()
	if got := exitCount.Load(); got != before {
		t.Errorf("exitProcess was scheduled despite dead watchdog (before=%d, now=%d) — restart fired", before, got)
	}

	// The MockCommander must show no `systemctl restart` (defence in depth; the
	// real restart uses exec.Command directly, but assert nothing leaked here).
	for _, c := range h.Cmd.(*commonExec.MockCommander).Calls {
		if c.Name == "systemctl" && len(c.Args) >= 1 && c.Args[0] == "restart" {
			t.Errorf("systemctl restart was issued despite dead watchdog: %+v", c)
		}
	}

	// Binary-restore on abort: the swap is undone, so execPath holds the
	// ORIGINAL (fast-exit) bytes, not the new no-watchdog binary. Otherwise the
	// next restart would load the unverified binary — the same false-confidence
	// gap, merely deferred.
	got, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("reading execPath after aborted update: %v", err)
	}
	if !bytes.Equal(got, originalBinary) {
		t.Errorf("execPath was not restored after abort: binary still holds the staged update, rollback copy not honoured")
	}
	if bytes.Equal(got, newBinary) {
		t.Errorf("execPath holds the NEW binary after abort — swap was not reverted")
	}
}

func TestComputeUpdateQuorum(t *testing.T) {
	cases := []struct {
		name          string
		onlineVoters  int
		totalVoters   int
		wantRefuse    bool
		wantSurvivors int
		wantQuorum    int
	}{
		// Standalone or near-standalone: nothing to lose.
		{"standalone single node", 1, 1, false, 0, 0},
		{"zero (treated as standalone)", 0, 0, false, 0, 0},

		// Two-voter cluster (already fragile per CLAUDE.md): losing one
		// leaves a single survivor, quorum is 2, so we refuse.
		{"two voters — refuse", 2, 2, true, 1, 2},

		// Three-voter cluster: losing one leaves two survivors, quorum
		// is still 2, so we allow.
		{"three voters — allow (rolling-style)", 3, 3, false, 2, 2},

		// Four-voter cluster: losing one leaves three survivors, quorum
		// is 3, allowed.
		{"four voters — allow", 4, 4, false, 3, 3},

		// Five-voter cluster: losing one leaves four, quorum is 3.
		{"five voters — allow", 5, 5, false, 4, 3},

		// Quorum is a majority of every voter, not of the ones online: with
		// voters already down, one more can break it.
		{"five voters, two down — refuse", 3, 5, true, 2, 3},
		{"four voters, one down — refuse", 3, 4, true, 2, 3},
		{"five voters, one down — allow", 4, 5, false, 3, 3},
		{"three voters, the others down — refuse", 1, 3, true, 0, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refuse, survivors, quorum := computeUpdateQuorum(tc.onlineVoters, tc.totalVoters)
			if refuse != tc.wantRefuse {
				t.Errorf("refuse: got %v, want %v", refuse, tc.wantRefuse)
			}
			if survivors != tc.wantSurvivors {
				t.Errorf("survivors: got %d, want %d", survivors, tc.wantSurvivors)
			}
			if quorum != tc.wantQuorum {
				t.Errorf("quorum: got %d, want %d", quorum, tc.wantQuorum)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Update flow: gzip-bomb defence. A malicious release tarball can declare
// (and stream) a multi-GB `sfpanel` entry that gzips to a few hundred KB —
// without a decompressed-size cap the receiver io.ReadAll-s the entry into
// memory and OOMs. The cap mirrors the per-entry cap RestoreBackup already
// applies (handler.go ~line 672 / maxEntrySize).
// ---------------------------------------------------------------------------

// makeOversizedSfpanelTarball returns a gzipped tar containing a single
// `sfpanel` entry of `size` zero bytes. Streamed through the tar writer so
// we never materialise the full payload in memory — a 300 MiB entry
// produces a ~300 KB on-disk archive (mostly zeros gzip down to ~1000:1).
func makeOversizedSfpanelTarball(t *testing.T, size int) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name:     "sfpanel",
		Mode:     0755,
		Size:     int64(size),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	// Stream zeros — never allocate the full payload in memory.
	zeros := make([]byte, 64*1024)
	remaining := size
	for remaining > 0 {
		n := len(zeros)
		if n > remaining {
			n = remaining
		}
		if _, err := tw.Write(zeros[:n]); err != nil {
			t.Fatal(err)
		}
		remaining -= n
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestRunUpdate_RejectsOversizedBinaryEntry pins C4: a malicious release
// archive can pack a high-compression-ratio `sfpanel` entry (e.g., 300 MiB
// of zeros compresses to a few hundred KB). Without the decompressed-size
// cap, the receiver io.ReadAll-s the entry into memory and OOMs. Verify
// the cap rejects with an SSE error event mentioning the size cap.
//
// Uses a pre-cutoff target version (0.12.5) so the post-v0.13.0 signature
// requirement (Task 1.3) doesn't refuse the release before the size cap
// gets a chance to run.
func TestRunUpdate_RejectsOversizedBinaryEntry(t *testing.T) {
	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)

	// 300 MiB > 256 MiB cap. Streamed through gzip so the on-disk archive
	// is a few hundred KB — well within reach of any test machine.
	archiveBytes := makeOversizedSfpanelTarball(t, 300*1024*1024)
	realHash := sha256.Sum256(archiveBytes)
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBytes)
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	// Current version < releaseTag so the downgrade guard doesn't fire.
	h := newHandler("0.12.4")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("SSE handler returns 200 first then emits error events; got status=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"step":"error"`) {
		t.Errorf("expected step:error in SSE body, got %q", body)
	}
	if !strings.Contains(body, "size cap") {
		t.Errorf("expected refusal mentioning 'size cap', got %q", body)
	}
}

// TestRunUpdate_AbortsWhenBackupWriteFails pins C5: if the execPath+".bak"
// backup write fails, the update must abort with an SSE error event and must
// NOT proceed to swap the binary — otherwise a later-failing update has no
// .bak to roll back to and the panel is bricked. We point osExecutable at a
// fake binary under a temp dir and pre-create <execPath>.bak as a *directory*
// so os.WriteFile fails (EISDIR). The original binary must be left untouched
// and no 'complete' event may fire.
//
// Pre-cutoff target (0.12.5) so the post-v0.13.0 signature requirement
// doesn't refuse the release before the backup step runs.
func TestRunUpdate_AbortsWhenBackupWriteFails(t *testing.T) {
	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)

	// A small, valid tarball with a real "sfpanel" entry that passes the
	// checksum and size-cap checks so execution reaches the backup step.
	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	newBinary := []byte("new sfpanel binary payload")
	_ = tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(newBinary)), Mode: 0755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(newBinary)
	_ = tw.Close()
	_ = gw.Close()

	realHash := sha256.Sum256(archiveBuf.Bytes())
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	withReleaseAPI(t, srv.URL+"/")

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	// Stage a fake current binary, then make <execPath>.bak un-writable by
	// pre-creating it as a directory. os.WriteFile then fails with EISDIR.
	dir := t.TempDir()
	execPath := filepath.Join(dir, "sfpanel")
	const originalBinary = "ORIGINAL sfpanel binary"
	if err := os.WriteFile(execPath, []byte(originalBinary), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(execPath+".bak", 0755); err != nil {
		t.Fatal(err)
	}
	withExecutable(t, execPath)

	h := newHandler("0.12.4")
	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("SSE handler returns 200 first then emits error events; got status=%d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `"step":"error"`) {
		t.Errorf("expected step:error in SSE body, got %q", body)
	}
	if !strings.Contains(body, "Backup failed") {
		t.Errorf("expected refusal mentioning 'Backup failed', got %q", body)
	}
	// The update must NOT have completed — no swap, so no 'complete' event.
	if strings.Contains(body, `"step":"complete"`) {
		t.Errorf("update completed despite failed backup — binary was swapped without a rollback copy: %q", body)
	}
	// The original binary must be left byte-for-byte intact (no rename over it).
	got, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("reading execPath after aborted update: %v", err)
	}
	if string(got) != originalBinary {
		t.Errorf("binary was swapped despite failed backup: got %q want %q", got, originalBinary)
	}
	// No .new staging file should be left renamed into place either.
	if _, err := os.Stat(execPath + ".new"); err == nil {
		t.Errorf("%s.new was left behind — swap path partially executed", execPath)
	}
}

// withRestartFlushDelay shrinks the SSE-flush pause before the systemd restart
// fires so the restart goroutine runs within the test rather than after a 2s
// real-clock wait. Restored via t.Cleanup.
func withRestartFlushDelay(t *testing.T, d time.Duration) {
	t.Helper()
	prev := restartFlushDelay
	restartFlushDelay = d
	t.Cleanup(func() {
		// Wait for any restart goroutine this test spawned to finish before
		// restoring the delay (and before the next test runs), so its delayed
		// exitProcess() can't bleed into a later test's exitCount measurement.
		restartWG.Wait()
		restartFlushDelay = prev
	})
}

// restartFailCommander makes `systemctl restart sfpanel` return a configured
// error while every other call (notably `systemctl is-active --quiet sfpanel`)
// succeeds. MockCommander keys configured outputs by command *name* only, so a
// plain SetOutput("systemctl", …) cannot distinguish is-active from restart;
// this arg-aware wrapper does.
//
// It also keeps its OWN mutex-guarded record of whether the restart fired,
// rather than reading the embedded MockCommander's unexported-mutex-protected
// Calls slice from the test goroutine — the restart runs in a background
// goroutine, so a direct read of that slice while the goroutine appends to it
// is a data race the test seam must not introduce.
type restartFailCommander struct {
	*commonExec.MockCommander
	restartErr error

	mu         sync.Mutex
	sawRestart bool
}

func (c *restartFailCommander) Run(name string, args ...string) (string, error) {
	// Record via the embedded mock for completeness, then derive the
	// args-aware result and our own guarded restart flag.
	out, err := c.MockCommander.Run(name, args...)
	if name == "systemctl" && len(args) >= 2 && args[0] == "restart" && args[1] == "sfpanel" {
		c.mu.Lock()
		c.sawRestart = true
		c.mu.Unlock()
		if c.restartErr != nil {
			return "", c.restartErr
		}
	}
	return out, err
}

// restartRan reports, under its own lock, whether `systemctl restart sfpanel`
// went through this Commander — safe to poll from the test goroutine while the
// restart runs in the background.
func (c *restartFailCommander) restartRan() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sawRestart
}

// buildRunUpdateToRestartHarness stands up the full RunUpdate scaffolding —
// fake release server with a real tarball, a long-lived "current" binary whose
// .bak copy keeps the spawned watchdog alive past the liveness probe, and the
// staged DB/config — so execution reaches the systemd restart branch. It
// returns the wired Handler and the recorded-call accessor.
//
// The current binary is a shell script that sleeps; its .bak copy is what the
// watchdog execs, so the watchdog process stays alive long enough for
// watchdogAlive() to report true and the handler to proceed to the restart.
func buildRunUpdateToRestartHarness(t *testing.T, cmd commonExec.Commander) *Handler {
	t.Helper()

	const (
		archiveName   = "sfpanel_0.12.5_linux_amd64.tar.gz"
		checksumsName = "checksums.txt"
		releaseTag    = "v0.12.5"
	)

	if !strings.Contains(archiveName, "_"+runtime.GOARCH+".") {
		t.Skipf("test fixture assumes amd64 asset naming, host is %s", runtime.GOARCH)
	}

	var archiveBuf bytes.Buffer
	gw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gw)
	newBinary := []byte("NEW sfpanel binary payload")
	if err := tw.WriteHeader(&tar.Header{Name: "sfpanel", Size: int64(len(newBinary)), Mode: 0755, Typeflag: tar.TypeReg}); err != nil {
		t.Fatalf("writing tar header: %v", err)
	}
	if _, err := tw.Write(newBinary); err != nil {
		t.Fatalf("writing tar body: %v", err)
	}
	_ = tw.Close()
	_ = gw.Close()

	realHash := sha256.Sum256(archiveBuf.Bytes())
	checksumsBody := fmt.Sprintf("%s  %s\n", hex.EncodeToString(realHash[:]), archiveName)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archiveBuf.Bytes())
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksumsBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{
			TagName: releaseTag,
			Assets: []release.Asset{
				{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
				{Name: checksumsName, BrowserDownloadURL: srv.URL + "/checksums"},
			},
		})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	withReleaseAPI(t, srv.URL+"/")

	// A long-lived "current" binary: a shell script that sleeps. The backup step
	// copies it to <execPath>.bak; the watchdog execs that .bak, so the watchdog
	// process stays alive across the liveness probe (unlike /bin/false, which
	// exits immediately).
	dir := t.TempDir()
	execPath := filepath.Join(dir, "sfpanel")
	if err := os.WriteFile(execPath, []byte("#!/bin/sh\nsleep 5\n"), 0755); err != nil {
		t.Fatalf("staging long-lived fake current binary: %v", err)
	}
	withExecutable(t, execPath)

	h := newHandler("0.12.4")
	h.Cmd = cmd
	// Port > 0 so the watchdog block runs; the sleeping watchdog never actually
	// polls the URL, it just needs to stay alive for the liveness probe.
	h.Port = 65000
	h.DBPath = filepath.Join(dir, "sfpanel.db")
	h.ConfigPath = filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(h.DBPath, []byte("db"), 0600); err != nil {
		t.Fatalf("staging db: %v", err)
	}
	if err := os.WriteFile(h.ConfigPath, []byte("cfg"), 0600); err != nil {
		t.Fatalf("staging config: %v", err)
	}
	return h
}

// TestRunUpdate_SystemdRestartFailureSelfExits pins Task 3.3: the self-update
// systemd restart now runs synchronously through the injected Commander
// (h.Cmd.Run) instead of fire-and-forget exec.Command(...).Start(). The OLD
// code's raw exec never touched h.Cmd, so the MockCommander recorded no
// `systemctl restart` — these assertions fail RED against it. The new code
// records the call and, on a restart FAILURE, self-exits so Restart=always
// reloads the freshly-staged binary.
func TestRunUpdate_SystemdRestartFailureSelfExits(t *testing.T) {
	withSystemdActive(t, true)
	withRestartFlushDelay(t, 5*time.Millisecond)

	cmd := &restartFailCommander{
		MockCommander: commonExec.NewMockCommander(),
		restartErr:    errors.New("Failed to restart sfpanel.service: Unit sfpanel.service is masked."),
	}
	h := buildRunUpdateToRestartHarness(t, cmd)

	before := exitCount.Load()

	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected SSE 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"step":"complete"`) {
		t.Errorf("expected step:complete (restart branch reached), got %q", body)
	}

	// Poll for the restart goroutine: it sleeps restartFlushDelay (5ms here),
	// runs `systemctl restart` (errors), then calls exitProcess().
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cmd.restartRan() && exitCount.Load() > before {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if !cmd.restartRan() {
		t.Fatalf("systemctl restart was not recorded by the Commander — restart did not go through h.Cmd.Run")
	}
	if got := exitCount.Load(); got <= before {
		t.Errorf("expected exitProcess to fire on restart failure (before=%d, now=%d) — self-exit safety net did not run", before, got)
	}
}

// TestRunUpdate_SystemdRestartSuccessNoSelfExit is the success counterpart: when
// `systemctl restart` returns nil, the call is still recorded (proving it went
// through the Commander) but exitProcess is NOT invoked — on a real host systemd
// SIGTERMs the process mid-Run; with a mock that returns success the Run simply
// returns and the goroutine exits without self-killing.
func TestRunUpdate_SystemdRestartSuccessNoSelfExit(t *testing.T) {
	withSystemdActive(t, true)
	withRestartFlushDelay(t, 5*time.Millisecond)

	// No restartErr → systemctl restart returns the mock's nil-error default.
	cmd := &restartFailCommander{MockCommander: commonExec.NewMockCommander()}
	h := buildRunUpdateToRestartHarness(t, cmd)

	// Drain any restart goroutine still pending from a prior test so its
	// delayed exitProcess() is counted in `before` rather than landing inside
	// our measurement window below.
	restartWG.Wait()
	before := exitCount.Load()

	e := echo.New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	ctx := e.NewContext(req, rec)

	if err := h.RunUpdate(ctx); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}

	// Poll for the restart goroutine to record the call.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cmd.restartRan() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if !cmd.restartRan() {
		t.Fatalf("systemctl restart was not recorded by the Commander on the success path")
	}
	// Deterministically wait for THIS test's restart goroutine to finish, then
	// assert it did not self-exit. No sleep — the WaitGroup join removes the
	// flakiness of guessing how long the goroutine needs.
	restartWG.Wait()
	if got := exitCount.Load(); got != before {
		t.Errorf("exitProcess fired on a successful restart (before=%d, now=%d) — should only self-exit on failure", before, got)
	}
}

// sigtermExitError returns what os/exec reports for a child killed by SIGTERM:
// what systemctl gets when the restart it asked for stops the unit it runs in.
func sigtermExitError(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "kill -TERM $$").Run()
	if err == nil {
		t.Fatal("sh survived its own SIGTERM")
	}
	return err
}

func TestRestartUnderWay(t *testing.T) {
	if !restartUnderWay(sigtermExitError(t)) {
		t.Error("systemctl killed by SIGTERM must read as the restart under way")
	}
	if restartUnderWay(exec.Command("sh", "-c", "exit 1").Run()) {
		t.Error("a non-zero exit is a failed restart, not one under way")
	}
	if restartUnderWay(errors.New("command timed out after 5m0s")) {
		t.Error("an error that is not an exit status is a failed restart")
	}
}

// A restart that worked kills systemctl with the SIGTERM that stops the unit,
// and that was read as a failure: every self-update logged "systemctl restart
// failed" and self-exited in the middle of the shutdown the restart had begun.
func TestRunUpdate_RestartUnderWayDoesNotSelfExit(t *testing.T) {
	withSystemdActive(t, true)
	withRestartFlushDelay(t, 5*time.Millisecond)

	cmd := &restartFailCommander{MockCommander: commonExec.NewMockCommander(), restartErr: sigtermExitError(t)}
	h := buildRunUpdateToRestartHarness(t, cmd)
	restartWG.Wait()
	before := exitCount.Load()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	if err := h.RunUpdate(echo.New().NewContext(req, httptest.NewRecorder())); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	restartWG.Wait()

	if !cmd.restartRan() {
		t.Fatal("systemctl restart was not reached")
	}
	if got := exitCount.Load(); got != before {
		t.Errorf("self-exited although systemctl was killed by the stop of its own restart (before=%d, now=%d)", before, got)
	}
}

// lateWriteRecorder counts writes and flushes made after the handler returned.
// net/http releases a response's writer when its handler returns, so on a real
// server a late write and flush dereference nil and panic. ResponseRecorder
// accepts them silently, which is how the restart goroutine's restart_failed
// event got past the tests while it panicked on most live self-updates.
type lateWriteRecorder struct {
	*httptest.ResponseRecorder
	returned atomic.Bool
	late     atomic.Int32
}

func (r *lateWriteRecorder) Write(b []byte) (int, error) {
	if r.returned.Load() {
		r.late.Add(1)
	}
	return r.ResponseRecorder.Write(b)
}

func (r *lateWriteRecorder) Flush() {
	if r.returned.Load() {
		r.late.Add(1)
	}
	r.ResponseRecorder.Flush()
}

func TestRunUpdate_RestartFailureDoesNotWriteToFinishedResponse(t *testing.T) {
	withSystemdActive(t, true)
	// Long enough that RunUpdate has returned, and the recorder knows it,
	// before the restart goroutine runs.
	withRestartFlushDelay(t, 50*time.Millisecond)

	cmd := &restartFailCommander{
		MockCommander: commonExec.NewMockCommander(),
		restartErr:    errors.New("Failed to restart sfpanel.service: Unit sfpanel.service is masked."),
	}
	h := buildRunUpdateToRestartHarness(t, cmd)
	restartWG.Wait()
	before := exitCount.Load()

	rec := &lateWriteRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil)
	if err := h.RunUpdate(echo.New().NewContext(req, rec)); err != nil {
		t.Fatalf("RunUpdate returned error: %v", err)
	}
	rec.returned.Store(true)
	restartWG.Wait()

	if got := exitCount.Load(); got <= before {
		t.Fatalf("a restart that failed must still self-exit (before=%d, now=%d)", before, got)
	}
	if n := rec.late.Load(); n != 0 {
		t.Errorf("the restart goroutine wrote to the response %d times after RunUpdate returned", n)
	}
}

// RestoreBackup restarts the same way and read the same SIGTERM as a failure.
func TestRestoreBackup_RestartUnderWayDoesNotSelfExit(t *testing.T) {
	withSystemdActive(t, true)
	withRestartFlushDelay(t, 5*time.Millisecond)

	h, _ := restoreHandler(t)
	cmd := &restartFailCommander{MockCommander: commonExec.NewMockCommander(), restartErr: sigtermExitError(t)}
	h.Cmd = cmd
	archive := buildTarGz(t, []tarEntry{
		{name: "sfpanel.db", typeflag: tar.TypeReg, body: validSQLiteDBBytes(t)},
		{name: "config.yaml", typeflag: tar.TypeReg, body: []byte("server:\n  port: 3628\n")},
	})
	restartWG.Wait()
	before := exitCount.Load()

	if rec := runRestore(t, h, archive); rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	restartWG.Wait()

	if !cmd.restartRan() {
		t.Fatal("systemctl restart was not reached")
	}
	if got := exitCount.Load(); got != before {
		t.Errorf("self-exited although systemctl was killed by the stop of its own restart (before=%d, now=%d)", before, got)
	}
}

// realInOwnScope is the launcher RunUpdate uses outside tests; TestMain
// swaps inOwnScope for a pass-through.
var realInOwnScope = inOwnScope

// Under systemd the update watchdog starts in a scope of its own, out of
// sfpanel.service's control group: the restart it watches stops everything
// in that group, and the watchdog died with the panel it was there to roll
// back. Without systemd there is no unit to leave, and no systemd-run.
func TestRunUpdate_WatchdogStartsInItsOwnScopeUnderSystemd(t *testing.T) {
	for _, systemd := range []bool{true, false} {
		t.Run(fmt.Sprintf("systemd=%v", systemd), func(t *testing.T) {
			withSystemdActive(t, systemd)
			withRestartFlushDelay(t, 5*time.Millisecond)
			var scoped []string
			prev := inOwnScope
			inOwnScope = func(unit string, argv []string) []string {
				scoped = append([]string{unit}, argv...)
				return argv
			}
			t.Cleanup(func() { inOwnScope = prev })

			cmd := &restartFailCommander{MockCommander: commonExec.NewMockCommander()}
			h := buildRunUpdateToRestartHarness(t, cmd)
			restartWG.Wait()
			rec := httptest.NewRecorder()
			c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil), rec)
			if err := h.RunUpdate(c); err != nil {
				t.Fatalf("RunUpdate: %v", err)
			}
			restartWG.Wait()
			if !strings.Contains(rec.Body.String(), `"step":"complete"`) {
				t.Fatalf("the update stopped short of the restart: %s", rec.Body.String())
			}
			if !systemd {
				if scoped != nil {
					t.Fatalf("without systemd the watchdog went through systemd-run: %q", scoped)
				}
				return
			}
			if len(scoped) < 3 || !strings.HasPrefix(scoped[0], "sfpanel-update-watchdog-") || scoped[2] != "watchdog-update" {
				t.Fatalf("under systemd the watchdog started as %q, want it in a scope of its own named sfpanel-update-watchdog-*", scoped)
			}
		})
	}
}

// The watchdog probes the panel at the address everything on this node
// reaches it by (paneltls.Self). Over http against a panel that serves only
// TLS its probe fails for all of its 90 seconds, and it then rolls the binary
// and the database back on an update that worked.
func TestRunUpdate_WatchdogProbesThePanelOverTLS(t *testing.T) {
	withSystemdActive(t, true) // the scope launcher is where the argv shows
	withRestartFlushDelay(t, 5*time.Millisecond)
	var argv []string
	prev := inOwnScope
	inOwnScope = func(_ string, a []string) []string { argv = a; return a }
	t.Cleanup(func() { inOwnScope = prev })

	h := buildRunUpdateToRestartHarness(t, &restartFailCommander{MockCommander: commonExec.NewMockCommander()})
	h.TLSEnabled = true
	restartWG.Wait()
	rec := httptest.NewRecorder()
	if err := h.RunUpdate(echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/api/v1/system/update", nil), rec)); err != nil {
		t.Fatalf("RunUpdate: %v", err)
	}
	restartWG.Wait()
	want := fmt.Sprintf("https://127.0.0.1:%d/api/v1/system/info", h.Port)
	if len(argv) < 5 || argv[4] != want {
		t.Fatalf("the watchdog started as %q, want it to probe %s: %s", argv, want, rec.Body)
	}
}

func TestInOwnScope_StartsATransientScope(t *testing.T) {
	got := realInOwnScope("sfpanel-update-watchdog-1", []string{"/usr/local/bin/sfpanel.bak", "watchdog-update"})
	want := []string{"systemd-run", "--scope", "--collect", "--unit=sfpanel-update-watchdog-1", "/usr/local/bin/sfpanel.bak", "watchdog-update"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inOwnScope = %q, want %q", got, want)
	}
}
