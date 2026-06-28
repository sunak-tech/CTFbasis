# アーキテクチャ

## 全体構成

```
[ Player / Author Browser ]
          |
          v
[ Frontend (SvelteKit) ]
          |
          v
[ Backend API (FastAPI) ]
          |
          +--> [ PostgreSQL ]      状態管理
          +--> [ Redis ]           キャッシュ・ジョブキュー
          +--> [ k3s API Server ]  インスタンス生成・破棄
          +--> [ Private Registry ] イメージ管理

[ k3s cluster ]
  ├── kube-system
  │     ├── Traefik           HTTP/TCP ルーティング
  │     └── CoreDNS
  ├── ctf-system              常駐サービス
  │     ├── Backend API
  │     ├── PostgreSQL
  │     ├── Redis
  │     └── Registry
  ├── ctf-shared              共通インスタンス
  │     ├── Web共通チャレンジ
  │     └── Pwn (socat/xinetd)
  └── inst-{user}-{chall}     専用インスタンス（動的）
        ├── Pod
        ├── Service
        ├── IngressRoute
        └── NetworkPolicy
```

## チャレンジタイプ別の接続方式

| タイプ | Namespace | ルーティング | 接続例 |
|---|---|---|---|
| Web 共通 | ctf-shared | Traefik IngressRoute (固定) | `https://web-a.challs.example.com` |
| Web 専用 | inst-* (動的) | Traefik IngressRoute (動的) | `https://inst-ab12.challs.example.com` |
| Pwn TCP | ctf-shared | ServiceLB NodePort | `nc challs.example.com 30001` |
| SSH 専用 | inst-* (動的) | ServiceLB NodePort (動的) | `ssh ctf@challs.example.com -p 32017` |
| Boot2Root | inst-* (動的) | ServiceLB NodePort (動的) | `ssh ctf@challs.example.com -p 32031` |

## RuntimeDriver 抽象化

`api/app/services/runtime/base.py` に定義された抽象クラス。
将来的に VM ランタイム追加時はここに実装を追加するだけでよい。

## TTL 管理

- Namespace のラベル `ctf/expires-at` に UNIX タイムスタンプを記録
- cleanup worker が定期的に期限切れ Namespace を削除
- Namespace 削除で Pod / Service / IngressRoute / NetworkPolicy が全部消える
