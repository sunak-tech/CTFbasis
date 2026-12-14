package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
	// spawnQuotaAdvisoryLockKey はクォータ確認〜インスタンス作成を直列化する
	// PostgreSQL トランザクション単位のアドバイザリロックキー。
	spawnQuotaAdvisoryLockKey int64 = 0x4354466261736973 // "CTFbasis"
)

// allocateTCPPortMaxAttempts はポート割当の競合リトライ回数の上限。
const allocateTCPPortMaxAttempts = 5

var (
	ErrRuntimeUnavailable        = errors.New("runtime driver unavailable")
	ErrInstanceForbidden         = errors.New("instance belongs to another user")
	ErrChallengeNotReady         = errors.New("challenge is not ready to spawn (missing image/port or unpublished)")
	ErrNoFreeTCPPort             = errors.New("no free tcp port available in configured range")
	ErrInstanceNotFound          = errors.New("instance not found")
	ErrChallengeTypeNotSpawnable = errors.New("this challenge type does not support per-user instance spawning")
	ErrMaxInstancesExceeded      = errors.New("maximum number of active instances per user reached")
	ErrClusterCapacityReached    = errors.New("cluster instance capacity reached")
	ErrInvalidInstanceState      = errors.New("instance is in an invalid state for this operation")
	ErrInvalidInput              = errors.New("invalid input")
)

// InstanceView は GetInstance のレスポンス。ssh/boot2root チャレンジでは
// 初回取得時のみ SSHUsername/SSHPassword を含む（以降は空文字＝JSON省略）。
type InstanceView struct {
	sqlc.Instance
	SSHUsername string `json:"ssh_username,omitempty"`
	SSHPassword string `json:"ssh_password,omitempty"`
}

type InstanceService struct {
	db     *db.DB
	driver runtime.RuntimeDriver
	cfg    *config.Config
}

func NewInstanceService(database *db.DB, driver runtime.RuntimeDriver, cfg *config.Config) *InstanceService {
	return &InstanceService{db: database, driver: driver, cfg: cfg}
}

// getOwnedInstance はインスタンスを取得し、所有者チェックまで行う共通処理。
// GetInstance / DestroyInstance / RestartInstance から呼ばれる。
func (s *InstanceService) getOwnedInstance(ctx context.Context, instanceID, userID string) (sqlc.Instance, uuid.UUID, error) {
	instanceUUID, err := uuid.Parse(instanceID)
	if err != nil {
		return sqlc.Instance{}, uuid.Nil, fmt.Errorf("%w: invalid instance id", ErrInvalidInput)
	}

	instance, err := s.db.Queries.GetInstance(ctx, instanceUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sqlc.Instance{}, uuid.Nil, ErrInstanceNotFound
		}
		return sqlc.Instance{}, uuid.Nil, fmt.Errorf("get instance: %w", err)
	}
	if instance.UserID.String() != userID {
		return sqlc.Instance{}, uuid.Nil, ErrInstanceForbidden
	}

	return instance, instanceUUID, nil
}

