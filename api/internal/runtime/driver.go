package runtime

import (
	"context"
	"time"
)

type ChallengeType string

const (
	TypeWebShared  ChallengeType = "web_shared"
	TypeWebPrivate ChallengeType = "web_private"
	TypePwn        ChallengeType = "pwn"
	TypeSSH        ChallengeType = "ssh"
	TypeBoot2Root  ChallengeType = "boot2root"
)

type SpawnRequest struct {
	InstanceID     string
	UserID         string
	ChallengeID    string
	ChallengeType  ChallengeType
	Image          string
	InternalPort   int
	TTLSeconds     int
	EnvVars        map[string]string
	ResourceCPU    string
	ResourceMemory string
	// RuntimeClass は Pod に適用する Kubernetes RuntimeClass 名（例: "gvisor", "runc", "kata"）。
	// 空文字の場合は k8s Driver 側の DefaultRuntimeClass を使用し、"none" なら未指定とする。
	RuntimeClass string
	// NodePort は pwn/ssh/boot2root 等、per-user NodePort で TCP を直接公開する
	// チャレンジタイプ向けに service 層で事前に割り当てたポート番号。
	// web_shared など未使用のタイプでは 0 のまま無視される。
	NodePort int
}

type ConnectionType string

const (
	ConnectionTypeURL ConnectionType = "url"
	ConnectionTypeTCP ConnectionType = "tcp"
	ConnectionTypeSSH ConnectionType = "ssh"
)

type ConnectionInfo struct {
	Type     ConnectionType
	URL      string
	Host     string
	Port     int
	Username string
	Password string
	Command  string
}

type InstancePhase string

const (
	PhaseCreating    InstancePhase = "creating"
	PhaseRunning     InstancePhase = "running"
	PhaseFailed      InstancePhase = "failed"
	PhaseTerminating InstancePhase = "terminating"
)

type InstanceStatus struct {
	InstanceID string
	Phase      InstancePhase
	Ready      bool
	Connection *ConnectionInfo
}

// InstanceRef は Destroy/Status/Restart が対象インスタンスを特定するために
// 必要な最小限の識別情報。per-user Namespace（inst-<instanceID>）方式か
// 共有 Namespace（ctf-shared）方式かは ChallengeType によって分岐するため、
// ChallengeID/UserID/ChallengeType もあわせて渡す。
type InstanceRef struct {
	InstanceID    string
	ChallengeID   string
	UserID        string
	ChallengeType ChallengeType
}

type RuntimeDriver interface {
	Spawn(ctx context.Context, req SpawnRequest) (*ConnectionInfo, error)
	Destroy(ctx context.Context, ref InstanceRef) error
	Status(ctx context.Context, ref InstanceRef) (*InstanceStatus, error)
	Restart(ctx context.Context, ref InstanceRef) error
}

// OrphanNamespaceCleaner は per-user Namespace を管理するドライバが実装する
// オプショナルインタフェース。DB に未終了レコードが存在しない孤児 Namespace を掃除する。
type OrphanNamespaceCleaner interface {
	CleanupOrphanNamespaces(ctx context.Context, activeIDs map[string]struct{}, gracePeriod time.Duration) (int, error)
}
