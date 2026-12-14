# CTFbasis Batch 3・Batch 4・CTFd SSO `nonce`・GitHub Actions CI 実装計画

- **作成日**: 2026-12-14
- **前提コミット**: `450830b`（Batch 2 完了時点、`premain` ブランチ）
- **目的**: リポジトリ内で完結する残タスク（フロントエンド認証・UX 仕上げ、K8s/セキュリティポリシー仕上げ、CTFd SSO リプレイ防止、GitHub Actions CI）を一括実装し、アプリ・IaC 層のコード開発を完了状態にする。
- **対象外（後回し / 任意オプション）**:
  - Proxmox VE 本番 4 VM 構築（Phase 1〜5）
  - CTFd プラグイン本体（別リポジトリ・独立 VM 維持）
  - 任意オプション：ArgoCD（導入時は `k8s/apps/overlays/prod-proxmox` と `k8s/platform/policies/` のみ管理）、拡張監視（Prometheus/Grafana/Loki/Tetragon。標準は `metrics-server` + `/admin` + Cilium Hubble）

---

## 確定した設計方針（2026-12-14 `/grill-me` 決定事項）

1. **`refresh_token` の `HttpOnly` Cookie 化（`MED-12`）**
   - レスポンス JSON から `refresh_token` を除外し、`HttpOnly` Cookie のみで配布する。
   - 属性は最小権限: `HttpOnly: true`, `SameSite: Lax`, `Path: "/api/auth"`, `Secure: cfg.CookieSecure`（環境変数 `COOKIE_SECURE`、未設定時は `!cfg.Debug`）。
   - `POST /api/auth/refresh` は Cookie を優先して読み取り、Cookie 不在時のみ JSON ボディ `{ "refresh_token": "..." }` にフォールバック（curl / テスト互換）。
   - `POST /api/auth/logout` を追加し、`Max-Age: -1`（同一属性 `Path: "/api/auth"` 等）で Cookie を確実に破棄する。
   - フロントエンド `apiFetch` / `auth.ts` に `credentials: "include"` を統一適用し、Go 側 CORS の `AllowCredentials: true`（明示的オリジン指定）と整合させる。
2. **管理者の任意インスタンス強制破棄 & プレイヤー再起動 UI（`MED-11`）**
   - `DELETE /api/admin/instances/:id`（`admin` ロール専用）を追加し、`/admin` インスタンス一覧に「強制破棄」ボタンを設置。
   - `/instances` に「再起動」ボタン（`POST /api/instances/:id/restart`）を追加。
3. **`helmfile.yaml` ブートストラップ整理（`MED-14`）**
   - `k8s/platform/helmfile.yaml` に `labels: { stage: base | registry }` を付与し、2 段階ブートストラップ手順（`stage=base` → `internal-ca.yaml` & `zot-htpasswd` Secret → `stage=registry`）を `docs/secure-infra-blueprint.md` に明文化。
4. **Zot タグ列挙プロキシ撤去（`MED-15`）**
   - 未使用の `k8s/platform/zot/zot-proxy-config.yaml` を削除し、Zot 構成をシンプルに保つ。
5. **CTFd SSO `nonce` リプレイ防止（Redis `SET ... NX EX`）**
   - `POST /api/auth/sso/ctfd` に必須フィールド `nonce`（16 文字以上）を追加し、HMAC-SHA256 署名対象を `"{ctfd_user_id}:{username}:{timestamp}:{nonce}"` に更新。
   - Redis キー `sso:nonce:<nonce>` を `SET ... NX EX <ttl>` で原子的に消費する。
   - **TTL**: `2 * CTFD_SSO_MAX_SKEW_SECONDS + 60` 秒（既定 120s → **300 秒**）。署名有効幅（`±maxSkew`）より必ず長く設定し、有効期限内のリプレイを完全遮断。
   - **障害時挙動**: **Fail-Closed**（Redis ストア未設定または接続エラー時は `503 Service Unavailable` で認証拒否）。既に消費済み `nonce` は `401 Unauthorized`。
6. **GitHub Actions CI**
   - 外部 DB / Redis なしでそのままグリーンに通る構成（`go vet` / `go test -race ./...` / `sqlc diff` / `pnpm build` / `kubectl kustomize`）。

---

## ワークストリーム別 実装仕様

並列実行（`/swarm`）や段階実行（`/goal`）がしやすいよう、変更ファイルが衝突しにくい 4 つのワークストリームに分割する。

