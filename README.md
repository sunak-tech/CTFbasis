# CTFbasis

**English** | [日本語](README.ja.md)

Standalone CTF challenge distribution and per-user instance orchestration platform built on Kubernetes.

> **Status:** Active development. Verified on local `k3d`; CTFd SSO plugin included in [ctfd-plugin/](ctfd-plugin/README.md); production Proxmox VE deployment is in progress.

## Overview

CTFbasis decouples dynamic challenge hosting from CTFd. CTFd focuses on scoreboards, flag submission, and teams (on an independent VM), while CTFbasis handles OCI image pushing (`docker save` tar via `go-containerregistry`, no `docker.sock`), per-user isolated containers, dynamic routing, and automatic TTL cleanup.

```text
[ CTFd (Independent VM) ]  <-- HMAC + Redis nonce SSO -->  [ CTFbasis (3-Tier k3s) ]
```

## Challenge Types

| Type | Isolation | Access |
|---|---|---|
| `web_shared` | Shared Deployment (`ctf-shared`) | Subdomain URL (`web-<id>.<domain>`) |
| `web_private` | Per-user Namespace (`inst-<id>`) | Subdomain URL (`inst-<id>.<domain>`) |
| `pwn` | Per-user Namespace (`inst-<id>`) | TCP NodePort (`30000-31000`) |
| `ssh` | Per-user Namespace (`inst-<id>`) | SSH NodePort (`32000-32767`) + one-time password |
| `boot2root` | Per-user Namespace (`inst-<id>`) | SSH NodePort (`32000-32767`) + one-time password (SUID enabled) |

## Usage

### 1. Author (`/author/challenges`)
1. Build your challenge container and export it (`docker save my-chall:latest -o my-chall.tar`, max `512MB` by default).
2. Create a challenge (type, resources, optional `runtime_class`: default / `gvisor` / `runc` / `kata`).
3. Upload the `.tar` with its container listening port (`internal_port`) and click **Publish**.
   - Re-uploading to an already-published `web_shared` challenge automatically rolls out the updated image/port.
   - See [Challenge Authoring Guide](docs/challenge-authoring-guide.md) for non-root/port constraints.

### 2. Player (`/challenges`, `/instances`)
- **`web_shared`**: Open the shared URL directly (does not count toward instance quota).
- **`web_private` / `pwn` / `ssh` / `boot2root`**: Click **Spawn** (default cap: `3` active instances/user). SSH credentials are fetched automatically and displayed once. Instances can be **restarted** or **destroyed** from `/instances`.

### 3. Admin (`/admin`)
- View platform stats, all challenges, all instances, and all users.
- Promote/demote user roles (`player` / `author` / `admin`) and **force-destroy** any active instance.
- **Automatic cleanup**: A background worker automatically destroys expired instances and orphan `inst-*` namespaces every `CLEANUP_INTERVAL_SECONDS` (default `60s`). The **Cleanup** button in `/admin` triggers an immediate manual run.

## Quick Start

### Local Development (`dev-k3d`)
Requires Docker, `k3d`, and `kubectl`.

```bash
# 1. Start pseudo 3-tier k3d cluster + local registry (k3d-ctfbasis-reg:5000)
bash scripts/dev-cluster.sh

# 2. Create ctfbasis-secrets (see docs/local-k3d-verification.md), build/push api & web, then deploy
kubectl apply -k k8s/apps/overlays/dev-k3d
```

Full walkthrough (secrets, image builds, security boundary tests): [Local k3d Verification Guide](docs/local-k3d-verification.md).

### Production (`prod-proxmox`, 3-Tier k3s)
Uses 2-stage Helmfile bootstrap (`k8s/platform/`) + Kustomize (`k8s/apps/overlays/prod-proxmox`):

```bash
# Stage 1: Core platform (Cilium, cert-manager, Traefik)
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync

# Apply internal CA, Zot htpasswd secret, and policies
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl apply -k k8s/platform/policies

# Stage 2: Zot OCI Registry (TLS + RBAC)
helmfile -f k8s/platform/helmfile.yaml -l stage=registry sync

# Deploy CTFbasis apps (after creating ctfbasis-secrets & cloudflared-token)
kubectl apply -k k8s/apps/overlays/prod-proxmox
```

