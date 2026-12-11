# CTFbasis リポジトリ横断 整合性・リスク監査レポート

## メタデータ

| 項目 | 内容 |
| --- | --- |
| **作成日** | `2026-12-11` |
| **対象リポジトリ** | `CTFbasis` (`/home/snack/dev/personal/CTFbasis`) |
| **監査対象範囲** | Backend (`api/`, `challenge-base-images/`), Frontend (`web/`), Kubernetes / Helm / Kustomize / Scripts (`k8s/`, `scripts/`), ドキュメント・環境変数テンプレート (`README.md`, `docs/`, `.env.example`, `.docker.env.example`, `.gitignore`) |
| **実施方針** | **読み取り専用監査（既存ファイルの変更・削除・コミットは一切なし）**。Critical / High 指摘はすべてソースコード・マニフェスト原本と突き合わせて検証済み。 |

---

## エグゼクティブサマリー

### 深刻度別 件数サマリー

| 深刻度 | 件数 | 主な影響 |
| --- | ---: | --- |
| **Critical** | **2** | 本番 Proxmox クラスタでの Zot 起動失敗（CrashLoop）および全チャレンジ Pod の `ImagePullBackOff` |
| **High** | **13** | 本番デプロイ即失敗（未存在 Secret / `:latest` 参照 / IngressRoute TLS 不整合）、認証トークン混同・シークレット検査バイパス、主要 UI フロー破綻（一覧クラッシュ・`web_shared` 利用不可・SSH パスワード取得不可）、リソースリーク |
| **Medium** | **21** | 競合状態・部分失敗リーク、`/tmp` 容量逼迫による Eviction、コンテナ/PSA/VAP 硬化の抜け、フロント/バック契約ギャップ、設計書と実マニフェストの乖離 |
| **Low** | **13** | Graceful Shutdown 欠如、環境変数テンプレート細部不整合、Probe 効率、旧テンプレート・未更新タスク表・ルート直下バイナリ整理 |
| **合計** | **49** | （4 領域の重複指摘を統合済み） |

### 全体評価

Track A の IaC 整備（`k8s/platform/`・`k8s/apps/`）およびセキュリティ硬化（非 root 実行・VAP・CCNP・Zot TLS/RBAC 導入）は設計思想として堅実であり、以下の基盤部分は正常に整合していることを確認した。

- `challenge-api` の `FROM scratch` イメージに対する `runAsUser: 65532` / `runAsNonRoot: true` 設定、`/health` Probe、および `k8s/apps/base/rbac.yaml` の権限網羅性（`CleanupOrphanNamespaces` 含む）
- `web` Deployment の非 root (`1001`)・`readOnlyRootFilesystem` + `/tmp`・`/app/.next/cache` の `emptyDir` 構成
- `k8s/platform/policies/validating-admission-policy.yaml` の CEL 式構文（Kubernetes v1.30+ 互換）

一方で、**「新構成（`k8s/platform/` + `k8s/apps/`）への移行途上のつなぎ込み漏れ」**（Zot の NetworkPolicy / Probe / CA Secret、IngressRoute の `websecure` ハードコード、`prod-proxmox` のイメージピン留め欠落、旧スクリプト・README の残存）と、**「バックエンド・フロントエンド間の主要導線と認証の綻び」**（空配列 `null` 返却、`web_shared` UI 未対応、SSH ワンタイムパスワード未ポーリング、JWT `token_type` 欠如）が複数残っており、現状のまま本番デプロイまたは実運用に入ると即座に障害となる。

---

## 1. 致命的 / 高リスク（Critical / High）

実稼働・デプロイ時に即座に壊れる箇所、またはセキュリティ上の直接的な穴となる箇所。

### Critical

#### `CRIT-01` [Critical / K8s・ネットワーク] Zot 向け NetworkPolicy がワーカーノードの `containerd` イメージ Pull を遮断
- **対象ファイル**: `k8s/apps/base/networkpolicy.yaml:49-98`, `k8s/platform/zot/values.yaml:22-28`
- **問題点 / 懸念**: `zot-ingress` (`app.kubernetes.io/name: zot`) と `registry-ingress` (`app in [registry, zot]`) が TCP `:5000` への Ingress を `ctf-system` 内の `app: challenge-api` Pod のみに限定している。一方 `zot/values.yaml` は Tier 3 Challenge Worker の `containerd` から Pull させるため `externalIPs: [10.10.20.20]` を公開している。Cilium eBPF (`kubeProxyReplacement: true`) 環境ではリモートノードからの `:5000` 接続がドロップされ、全チャレンジ Pod が `ImagePullBackOff` になる。
- **推奨対応方針**: チャレンジ Pod CIDR/Namespace からの遮断は維持しつつ、ワーカーノード IP（`ipBlock`）または CiliumNetworkPolicy の `fromEntities: [host, remote-node]` から Zot `:5000` への Ingress を許可する。

#### `CRIT-02` [Critical / K8s・レジストリ] Zot Helm チャートのデフォルト HTTP Probe が TLS + htpasswd 設定と衝突し CrashLoopBackOff
- **対象ファイル**: `k8s/platform/zot/values.yaml:50-89`
- **問題点 / 懸念**: `config.json` で `http.tls`（HTTPS 専用）と `http.auth.htpasswd`（`anonymousPolicy: []`）を有効化しているが、`values.yaml` で `project-zot/zot` チャート既定の `httpGet` (`scheme: HTTP`, `/v2/`) Probe を上書きしていない。HTTPS 専用ポートへの平文 HTTP は 400 / 接続リセットとなり（HTTPS にしても無認証で 401）、Zot Pod が Readiness / Liveness に失敗して起動し続けることができない。
- **推奨対応方針**: `k8s/platform/zot/values.yaml` に `startupProbe` / `livenessProbe` / `readinessProbe` を明示追加し、`tcpSocket: { port: 5000 }`（または別途公開する無認証ヘルスエンドポイント）を使用する。

---

### High

