#　7/27デプロイ（MVP実装での記録）

今回の一連の流れの総括

段階	問題	解決策
Artifact upload	/tmpが存在しない(scratchイメージ)	ホスト/tmpをマウント
Docker操作	dockerソケット未接続	/var/run/docker.sockをマウント
Image tag	REGISTRY_URLに=が混入	.env修正
Publish	resource_memoryが256m(不正単位)	gooseマイグレーションで256Miに修正
リソース確認	namespace違い(ctf-systemではなくctf-shared)	正しいnamespaceで確認