package service

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

var _ ImagePusher = (*OCIRegistryPusher)(nil)

func newBasicAuthRegistryServer(t *testing.T, expectedUser, expectedPass string) (*httptest.Server, string) {
	t.Helper()

	regHandler := registry.New()
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != expectedUser || pass != expectedPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="ctfbasis-test-registry"`)
			w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		regHandler.ServeHTTP(w, r)
	})

	srv := httptest.NewTLSServer(protected)
	t.Cleanup(srv.Close)

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: srv.Certificate().Raw,
	})
	caFile := filepath.Join(t.TempDir(), "registry-ca.crt")
	if err := os.WriteFile(caFile, certPEM, 0o600); err != nil {
		t.Fatalf("write CA cert file: %v", err)
	}

	return srv, caFile
}

func writeTestDockerSaveTarball(t *testing.T) (string, string) {
	t.Helper()

	img, err := random.Image(1024, 1)
	if err != nil {
		t.Fatalf("create random image: %v", err)
	}
	digest, err := img.Digest()
	if err != nil {
		t.Fatalf("compute image digest: %v", err)
	}

	tarPath := filepath.Join(t.TempDir(), "challenge.tar")
	ref := name.MustParseReference("challenge-test:latest")
	if err := tarball.WriteToFile(tarPath, ref, img); err != nil {
		t.Fatalf("write docker-save tarball: %v", err)
	}

	return tarPath, digest.String()
}

func TestOCIRegistryPusher_PushTarball_Success(t *testing.T) {
	const (
		validUser   = "api-pusher"
		validPass   = "s3cr3t-push-pass"
		challengeID = "chall-1234"
		tag         = "abcdef012345"
	)

	srv, caFile := newBasicAuthRegistryServer(t, validUser, validPass)
	tarPath, expectedDigest := writeTestDockerSaveTarball(t)
	host := strings.TrimPrefix(srv.URL, "https://")

	pusher, err := NewOCIRegistryPusher(RegistryPusherConfig{
		RegistryURL: srv.URL,
		CACertFile:  caFile,
		Username:    validUser,
		Password:    validPass,
		Insecure:    false,
	})
	if err != nil {
		t.Fatalf("NewOCIRegistryPusher failed: %v", err)
	}

	gotRef, err := pusher.PushTarball(context.Background(), tarPath, challengeID, tag)
	if err != nil {
		t.Fatalf("PushTarball failed: %v", err)
	}

	wantPrefix := fmt.Sprintf("%s/challenges/%s@sha256:", host, challengeID)
	if !strings.HasPrefix(gotRef, wantPrefix) {
		t.Fatalf("unexpected digest ref %q: want prefix %q", gotRef, wantPrefix)
	}

	digestPattern := regexp.MustCompile(`^` + regexp.QuoteMeta(host) + `/challenges/` + regexp.QuoteMeta(challengeID) + `@sha256:[0-9a-f]{64}$`)
	if !digestPattern.MatchString(gotRef) {
		t.Fatalf("returned ref %q does not match expected <host>/challenges/<id>@sha256:<64-hex> format", gotRef)
	}

	wantExact := fmt.Sprintf("%s/challenges/%s@%s", host, challengeID, expectedDigest)
	if gotRef != wantExact {
		t.Fatalf("returned ref = %q, want %q", gotRef, wantExact)
	}
}

func TestOCIRegistryPusher_PushTarball_WrongBasicAuthFails(t *testing.T) {
	srv, caFile := newBasicAuthRegistryServer(t, "api-pusher", "correct-password")
	tarPath, _ := writeTestDockerSaveTarball(t)

	pusher, err := NewOCIRegistryPusher(RegistryPusherConfig{
		RegistryURL: srv.URL,
		CACertFile:  caFile,
		Username:    "api-pusher",
		Password:    "wrong-password",
		Insecure:    false,
	})
	if err != nil {
		t.Fatalf("NewOCIRegistryPusher failed: %v", err)
	}

	if _, err := pusher.PushTarball(context.Background(), tarPath, "chall-auth", "deadbeef0001"); err == nil {
		t.Fatal("expected error when pushing with wrong Basic Auth credentials, got nil")
	}
}

func TestOCIRegistryPusher_PushTarball_UntrustedTLSFails(t *testing.T) {
	srv, _ := newBasicAuthRegistryServer(t, "api-pusher", "correct-password")
	tarPath, _ := writeTestDockerSaveTarball(t)

	pusher, err := NewOCIRegistryPusher(RegistryPusherConfig{
		RegistryURL: srv.URL,
		CACertFile:  "",
		Username:    "api-pusher",
		Password:    "correct-password",
		Insecure:    false,
	})
	if err != nil {
		t.Fatalf("NewOCIRegistryPusher failed: %v", err)
	}

	if _, err := pusher.PushTarball(context.Background(), tarPath, "chall-tls", "deadbeef0002"); err == nil {
		t.Fatal("expected error when pushing to self-signed TLS registry without CA cert and Insecure=false, got nil")
	}
}