#### `HIGH-01` [High / K8s・Docs] `prod-proxmox` が未作成 Secret `zot-tls-ca` をマウント＋設計書と実マニフェストの Secret / CA パス不整合
- **対象ファイル**: `k8s/apps/overlays/prod-proxmox/patch-prod-env.yaml:13,29-36`, `k8s/platform/cert-manager/internal-ca.yaml:21,49`, `k8s/apps/base/challenge-api.yaml:65-107`, `k8s/apps/overlays/prod-proxmox/cloudflared.yaml:38-42`, `docs/secure-infra-blueprint.md:813,819-832,1688,1738,1846`, `.docker.env.example:33`
- **問題点 / 懸念**:
  1. `patch-prod-env.yaml` が `REGISTRY_CA_CERT_FILE: "/etc/ctfbasis/ca/ca.crt"` と必須 Secret `zot-tls-ca` のマウントを定義しているが、`internal-ca.yaml` が作成するのは `ctf-internal-root-ca-secret` (`cert-manager` NS) と `zot-tls-secret` (`ctf-system` NS) のみであり、`zot-tls-ca` は存在しないため `challenge-api` が `ContainerCreating` で停止する。
  2. 設計書 Runbook (`secure-infra-blueprint.md`) と実マニフェスト間で Secret 名・キー名・パスが食い違っている（Zot Push: `ctfbasis-registry-push` vs `ctfbasis-secrets`、CA: `ctf-internal-ca-cert` `/etc/ctfbasis/certs/ca.crt` vs `zot-tls-ca` `/etc/ctfbasis/ca/ca.crt` vs `.docker.env.example` `/etc/ssl/certs/ctf-internal-ca.crt`、Cloudflare: `CLOUDFLARE_TUNNEL_TOKEN` vs `cloudflared-token` の `TUNNEL_TOKEN`）。
- **推奨対応方針**: `zot-tls-secret` から `items: [{ key: ca.crt, path: ca.crt }]` で `ca.crt` のみマウントする（`tls.key` を露出させない）か、`trust-manager` / 明文化された Secret 作成手順で `zot-tls-ca` を配布し、`secure-infra-blueprint.md` と `.docker.env.example` を実マニフェスト仕様へ統一する。

#### `HIGH-02` [High / Backend・K8s] Traefik `websecure` / `tls: {}` / `https://` のハードコードが `dev-k3d` と `prod-proxmox` の双方で不整合
- **対象ファイル**: `api/internal/runtime/k8s/driver.go:155,201,375,380,891,900`, `k8s/apps/overlays/dev-k3d/ingressroutes.yaml:8-9,23-24`, `k8s/apps/overlays/prod-proxmox/ingressroutes.yaml:8-16,24-32`, `k8s/platform/traefik/values.yaml:21-33`, `docs/secure-infra-blueprint.md:404-406`
- **問題点 / 懸念**:
  - `dev-k3d` では Portal/API が `entryPoints: [web]` (HTTP `:8080`) なのに対し、`driver.go` は `entryPoints: ["websecure"]`・`tls: {}`・`https://`（ポート指定なし）をハードコードしているため、`web_shared`/`web_private` 問題が HTTP 到達不能になる。
  - `prod-proxmox` では `ingressroutes.yaml` と `driver.go` が `websecure` + 空 `tls: {}` を使う一方、`traefik/values.yaml` に証明書設定がないため Traefik は自己署名証明書を `:443` で返し、`:80` にはルートがない。設計書 (`blueprint.md:404-406`) の `cloudflared` → `http://traefik...:80` 転送と矛盾し全ルートが 404 になる。
- **推奨対応方針**: `INGRESS_ENTRYPOINT` / `INGRESS_TLS_ENABLED` / URL スキーム（および dev 用ポート）を環境変数化し、`prod-proxmox` では `cloudflared` → Traefik 間を `web` (`:80`) に揃えるか、内部 CA 証明書を用いた `TLSStore` を `websecure` に構成する。

#### `HIGH-03` [High / K8s] `prod-proxmox` overlay に `images:` 指定がなく Docker Hub の未存在 `:latest` を参照
- **対象ファイル**: `k8s/apps/overlays/prod-proxmox/kustomization.yaml:1-11`, `k8s/apps/base/challenge-api.yaml:57`, `k8s/apps/base/web.yaml:25`
- **問題点 / 懸念**: `dev-k3d/kustomization.yaml:8-14` と異なり、`prod-proxmox/kustomization.yaml` に `images:` オーバーライドがないため、`ctfbasis/api:latest` と `ctfbasis/web:latest` をそのままデプロイし、イメージ Pull に失敗する。
- **推奨対応方針**: `prod-proxmox/kustomization.yaml` に自社レジストリ・固定タグ/ダイジェストを指す `images:` オーバーライドを追加する。

#### `HIGH-04` [High / Frontend・K8s] ビルド時埋め込み `NEXT_PUBLIC_API_BASE_URL` と別ホスト IngressRoute の結合による 404 リスク
- **対象ファイル**: `web/Dockerfile:18-20`, `web/src/lib/api-client.ts:3`, `web/src/lib/auth.ts:6`, `k8s/apps/overlays/dev-k3d/ingressroutes.yaml:11,26`, `k8s/apps/overlays/prod-proxmox/ingressroutes.yaml:11,27`
- **問題点 / 懸念**: `portal.*` と `api.*` が別ホストで配信されている一方、`web/Dockerfile` の `NEXT_PUBLIC_API_BASE_URL` の既定値は `""` である。`--build-arg` を付けずにビルドされたイメージでは `/api/*` が `portal.*` へ飛び Next.js の 404 になる。
- **推奨対応方針**: Traefik で `portal.*` の `PathPrefix(\`/api\`)` を `challenge-api:8080` へルーティングして同一オリジン化する（CORS・ビルド引数依存も解消）、またはランタイム設定注入に切り替える。

#### `HIGH-05` [High / Backend・セキュリティ] JWT の access / refresh トークンに `token_type` がなく相互流用が可能
- **対象ファイル**: `api/internal/auth/jwt.go:21-51`, `api/internal/middleware/auth.go:15-39`, `api/internal/handler/auth.go:202-231`
- **問題点 / 懸念**: access トークンと 7 日間有効な refresh トークンが同一の署名鍵・`Claims` 構造体を共有しており種別識別子がない。`middleware.JWT` は `Role == ""` の refresh トークンを `RequireRole` のない全プレイヤールート（`/api/challenges`, `/api/instances/*` 等）で受け入れてしまい、逆に `POST /api/auth/refresh` は access トークンで新たな 7 日 refresh トークンを発行できてしまう。
- **推奨対応方針**: `auth.Claims` に `TokenType` (`"access"` / `"refresh"`) を追加し、`middleware.JWT` で `"access"`、`Handler.Refresh` で `"refresh"` を厳格に検証する。

#### `HIGH-06` [High / Backend・セキュリティ] 本番シークレット起動時チェックが `.env.example` のプレースホルダ値でバイパスされる
- **対象ファイル**: `api/internal/config/config.go:121-128`, `.env.example:27,65`, `.docker.env.example:26,57`
- **問題点 / 懸念**: `DEBUG=false` 時のガードは `JWTSecret == "changeme"` / `InternalAPIToken == "changeme"` の完全一致しか弾かない。一方 `.env.example` と `.docker.env.example` は `changeme_jwt_secret` / `changeme_internal_api_token` を記載しており、コピーしたまま本番起動してもチェックを素通りする。
- **推奨対応方針**: `!cfg.Debug` 時は `changeme` プレフィックスやテンプレート値を含む文字列を拒否し、さらに最小長（例: 32 バイト以上）を強制する。