// SpawnInstance は指定チャレンジのインスタンスを起動する。
// 既にアクティブなインスタンスがあればそれをそのまま返す。
func (s *InstanceService) SpawnInstance(ctx context.Context, challengeID, userID string) (sqlc.Instance, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("%w: invalid challenge id", ErrInvalidInput)
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("%w: invalid user id", ErrInvalidInput)
	}

	existing, err := s.db.Queries.GetActiveInstanceByUserAndChallenge(ctx, sqlc.GetActiveInstanceByUserAndChallengeParams{
		UserID:      userUUID,
		ChallengeID: challengeUUID,
	})
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return sqlc.Instance{}, fmt.Errorf("check active instance: %w", err)
	}

	if s.driver == nil {
		return sqlc.Instance{}, ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, challengeUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sqlc.Instance{}, ErrChallengeNotFound
		}
		return sqlc.Instance{}, fmt.Errorf("get challenge: %w", err)
	}
	if !challenge.Published || !challenge.Image.Valid || !challenge.InternalPort.Valid {
		return sqlc.Instance{}, ErrChallengeNotReady
	}

	// web_shared は Publish 時に ctf-shared へ共有インスタンスが1つ作られる
	// 方式であり、per-user インスタンスの概念が無い。ここを通すと Publish
	// とは別の重複 Deployment が ctf-shared に増殖してしまうため拒否する。
	challengeType := runtime.ChallengeType(challenge.Type)
	if challengeType == runtime.TypeWebShared {
		return sqlc.Instance{}, ErrChallengeTypeNotSpawnable
	}

	ttlSeconds := int(challenge.TtlSeconds)
	if ttlSeconds <= 0 {
		ttlSeconds = s.cfg.DefaultTTLSeconds
	}

	instance, reused, err := s.reserveInstanceSlot(ctx, challengeUUID, userUUID, ttlSeconds)
	if err != nil {
		return sqlc.Instance{}, err
	}
	if reused {
		return instance, nil
	}

	var nodePort int
	var portAllocated bool
	if start, end, ok := portRangeFor(challengeType, s.cfg); ok {
		allocated, err := s.allocatePort(ctx, instance.ID, start, end)
		if err != nil {
			_, _ = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
				ID:    instance.ID,
				Phase: "terminated",
			})
			return sqlc.Instance{}, fmt.Errorf("allocate port: %w", err)
		}
		nodePort = int(allocated)
		portAllocated = true
	}

	var envVars map[string]string
	if challengeType == runtime.TypeSSH || challengeType == runtime.TypeBoot2Root {
		// ssh-base 系イメージの entrypoint.sh はこの3変数だけを読んで
		// パスワード生成後に内部APIへ資格情報を通知する（ConfigMapや
		// command上書きは不要。challenge-base-images/ssh-base 参照）。
		envVars = map[string]string{
			"INSTANCE_ID":        instance.ID.String(),
			"INTERNAL_API_URL":   s.cfg.InternalAPIBaseURL,
			"INTERNAL_API_TOKEN": auth.DeriveInstanceToken(s.cfg.InternalAPIToken, instance.ID.String()),
		}
	}

	conn, err := s.driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     instance.ID.String(),
		UserID:         userUUID.String(),
		ChallengeID:    challengeUUID.String(),
		ChallengeType:  challengeType,
		Image:          challenge.Image.String,
		InternalPort:   int(challenge.InternalPort.Int32),
		TTLSeconds:     ttlSeconds,
		EnvVars:        envVars,
		ResourceCPU:    challenge.ResourceCpu,
		ResourceMemory: challenge.ResourceMemory,
		RuntimeClass:   challenge.RuntimeClass,
		NodePort:       nodePort,
	})
	if err != nil {
		if portAllocated {
			_ = s.db.Queries.ReleasePort(ctx, instance.ID)
		}
		_, _ = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
			ID:    instance.ID,
			Phase: "terminated",
		})
		return sqlc.Instance{}, fmt.Errorf("spawn instance: %w", err)
	}

	updated, err := s.db.Queries.UpdateInstanceConnection(ctx, sqlc.UpdateInstanceConnectionParams{
		ID:       instance.ID,
		ConnType: sql.NullString{String: string(conn.Type), Valid: true},
		ConnUrl:  sql.NullString{String: conn.URL, Valid: conn.URL != ""},
		ConnHost: sql.NullString{String: conn.Host, Valid: conn.Host != ""},
		ConnPort: sql.NullInt32{Int32: int32(conn.Port), Valid: conn.Port != 0},
	})
	if err != nil {
		// K8s 上にはすでにインスタンスが作られているため、DB 更新失敗時は
		// リーク防止のため K8s リソース・ポート・DB フェーズをロールバックする。
		rollbackCtx := context.WithoutCancel(ctx)
		if destroyErr := s.driver.Destroy(rollbackCtx, runtime.InstanceRef{
			InstanceID:    instance.ID.String(),
			ChallengeID:   challengeUUID.String(),
			UserID:        userUUID.String(),
			ChallengeType: challengeType,
		}); destroyErr != nil {
			slog.Warn("SpawnInstance: rollback driver.Destroy failed", "instance_id", instance.ID, "err", destroyErr)
		}
		if portAllocated {
			_ = s.db.Queries.ReleasePort(rollbackCtx, instance.ID)
		}
		_, _ = s.db.Queries.UpdateInstancePhase(rollbackCtx, sqlc.UpdateInstancePhaseParams{
			ID:    instance.ID,
			Phase: "terminated",
		})
		return sqlc.Instance{}, fmt.Errorf("update instance connection: %w", err)
	}

	return updated, nil
}

