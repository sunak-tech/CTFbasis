# CTFbasis

**English** | [日本語](README.ja.md)

Standalone Kubernetes platform for dynamic CTF challenge hosting and per-user isolated instances.

```text
[ CTFd (Independent VM + ctfbasis_sso) ] <-- HMAC + Redis nonce SSO --> [ CTFbasis (3-Tier k3s) ]
```

CTFd handles scoreboards, teams, and flags; CTFbasis handles `docker save` tar push (`go-containerregistry`, no `docker.sock`, `@sha256` pinned), isolated execution, routing, and automatic TTL cleanup.

## Challenge Types

| Type | Isolation | Access |
|---|---|---|
| `web_shared` | Shared Pod (`ctf-shared`) | `web-<id>.<domain>` |
| `web_private` | Per-user NS (`inst-<id>`) | `inst-<id>.<domain>` |
| `pwn` | Per-user NS (`inst-<id>`) | TCP NodePort (`30000-31000`) |
| `ssh` | Per-user NS (`inst-<id>`) | SSH NodePort (`32000-32767`) + one-time password |
| `boot2root` | Per-user NS (`inst-<id>`) | SSH NodePort (`32000-32767`) + one-time password (SUID enabled) |

## Role Workflows

- **Author (`/author/challenges`)**: Create challenge → upload `docker save` `.tar` (API default `512MB`; **100MB max via Cloudflare Free Tunnel** — use `kubectl port-forward` for larger images) + `internal_port` → **Publish** → 1-click copy CTFd deep-link Markdown. Re-uploading a published `web_shared` auto-rolls out the Pod/Service. Note: standard `nginx:alpine` fails on Web challenges because `CHOWN` is dropped — use non-root images (e.g., `nginxinc/nginx-unprivileged:alpine`). See [Challenge Authoring Guide](docs/challenge-authoring-guide.md).
- **Player (`/challenges`, `/instances`)**: Open `web_shared` URL directly, or **Spawn** isolated instances (default `3`/user, auto TTL cleanup). Restart or destroy from `/instances`; SSH passwords are shown once.
- **Admin (`/admin`)**: View stats/challenges/instances/users, change roles, force-destroy instances, or trigger manual cleanup (auto-runs every `CLEANUP_INTERVAL_SECONDS`, default `60s`).

## Quick Start

### Local (`dev-k3d`)
Requires Docker, `k3d`, `kubectl`. Full steps: [docs/local-k3d-verification.md](docs/local-k3d-verification.md).

```bash
bash scripts/dev-cluster.sh
# Create ctfbasis-secrets, build/push api & web, then:
kubectl apply -k k8s/apps/overlays/dev-k3d
```

### Production (`prod-proxmox`, 3-Tier k3s)
Full Runbook & env reference: [docs/secure-infra-blueprint.md](docs/secure-infra-blueprint.md).

```bash
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl apply -k k8s/platform/policies
# Create zot-htpasswd Secret, then:
kubectl apply -f k8s/platform/zot/zot.yaml
# Create ctfbasis-secrets & cloudflared-token, then:
kubectl apply -k k8s/apps/overlays/prod-proxmox
```

## Security Highlights

- **3-Tier Isolation**: Dedicated Control-Plane / System / Challenge nodes (`ctf.io/pool` taints, `ValidatingAdmissionPolicy`, `CiliumClusterwideNetworkPolicy`, PSA `baseline`, Proxmox FW).
- **Sandboxed Runtime**: gVisor (`runsc`) default, per-type `SecurityContext`, `@sha256` digest-pinned OCI images (no `docker.sock`).
- **Auth & Anti-DoS**: `HttpOnly; SameSite=Lax; Path=/api/auth` refresh cookies, Redis `--requirepass` + rate limits, fail-closed Redis `nonce` for CTFd SSO, per-instance HMAC tokens for SSH callbacks.

## Repository Layout

```text
CTFbasis/
├── api/                    # Go + Echo v4 API (PostgreSQL/sqlc, Redis, K8s driver)
├── web/                    # Next.js App Router + TypeScript UI
├── ctfd-plugin/            # CTFd SSO plugin (HMAC + nonce, zero DB changes)
├── k8s/
│   ├── platform/           # Helmfile (Cilium, cert-manager, Traefik, Zot) & policies
│   └── apps/               # Kustomize base + dev-k3d / prod-proxmox overlays
├── challenge-base-images/  # Base images (web-base, pwn-base, ssh-base)
├── scripts/                # Local k3d setup (dev-cluster.sh)
├── .github/workflows/      # CI (tests/build/kustomize) & GHCR release (v* tags)
└── docs/                   # Active docs (index: docs/README.md)
```

## Documentation

- [Documentation Index](docs/README.md)
- [Challenge Authoring Guide](docs/challenge-authoring-guide.md)
- [CTFd SSO Contract (v2)](docs/ctfd-sso-contract.md)
- [CTFd SSO Plugin](ctfd-plugin/README.md)
- [Local k3d Verification](docs/local-k3d-verification.md)
- [Cloudflare Tunnel & Access Guide](docs/cloudflare-tunnel-guide.md)
- [Proxmox Secure Infrastructure & Runbook](docs/secure-infra-blueprint.md)
- Configuration reference: [.env.example](.env.example)

## License

[MIT License](LICENSE)
