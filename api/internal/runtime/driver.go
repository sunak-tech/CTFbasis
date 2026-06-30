package runtime

import "context"

type ChallengeType string

const (
	TypeWebShared  ChallengeType = "web-shared"
	TypeWebPerUser ChallengeType = "web-per-user"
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

type RuntimeDriver interface {
	Spawn(ctx context.Context, req SpawnRequest) (*ConnectionInfo, error)
	Destroy(ctx context.Context, instanceID string) error
	Status(ctx context.Context, instanceID string) (*InstanceStatus, error)
	Restart(ctx context.Context, instanceID string) error
}