// reserveInstanceSlot はトランザクション＋PostgreSQL アドバイザリロックで
// 既存チェック・ユーザー上限・クラスタ総数上限・レコード作成を直列化する。
func (s *InstanceService) reserveInstanceSlot(ctx context.Context, challengeUUID, userUUID uuid.UUID, ttlSeconds int) (sqlc.Instance, bool, error) {
	if s.db.SqlDB == nil {
		// テスト等で SqlDB が未設定の場合のフォールバック
		return s.reserveInstanceSlotWithQueries(ctx, s.db.Queries, challengeUUID, userUUID, ttlSeconds)
	}

	tx, err := s.db.SqlDB.BeginTx(ctx, nil)
	if err != nil {
		return sqlc.Instance{}, false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", spawnQuotaAdvisoryLockKey); err != nil {
		return sqlc.Instance{}, false, fmt.Errorf("acquire spawn lock: %w", err)
	}

	qtx := s.db.Queries.WithTx(tx)
	inst, reused, err := s.reserveInstanceSlotWithQueries(ctx, qtx, challengeUUID, userUUID, ttlSeconds)
	if err != nil {
		return sqlc.Instance{}, false, err
	}
	if reused {
		return inst, true, nil
	}
	if err := tx.Commit(); err != nil {
		return sqlc.Instance{}, false, fmt.Errorf("commit spawn slot: %w", err)
	}
	return inst, false, nil
}

func (s *InstanceService) reserveInstanceSlotWithQueries(ctx context.Context, q *sqlc.Queries, challengeUUID, userUUID uuid.UUID, ttlSeconds int) (sqlc.Instance, bool, error) {
	existing, err := q.GetActiveInstanceByUserAndChallenge(ctx, sqlc.GetActiveInstanceByUserAndChallengeParams{
		UserID:      userUUID,
		ChallengeID: challengeUUID,
	})
	if err == nil {
		return existing, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return sqlc.Instance{}, false, fmt.Errorf("check active instance: %w", err)
	}

	activeCount, err := q.CountActiveInstancesByUser(ctx, userUUID)
	if err != nil {
		return sqlc.Instance{}, false, fmt.Errorf("count active instances: %w", err)
	}
	if int(activeCount) >= s.cfg.MaxInstancesPerUser {
		return sqlc.Instance{}, false, fmt.Errorf("%w (limit: %d)", ErrMaxInstancesExceeded, s.cfg.MaxInstancesPerUser)
	}

	if s.cfg.MaxTotalInstances > 0 {
		totalActive, err := q.CountAllActiveInstances(ctx)
		if err != nil {
			return sqlc.Instance{}, false, fmt.Errorf("count all active instances: %w", err)
		}
		if int(totalActive) >= s.cfg.MaxTotalInstances {
			return sqlc.Instance{}, false, fmt.Errorf("%w (limit: %d)", ErrClusterCapacityReached, s.cfg.MaxTotalInstances)
		}
	}

	instance, err := q.CreateInstance(ctx, sqlc.CreateInstanceParams{
		ChallengeID: challengeUUID,
		UserID:      userUUID,
		Column3:     sql.NullString{String: fmt.Sprintf("%d", ttlSeconds), Valid: true},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			existing, getErr := s.db.Queries.GetActiveInstanceByUserAndChallenge(ctx, sqlc.GetActiveInstanceByUserAndChallengeParams{
				UserID:      userUUID,
				ChallengeID: challengeUUID,
			})
			if getErr == nil {
				return existing, true, nil
			}
		}
		return sqlc.Instance{}, false, fmt.Errorf("create instance record: %w", err)
	}
	return instance, false, nil
}

// GetInstance はインスタンス情報を返す。ssh/boot2root チャレンジでは、
// entrypoint がまだ登録していなければ資格情報は付かず、登録済みで
// plain_password が残っていれば一度だけ SSHUsername/SSHPassword に載せて
// ConsumeSSHPlainPassword で NULL 化する（以降は返さない）。
func (s *InstanceService) GetInstance(ctx context.Context, instanceID, userID string) (InstanceView, error) {
	instance, _, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return InstanceView{}, err
	}
	view := InstanceView{Instance: instance}

	challenge, err := s.db.Queries.GetChallenge(ctx, instance.ChallengeID)
	if err != nil {
		return InstanceView{}, fmt.Errorf("challenge not found: %w", err)
	}
	challengeType := runtime.ChallengeType(challenge.Type)
	if challengeType != runtime.TypeSSH && challengeType != runtime.TypeBoot2Root {
		return view, nil
	}

	creds, err := s.db.Queries.ConsumeSSHCredentialsAtomic(ctx, instance.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return view, nil // entrypoint がまだ資格情報を登録していない
		}
		return InstanceView{}, fmt.Errorf("consume ssh credentials: %w", err)
	}

	if creds.PlainPassword.Valid {
		view.SSHUsername = creds.Username
		view.SSHPassword = creds.PlainPassword.String
	}

	return view, nil
}