#### `HIGH-07` [High / Backend] `PublishChallenge` が検証・K8s Spawn より前に `published=true` をコミット
- **対象ファイル**: `api/internal/service/challenge.go:324-358`
- **問題点 / 懸念**: `s.db.Queries.PublishChallenge`（324 行目）を、`Image`/`InternalPort` 検証（330 行目）、`s.driver == nil` 確認（333 行目）、`s.driver.Spawn`（342 行目）より先に実行している。後続チェックや Spawn が失敗してもロールバックされず、未起動のまま `published=true` が DB に残る。
- **推奨対応方針**: DB 更新前に検証と `web_shared` の `driver.Spawn` を完了させる（または失敗時に `UnpublishChallenge` で確実にロールバックする）。

#### `HIGH-08` [High / Backend] `DeleteChallenge` が `web_shared` の K8s リソース (`ctf-shared`) を削除せず永続リーク
- **対象ファイル**: `api/internal/service/challenge.go:224-254`
- **問題点 / 懸念**: `web_shared` は `PublishChallenge` 時に `instances` 行を作らず `ctf-shared` にデプロイされるが、`DeleteChallenge` は `ListInstancesByChallenge` の結果しか片付けない。公開済み `web_shared` を削除すると Deployment / Service / NetworkPolicy / IngressRoute が永続的に残留する（`CleanupOrphanNamespaces` は `inst-*` のみ対象）。
- **推奨対応方針**: `DeleteChallenge` で対象問題の `Type == "web_shared"` を判定し、DB 削除前に `s.driver.Destroy` (`ChallengeType: runtime.TypeWebShared`) を呼び出す。

#### `HIGH-09` [High / Backend・K8s] 1 レプリカ NodePort Service の `ExternalTrafficPolicy: Local` によりマルチノード TCP/SSH 接続がドロップ
- **対象ファイル**: `api/internal/runtime/k8s/driver.go:571,705-723`
- **問題点 / 懸念**: `pwn`/`ssh`/`boot2root` は `Replicas: 1` かつ `ExternalTrafficPolicy: Local` で作成される。複数台の Challenge Worker がある環境で、ヘルスチェック付き外部 L4 LB なしに `CONNECT_HOST`（単一ノード IP 等）へ接続すると、Pod が乗っていないノード宛の `nc`/`ssh` トラフィックがすべてドロップされる。
- **推奨対応方針**: 外部 L4 LB を前段に置かない構成では `ExternalTrafficPolicy: Cluster` を既定とし、必要時のみ環境変数で `Local` を選択可能にする。

#### `HIGH-10` [High / Frontend・Backend] 公開問題 0 件時に `GET /api/challenges` が JSON `null` を返し `/challenges` 画面がクラッシュ
- **対象ファイル**: `api/db/sqlc/challenges.sql.go:234`, `api/internal/handler/challenges.go:14-20`, `api/internal/handler/admin.go:16-21`, `web/src/app/(protected)/challenges/page.tsx:13-15`
- **問題点 / 懸念**: sqlc 生成コードが `var items []Challenge`（nil スライス）を返すため、初期デプロイ直後など 0 件時に `c.JSON(200, challenges)` が `[]` ではなく `null` を出力する。フロントエンドは `raw.map(toChallenge)` で `TypeError` を起こし、空状態ではなく「取得に失敗しました」エラー表示になる（`ListAdminInstances` も同様）。
- **推奨対応方針**: バックエンドで `sqlc.yaml` に `emit_empty_slices: true` を設定（またはハンドラで空スライス初期化）し、フロントエンド側も `(raw ?? []).map(toChallenge)` で防御する。

#### `HIGH-11` [High / Frontend・Backend] `web_shared` 問題がプレイヤー UI から利用不能
- **対象ファイル**: `web/src/app/(protected)/challenges/[id]/page.tsx:66-83`, `api/internal/service/instance.go:109-115`
- **問題点 / 懸念**: `ChallengeDetailPage` は `web_shared` にも「インスタンス起動」ボタンを表示するが、バックエンドは `web_shared` への `POST /api/challenges/:id/instances` を `400 Bad Request` (`ErrChallengeTypeNotSpawnable`) で拒否する。また API は共有 URL を返さず UI にもリンクがないため、プレイヤーは `web_shared` に到達する手段がない。
- **推奨対応方針**: 公開済み `web_shared` の共有 URL を API レスポンスに含める（またはエンドポイントで返却）ようにし、UI では起動ボタンの代わりに直接リンクを表示する。

#### `HIGH-12` [High / Frontend・Backend] `ssh` / `boot2root` のワンタイムパスワード取得フローが UI 上で機能しない
- **対象ファイル**: `web/src/app/(protected)/challenges/[id]/page.tsx:28-45,82`, `web/src/app/(protected)/instances/page.tsx:17-35,58-60`, `web/src/components/ConnectionInfo.tsx:48-75`, `api/internal/service/instance.go:76-203,205-242`
- **問題点 / 懸念**: `POST /api/challenges/:id/instances` は `sqlc.Instance` を返すため起動直後のレスポンスには `ssh_username`/`ssh_password` が含まれず、パスワードは Pod 起動後に非同期登録される。しかし `ChallengeDetailPage` は `GET /api/instances/:id` をポーリングせず再取得ボタンもないため、常に `<username>` と「まだコンテナが起動中か、既に表示済みです」しか表示されない。`/instances` も再取得 UI がなく「起動画面でのみ表示」という誤解を招く文言になっている。
- **推奨対応方針**: `ssh`/`boot2root` 起動後に `challenges/[id]/page.tsx` で `GET /api/instances/:id` をバックオフ付きポーリングして認証情報取得まで待機させ、`/instances` にも手動更新ボタン追加と文言修正を行う。