### Workstream A: Backend 認証 Cookie・公開設定・Admin 強制破棄・SSO `nonce`

対象ファイル:
- `api/internal/config/config.go`, `api/internal/config/config_test.go`
- `api/internal/middleware/ratelimit.go`（または新規 `api/internal/auth/nonce.go`）
- `api/internal/handler/auth.go`, `api/internal/handler/handler.go`, `api/internal/handler/admin.go`
- `api/internal/service/instance.go`
- `api/internal/router/router.go`, `api/internal/router/router_test.go`
- `.env.example`, `.docker.env.example`

実装詳細:
1. **Config (`COOKIE_SECURE`)**:
   - `CookieSecure bool` を追加。環境変数 `COOKIE_SECURE` が設定されていればその値、未設定時は `!cfg.Debug` を既定値にする。
   - `.env.example` / `.docker.env.example` / `k8s/apps/base/challenge-api.yaml` / `k8s/apps/overlays/dev-k3d/patch-dev.yaml` に `COOKIE_SECURE` を追記（`dev-k3d` は `"false"`, `base`/`prod` は `"true"`）。
2. **HttpOnly Refresh Cookie (`MED-12`)**:
   - `handler/auth.go` に `setRefreshTokenCookie(c, token)` / `clearRefreshTokenCookie(c)` ヘルパーを追加:
     - Name: `ctfbasis_refresh_token`
     - `Path: "/api/auth"`, `HttpOnly: true`, `SameSite: http.SameSiteLaxMode`, `Secure: h.Cfg.CookieSecure`, `MaxAge: 7*24*3600`（破棄時は `MaxAge: -1`, `Value: ""`）
   - `Login`, `Register`, `Refresh`, `SSOCTFd` のレスポンス型を `accessTokenResponse{ AccessToken string }` に統一し、`refresh_token` は Cookie のみで配布する。
   - `Refresh`: Cookie `ctfbasis_refresh_token` を優先取得し、空の場合のみ JSON ボディ `{ "refresh_token": "..." }` にフォールバック。
   - `Logout`: `POST /api/auth/logout` を追加し、`clearRefreshTokenCookie(c)` を実行して `204 No Content` を返す。
3. **認証公開設定エンドポイント (`MED-10`)**:
   - `GET /api/auth/config`（認証不要）を追加し、`{ "allow_self_register": h.Cfg.AllowSelfRegister }` を返す。
4. **Admin 任意インスタンス強制破棄 (`MED-11`)**:
   - `InstanceService.ForceDestroyInstance(ctx, instanceID)` を追加（所有者チェックなし、UUID 不正は `ErrInvalidInput`、不存在は `ErrInstanceNotFound`、`terminated` 済みは no-op）。
   - `handler/admin.go` に `DeleteAdminInstance` (`DELETE /api/admin/instances/:id`) を追加し、`router.go` の `admin` グループへ登録。
5. **CTFd SSO `nonce` リプレイ防止**:
   - `NonceStore` インタフェース `Consume(ctx, nonce string, ttl time.Duration) (consumed bool, err error)` と Redis 実装（`SetNX(ctx, "sso:nonce:"+nonce, "1", ttl)`）を追加。
   - `ssoCTFdRequest` に `Nonce string` を追加。必須・16 文字以上を検証し、HMAC 署名対象を `fmt.Sprintf("%d:%s:%d:%s", req.CTFdUserID, req.Username, req.Timestamp, req.Nonce)` に変更。
   - 署名検証後、TTL `time.Duration(h.Cfg.CTFdSSOMaxSkewSeconds*2+60) * time.Second` で `NonceStore.Consume` を実行:
     - `h.NonceStore == nil` または `err != nil` → **`503 Service Unavailable`**（Fail-Closed）
     - `!consumed`（既使用）→ **`401 Unauthorized`**（`"sso nonce already used"`）
   - ユニットテスト（スタブ `NonceStore` で初回成功・2回目 401・ストア障害時 503・Cookie 発行/破棄/リフレッシュ・`GET /api/auth/config`・`DELETE /api/admin/instances/:id` の RBAC）。

---

### Workstream B: Frontend 認証 Cookie 移行・UX・`runtime_class`・Probe (`Batch 3`)