func (s *InstanceService) DestroyInstance(ctx context.Context, instanceID, userID string) error {
	instance, _, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if instance.Phase == "terminated" {
		return nil // 既に破棄済みなら冪等に no-op
	}
	return s.destroyInstance(ctx, instance)
}

// ForceDestroyInstance は管理者が所有者を問わず指定インスタンスを強制破棄する。
// UUID 不正は ErrInvalidInput、不存在は ErrInstanceNotFound、既に terminated なら no-op。
func (s *InstanceService) ForceDestroyInstance(ctx context.Context, instanceID string) error {
	instanceUUID, err := uuid.Parse(instanceID)
	if err != nil {
		return fmt.Errorf("%w: invalid instance id", ErrInvalidInput)
	}

	instance, err := s.db.Queries.GetInstance(ctx, instanceUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInstanceNotFound
		}
		return fmt.Errorf("get instance: %w", err)
	}
	if instance.Phase == "terminated" {
		return nil // 既に破棄済みなら冪等に no-op
	}
	return s.destroyInstance(ctx, instance)
}

// destroyInstance は所有者チェック済みの（あるいは cleanup worker のように
// 所有者チェックが不要な）インスタンスの破棄本体。DestroyInstance と
// DestroyExpiredInstances の両方から呼ばれる共通ロジック。
func (s *InstanceService) destroyInstance(ctx context.Context, instance sqlc.Instance) error {
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, instance.ChallengeID)
	if err != nil {
		return fmt.Errorf("challenge not found: %w", err)
	}

	if _, err := s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instance.ID,
		Phase: "terminating",
	}); err != nil {
		return fmt.Errorf("update instance phase: %w", err)
	}

	ref := runtime.InstanceRef{
		InstanceID:    instance.ID.String(),
		ChallengeID:   instance.ChallengeID.String(),
		UserID:        instance.UserID.String(),
		ChallengeType: runtime.ChallengeType(challenge.Type),
	}
	if err := s.driver.Destroy(ctx, ref); err != nil {
		return fmt.Errorf("destroy instance: %w", err)
	}

	// pwn 等で割り当てたポートを解放する。対象行が無い場合は no-op。
	if err := s.db.Queries.ReleasePort(ctx, instance.ID); err != nil {
		return fmt.Errorf("release tcp port: %w", err)
	}

	_, err = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instance.ID,
		Phase: "terminated",
	})
	return err
}

// DestroyExpiredInstances は cleanup worker から呼ばれる。TTL を過ぎた
// インスタンスを列挙し、所有者チェックなしで destroyInstance にかける。
// 1件の失敗が残りをブロックしないよう、エラーは集約して継続する。
func (s *InstanceService) DestroyExpiredInstances(ctx context.Context) (int, error) {
	expired, err := s.db.Queries.ListExpiredInstances(ctx)
	if err != nil {
		return 0, fmt.Errorf("list expired instances: %w", err)
	}

	var destroyed int
	var errs []error
	for _, instance := range expired {
		if err := s.destroyInstance(ctx, instance); err != nil {
			errs = append(errs, fmt.Errorf("instance %s: %w", instance.ID, err))
			continue
		}
		destroyed++
	}

	return destroyed, errors.Join(errs...)
}

// CleanupOrphanNamespaces は DB に未終了レコードが存在しない孤児 inst-* Namespace を
// ドライバのオプショナルインタフェース経由で掃除する。
func (s *InstanceService) CleanupOrphanNamespaces(ctx context.Context, gracePeriod time.Duration) (int, error) {
	if s.driver == nil {
		return 0, ErrRuntimeUnavailable
	}

	cleaner, ok := s.driver.(runtime.OrphanNamespaceCleaner)
	if !ok {
		return 0, nil
	}

	instances, err := s.db.Queries.ListNonTerminatedInstances(ctx)
	if err != nil {
		return 0, fmt.Errorf("list non-terminated instances: %w", err)
	}

	activeIDs := make(map[string]struct{}, len(instances))
	for _, inst := range instances {
		activeIDs[inst.ID.String()] = struct{}{}
	}

	return cleaner.CleanupOrphanNamespaces(ctx, activeIDs, gracePeriod)
}