#### `HIGH-13` [High / K8s・Scripts・Docs] 旧スクリプト・旧マニフェストおよび `README.md` 手順が新構成と真っ向衝突
- **対象ファイル**: `README.md:85-102`, `scripts/setup-k3s.sh:6-26,31`, `scripts/init-manifests.sh:6-13`, `k8s/system/postgres.yaml:22-34`, `k8s/system/registry.yaml:1-58`, `k8s/system/networkpolicy.yaml:1-101`, `k8s/shared/namespace.yaml:1-7`
- **問題点 / 懸念**: `README.md` が案内する旧スクリプト（`init-manifests.sh` / `setup-k3s.sh`）および `k8s/system/` は、平文 HTTP `registry:2`・旧 Secret 名 `ctfbasis-env`・k3s 内蔵 Traefik/Flannel・`ctf.io/pool: system` 欠落（VAP Policy 3 で拒否）・`Recreate` 戦略欠落・`zot-ingress`/`web-ingress` 欠落といった旧構成であり、現行 `k8s/platform/` + `k8s/apps/` と互換性がなく実行すると即座に壊れる。
- **推奨対応方針**: `README.md` の手順をローカル (`docs/local-k3d-verification.md` + `k8s/apps/overlays/dev-k3d`)・本番 (`docs/secure-infra-blueprint.md` + `k8s/platform/` + `k8s/apps/overlays/prod-proxmox`) へ差し替え、旧 `k8s/{system,shared,traefik}/` と旧スクリプトを廃止または非推奨明記する。

---

## 2. 中リスク（Medium）

環境差異・エッジケース・セキュリティ硬化の抜け・フロント/バック契約不整合・ドキュメント乖離。

### Backend / コンテナ

#### `MED-01` [Medium / Backend・K8s] Artifact アップロードの `/tmp` 二重バッファリングと `emptyDir.sizeLimit: 1Gi` による Eviction リスク
- **対象ファイル**: `api/internal/handler/challenges.go:114-127`, `api/internal/service/challenge.go:277-299`, `k8s/apps/base/challenge-api.yaml:22,126-139`
- **問題点 / 懸念**: `MAX_ARTIFACT_MB=512` に対し、`ParseMultipartForm(32<<20)` が `/tmp/multipart-*` へ約 480MB を書き出し、さらに `UploadArtifact` が `/tmp/challenge-artifact-*.tar` へ丸ごとコピーするため、1 回の最大アップロードだけで約 1GB に達する。2 件同時アップロード等で `sizeLimit: 1Gi` を超え kubelet に Pod Eviction される。
- **推奨対応方針**: `c.Request().MultipartReader()` で単一の一時ファイルへ直接ストリーミングし、`/tmp` の `sizeLimit` を `2Gi`〜`4Gi` に引き上げて `ephemeral-storage` リソース指定を追加する。

#### `MED-02` [Medium / Backend] `InstanceService` の競合状態と部分失敗時リソースリーク
- **対象ファイル**: `api/internal/service/instance.go:86-137,166-200,225-239`
- **問題点 / 懸念**:
  - `CountActiveInstancesByUser` と `CreateInstance` が非トランザクションのため、同時リクエストで `MAX_INSTANCES_PER_USER` を突破でき、同一問題への同時起動は `uq_instances_active` (`23505`) 衝突で 500 になる。
  - `driver.Spawn` 成功後に `UpdateInstanceConnection` が失敗すると `driver.Destroy`・`ReleasePort`・`terminated` 更新が行われず TTL までリークする。
  - `GetSSHCredentials` と `ConsumeSSHPlainPassword` が非原子的で、同時 `GET /api/instances/:id` でワンタイムパスワードが複数回返る可能性がある。
- **推奨対応方針**: クォータ確認〜作成をトランザクション＋行ロック/アドバイザリロックで直列化し `23505` を既存返却に吸収する。`UpdateInstanceConnection` 失敗時のロールバックと、単一 SQL (`UPDATE ... RETURNING`) による原子的パスワード消費を実装する。

#### `MED-03` [Medium / Backend・Base Image] `ssh-base/entrypoint.sh` が登録失敗を握り潰し `INTERNAL_API_TOKEN` を `sshd` に残留
- **対象ファイル**: `challenge-base-images/ssh-base/entrypoint.sh:12-20`
- **問題点 / 懸念**: `curl -s -X POST` に `-f` / `--retry` / `--max-time` がなく、4xx/5xx でも終了コード 0 で成功ログを出してしまい認証情報が登録されない。また `exec /usr/sbin/sshd` 前に `INTERNAL_API_TOKEN` を `unset` しないため `/proc/1/environ` に残る。
- **推奨対応方針**: `curl -fsS --max-time 10 --retry 5 --retry-delay 2 --retry-all-errors` を使用し、`exec` 直前に `unset INTERNAL_API_TOKEN` を行う。

#### `MED-04` [Medium / Backend] `CleanupOrphanNamespaces` の全件ロードと `ListAdminInstances` の生 `sqlc.Instance` 返却
- **対象ファイル**: `api/internal/service/instance.go:328-338`, `api/internal/handler/admin.go:16-22`, `api/db/queries/instances.sql:15-24`
- **問題点 / 懸念**: `CleanupOrphanNamespaces` が 60 秒ごとに終了済みを含む全 `instances` をロードして Go 側でフィルタしておりメモリ・DB 負荷が線形増大する。`ListAdminInstances` もページネーションなしで `sql.NullString` ラッパー付きの生構造体を返している。
- **推奨対応方針**: `WHERE phase != 'terminated'` の専用クエリを追加し、`ListAdminInstances` はページネーション付きの整形済み DTO スライス（非 nil）を返す。

#### `MED-05` [Medium / Backend] センチネルエラー未ラップによる 500 エラー多発
- **対象ファイル**: `api/internal/service/instance.go:58-66,77-80,101-104,402,420`, `api/internal/service/challenge.go:124-128,175-178,225-228,261-264,316-319,366-369`, `api/internal/handler/helper.go:30-49`
- **問題点 / 懸念**: `sql.ErrNoRows` が `ErrInstanceNotFound` / `ErrChallengeNotFound` にラップされず、UUID パース失敗や `ErrNoFreeTCPPort` も `respondServiceError` で未処理のため、いずれも `500 internal error` になる。
- **推奨対応方針**: `sql.ErrNoRows` を各種 NotFound エラーへラップし、UUID 不正は `400`、`ErrNoFreeTCPPort` は `503 Service Unavailable` へマッピングする。

#### `MED-06` [Medium / Backend] `UpdateChallenge` で `resource_cpu` / `resource_memory` / `ttl_seconds` の検証・上限チェック欠如
- **対象ファイル**: `api/internal/service/challenge.go:190-201`
- **問題点 / 懸念**: `author` が不正な K8s Quantity 文字列（Spawn 時に失敗）や過大な CPU/メモリ上限を保存でき、負の `ttl_seconds` もエラーにならず無視される。
- **推奨対応方針**: `resource.ParseQuantity` による形式検証と上下限チェック、および `TTLSeconds < 0` の `ErrInvalidChallengeInput` 拒否を追加する。