Monitoring (Prometheus/Loki/Tetragon) and ArgoCD are optional add-ons; the default stack is lightweight (`metrics-server` + `/admin` + Cilium Hubble). Full Runbook: [Secure Infrastructure Blueprint](docs/secure-infra-blueprint.md).

## Key Configuration

See [.env.example](.env.example) and [k8s/apps/base/challenge-api.yaml](k8s/apps/base/challenge-api.yaml) for the full list.

| Variable | Default | Description |
|---|---|---|
| `DEBUG` | `false` | Must be `false` in production (enforces >=32-byte non-placeholder secrets) |
| `COOKIE_SECURE` | `!DEBUG` | `Secure` flag on `HttpOnly` refresh cookie (`false` for local HTTP, `true` for HTTPS) |
| `ALLOW_SELF_REGISTER` | `true` (`false` in prod) | Enables `/api/auth/register` and registration UI |
| `DEFAULT_TTL_SECONDS` | `1800` | Default instance lifetime (seconds) |
| `CLEANUP_INTERVAL_SECONDS` | `60` | Background expired-instance & orphan-namespace cleanup interval |
| `MAX_INSTANCES_PER_USER` | `3` | Max concurrent active instances per user |
| `MAX_TOTAL_INSTANCES` | `100` | Cluster-wide active instance cap (`0` = unlimited) |
| `RATE_LIMIT_AUTH_PER_MIN` / `_SPAWN_PER_MIN` | `20` / `10` | Redis-backed rate limits per minute (`0` = disabled) |
| `DEFAULT_RUNTIME_CLASS` | `gvisor` | Default sandbox RuntimeClass (`gvisor` / `runc` / `kata` / `none`) |
| `WEB_REQUIRE_NON_ROOT` | `false` | Set `true` to enforce `runAsNonRoot: true` on Web challenges |
| `CTFD_SSO_SECRET` | `""` | Shared HMAC secret for CTFd SSO (empty disables `/api/auth/sso/ctfd`) |

## Security Highlights

- **3-Tier Isolation**: Dedicated Control-Plane, System, and Challenge nodes (`ctf.io/pool` taints + `ValidatingAdmissionPolicy` + `CiliumClusterwideNetworkPolicy` + PSA `baseline`).
- **Sandboxed Execution**: gVisor (`runsc`) default, per-type `SecurityContext`, `@sha256` digest-pinned OCI images (no `docker.sock`).
- **Auth & Anti-DoS**: `HttpOnly; SameSite=Lax; Path=/api/auth` refresh cookies, JWT `token_type` enforcement, Redis `--requirepass` + rate limiting, fail-closed Redis `nonce` replay protection for CTFd SSO, and per-instance HMAC tokens for SSH credential callbacks.

## Repository Layout

```text
CTFbasis/
├── api/                    # Go + Echo v4 API (PostgreSQL/sqlc, Redis, K8s driver)
├── web/                    # Next.js (App Router) + TypeScript UI
├── ctfd-plugin/            # CTFd SSO plugin (HMAC + nonce, zero CTFd DB changes)
├── k8s/
│   ├── platform/           # Helmfile (Cilium, cert-manager, Traefik, Zot) & policies
│   └── apps/               # Kustomize base + dev-k3d / prod-proxmox overlays
├── challenge-base-images/  # Base Dockerfiles (web-base, pwn-base, ssh-base)
├── scripts/                # Local k3d setup script (dev-cluster.sh)
├── .github/workflows/      # CI (go vet/test -race, sqlc diff, next build, kustomize)
└── docs/                   # Active docs & archived specs (docs/history/)
```

## Documentation

- [Challenge Authoring Guide](docs/challenge-authoring-guide.md)
- [Local k3d Verification Guide](docs/local-k3d-verification.md)
- [3-Tier Proxmox Secure Infrastructure Blueprint & Runbook](docs/secure-infra-blueprint.md)
- [CTFd SSO Contract (v2, nonce + HttpOnly Cookie)](docs/ctfd-sso-contract.md)
- [CTFd SSO Plugin Guide](ctfd-plugin/README.md)
- [Repository Consistency Audit Report](docs/repo-consistency-audit-2026-12-11.md)

## License

[MIT License](LICENSE)