対象ファイル:
- `web/src/lib/auth.ts`, `web/src/lib/api-client.ts`, `web/src/lib/types.ts`, `web/src/lib/instance-tracker.ts`
- `web/src/app/layout.tsx`
- `web/src/app/healthz/route.ts`（新規）
- `web/src/app/login/page.tsx`, `web/src/app/register/page.tsx`, `web/src/app/sso/sso-handler.tsx`
- `web/src/app/(protected)/instances/page.tsx`, `web/src/app/(protected)/admin/page.tsx`
- `web/src/app/(protected)/author/challenges/new/page.tsx`, `web/src/app/(protected)/author/challenges/[id]/page.tsx`
- `web/src/components/ConnectionInfo.tsx`
- `k8s/apps/base/web.yaml`（Probe パスを `/healthz` へ変更）

実装詳細:
1. **認証 Cookie & トークン状態管理 (`MED-12`)**:
   - `auth.ts`: `refresh_token` の `localStorage` 保存・読取を廃止し、`access_token` のみ保持。
   - `isAuthenticated()`: JWT ペイロードの `exp` を確認し、期限切れ（または不正 JWT）の場合は `false`（ただしリフレッシュ可能な設計とする場合は保護レイアウトまたは初回 API 失敗時に自動リフレッシュ）。
   - `refreshTokens()`: モジュールレベルの `refreshInFlight: Promise<boolean> | null` で **single-flight 化**し、`POST /api/auth/refresh` を `credentials: "include"` で実行。
   - `logout()`: `POST /api/auth/logout`（`credentials: "include"`、失敗しても続行）を呼んだ上で、`access_token` と `clearKnownInstances()`（`ctfbasis_known_instances`）を両方消去して `/login` へ遷移。
   - `api-client.ts`: 全 `fetch` に `credentials: "include"` を付与。
   - `instances/page.tsx`: `GET /api/instances/:id` が `403` または `404` を返したら `forgetInstance(id)` でトラッカーから除去。
2. **操作 UI 追加 (`MED-11`)**:
   - `instances/page.tsx`: 各アクティブインスタンスに「再起動」ボタン（`POST /api/instances/:id/restart`、実行中状態＋完了メッセージ表示）を追加。
   - `admin/page.tsx`: 全インスタンス一覧の非 `terminated` 行に「強制破棄」ボタン（確認ダイアログ → `DELETE /api/admin/instances/:id` → 一覧再取得）を追加。
3. **`runtime_class` Author UI (`MED-09`)**:
   - `types.ts`: `RUNTIME_CLASSES = ["", "gvisor", "runc", "kata"] as const`、`ApiChallenge` / `Challenge` / `CreateChallengeRequest` / `UpdateChallengeRequest` に `runtime_class` を追加。
   - `author/challenges/new/page.tsx` と `[id]/page.tsx`: `RuntimeClass` セレクトボックス（既定 / `gvisor` / `runc` / `kata`）を追加。
4. **`ALLOW_SELF_REGISTER=false` UX (`MED-10`)**:
   - `login/page.tsx`: マウント時に `GET /api/auth/config` を取得し、`allow_self_register === false` の場合は新規登録リンクを非表示にする。
   - `register/page.tsx`: `GET /api/auth/config` で無効ならフォーム代わりに「現在、新規アカウント登録は無効化されています（CTFd 経由でログインしてください）」を表示。403 応答時も日本語メッセージ表示。
5. **Low 項目 (`LOW-04`〜`LOW-06`)**:
   - `LOW-04`: `web/src/app/healthz/route.ts`（`GET` -> `200 OK { "status": "ok" }`）を作成し、`k8s/apps/base/web.yaml` の `readinessProbe` / `livenessProbe` を `/healthz` へ変更（※Traefik の `/api` ルートと衝突しないよう `/healthz` を使用）。
   - `LOW-05`: `web/src/app/sso/sso-handler.tsx` に `nonce` クエリパラメータ取得＋送信、`Number.isInteger(v) && v > 0` 検証、`useRef` による React StrictMode 二重送信ガードを追加。
   - `LOW-06`: `web/src/components/ConnectionInfo.tsx` で `connHost && connPort` の存在ガードを追加、`web/src/app/layout.tsx` を `<html lang="ja">` に修正。

---

### Workstream C: Kubernetes・セキュリティポリシー仕上げ & ドキュメント同期 (`Batch 4`)

対象ファイル:
- `k8s/platform/helmfile.yaml`
- `k8s/platform/zot/zot-proxy-config.yaml`（削除）
- `k8s/platform/policies/validating-admission-policy.yaml`
- `k8s/apps/base/postgres.yaml`
- `api/internal/runtime/k8s/driver.go`, `api/internal/runtime/k8s/driver_test.go`
- `docs/secure-infra-blueprint.md`, `docs/local-k3d-verification.md`, `docs/history/ctfd-sso-contract.md`（または現行契約ドキュメント）