#### `MED-07` [Medium / Backend・コンテナ] コンテナ非 root 硬化の抜け（`web_shared`/`web_private`・`api/Dockerfile`）
- **対象ファイル**: `api/internal/runtime/k8s/driver.go:611-620`, `challenge-base-images/web-base/Dockerfile:8,14`, `api/Dockerfile:8-13`
- **問題点 / 懸念**: `containerHardeningForType` が `web_shared`/`web_private` に `RunAsNonRoot: true` を設定しておらず、カスタム Web イメージが root で動作しうる。また `api/Dockerfile` に `USER 65532:65532` がなく単体 `docker run` 時に UID 0 で起動する。
- **推奨対応方針**: `api/Dockerfile` に `USER 65532:65532` を追加し、Web 問題でも `web-base` に合わせて `RunAsNonRoot: true` の強制を検討する。

#### `MED-08` [Medium / Backend] `web_shared` の `Destroy` エラー握り潰しと `DestroyInstance`/`RestartInstance` のフェーズガード欠如
- **対象ファイル**: `api/internal/runtime/k8s/driver.go:321-330`, `api/internal/service/instance.go:244-292,343-363`
- **問題点 / 懸念**: `Driver.Destroy` (`web_shared`) が 4 リソースすべての削除エラーを無視して `nil` を返す。また `terminated` 済みインスタンスに対する `DestroyInstance` がフェーズを `terminating` に巻き戻し、`RestartInstance` は K8s NotFound で 500 になる。
- **推奨対応方針**: `NotFound` 以外の削除エラーを集約して返し、`terminated` 済みへの `DestroyInstance` は no-op、`terminating`/`terminated` への `RestartInstance` は 400/409 で拒否する。

---

### Frontend / 契約

#### `MED-09` [Medium / Frontend・契約] `runtime_class` がフロントエンド型定義・Author UI に未対応
- **対象ファイル**: `web/src/lib/types.ts:30-66,145-158`, `web/src/app/(protected)/author/challenges/new/page.tsx:10-16,72-102`, `web/src/app/(protected)/author/challenges/[id]/page.tsx:39-44,161-207`, `api/db/sqlc/models.go:31`, `api/internal/service/challenge.go:22-37,112-119`
- **問題点 / 懸念**: バックエンドは `runtime_class` (`"" | "gvisor" | "runc" | "kata"`) に対応しているが、フロントエンドの型・作成フォーム・編集フォームに一切なく、UI から `kata` 等を選択できない。
- **推奨対応方針**: `types.ts` に `runtime_class` を追加し、Author 作成・編集画面にセレクトボックスを実装する。

#### `MED-10` [Medium / Frontend・契約] `ALLOW_SELF_REGISTER=false`（本番既定）時の `/login`・`/register` UX 不整合
- **対象ファイル**: `k8s/apps/overlays/prod-proxmox/patch-prod-env.yaml:10`, `web/src/app/login/page.tsx:75-80`, `web/src/app/register/page.tsx:16-32`, `api/internal/handler/auth.go:72-74`
- **問題点 / 懸念**: 本番で自己登録が無効化されているのに `/login` に登録リンクが常時表示され、フォーム送信後に 403 英語メッセージ `"self registration is disabled"` で失敗する。
- **推奨対応方針**: `GET /api/auth/config` 等の公開設定エンドポイントで `allow_self_register` を返して UI 側で出し分け、403 時は日本語メッセージを表示する。

#### `MED-11` [Medium / Frontend] `/admin` UI・`RestartInstance` UI の未実装および `player` への `Author` ナビ表示
- **対象ファイル**: `api/internal/router/router.go:92,97-102`, `web/src/app/(protected)/layout.tsx:30-34`, `web/src/app/(protected)/instances/page.tsx:67-81`
- **問題点 / 懸念**: `/api/admin/*` 5 本と `POST /api/instances/:id/restart` に対応する画面・ボタンがなく、`/register` で案内している管理者によるロール昇格も UI から行えない。また `player` にも `Author` リンクが表示されクリックすると無言で `/challenges` へ戻される。
- **推奨対応方針**: `getRole()` に応じて `Author` / `Admin` ナビを出し分け、`/instances` に再起動ボタン、`/admin` に管理画面を実装する。

#### `MED-12` [Medium / Frontend・セキュリティ] 認証トークンの `localStorage` 保存・ログアウト時の履歴残留・リフレッシュ競合
- **対象ファイル**: `web/src/lib/auth.ts:34-68,121-144`, `web/src/lib/api-client.ts:57-66`, `web/src/lib/instance-tracker.ts:7-35`, `web/src/app/(protected)/instances/page.tsx:20-32`, `web/next.config.ts`
- **問題点 / 懸念**:
  - `access_token` と 7 日間有効な `refresh_token` が CSP 未設定のまま `localStorage` に保存されており XSS 時の被害が大きい。
  - `logout()` が `ctfbasis_known_instances` を消去せず、`/instances` も 404 時しか忘却しないため、同一ブラウザで別ユーザーへ切り替えると前ユーザーのインスタンス ID に対して 403 リクエストを送り続ける。
  - 並列 401 発生時に `refreshTokens()` の多重実行抑止がなく、`isAuthenticated()` も JWT `exp` を検証していない。
- **推奨対応方針**: `logout()` でのトラッカー消去（またはユーザー別名前空間化）と 403 時の忘却、`refreshTokens()` の single-flight 化、`exp` チェック、および `refresh_token` の `HttpOnly; Secure; SameSite=Lax` Cookie 化（または厳格な CSP ヘッダ付与）を行う。

#### `MED-13` [Medium / Frontend] Artifact アップロード画面の `internal_port` 未反映・413 エラー処理不足
- **対象ファイル**: `web/src/app/(protected)/author/challenges/[id]/page.tsx:24,38-44,85-91,210-245`, `api/internal/handler/challenges.go:114-127`
- **問題点 / 懸念**: 既存の `challenge.internalPort` がフォーム初期値に反映されず現在値も非表示。また Cloudflare（100MB 制限）や Traefik が HTML 413 を返した際に汎用エラー文字列しか出ない。
- **推奨対応方針**: ロード時に `internalPort` を初期値反映・現在値表示し、クライアント側サイズ目安表示と 413 専用の日本語エラーメッセージを追加する。

---

### Kubernetes / セキュリティ

#### `MED-14` [Medium / K8s・Helmfile] `helmfile.yaml` のブートストラップ依存ギャップ
- **対象ファイル**: `k8s/platform/helmfile.yaml:42-50`, `k8s/platform/cert-manager/internal-ca.yaml:43-67`
- **問題点 / 懸念**: `helmfile sync` が `cert-manager` 直後に `zot` をインストールするが、`zot-tls-secret` を発行する `internal-ca.yaml` が Helmfile 外にあるため初回同期時に `zot` が `ContainerCreating` で詰まる。
- **推奨対応方針**: `internal-ca.yaml` を Helmfile の raw release / hook に組み込むか、2 段階ブートストラップ手順（`stage=1` → `internal-ca.yaml`・`zot-htpasswd` → `helmfile sync`）を明文化する。

