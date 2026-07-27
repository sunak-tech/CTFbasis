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