実装詳細:
1. **`MED-14`**: `k8s/platform/helmfile.yaml` の各リリースに `labels: { stage: base }`（`cilium`, `cert-manager`, `traefik`）および `labels: { stage: registry }`（`zot`）を付与。コメントと `docs/secure-infra-blueprint.md` に 2 段階ブートストラップ手順（`helmfile -l stage=base sync` → `internal-ca.yaml` & `zot-htpasswd` → `helmfile -l stage=registry sync`）を記載。
2. **`MED-15`**: 未使用の `k8s/platform/zot/zot-proxy-config.yaml` を削除し、参照が残っていれば整理。
3. **`MED-16` / `MED-18`**:
   - `driver.go`: 動的作成する `inst-*` Namespace に `pod-security.kubernetes.io/enforce: baseline` ラベルを付与。
   - `driver.go`: `ensureNamespace`（`ctf-shared`）にも `ctf/type: shared` と `pod-security.kubernetes.io/enforce: baseline` を付与。
   - `validating-admission-policy.yaml` Policy 2 (`deny-privileged-challenge-pods`): `hostPort` 禁止、`procMount: Unmasked` 禁止、危険 Capability（`SYS_ADMIN`, `NET_ADMIN`, `SYS_PTRACE`, `SYS_MODULE`, `DAC_READ_SEARCH`）追加禁止の CEL ルールを追加。
   - `driver_test.go`: `inst-*` および `ctf-shared` 作成時の PSA / `ctf/type` ラベル付与を検証するテストを追加。
4. **`MED-17` 残り**: `k8s/apps/base/postgres.yaml` に `seccompProfile: RuntimeDefault` およびコンテナ `securityContext`（`allowPrivilegeEscalation: false`）を追加（※公式 `postgres:16-alpine` の entrypoint が `gosu` で `postgres` ユーザーへ切り替えるため、`capabilities.drop: [ALL]` を入れる場合は `CHOWN`/`DAC_OVERRIDE`/`FOWNER`/`SETUID`/`SETGID` の要否を確認し安全に硬化する）。
5. **`MED-20` / `MED-21`**:
   - `docs/secure-infra-blueprint.md`: VAP 名・ディレクトリ構成・任意オプション（ArgoCD / 拡張監視）・2 段階 Helmfile 手順を実マニフェストへ同期。
   - `docs/local-k3d-verification.md`: 新 `dev-k3d` overlay 手順へ一本化し、旧 `k8s/system/` 参照を整理。
   - CTFd SSO 契約ドキュメントへ `nonce` 必須化と TTL / Fail-Closed 仕様を反映。

---

### Workstream D: GitHub Actions CI

対象ファイル:
- `.github/workflows/ci.yml`（新規）

実装詳細:
- トリガー: `push`（`main`, `premain`）, `pull_request`
- すべて外部 DB / Redis なしで完結する 3 ジョブを並列実行:
  1. **`api` ジョブ**: Go `1.25.x` セットアップ → `go vet ./...` → `go test -count=1 -race ./...` → `sqlc` インストール＋`sqlc diff`
  2. **`web` ジョブ**: Node `20` + `pnpm` セットアップ → `pnpm install --frozen-lockfile` → `pnpm build`（TypeScript 型チェック含む）
  3. **`k8s` ジョブ**: `kubectl` セットアップ → `kubectl kustomize k8s/apps/overlays/dev-k3d` & `kubectl kustomize k8s/apps/overlays/prod-proxmox` の検証

---

## 検証チェックリスト（完了条件）

- [ ] `cd api && go build ./... && go vet ./... && go test -count=1 -race ./... && sqlc diff` がすべて PASS
- [ ] `cd web && pnpm build`（または `./node_modules/.bin/next build`）がエラーゼロで PASS
- [ ] `kubectl kustomize k8s/apps/overlays/dev-k3d` / `prod-proxmox` がエラーゼロで生成成功
- [ ] `.github/workflows/ci.yml` の YAML 構文・コマンド整合性確認
- [ ] （ローカル `k3d` が起動中であれば）`api`/`web` 再デプロイ後、Cookie 認証（ログイン → リフレッシュ → ログアウト Cookie 破棄）・`/healthz`・`/admin` 強制破棄・`/instances` 再起動の疎通確認