#### `MED-15` [Medium / K8s・セキュリティ] `zot-proxy-config.yaml` が未使用でタグ列挙ブロックが未適用
- **対象ファイル**: `k8s/platform/zot/zot-proxy-config.yaml:1-39`, `k8s/platform/zot/values.yaml:50-88`
- **問題点 / 懸念**: `/v2/_catalog` や `/v2/*/tags/list` を遮断する `zot-proxy-config.yaml` が Helmfile・Kustomize・`zot/values.yaml` のどこからも参照されておらず、`node-puller` によるタグ列挙がブロックされていない。
- **推奨対応方針**: `zot/values.yaml` に nginx サイドカーとして組み込む（Zot は `127.0.0.1:5001` 待受）か、不要であれば未使用マニフェストを削除する。

#### `MED-16` [Medium / K8s・セキュリティ] `inst-*` Namespace の PSA `baseline` 未付与と VAP Policy 2 の検査抜け
- **対象ファイル**: `k8s/platform/policies/validating-admission-policy.yaml:45-91`, `api/internal/runtime/k8s/driver.go:170-174,220-224,274-278`, `k8s/apps/base/namespaces.yaml:15-18`
- **問題点 / 懸念**: `ctf-shared` は PSA `baseline` を持つが、`driver.go` が動的作成する `inst-*` Namespace には PSA ラベルがなく、VAP `deny-privileged-challenge-pods` も `hostPort`・危険 Capability (`SYS_ADMIN`, `NET_ADMIN`, `SYS_PTRACE`)・`procMount: Unmasked` を検査していない。
- **推奨対応方針**: `driver.go` で `inst-*` 作成時に `pod-security.kubernetes.io/enforce: baseline` を付与し、VAP Policy 2 に `hostPort`・危険 Capability 拒否の CEL ルールを追加する。

#### `MED-17` [Medium / K8s・セキュリティ] `postgres` / `redis` の `securityContext` 硬化不足と Redis 無認証
- **対象ファイル**: `k8s/apps/base/postgres.yaml:18-66`, `k8s/apps/base/redis.yaml:18-45`
- **問題点 / 懸念**: 両 Deployment に `seccompProfile: RuntimeDefault`・`allowPrivilegeEscalation: false`・`capabilities.drop: [ALL]` がなく、`redis` はパスワード認証 (`--requirepass`) なしで動作している。
- **推奨対応方針**: `securityContext` 硬化を追加し、Redis を使う場合は `ctfbasis-secrets` 経由で認証を有効化する（未使用なら Deployment 自体の撤去も検討）。

#### `MED-18` [Medium / K8s・Backend] `driver.go:ensureNamespace` が `ctf-shared` 作成時に `ctf/type: shared`・PSA ラベルを付与しない
- **対象ファイル**: `api/internal/runtime/k8s/driver.go:463-480`, `k8s/platform/policies/ccnp-challenge-isolation.yaml:13-21`, `k8s/platform/policies/validating-admission-policy.yaml:28-32`
- **問題点 / 懸念**: `ctf-shared` が事前作成されていない場合、`ensureNamespace` はラベルなしで作成しようとし（VAP Policy 1 で拒否されるか、VAP 未適用時は `ccnp-challenge-isolation` や PSA をバイパスする）。
- **推奨対応方針**: `ensureNamespace` に `ctf/type: shared` と PSA ラベルを付与する（かつ `namespaces.yaml` による事前作成前提を明文化する）。

---

### ドキュメント整合性

#### `MED-19` [Medium / Docs] Markdown リンク切れ 11 件・未存在ファイル参照および `README.md` の大幅陳腐化
- **対象ファイル**: `README.md:12,23,26,31,35,43-47,70-71,79,93,102,106-112`, `docs/secure-infra-blueprint.md:9`, `.env.example:72`, `.docker.env.example:63`
- **問題点 / 懸念**: `README.md` 内の `docs/*.md`・`docs/*.html` リンク 10 件がすべてリンク切れ（`docs/history/` へ移動済み）、現行アクティブ文書 5 本へのリンクが皆無、未存在の `web/.env.example` やルート `AGENTS.md` (`blueprint.md:9`) への参照がある。また `README.md` 本文の実装状況（`web_private` 未実装表記・Pwn 共通表記・Docker Driver 残存表記・`registry:2` 表記）も実態と大きく乖離している。
- **推奨対応方針**: `README.md` 全体を現行アーキテクチャ・実装状況・ドキュメント構成に合わせて刷新し、`.env.example`・`.docker.env.example`・`blueprint.md:9` のリンク先を修正する。

#### `MED-20` [Medium / Docs] `docs/secure-infra-blueprint.md` と `k8s/platform/`・`k8s/apps/` 実マニフェストの乖離
- **対象ファイル**: `docs/secure-infra-blueprint.md:401,1070,1114,1234,1252,1324,1335,1417-1423,1435-1442,1496-1528,1726,1774-1798,1828-1859`, `docs/secure-infra-implementation-plan.md:95-96`
- **問題点 / 懸念**: VAP 名（設計書 `deny-unsafe-challenge-pods` vs 実体 `deny-privileged-challenge-pods`＋3 つ目の `require-system-pool-selector`）、ファイル名（`cloudflared-config.yaml` vs `cloudflared.yaml`、`dev-k3d/patch-env.yaml` vs `patch-dev.yaml` + `ingressroutes.yaml`）、未作成の Phase 6 (`monitoring`/`tetragon`) 参照、および §8 の `dev-k3d` 推奨値（1 ノード・`localtest.me`・`localhost:5000`）と実 `dev-k3d`（擬似 3 層・`127.0.0.1.nip.io`・`k3d-ctfbasis-reg:5000`）の不一致が多数存在する。
- **推奨対応方針**: `blueprint.md` のポリシー名・ディレクトリ構成図・Phase 6 未実装注記・§8 `dev-k3d` 表を実マニフェストへ同期する。

#### `MED-21` [Medium / Docs] `docs/local-k3d-verification.md` 内の新旧 2 系統手順の混在
- **対象ファイル**: `docs/local-k3d-verification.md:76-82,119,199,288-338`
- **問題点 / 懸念**: Step 2 は旧 `k8s/system/`（`ctfbasis-env`・ホスト `:8081`）を主手順とし、Appendix A は新 `k8s/apps/overlays/dev-k3d`（`ctfbasis-secrets`・クラスタ内 `:8080`）を併記している。Appendix A 構成で Step 3 Test 3 (`registry.ctf-system.svc.cluster.local:5000`) を実行すると Service 不在で前提が崩れる。
- **推奨対応方針**: Appendix A の `dev-k3d` overlay 手順を主手順へ一本化し、旧 `k8s/system/` 手順と Test 3 の接続先を整理する。