func (s *InstanceService) RestartInstance(ctx context.Context, instanceID, userID string) error {
	instance, instanceUUID, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if instance.Phase == "terminating" || instance.Phase == "terminated" {
		return fmt.Errorf("%w: cannot restart instance in phase %q", ErrInvalidInstanceState, instance.Phase)
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, instance.ChallengeID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChallengeNotFound
		}
		return fmt.Errorf("get challenge: %w", err)
	}

	return s.driver.Restart(ctx, runtime.InstanceRef{
		InstanceID:    instanceUUID.String(),
		ChallengeID:   instance.ChallengeID.String(),
		UserID:        instance.UserID.String(),
		ChallengeType: runtime.ChallengeType(challenge.Type),
	})
}

// portRangeFor はチャレンジタイプごとのポート割当レンジを返す。
// pwn は TCP_PORT_RANGE、ssh/boot2root は SSH_PORT_RANGE を使う。
// tcp_port_allocations テーブルは共用だがレンジが重ならないため衝突しない。
// ok=false はそのタイプがポート割当を必要としないことを示す。
func portRangeFor(t runtime.ChallengeType, cfg *config.Config) (start, end int, ok bool) {
	switch t {
	case runtime.TypePwn:
		return cfg.TCPPortRangeStart, cfg.TCPPortRangeEnd, true
	case runtime.TypeSSH, runtime.TypeBoot2Root:
		return cfg.SSHPortRangeStart, cfg.SSHPortRangeEnd, true
	default:
		return 0, 0, false
	}
}

// allocatePort は [start, end] の範囲内で未使用のポートを選び、
// tcp_port_allocations に確保する。同時リクエストと競合した場合
// （UNIQUE制約違反）は候補を選び直して数回リトライする。
func (s *InstanceService) allocatePort(ctx context.Context, instanceID uuid.UUID, start, end int) (int32, error) {
	for attempt := 0; attempt < allocateTCPPortMaxAttempts; attempt++ {
		used, err := s.db.Queries.ListAllocatedPorts(ctx)
		if err != nil {
			return 0, fmt.Errorf("list allocated ports: %w", err)
		}
		usedSet := make(map[int32]struct{}, len(used))
		for _, p := range used {
			usedSet[p] = struct{}{}
		}

		var candidate int32 = -1
		for port := start; port <= end; port++ {
			if _, taken := usedSet[int32(port)]; !taken {
				candidate = int32(port)
				break
			}
		}
		if candidate == -1 {
			return 0, ErrNoFreeTCPPort
		}

		allocated, err := s.db.Queries.AllocateTCPPort(ctx, sqlc.AllocateTCPPortParams{
			InstanceID: instanceID,
			Port:       candidate,
		})
		if err == nil {
			return allocated.Port, nil
		}

		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			continue // 競合。次の試行で選び直す。
		}
		return 0, fmt.Errorf("allocate port: %w", err)
	}

	return 0, ErrNoFreeTCPPort
}

// RegisterSSHCredentials は ssh/boot2root コンテナの entrypoint から
// 内部API経由で呼ばれ、生成済みパスワードを bcrypt ハッシュ化して保存する。
// Restart 等でコンテナが再起動すると entrypoint は新しいパスワードを再登録
// するため、二重登録は正常系として冪等に上書きする（UpsertSSHCredentials）。
func (s *InstanceService) RegisterSSHCredentials(ctx context.Context, instanceID, username, password string) error {
	instanceUUID, err := uuid.Parse(instanceID)
	if err != nil {
		return fmt.Errorf("%w: invalid instance id", ErrInvalidInput)
	}

	hashed, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	_, err = s.db.Queries.UpsertSSHCredentials(ctx, sqlc.UpsertSSHCredentialsParams{
		InstanceID:     instanceUUID,
		Username:       username,
		HashedPassword: hashed,
		PlainPassword:  sql.NullString{String: password, Valid: true},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolation {
			return ErrInstanceNotFound
		}
		return fmt.Errorf("upsert ssh credentials: %w", err)
	}

	return nil
}