#　7/27デプロイ（MVP実装での記録）

今回の一連の流れの総括

段階	問題	解決策
Artifact upload	/tmpが存在しない(scratchイメージ)	ホスト/tmpをマウント
Docker操作	dockerソケット未接続	/var/run/docker.sockをマウント
Image tag	REGISTRY_URLに=が混入	.env修正
Publish	resource_memoryが256m(不正単位)	gooseマイグレーションで256Miに修正
リソース確認	namespace違い(ctf-systemではなくctf-shared)	正しいnamespaceで確認

## pwn タイプ インスタンス生成の実装

web_shared（artifact upload → publish → 固定URL公開）に続き、pwn タイプ（per-user・NodePort直接公開）のインスタンス生成を実装。web_shared の既存フローは無変更。

段階	問題	解決策
RuntimeDriver interface	Destroy/Status/RestartがinstanceIDのみ受け取り、per-user Namespaceを特定できない	InstanceRef(InstanceID/ChallengeID/UserID/ChallengeType)を渡すシグネチャに変更
k8s/driver.go	pwn未実装(ErrNotImplemented)	spawnPwnを実装。inst-<instanceID> Namespace + Deployment + NodePort Service + NetworkPolicy(Ingress=internal_portのみ、Egress=DNSのみ)を作成
ポート割当	tcp_port_allocations/ListAllocatedPortsがどこからも呼ばれていない	service/instance.goにallocateTCPPortを実装。TCP_PORT_RANGE_START/END内で空きポートを選定し確保。UNIQUE制約競合時は最大5回リトライ
Spawn失敗時のロールバック	driver.Spawn失敗時にDBのポート割当行が解放されず永久にリーク	失敗時はReleasePortを呼んでからphase=terminatedにするよう修正
k8s側の途中失敗	spawnPwn内でDeployment/NetworkPolicy/Service作成が一部だけ成功しNamespaceが残留する	defer + named returnで、途中失敗時はNamespaceごとベストエフォート削除
Destroy配線	DestroyInstance/RestartInstanceがper-user Namespaceを特定できず破棄漏れ	GetChallengeでtypeを取得しInstanceRefを組み立ててdriverに渡す。Destroy成功後はReleasePortも呼ぶ
Namespace名の63文字制限	inst-<userID>-<challengeID>(UUID2つ連結、最大78文字)がK8sの63文字/63バイト制限に抵触しエラー	inst-<instanceID>(UUID1つ、41文字)に変更。命名ロジックをinstanceNamespace()1箇所に集約しSpawn/Destroy/Status/Restart全経路から共通利用
Windowsビルド	docker/go-connections v0.7.0でsockets.DialPipe未定義エラー	v0.5.0に固定してgo mod tidy
ドキュメント整合性	docs/architecture.mdのpwn行が旧設計(ctf-shared共有+Traefik TCP EntryPoint)のまま	inst-{user}-{chall}/NodePort(動的ポート割当)に更新

検証: `go build ./...` / `go vet ./...` / `go test ./...`（router_test.go含む）はパス。k3d実クラスタでのpwn疎通確認（nc接続、Namespace/ポート破棄漏れの有無）は未実施、次回デプロイ時に確認予定。

## ssh / boot2root タイプ インスタンス生成の実装（フェーズ3）

pwn の仕組み（per-user Namespace inst-<instanceID>、NodePort、allocateTCPPort/ReleasePort）を土台に、ssh/boot2root の spawn・資格情報登録・初回パスワード返却までを実装。web_private は対象外。web_shared/pwn の既存フローは無変更。