---

## 3. 低リスク / ドキュメント・整理事項（Low）

#### `LOW-01` [Low / Backend] `CleanupWorker` の `CLEANUP_INTERVAL_SECONDS <= 0` パニックと Graceful Shutdown 欠如
- **対象ファイル**: `api/internal/worker/cleanup.go:26-27`, `api/cmd/server/main.go:28-33`
- **問題点 / 懸念**: `time.NewTicker` に非正値を渡すとパニックする。また `main.go` が `SIGTERM`/`SIGINT` を捕捉せず Echo やワーカーをグレースフル停止しない。
- **推奨対応方針**: `config.Load()` で正値検証し、`signal.NotifyContext` + `e.Shutdown` を実装する。

#### `LOW-02` [Low / Backend] `ListExpiredInstances` が `terminating_at IS NULL` 行を取りこぼす
- **対象ファイル**: `api/db/migrations/00003_security_hardening.sql:6-7`, `api/db/queries/instances.sql:60-63`
- **問題点 / 懸念**: マイグレーション `00003` 以前から存在する `terminating` 行（`terminating_at IS NULL`）は `< NOW() - INTERVAL '2 minutes'` が NULL 評価となり回収されない。
- **推奨対応方針**: クエリ条件を `(terminating_at IS NULL OR terminating_at < NOW() - INTERVAL '2 minutes')` に緩和するかマイグレーションでバックフィルする。

#### `LOW-03` [Low / Backend・Config] 環境変数テンプレート・`JWT_ALGORITHM`・未使用 `REDIS_URL`・DB DSN の細部不整合
- **対象ファイル**: `api/internal/config/config.go:77,80,83,107,112`, `api/internal/auth/jwt.go:45`, `api/internal/db/db.go:19-26`, `.env.example:24,28`, `.docker.env.example:23,27,33`, `api/internal/service/challenge.go:277`
- **問題点 / 懸念**: `ALLOWED_ORIGINS`/`PORT`/`ARTIFACT_TMP_DIR` がテンプレート未記載、`JWT_ALGORITHM` が検証側のみで署名側は `HS256` 固定、`REDIS_URL` がコード上で未使用、`REGISTRY_URL` 既定値が旧 `registry.ctf-system...`、DB DSN が `sslmode=disable` 固定かつパスワード未エスケープ。
- **推奨対応方針**: テンプレートへの追記・デフォルト値統一、`JWT_ALGORITHM` の署名反映または廃止、`REDIS_URL` の整理、および `pgxpool.ParseConfig` / `url.URL` による安全な DSN 構築＋`POSTGRES_SSLMODE` 設定化を行う。

#### `LOW-04` [Low / Frontend・K8s] K8s `web` Probe が `/` を叩き Next.js 307 リダイレクトを発生
- **対象ファイル**: `k8s/apps/base/web.yaml:40-51`, `web/src/app/page.tsx:3-5`
- **問題点 / 懸念**: `/` が `/challenges` へ 307 リダイレクトするため、毎回の Probe で不要なリダイレクトとレンダリングが走る。
- **推奨対応方針**: `web/src/app/api/health/route.ts` (`200 OK`) を追加し Probe のパスを変更する。

#### `LOW-05` [Low / Frontend] `/sso` の数値パース検証不足と React StrictMode での二重送信
- **対象ファイル**: `web/src/app/sso/sso-handler.tsx:15-41`
- **問題点 / 懸念**: `Number(ctfdUserId)` / `Number(timestamp)` の `NaN` チェックがなく、StrictMode では `useEffect` が 2 回 POST する。
- **推奨対応方針**: `Number.isInteger(v) && v > 0` 検証と `useRef` による重複実行ガードを追加する。

#### `LOW-06` [Low / Frontend] `ConnectionInfo` の `undefined` 補間と `RootLayout` の `lang="en"`
- **対象ファイル**: `web/src/components/ConnectionInfo.tsx:39,53`, `web/src/app/layout.tsx:27`
- **問題点 / 懸念**: `connHost`/`connPort` 未定義時に `nc undefined undefined` 等が出力されうる。また日本語 UI に対し `<html lang="en">` になっている。
- **推奨対応方針**: `connHost && connPort` の存在ガードを追加し、`lang="ja"` へ修正する。

#### `LOW-07` [Low / K8s] NetworkPolicy の広範な Namespace セレクタと `ctf-system` の Egress 制限欠如
- **対象ファイル**: `k8s/apps/base/networkpolicy.yaml:111-120,137-143,159-162`, `api/internal/runtime/k8s/driver.go:778-795,814-820,842-848`
- **問題点 / 懸念**: `kube-system` や `ctf-system` 全体への許可となっており Traefik / CoreDNS の `podSelector` で絞られていない。また `ctf-system` 各 Pod に Egress 制限がない。
- **推奨対応方針**: Traefik (`app.kubernetes.io/name: traefik`) / CoreDNS (`k8s-app: kube-dns`) への `podSelector` 絞り込みと `postgres`/`redis`/`zot` の Egress 制限を追加する。

#### `LOW-08` [Low / K8s] `prod-proxmox` / `k8s/platform/` のプレースホルダドメイン・ハードコード IP
- **対象ファイル**: `k8s/apps/overlays/prod-proxmox/ingressroutes.yaml:11,27`, `k8s/apps/base/challenge-api.yaml:13-15`, `k8s/platform/cilium/values.yaml:6`, `k8s/platform/zot/values.yaml:28`, `k8s/platform/cert-manager/internal-ca.yaml:63`
- **問題点 / 懸念**: `challs.example.com` / `portal.example.org` や `10.10.20.11` / `10.10.20.20` が直接埋め込まれている。
- **推奨対応方針**: 本番構築前に実ドメイン・実 IP へ差し替える（または変数化・置換チェックリスト化）。

#### `LOW-09` [Low / K8s] `cloudflared` の Readiness / Liveness Probe 未設定
- **対象ファイル**: `k8s/apps/overlays/prod-proxmox/cloudflared.yaml:30-55`
- **問題点 / 懸念**: トンネル異常時の自動検知・復旧ができない。
- **推奨対応方針**: `--metrics 0.0.0.0:2000` を追加し `GET /ready :2000` で Probe を設定する。

