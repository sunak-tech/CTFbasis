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