段階	問題	解決策
設計調査	k8s/templates/per-user-ssh.yaml(ConfigMapでentrypoint注入しcommand上書き)と実際のベースイメージchallenge-base-images/ssh-base(Dockerfileで`ENTRYPOINT ["/entrypoint.sh"]`済み、自前でパスワード生成+API通知)が食い違っていた	ベースイメージの環境変数方式(INSTANCE_ID/INTERNAL_API_URL/INTERNAL_API_TOKENを渡すだけ)を採用。ConfigMap/command上書きは不要と判明し実装量を削減
k8s/driver.go	ssh/boot2root未実装(ErrNotImplemented)	spawnSSHを実装。pwnのreconcileDeployment/reconcileNodePortServiceをそのまま再利用し、新規reconcileSSHNetworkPolicy(Ingress=internal_portのみ、Egress=DNS+ctf-system namespace全ポート)を追加
Destroy/Status/Restart	pwn専用の分岐条件のままだとssh/boot2rootのper-user Namespaceを特定できない	isPerUserNamespaceType(pwn/ssh/boot2root)ヘルパーに一般化し3箇所を置き換え
ポート範囲	pwnはTCP_PORT_RANGE、sshはSSH_PORT_RANGEを使うべきだが専用ロジックがなかった	allocateTCPPort(ctx,instanceID)をallocatePort(ctx,instanceID,start,end)に汎化し、portRangeForでタイプごとにレンジを振り分け。tcp_port_allocationsテーブルは共用のままスキーマ変更なし(レンジが重ならないため衝突しない)
資格情報登録	POST /internal/instances/:id/credentialsが未実装スタブ	RegisterSSHCredentialsを実装。bcryptハッシュ化してUpsertSSHCredentials(新規sqlcクエリ、ON CONFLICT DO UPDATEで冪等)。Restartでpodが再起動し再登録されるケースを冪等に許容
初回パスワード返却	GetInstanceがsqlc.Instanceをそのまま返しssh資格情報を返す口がなかった	InstanceView(sqlc.Instance埋め込み+ssh_username/ssh_password omitempty)を新設。ssh/boot2rootかつplain_password非NULLの場合のみ1回返しConsumeSSHPlainPasswordでNULL化
ハンドラ配置	RegisterInstanceCredentialsがadmin.go(admin専用ハンドラ群)にスタブとして置かれていた	instances.go(インスタンス関連ハンドラ群)に実装を移動。admin.goのスタブは削除
新規設定	entrypoint.shが内部APIへコールバックする先(challenge-api Serviceのアドレス)が未設定	config.InternalAPIBaseURL(env: INTERNAL_API_BASE_URL, default http://challenge-api.ctf-system.svc.cluster.local:8080)を追加。実サービスのmanifestがリポジトリに無いため推定値、.envで上書き可能
実機検証で発見	参加者向けチャレンジDockerfileがContainerSSH(containerssh/agent)前提で作られており、コンテナ内にsshdが存在せずNodePort接続がConnection refusedになった	CTFbasisは素のTCP直結のみでSSHプロトコル中継はしないため、チャレンジイメージ側がsshdを内蔵する必要があると判明。ssh-base互換のDockerfileへ書き換えを作成者に指示する方針に決定
ドキュメント整合性	k8s/templates/per-user-ssh.yamlが旧ConfigMap設計のまま	環境変数方式に合わせて全面更新。docs/challenge-author-guide.mdに「SSH/Boot2Rootはssh-base準拠でsshdを内蔵する必要がある」「ContainerSSH等のゲートウェイ方式は非対応」「固定クレデンシャル方式も可」を追記

検証: `go build ./...` / `go vet ./...` / `go test ./...`はパス。`sqlc generate`を実際に実行し差分はUpsertSSHCredentials関連のみと確認。k3d実クラスタでpwnのSpawnInstance疎通は確認済み(conn_type=tcp, conn_host=sunak.net, conn_port=30000)。ssh側は実機検証中にChallengeイメージ側の問題(ContainerSSH前提)が見つかり、イメージ差し替え待ち。GetInstance初回パスワード返却・Destroy時のNamespace/ポート解放・boot2rootの基本フローは未検証、イメージ差し替え後に確認予定。

## cleanup worker の実装（フェーズ4）

TTL(`expires_at`)を過ぎたインスタンスを自動でDestroyする定期実行ワーカーを追加。

段階	問題	解決策
未実装	ListExpiredInstancesがどこからも呼ばれておらず、TTL切れインスタンスがNamespace/ポート割当ごと残り続ける	internal/workerパッケージを新設。CleanupIntervalSeconds(env: CLEANUP_INTERVAL_SECONDS, default 60)間隔でDestroyExpiredInstancesを実行
重複ロジック	DestroyInstance(所有者チェックあり)と同じ破棄処理(terminating化→driver.Destroy→ReleasePort→terminated化)をworker用に再実装すると二重管理になる	destroyInstance(ctx, instance)を共通ヘルパーとして切り出し、DestroyInstance(所有者チェック後に呼ぶ)とDestroyExpiredInstances(所有者チェックなしで全件に対して呼ぶ)の両方から利用
DI経路	main.goがcleanup workerにInstanceServiceを渡したいが、router.New内部でdriver/serviceが構築されており外から見えない	router.Newの戻り値を(*echo.Echo, *service.InstanceService)に変更し、main.goが同じInstanceServiceインスタンスをworkerにも渡せるように

検証: `go build ./...` / `go vet ./...` / `go test ./...`はパス。k3d実クラスタでのTTL切れ→自動Destroy確認は未実施。

---

## API仕様と動作の現状まとめ（2026-07-27時点）

> ⚠️ **[2026-11-15 注記] 本節は 2026-07-27 時点の記録です（履歴保持のため残しています）。その後のコミットで以下は解消済みです：**
> - 「既知の癖 2 (`web_shared` が SpawnInstance で叩ける)」→ `ErrChallengeTypeNotSpawnable` で拒否するよう修正済み。
> - 「既知の癖 3 (`/api/admin/*` の role=admin 未強制・未実装)」→ `RequireRole("admin")` 適用＆全ハンドラ実装済み。
> - 「既知の癖 4 (`DeleteChallenge` が稼働中 instance で失敗)」→ 先行破棄・削除ロジック実装済み。
> - 「既知の癖 5 (Challenge 操作系に所有者チェックが無い)」→ `authorizeChallengeOwner` 実装済み（※ただし `POST /api/challenges` 自体にロール制限が無いため `player` が自作問題のオーナーになれる課題 C-1 が残っています。最新監査は [status-and-security-audit.md](status-and-security-audit.md) を参照）。

エンドポイントが増えてきたため、現状の挙動を一次資料として整理する。実装の詳細は各ハンドラ（`api/internal/handler/`）・サービス（`api/internal/service/`）を正とし、本節はその要約。

### 認証まわり

- `Authorization: Bearer <access_token>` が `/api/*`（`/api/auth/*` を除く）で必須。JWTは HS256、`alg:none` は拒否。
- access token: `user_id` + `role` を保持。有効期限は `JWT_EXPIRE_MINUTES`（default 1440分）。
- refresh token: `role` を持たない固定7日。Refresh時にDBから最新roleを引き直して再発行（権限昇格不可）。
- ログイン失敗はユーザー有無に関わらず一律 `401`（ユーザー列挙対策）。
- `/internal/*` は JWT ではなく `X-Internal-Token`（`INTERNAL_API_TOKEN`）で保護。参加者トークンでは通らない。

### エンドポイント一覧

Method | Path | 認証 | 状態 | 備考
---|---|---|---|---
GET | `/health` | 不要 | ✅ |
POST | `/api/auth/login` | 不要 | ✅ | `{username,password}` → `{access_token,refresh_token}`
POST | `/api/auth/refresh` | 不要 | ✅ | `{refresh_token}` → 新ペア
GET | `/api/challenges` | JWT | ✅ | 常に `published=true` のみ（adminでも未公開は見えない）
POST | `/api/challenges` | JWT | ✅ | `{title,description,category,difficulty,type}`。type/difficultyの値域バリデーションなし（DBのCHECK制約違反で500になる）
GET | `/api/challenges/:id` | JWT | ✅ | 未公開はrole=admin以外に404
PATCH | `/api/challenges/:id` | JWT | ✅ | `{title,resource_cpu,resource_memory,ttl_seconds}` 部分更新。所有者チェックの実装は要確認
DELETE | `/api/challenges/:id` | JWT | ⚠️ | 稼働中instanceが1つでもあると `ON DELETE RESTRICT` でDBエラー→500（先行削除ロジック未実装）
POST | `/api/challenges/:id/publish` | JWT | ✅ | web_sharedのみ即座にdriver.Spawn実行（`ctf-shared`に共有Deployment作成、固定URL払い出し）。それ以外のtypeは`published=true`にするだけ
POST | `/api/challenges/:id/artifact` | JWT | ✅ | multipart `{file, internal_port}`。docker load→tag→push、`compose_hash`はSHA256
POST | `/api/challenges/:id/instances` | JWT | ✅ | = SpawnInstance。下記「Instance生成」参照
GET | `/api/instances/:id` | JWT | ✅ | 所有者のみ。ssh/boot2rootは初回のみ`ssh_username`/`ssh_password`を含む
POST | `/api/instances/:id/restart` | JWT | ✅ | 所有者のみ。ポート再割当はしない
DELETE | `/api/instances/:id` | JWT | ✅ | 所有者のみ。Namespace削除＋ポート解放
GET | `/api/admin/instances` | JWT | ⬜ | `501 Not Implemented`。**role=adminチェックがルーティング・ハンドラどちらにも無い**（実装時に追加必須）
GET | `/api/admin/users` | JWT | ⬜ | 同上
POST | `/api/admin/cleanup` | JWT | ⬜ | 同上（TTL自動削除自体はcleanup workerが別途常時実行中）
GET | `/api/admin/stats` | JWT | ⬜ | 同上
POST | `/internal/instances/:id/credentials` | X-Internal-Token | ✅ | `{username,password}`。bcryptハッシュ化してUPSERT（冪等）

### Challenge type別のインスタンス化の挙動差分

Type | Publish時の動作 | SpawnInstance時の動作 | 接続情報
---|---|---|---
`web_shared` | `ctf-shared` namespaceに共有Deployment/Service/IngressRoute作成、即座に固定URL払い出し | 型チェックが無いため実は呼べてしまう（後述の注意点参照） | `conn_type=url`, `https://web-<challengeID>.<BASE_DOMAIN>`
`pwn` | 何もしない（published=trueのみ） | `inst-<instanceID>` namespace + NodePort Service作成。`TCP_PORT_RANGE`(30000-31000)から割当 | `conn_type=tcp`, `conn_host=<BASE_DOMAIN>`, `conn_port=<NodePort>`
`ssh` / `boot2root` | 何もしない | pwnと同じNamespace方式。`SSH_PORT_RANGE`(32000-32767)から割当。イメージがsshd内蔵必須（ContainerSSH等のゲートウェイ方式は非対応） | `conn_type=ssh`（boot2rootも同じ値、DBのCHECK制約に`boot2root`という値は存在しない）
`web_private` | 何もしない | `driver.Spawn`が`ErrNotImplemented`を返し500 | 未実装

### Instance の状態遷移（`instances.phase`）

```
creating → running   (driver.Spawn成功、UpdateInstanceConnection)
creating → terminated (driver.Spawn失敗、割当済みポートはReleasePortで解放)
running  → terminating → terminated  (DestroyInstance / cleanup worker)
running  → running   (RestartInstance、phase維持、ポート再割当なし)
```

- `SpawnInstance`は`GetActiveInstanceByUserAndChallenge`で冪等性チェックが先頭にあり、既にアクティブなインスタンスがあればそれをそのまま返す（新規作成しない）。
- `DestroyInstance`（手動）と`DestroyExpiredInstances`（cleanup worker、`CLEANUP_INTERVAL_SECONDS`間隔）は内部で同じ`destroyInstance`ヘルパーを共有。TTL切れと手動破棄が競合しても、k8s側のDestroy・DBのReleasePort・UpdateInstancePhaseは全て冪等なので二重実行しても壊れない。

### 既知の癖・注意点

1. **レスポンスJSONに`database/sql`の内部表現が漏れる**: `sqlc.Instance`/`sqlc.Challenge`をハンドラがそのまま`c.JSON()`しているため、nullableカラム（`conn_type`,`conn_url`,`conn_host`,`conn_port`等）が`"conn_type":{"String":"tcp","Valid":true}`のような形で返る。値自体は正しいが素の値ではない。DTO変換層は未整備（`sqlc.yml`の`emit_pointers_for_null_types: true`も実際には反映されていない）。
2. **`web_shared`もSpawnInstance経由で叩けてしまう**: `SpawnInstance`はchallenge typeでの分岐が無く、`driver.Spawn`が対応していれば何でも通す。web_sharedに対して`POST /challenges/:id/instances`を呼ぶと、`instances`テーブルに新しい行ができ、`chall-<新しいinstanceID>`という別のDeploymentが`ctf-shared`に増える（本来のPublish時に作られる共有インスタンスとは別物）。フロント/CTFd側はweb_sharedに対してこのエンドポイントを叩かない運用で回避する必要がある。
3. **管理API(`/api/admin/*`)はrole=adminを強制していない**: 現状は`501`を返すだけなので実害はないが、実装時はハンドラまたはミドルウェアでrole検証を追加しないと一般playerが叩けてしまう。
4. **`DeleteChallenge`は稼働中instanceがあると失敗する**: `ON DELETE RESTRICT`によりDBエラー、ハンドラは汎用的に`500`を返す（`400`等の分かりやすいエラーにはなっていない）。
5. **Challenge操作系に所有者チェックが無い（確認済み・要修正）**: `UpdateChallenge`/`DeleteChallenge`/`UploadArtifact`/`PublishChallenge`はいずれも`userID`引数を受け取るが本文で一切使用していない（`UploadArtifact`と`PublishChallenge`は明示的に`_ = userID`で破棄）。つまり認証さえ通れば**他人が作成したchallengeでも更新・削除・アーティファクト差し替え・公開が可能**（`author_id`との一致チェックが無い）。`InstanceService`側（`getOwnedInstance`）は所有者チェックを行っているのと対照的。フェーズ4以降で優先的に直すべき認可バグ。

## 接続先ホスト分離 / CTFd SSO受け口 / author運用整備（2026-07-30）

フロントエンド初期実装後、実際にブラウザ操作したユーザーから報告された3件の問題を修正。

段階	問題	解決策
接続先ホスト表示	ssh/pwnの接続コマンドが`BASE_DOMAIN`（web_sharedのサブドメインルーティング用ドメイン）をそのまま出しており、運用者が意図した「サーバーの実IP」ではなかった	`CONNECT_HOST`環境変数を新設。pwn/sshのみ`d.connectHost`を使うよう`k8s/driver.go`のspawnPwn/spawnSSHを変更、未設定時は`BASE_DOMAIN`にフォールバック。web_sharedのドメイン組み立ては無変更
プレイヤーアカウント	自己登録すら存在せず、CTFd連携も未設計だった	`POST /api/auth/register`（role=player固定）と`POST /api/auth/sso/ctfd`（CTFd側プラグインが発行する署名付きリクエストを検証しユーザー自動作成）を追加。署名はHMAC-SHA256、シークレットは`CTFD_SSO_SECRET`。CTFd側プラグイン本体は別リポジトリ想定で今回は未実装、契約は`docs/ctfd-sso-contract.md`に記載
authorアカウント作成方法	自己登録もrole変更APIも存在せず、authorになる手段が無かった	`PATCH /api/admin/users/:id/role`（admin専用、既存の`UpdateUserRole`死コードを配線）を追加。運用は「自己登録→adminがAPI経由でauthorに昇格」。管理画面は今回も対象外（API直叩き運用）
ファイル選択ボタンが見えない	artifactアップロードの`<input type="file">`がダークモードで背景と同化していた	`web/src/app/(protected)/author/challenges/[id]/page.tsx`にTailwindの`file:`系クラスを追加し、テーマに関わらず視認できるボタンに
公開したchallengeを非公開に戻せない	`PublishChallenge`が一方向で、対応する`UnpublishChallenge`のGoハンドラ/ルートが無かった（SQLクエリ自体は既存・未使用）	`ChallengeService.UnpublishChallenge`と`POST /api/challenges/:id/unpublish`を追加。web_sharedの場合はPublish時に起動した共有デプロイを`driver.Destroy`でベストエフォート削除
誤って作ったchallengeをGUIから削除できない	`DELETE /api/challenges/:id`はバックエンド側は完備していたがフロントに削除ボタンが無かった	author編集ページに確認ダイアログ付きの削除ボタンを追加するだけ（バックエンド変更なし）

DBマイグレーション: `00002_add_ctfd_user_id.sql`で`users.ctfd_user_id`（nullable, unique）を追加。`CreateUser`クエリの引数を4つに変更したため`sqlc generate`を再実行（差分は`api/db/sqlc/`のみ、手編集なし）。

既知の制約: CTFd SSOのリプレイ対策はタイムスタンプ許容窓（デフォルト120秒）のみで、nonce管理は未実装（`docs/ctfd-sso-contract.md`に明記）。CTFd側プラグイン本体は別セッション/別リポジトリでの実装が必要。

検証: `go build ./...` / `go vet ./...` / `go test ./...`、`sqlc generate`（差分確認済み）、`pnpm lint` / `pnpm build`。k3d実クラスタでのCTFd SSO疎通・CONNECT_HOSTの実機確認は次回デプロイ時に実施予定。