#### `LOW-10` [Low / K8s] 旧テンプレート `k8s/templates/per-user-{ssh,web}.yaml` のドリフト
- **対象ファイル**: `k8s/templates/per-user-ssh.yaml:60-72,100-106`, `k8s/templates/per-user-web.yaml:1-16,65`
- **問題点 / 懸念**: 現行 `driver.go` と仕様・コメント（`web_private` 未実装表記・旧命名規約）が乖離している。
- **推奨対応方針**: 現行仕様へ更新するか、参照用旧ファイルとして削除・アーカイブする。

#### `LOW-11` [Low / Docs] 計画書・残タスク表のステータス陳腐化
- **対象ファイル**: `docs/track-a-iac-implementation-plan.md:4`, `docs/remaining-tasks-2026-12-09.md:4,38,45-55`
- **問題点 / 懸念**: Track A IaC や `dev-cluster.sh`・孤児 Namespace 回収が実装済みなのに「承認待ち」「未着手 `[ ]`」のまま残っている。
- **推奨対応方針**: ステータスとチェックボックスを実績に合わせて更新する。

#### `LOW-12` [Low / Docs] アクティブ文書内の旧 Windows 手順・個人メモ文言の残留
- **対象ファイル**: `docs/secure-infra-implementation-plan.md:237-245`, `docs/local-k3d-verification.md:3`
- **問題点 / 懸念**: 旧 Windows PowerShell 検証コマンドや非定型の注意行（`＝＝＝＝＝＝＝注意！！...`）が残っている。
- **推奨対応方針**: `secure-infra-implementation-plan.md` に完了注記を入れ、`local-k3d-verification.md:3` を通常の Markdown Note に整形する。

#### `LOW-13` [Low / リポジトリ衛生] リポジトリルート直下の 21 MB 実行バイナリ `lazygit` と `.gitignore` 整備
- **対象ファイル**: `lazygit` (21,147,810 bytes), `.gitignore:72-76`
- **問題点 / 懸念**: 未追跡とはいえ 21 MB のバイナリがルート直下に存在し、アーカイブ作成や Docker ビルドコンテキスト肥大化の要因になる。`.gitignore` にも個人ツール依存の記述や末尾改行欠落がある。
- **推奨対応方針**: `lazygit` を `~/.local/bin` 等へ移動し、個人ツール除外設定はグローバル gitignore (`~/.config/git/ignore`) へ移す。

---

## 4. 優先度付き修正ロードマップ

最小の手戻りで「ローカル (`dev-k3d`) → 本番 (`prod-proxmox`) → 運用機能」の順に健全化できる推奨実施順序を示す。

### Phase 1: デプロイブロッカー & 重大セキュリティ修正（最優先・即時着手）
1. **Zot 起動・Pull 疎通修正** (`CRIT-01`, `CRIT-02`, `HIGH-01`):
   - `k8s/platform/zot/values.yaml` に TCP Probe を追加
   - `k8s/apps/base/networkpolicy.yaml`（または CCNP）でワーカーノードから Zot `:5000` への Pull を許可
   - `prod-proxmox/patch-prod-env.yaml` の CA マウントを `zot-tls-secret` (`ca.crt` のみ) へ修正
2. **IngressRoute / ルーティング統一 & イメージ固定** (`HIGH-02`, `HIGH-03`, `HIGH-04`, `HIGH-09`):
   - `driver.go` の IngressRoute `entryPoints` / `tls` / URL スキームを環境変数化（`dev-k3d` は HTTP `web`、`prod-proxmox` は `cloudflared` 転送先と一致させる）
   - `portal.*` 上の `/api` ルーティング導入（またはビルド引数/ランタイム設定整理）と `prod-proxmox/kustomization.yaml` の `images:` 固定
   - `ExternalTrafficPolicy` を既定 `Cluster`（設定可能）へ変更
3. **認証・シークレット防御** (`HIGH-05`, `HIGH-06`):
   - JWT `TokenType` クレーム導入と `middleware.JWT` / `Refresh` での厳格検証
   - `config.Load()` の本番シークレット検証強化（`changeme*` 拒否・最小長チェック）

### Phase 2: プレイヤー・作問者のコア機能破綻の修復
1. **バックエンド状態整合性** (`HIGH-07`, `HIGH-08`, `HIGH-10`):
   - `PublishChallenge` の検証・Spawn 先行化（またはロールバック）
   - `DeleteChallenge` での `web_shared` K8s リソース削除
   - sqlc `emit_empty_slices: true`（または空スライス初期化）＋フロント側 `?? []` 防御
2. **プレイヤー UI 導線修復** (`HIGH-11`, `HIGH-12`):
   - `web_shared` の共有 URL 公開 API と UI 直接リンク表示
   - `ssh`/`boot2root` 起動後の `GET /api/instances/:id` ポーリング実装と `/instances` 更新 UI・文言修正

### Phase 3: 安定性・セキュリティ硬化・契約ギャップ解消
1. **バックエンド堅牢化** (`MED-01`〜`MED-08`):
   - Artifact アップロードの直接ストリーミング化＋`/tmp` `sizeLimit` 拡大
   - `InstanceService` のトランザクション/ロック化・原子的パスワード消費・ロールバック追加
   - `ssh-base/entrypoint.sh` の `curl -fsS --retry` 化と `unset INTERNAL_API_TOKEN`
   - センチネルエラー整備、入力上限検証、`CleanupOrphanNamespaces` クエリ最適化、`api/Dockerfile` `USER` 追加
2. **K8s セキュリティ硬化** (`MED-14`〜`MED-18`):
   - `inst-*` / `ctf-shared` の PSA `baseline`・ラベル付与、VAP Policy 2 拡張、`postgres`/`redis` 硬化、`zot-proxy-config.yaml` 配線または撤去、Helmfile 2 段階手順化
3. **フロントエンド機能・セキュリティ改善** (`MED-09`〜`MED-13`):
   - `runtime_class` 対応、`ALLOW_SELF_REGISTER` 連動、`/admin`・再起動 UI・ロール別ナビ制御、`logout()` 時のトラッカー消去・リフレッシュ単一化・CSP/Cookie 検討、アップロード UI 改善

### Phase 4: ドキュメント・旧資産・軽微改善の整理
1. **旧資産整理とドキュメント同期** (`HIGH-13`, `MED-19`〜`MED-21`, `LOW-10`〜`LOW-13`):
   - `README.md` 全面刷新、旧 `k8s/{system,shared,traefik}/`・旧スクリプトの廃止/非推奨化
   - `docs/secure-infra-blueprint.md`・`docs/local-k3d-verification.md`・残タスク表の現行仕様同期
   - ルート直下 `lazygit` 移動と `.gitignore` 整理
2. **運用ポリッシュ** (`LOW-01`〜`LOW-09`):
   - Graceful Shutdown、`/api/health`、`cloudflared` Probe、NetworkPolicy セレクタ絞り込み、環境変数テンプレート・DSN 改善
