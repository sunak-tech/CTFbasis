# ローカル E2E 検証で検出した課題と修正案 (2026-12-13)

ローカル `k3d` 環境（`ctfbasis-dev`）でのブラウザ通し検証（作問者アップロード → 公開 → 参加者インスタンス起動・破棄）において確認された 4 件の課題について、実測ログに基づく根本原因と修正案をまとめる。

> **注**: 本ドキュメントは修正案の整理のみであり、コードへの適用は別途実施する。

---

## サマリー

| ID | 事象 | 重要度 | 主な対象箇所 |
|----|------|--------|-------------|
| E2E-01 | インスタンス破棄直後に再作成すると `Internal Error`（少し待つと成功） | High | `api/internal/runtime/k8s/driver.go` |
| E2E-02 | SSH インスタンスの認証情報取得が終わらない／時間がかかる | High | `challenge-base-images/ssh-base/entrypoint.sh` |
| E2E-03 | 公開済み `web_shared` のイメージ／`internal_port` 更新が稼働中 Pod/Service に反映されない | Medium | `api/internal/service/challenge.go`, `web/src/app/(protected)/author/challenges/[id]/page.tsx` |
| E2E-04 | テスト用 Web サンプルイメージが非 root 制約で `CrashLoopBackOff`（503）になる | Low (検証資材) | 検証用サンプル tar / `challenge-base-images/web-base` ドキュメント |

---

## E2E-01: インスタンス破棄直後の再作成で `Internal Error`

### 現象
- `pwn` / `ssh` インスタンスを破棄（Destroy）した直後に新しいインスタンスを生成すると `500 Internal Server Error` が返る。
- 5〜15 秒ほど待つと正常に生成できるようになる。

### 実測ログ
```text
ERROR SpawnInstance: service error err="spawn instance: Service \"challenge\" is invalid: spec.ports[0].nodePort: Invalid value: 32000: provided port is already allocated"
```

### 根本原因
- `api/internal/runtime/k8s/driver.go` の `Driver.Destroy` が per-user Namespace 型（`pwn` / `ssh` / `web_private`）に対して `Namespaces().Delete()` のみを呼んでいる。
- Kubernetes の Namespace 削除は非同期であり、中の Pod が終了するまで `Service/challenge` が残り、NodePort（例: `32000`）を解放しない。
- 一方 `api/internal/service/instance.go` の `destroyInstance` は即座に DB 上のポート割当を解放するため、直後の `SpawnInstance` が同じ `32000` を再割り当てし、Kubernetes API の NodePort アロケータと衝突する。

### 修正案
1. **`api/internal/runtime/k8s/driver.go` (`Driver.Destroy`)**:
   - `isPerUserNamespaceType(ref.ChallengeType)` の場合、`Namespaces().Delete()` を呼ぶ**直前に** `Services(namespace).Delete(ctx, perUserResourceName, ...)` を明示的に実行する（`NotFound` は無視）。
   - `Service` 単体の削除は Kubernetes API 側で即座に NodePort を解放するため、直後の再作成でも同じポートが衝突しなくなる。
2. **ユニットテスト追加 (`api/internal/runtime/k8s/driver_test.go`)**:
   - `Destroy` 実行時に `Service` が `Namespace` 削除前に削除されること、および `Service` が既に `NotFound` でもエラーにならないことを検証する。

### 確認方法
- `ssh` / `pwn` インスタンスを起動 → 破棄 → 間を置かず即座に再起動を複数回繰り返し、`Internal Error` が出ないことを確認する。

---

## E2E-02: SSH 認証情報取得が終わらない／時間がかかる

### 現象
- `ssh` インスタンス起動後、UI 上で「SSH 認証情報を取得中...」のまま進まない（または大幅に時間がかかる）。

### 実測ログ
- Pod 起動直後のログ:
  ```text
  [*] SSH challenge starting...
  [*] Instance ID: 1868e93e-4703-4de6-b6ae-c0f37842a2be
  Server listening on 0.0.0.0 port 22.
  Server listening on :: port 22.
  ```
  `[*] Credentials registered.` が出力されていない。
- 起動完了後に同じ Pod 内から同一の `curl` コマンドを手動実行すると即座に `HTTP/1.1 204 No Content` で登録成功。

### 根本原因
- `challenge-base-images/ssh-base/entrypoint.sh` の資格情報通知が以下の通り **リトライなし・エラー非表示（`-s`）** になっている:
  ```bash
  curl -s -X POST "${INTERNAL_API_URL}/internal/instances/${INSTANCE_ID}/credentials" \
    -H "Content-Type: application/json" \
    -H "X-Internal-Token: ${INTERNAL_API_TOKEN}" \
    -d "{\"username\": \"ctf\", \"password\": \"${PASSWORD}\"}" \
    && echo "[*] Credentials registered."
  ```
- 新規 Namespace `inst-*` の作成直後は、NetworkPolicy や DNS / Service ルーティングの反映に数百 ms〜数秒かかる場合がある。その一瞬に 1 回目の `curl` が失敗すると、bash の `&&` 評価により `set -e` でも終了せず、エラーログも出ないまま二度と登録されない。

