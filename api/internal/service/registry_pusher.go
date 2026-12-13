package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// ImagePusher は docker save 形式の tar アーカイブを OCI レジストリへ Push し、
// Digest 固定のイメージ参照（<host>/challenges/<challengeID>@sha256:<digest>）を返す。
type ImagePusher interface {
	PushTarball(ctx context.Context, tarPath, challengeID, tag string) (string, error)
}

// RegistryPusherConfig は OCIRegistryPusher の接続設定。
type RegistryPusherConfig struct {
	RegistryURL string
	CACertFile  string
	Username    string
	Password    string
	Insecure    bool
}

// OCIRegistryPusher は docker.sock を介さずに go-containerregistry で
// tar アーカイブから直接 OCI レジストリへ Push する実装。
type OCIRegistryPusher struct {
	registryHost string
	username     string
	password     string
	insecure     bool
	transport    http.RoundTripper
}

type tlsOnlyTransport struct {
	base http.RoundTripper
}

func (t *tlsOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		return nil, fmt.Errorf("refusing insecure %s request to %s (set REGISTRY_INSECURE=true to allow)", req.URL.Scheme, req.URL.Host)
	}
	return t.base.RoundTrip(req)
}

// NewOCIRegistryPusher は TLS / 内部CA証明書 / Basic認証設定を検証・構築して
// OCIRegistryPusher を返す。
func NewOCIRegistryPusher(cfg RegistryPusherConfig) (*OCIRegistryPusher, error) {
	host := strings.TrimSpace(cfg.RegistryURL)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimRight(host, "/")
	if host == "" {
		return nil, errors.New("registry URL is required")
	}

	var baseTransport *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		baseTransport = dt.Clone()
	} else {
		baseTransport = &http.Transport{}
	}

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if cfg.CACertFile != "" {
		pemBytes, err := os.ReadFile(cfg.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read registry CA cert %q: %w", cfg.CACertFile, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, fmt.Errorf("append registry CA cert %q: invalid PEM data", cfg.CACertFile)
		}
		tlsCfg.RootCAs = pool
	}
	baseTransport.TLSClientConfig = tlsCfg

	var rt http.RoundTripper = baseTransport
	if !cfg.Insecure {
		rt = &tlsOnlyTransport{base: baseTransport}
	}

	return &OCIRegistryPusher{
		registryHost: host,
		username:     cfg.Username,
		password:     cfg.Password,
		insecure:     cfg.Insecure,
		transport:    rt,
	}, nil
}

// PushTarball は docker save 形式の tarPath を読み込み、<host>/challenges/<challengeID>:<tag> へ
// Push した上で、キャッシュ汚染を防ぐ Digest 固定参照（@sha256:...）を返す。
func (p *OCIRegistryPusher) PushTarball(ctx context.Context, tarPath, challengeID, tag string) (string, error) {
	if strings.TrimSpace(challengeID) == "" {
		return "", errors.New("challengeID is required")
	}
	if strings.TrimSpace(tag) == "" {
		tag = "latest"
	}

	img, err := tarball.ImageFromPath(tarPath, nil)
	if err != nil {
		return "", fmt.Errorf("load image from tarball: %w", err)
	}

	digest, err := img.Digest()
	if err != nil {
		return "", fmt.Errorf("compute image digest: %w", err)
	}

	var nameOpts []name.Option
	if p.insecure {
		nameOpts = append(nameOpts, name.Insecure)
	}
	rawTag := fmt.Sprintf("%s/challenges/%s:%s", p.registryHost, challengeID, tag)
	tagRef, err := name.NewTag(rawTag, nameOpts...)
	if err != nil {
		return "", fmt.Errorf("parse target image reference %q: %w", rawTag, err)
	}

	remoteOpts := []remote.Option{
		remote.WithContext(ctx),
		remote.WithTransport(p.transport),
	}
	if p.username != "" || p.password != "" {
		remoteOpts = append(remoteOpts, remote.WithAuth(&authn.Basic{
			Username: p.username,
			Password: p.password,
		}))
	}

	if err := remote.Write(tagRef, img, remoteOpts...); err != nil {
		return "", fmt.Errorf("push image %s: %w", tagRef.Name(), err)
	}

	return fmt.Sprintf("%s/challenges/%s@%s", p.registryHost, challengeID, digest.String()), nil
}