### 修正案
1. **`challenge-base-images/ssh-base/entrypoint.sh`**:
   - `curl` にリトライとエラー出力を追加する:
     ```bash
     curl -fsS --retry 10 --retry-delay 1 --retry-max-time 30 --retry-all-errors \
       -X POST "${INTERNAL_API_URL}/internal/instances/${INSTANCE_ID}/credentials" \
       -H "Content-Type: application/json" \
       -H "X-Internal-Token: ${INTERNAL_API_TOKEN}" \
       -d "{\"username\": \"ctf\", \"password\": \"${PASSWORD}\"}" \
       && echo "[*] Credentials registered."
     ```
   - 失敗時は `stderr` に理由が残るようにし、リトライ上限を超えても登録できなかった場合はコンテナログから即座に原因追跡できるようにする。
2. **検証用イメージ再ビルド**:
   - 更新後の `challenge-base-images/ssh-base` からテスト用 tar を再作成する。

### 確認方法
- `ssh` インスタンスを新規起動し、数秒以内に Pod ログへ `[*] Credentials registered.` が出力され、UI に `ssh ctf@...` とパスワードが表示されることを確認する。

---

## E2E-03: 公開済み `web_shared` の Artifact 更新が反映されない（および URL 仕様の明確化）

### 現象
- 公開済みの `web_shared` 問題でイメージや `internal_port` をアップロードし直しても、稼働中の Pod / Service に反映されない。
- また、`internal_port` を変更しても参加者側の URL（ポート番号）が変わらないため、反映されているか分かりにくい。

### 仕様と根本原因
- **URL 仕様について（正常挙動）**:
  - `web_shared` の公開 URL（例: `http://web-<challenge-id>.127.0.0.1.nip.io:8080`）の `:8080` は Traefik の入口ポートであり、`internal_port` を変えても**参加者側 URL は変わらない**のが仕様（`internal_port` は裏側の `Service (port 80) -> コンテナ (targetPort: internal_port)` のみを切り替える）。
- **バグ箇所**:
  - `api/internal/service/challenge.go` の `UploadArtifact` は DB の `image` / `internal_port` / `compose_hash` を更新するだけで、**既に `published == true` の `web_shared` に対して `driver.Spawn`（既存 Deployment / Service / NetworkPolicy の reconcile）を呼んでいない**。
  - そのため、作問者が一度「非公開に戻す → 再公開」しない限り、稼働中の Pod は古いイメージ・古い `targetPort` のままになる。

### 修正案
1. **`api/internal/service/challenge.go` (`UploadArtifact`)**:
   - `UpdateChallengeArtifact` 完了後、`updated.Published && updated.Type == string(runtime.TypeWebShared) && s.driver != nil` の場合に `s.driver.Spawn(...)` を実行し、稼働中の Deployment / Service / NetworkPolicy を新しいイメージと `internal_port` で自動ローリング更新する。
2. **`web/src/app/(protected)/author/challenges/[id]/page.tsx`（任意・UX 改善）**:
   - `internal_port` の補足文に「`web_shared` / `web_private` の公開 URL のポート自体は変わらず、裏側のコンテナ転送先ポートのみ変更されます」と明記する。
   - アップロード成功時にフィードバックメッセージ（「アップロード完了（公開中の web_shared は自動更新されます）」等）を表示する。

### 確認方法
- 公開済みの `web_shared` 問題で別イメージ／別 `internal_port` を再アップロードし、非公開化せずに `ctf-shared` の Deployment イメージと Service `targetPort` が即座に更新されることを確認する。

---

## E2E-04: テスト用 Web サンプルイメージの非 root 非対応（503 / `CrashLoopBackOff`）

### 現象
- 標準 `nginx:alpine` ベースで作成したサンプル Web イメージをアップロード・公開すると、Pod が `CrashLoopBackOff` となりアクセス時に `503 Service Unavailable` が返る。

### 実測ログ
```text
nginx: [emerg] chown("/var/cache/nginx/client_temp", 101) failed (1: Operation not permitted)
```

### 根本原因
- セキュリティハードニングにより、Web / Pwn チャレンジ Pod は `runAsNonRoot: true`, `runAsUser: 1000`, `allowPrivilegeEscalation: false`, `capabilities.drop: ["ALL"]` で起動する。
- 標準 `nginx:alpine` は root 権限での `chown` と 80 番ポート bind を前提としているため起動できない。

### 修正案
1. **検証用サンプルイメージの差し替え**:
   - Web サンプルは非 root 対応イメージ（例: `nginxinc/nginx-unprivileged:alpine` で `internal_port: 8080`、または `challenge-base-images/web-base` ベースの Node.js サーバーで `internal_port: 3000`）を使用する。
2. **作問者向けドキュメント／UI ヒントの整備**:
   - Web チャレンジは非 root（UID 1000）で実行されるため、**1024 番以上のポート（例: `8080` / `3000`）で待ち受ける非 root 対応イメージ**を使う必要がある旨を `myself/browser-e2e-walkthrough.md` および作問者ガイドに記載する。

---

## 推奨実施順序

1. **E2E-01**（`driver.go` の `Service` 先行削除＋テスト）
2. **E2E-03**（`challenge.go` の公開中 `web_shared` 自動再反映＋テスト）
3. **E2E-02**（`ssh-base/entrypoint.sh` の `curl` リトライ追加）
4. **E2E-04**（サンプル tar 再作成＆ガイド追記）
5. Go テスト / Next.js ビルド → `k3d` 再デプロイ → E2E 再検証
