package k8s

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

const (
	sharedNamespace      = "ctf-shared"
	psaEnforceLabelKey   = "pod-security.kubernetes.io/enforce"
	psaEnforceLabelValue = "baseline"
)

// perUserResourceName は per-user Namespace (inst-<instanceID>) 内で
// 使う Deployment/Service/NetworkPolicy の固定名。Namespace 自体で一意性が
// 担保されるため、k8s/templates/per-user-*.yaml と同じ "challenge" を使う。
const perUserResourceName = "challenge"

var ErrNotImplemented = errors.New("kubernetes runtime: not implemented")

var ingressRouteGVR = schema.GroupVersionResource{
	Group:    "traefik.io",
	Version:  "v1alpha1",
	Resource: "ingressroutes",
}

var _ runtime.OrphanNamespaceCleaner = (*Driver)(nil)

type Driver struct {
	client                kubernetes.Interface
	dynamic               dynamic.Interface
	baseDomain            string
	connectHost           string
	defaultRuntimeClass   string
	challengeNodePool     string
	webRequireNonRoot     bool
	ingressEntryPoint     string
	ingressTLSEnabled     bool
	ingressURLScheme      string
	ingressPublicPort     int
	nodePortTrafficPolicy corev1.ServiceExternalTrafficPolicy
}

func New(cfg *config.Config) (*Driver, error) {
	var (
		restCfg *rest.Config
		err     error
	)

	if cfg.InCluster {
		restCfg, err = rest.InClusterConfig()
	} else {
		restCfg, err = clientcmd.BuildConfigFromFlags("", cfg.Kubeconfig)
	}
	if err != nil {
		return nil, err
	}

	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}

	dynamicClient, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}

	return NewWithClients(clientset, dynamicClient, cfg), nil
}

// NewWithClients は注入された Kubernetes クライアントで Driver を生成する。
// ユニットテストで fake クライアントを差し込む用途にも使用する。
func NewWithClients(client kubernetes.Interface, dynamicClient dynamic.Interface, cfg *config.Config) *Driver {
	d := &Driver{
		client:                client,
		dynamic:               dynamicClient,
		ingressEntryPoint:     "web",
		ingressTLSEnabled:     false,
		ingressURLScheme:      "https",
		ingressPublicPort:     0,
		nodePortTrafficPolicy: corev1.ServiceExternalTrafficPolicyLocal,
	}
	if cfg != nil {
		d.baseDomain = cfg.BaseDomain
		d.connectHost = cfg.ConnectHost
		d.defaultRuntimeClass = cfg.DefaultRuntimeClass
		d.challengeNodePool = cfg.ChallengeNodePool
		d.webRequireNonRoot = cfg.WebRequireNonRoot
		if ep := strings.TrimSpace(cfg.IngressEntryPoint); ep != "" {
			d.ingressEntryPoint = ep
		}
		d.ingressTLSEnabled = cfg.IngressTLSEnabled
		if scheme := strings.ToLower(strings.TrimSpace(cfg.IngressURLScheme)); scheme != "" {
			d.ingressURLScheme = scheme
		}
		if cfg.IngressPublicPort > 0 {
			d.ingressPublicPort = cfg.IngressPublicPort
		}
		if strings.EqualFold(strings.TrimSpace(cfg.NodePortExternalTrafficPolicy), "Cluster") {
			d.nodePortTrafficPolicy = corev1.ServiceExternalTrafficPolicyCluster
		}
	}
	return d
}

// FormatChallengeURL は web_shared / web_private 問題向けの公開 URL を組み立てる。
// scheme が空の場合は "https" を既定とし、port > 0 の場合のみ ":<port>" を付与する。
func FormatChallengeURL(scheme, host string, port int) string {
	s := strings.ToLower(strings.TrimSpace(scheme))
	if s == "" {
		s = "https"
	}
	if port > 0 {
		return fmt.Sprintf("%s://%s:%d", s, host, port)
	}
	return fmt.Sprintf("%s://%s", s, host)
}

func (d *Driver) Spawn(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	switch req.ChallengeType {
	case runtime.TypeWebShared:
		return d.spawnWebShared(ctx, req)
	case runtime.TypeWebPrivate:
		return d.spawnWebPrivate(ctx, req)
	case runtime.TypePwn:
		return d.spawnPwn(ctx, req)
	case runtime.TypeSSH, runtime.TypeBoot2Root:
		return d.spawnSSH(ctx, req)
	default:
		return nil, ErrNotImplemented
	}
}

// isPerUserNamespaceType は per-user Namespace (inst-<instanceID>) 方式の
// チャレンジタイプかどうかを返す。Destroy/Status/Restart の対象特定に使う。
func isPerUserNamespaceType(t runtime.ChallengeType) bool {
	switch t {
	case runtime.TypeWebPrivate, runtime.TypePwn, runtime.TypeSSH, runtime.TypeBoot2Root:
		return true
	default:
		return false
	}
}

func (d *Driver) spawnWebShared(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	if req.Image == "" {
		return nil, errors.New("image is required")
	}
	if req.InternalPort <= 0 {
		return nil, errors.New("internal port is required")
	}

	name := challengeName(req.ChallengeID)
	if err := d.ensureNamespace(ctx); err != nil {
		return nil, err
	}

	if err := d.reconcileDeployment(ctx, sharedNamespace, name, req); err != nil {
		return nil, err
	}
	if err := d.reconcileService(ctx, sharedNamespace, name, req); err != nil {
		return nil, err
	}
	if err := d.reconcileNetworkPolicy(ctx, sharedNamespace, name, req); err != nil {
		return nil, err
	}
	host := fmt.Sprintf("web-%s.%s", req.ChallengeID, d.baseDomain)
	if err := d.applyIngressRoute(ctx, sharedNamespace, name, host); err != nil {
		return nil, err
	}

	return &runtime.ConnectionInfo{
		Type: runtime.ConnectionTypeURL,
		URL:  FormatChallengeURL(d.ingressURLScheme, host, d.ingressPublicPort),
	}, nil
}

// spawnWebPrivate は web_private チャレンジ用の per-user インスタンスを inst-<instanceID>
// Namespace に生成し、Traefik IngressRoute 経由で専用サブドメインに公開する。
func (d *Driver) spawnWebPrivate(ctx context.Context, req runtime.SpawnRequest) (conn *runtime.ConnectionInfo, err error) {
	if req.Image == "" {
		return nil, errors.New("image is required")
	}
	if req.InternalPort <= 0 {
		return nil, errors.New("internal port is required")
	}

	namespace := instanceNamespace(req.InstanceID)
	labels := map[string]string{
		"ctf/type":         "per-user-web",
		"ctf/user":         req.UserID,
		"ctf/challenge":    req.ChallengeID,
		psaEnforceLabelKey: psaEnforceLabelValue,
	}
	if err = d.ensureNamespaceNamed(ctx, namespace, labels); err != nil {
		return nil, err
	}

	defer func() {
		if err != nil {
			d.cleanupNamespace(namespace)
		}
	}()

	host := fmt.Sprintf("inst-%s.%s", req.InstanceID, d.baseDomain)
	if err = d.reconcileDeployment(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcileService(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcileWebPrivateNetworkPolicy(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.applyIngressRoute(ctx, namespace, perUserResourceName, host); err != nil {
		return nil, err
	}

	return &runtime.ConnectionInfo{
		Type: runtime.ConnectionTypeURL,
		URL:  FormatChallengeURL(d.ingressURLScheme, host, d.ingressPublicPort),
	}, nil
}

// spawnPwn は pwn チャレンジ用の per-user インスタンスを inst-<userID>-<challengeID>
// Namespace に生成し、NodePort で TCP を直接公開する。ポート番号は service 層で
// 事前に割り当て済みのものを req.NodePort で受け取る。
func (d *Driver) spawnPwn(ctx context.Context, req runtime.SpawnRequest) (conn *runtime.ConnectionInfo, err error) {
	if req.Image == "" {
		return nil, errors.New("image is required")
	}
	if req.InternalPort <= 0 {
		return nil, errors.New("internal port is required")
	}
	if req.NodePort <= 0 {
		return nil, errors.New("node port is required")
	}

	namespace := instanceNamespace(req.InstanceID)
	labels := map[string]string{
		"ctf/type":         "per-user-pwn",
		"ctf/user":         req.UserID,
		"ctf/challenge":    req.ChallengeID,
		psaEnforceLabelKey: psaEnforceLabelValue,
	}
	if err = d.ensureNamespaceNamed(ctx, namespace, labels); err != nil {
		return nil, err
	}

	// 途中で失敗した場合、この spawn 試行が触った Namespace ごと片付ける。
	// Namespace 名は instanceID ベースでインスタンスごとに一意なので、
	// このNamespaceを丸ごと消してよい。
	defer func() {
		if err != nil {
			d.cleanupNamespace(namespace)
		}
	}()

	if err = d.reconcileDeployment(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcilePwnNetworkPolicy(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcileNodePortService(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}

	return &runtime.ConnectionInfo{
		Type:    runtime.ConnectionTypeTCP,
		Host:    d.connectHost,
		Port:    req.NodePort,
		Command: fmt.Sprintf("nc %s %d", d.connectHost, req.NodePort),
	}, nil
}

// spawnSSH は ssh/boot2root チャレンジ用の per-user インスタンスを生成する。
// ベースイメージ（challenge-base-images/ssh-base）は自前でパスワード生成と
// 内部APIへの資格情報通知を行うため、driver は ConfigMap や command 上書きを
// 行わず、req.EnvVars（INSTANCE_ID/INTERNAL_API_URL/INTERNAL_API_TOKEN、
// service層が設定）を渡すだけでよい。Namespace/Deployment/Service の作り方は
// spawnPwn と同一（reconcileDeployment/reconcileNodePortService を共用）。
func (d *Driver) spawnSSH(ctx context.Context, req runtime.SpawnRequest) (conn *runtime.ConnectionInfo, err error) {
	if req.Image == "" {
		return nil, errors.New("image is required")
	}
	if req.InternalPort <= 0 {
		return nil, errors.New("internal port is required")
	}
	if req.NodePort <= 0 {
		return nil, errors.New("node port is required")
	}

	namespace := instanceNamespace(req.InstanceID)
	labels := map[string]string{
		"ctf/type":         "per-user-ssh",
		"ctf/user":         req.UserID,
		"ctf/challenge":    req.ChallengeID,
		psaEnforceLabelKey: psaEnforceLabelValue,
	}
	if err = d.ensureNamespaceNamed(ctx, namespace, labels); err != nil {
		return nil, err
	}

	// 途中で失敗した場合、この spawn 試行が触った Namespace ごと片付ける
	// （spawnPwn と同じ方針。詳細はそちらのコメント参照）。
	defer func() {
		if err != nil {
			d.cleanupNamespace(namespace)
		}
	}()

	if err = d.reconcileDeployment(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcileSSHNetworkPolicy(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}
	if err = d.reconcileNodePortService(ctx, namespace, perUserResourceName, req); err != nil {
		return nil, err
	}

	return &runtime.ConnectionInfo{
		Type:     runtime.ConnectionTypeSSH,
		Host:     d.connectHost,
		Port:     req.NodePort,
		Username: "ctf",
		Command:  fmt.Sprintf("ssh ctf@%s -p %d", d.connectHost, req.NodePort),
	}, nil
}

func (d *Driver) Destroy(ctx context.Context, ref runtime.InstanceRef) error {
	if isPerUserNamespaceType(ref.ChallengeType) {
		namespace := instanceNamespace(ref.InstanceID)
		// NodePort は Namespace の非同期削除が完了するまで Service が握り続けるため、
		// 先に Service を明示削除して即座に NodePort を解放する。
		if err := d.client.CoreV1().Services(namespace).Delete(ctx, perUserResourceName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete service %s/%s: %w", namespace, perUserResourceName, err)
		}
		propagation := metav1.DeletePropagationForeground
		err := d.client.CoreV1().Namespaces().Delete(ctx, namespace, metav1.DeleteOptions{PropagationPolicy: &propagation})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return nil
	}

	name := challengeName(ref.InstanceID)
	propagation := metav1.DeletePropagationBackground
	deleteOpts := metav1.DeleteOptions{PropagationPolicy: &propagation}

	var errs []error
	if err := d.client.AppsV1().Deployments(sharedNamespace).Delete(ctx, name, deleteOpts); err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, fmt.Errorf("delete deployment %s: %w", name, err))
	}
	if err := d.client.CoreV1().Services(sharedNamespace).Delete(ctx, name, deleteOpts); err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, fmt.Errorf("delete service %s: %w", name, err))
	}
	if err := d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Delete(ctx, name, deleteOpts); err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, fmt.Errorf("delete networkpolicy %s: %w", name, err))
	}
	if d.dynamic != nil {
		if err := d.dynamic.Resource(ingressRouteGVR).Namespace(sharedNamespace).Delete(ctx, name, deleteOpts); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("delete ingressroute %s: %w", name, err))
		}
	}

	return errors.Join(errs...)
}

func (d *Driver) Status(ctx context.Context, ref runtime.InstanceRef) (*runtime.InstanceStatus, error) {
	namespace := sharedNamespace
	name := challengeName(ref.InstanceID)
	if isPerUserNamespaceType(ref.ChallengeType) {
		namespace = instanceNamespace(ref.InstanceID)
		name = perUserResourceName
	}

	deploy, err := d.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			status := &runtime.InstanceStatus{
				InstanceID: ref.InstanceID,
				Phase:      runtime.PhaseFailed,
				Ready:      false,
				Connection: d.webConnectionInfo(ref),
			}
			return status, nil
		}
		return nil, err
	}

	ready := deploy.Status.AvailableReplicas > 0
	phase := runtime.PhaseCreating
	if ready {
		phase = runtime.PhaseRunning
	}

	status := &runtime.InstanceStatus{
		InstanceID: ref.InstanceID,
		Phase:      phase,
		Ready:      ready,
		Connection: d.webConnectionInfo(ref),
	}
	return status, nil
}

func (d *Driver) webConnectionInfo(ref runtime.InstanceRef) *runtime.ConnectionInfo {
	switch ref.ChallengeType {
	case runtime.TypeWebShared:
		return &runtime.ConnectionInfo{
			Type: runtime.ConnectionTypeURL,
			URL:  FormatChallengeURL(d.ingressURLScheme, fmt.Sprintf("web-%s.%s", ref.InstanceID, d.baseDomain), d.ingressPublicPort),
		}
	case runtime.TypeWebPrivate:
		return &runtime.ConnectionInfo{
			Type: runtime.ConnectionTypeURL,
			URL:  FormatChallengeURL(d.ingressURLScheme, fmt.Sprintf("inst-%s.%s", ref.InstanceID, d.baseDomain), d.ingressPublicPort),
		}
	default:
		return nil
	}
}

func (d *Driver) Restart(ctx context.Context, ref runtime.InstanceRef) error {
	namespace := sharedNamespace
	name := challengeName(ref.InstanceID)
	if isPerUserNamespaceType(ref.ChallengeType) {
		namespace = instanceNamespace(ref.InstanceID)
		name = perUserResourceName
	}

	deploy, err := d.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	if deploy.Spec.Template.Annotations == nil {
		deploy.Spec.Template.Annotations = map[string]string{}
	}
	deploy.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().UTC().Format(time.RFC3339Nano)

	_, err = d.client.AppsV1().Deployments(namespace).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

// CleanupOrphanNamespaces は per-user Namespace (inst-<uuid>) のうち、
// すべての安全条件を満たす孤児 Namespace のみを削除する。
//   1. Namespace 名が inst-<uuid> 形式であること
//   2. ラベル ctf/type が存在すること（手動作成 Namespace を保護）
//   3. DeletionTimestamp == nil（既に削除進行中でないこと）
//   4. CreationTimestamp から gracePeriod 以上経過していること（起動処理中との競合防止）
//   5. activeIDs に含まれないこと（DB の未終了インスタンスを保護）
func (d *Driver) CleanupOrphanNamespaces(ctx context.Context, activeIDs map[string]struct{}, gracePeriod time.Duration) (int, error) {
	nsList, err := d.client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		LabelSelector: "ctf/type",
	})
	if err != nil {
		return 0, fmt.Errorf("list managed namespaces: %w", err)
	}

	propagation := metav1.DeletePropagationBackground
	deleteOpts := metav1.DeleteOptions{PropagationPolicy: &propagation}

	var deleted int
	var errs []error
	for _, ns := range nsList.Items {
		if !strings.HasPrefix(ns.Name, "inst-") {
			continue
		}
		instanceID := strings.TrimPrefix(ns.Name, "inst-")
		if _, err := uuid.Parse(instanceID); err != nil {
			continue
		}
		if ns.Labels["ctf/type"] == "" {
			continue
		}
		if ns.DeletionTimestamp != nil {
			continue
		}
		if ns.CreationTimestamp.IsZero() || time.Since(ns.CreationTimestamp.Time) < gracePeriod {
			continue
		}
		if _, active := activeIDs[instanceID]; active {
			continue
		}

		if err := d.client.CoreV1().Namespaces().Delete(ctx, ns.Name, deleteOpts); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("delete orphan namespace %s: %w", ns.Name, err))
			continue
		}
		deleted++
	}

	return deleted, errors.Join(errs...)
}

func (d *Driver) ensureNamespace(ctx context.Context) error {
	return d.ensureNamespaceNamed(ctx, sharedNamespace, map[string]string{
		"ctf/type":         "shared",
		psaEnforceLabelKey: psaEnforceLabelValue,
	})
}

func (d *Driver) ensureNamespaceNamed(ctx context.Context, name string, labels map[string]string) error {
	_, err := d.client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}

	_, err = d.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
	}, metav1.CreateOptions{})
	return err
}

// cleanupNamespace は spawn 失敗時のベストエフォート・ロールバック用。
// 元の ctx が既にキャンセルされている可能性があるため呼び出し元では使わず、
// 内部で独立した context を使う。失敗してもログのみで、呼び出し元の
// エラーは上書きしない。
func (d *Driver) cleanupNamespace(namespace string) {
	propagation := metav1.DeletePropagationBackground
	err := d.client.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{PropagationPolicy: &propagation})
	if err != nil && !apierrors.IsNotFound(err) {
		slog.Warn("k8s runtime: cleanup namespace after spawn failure", "namespace", namespace, "err", err)
	}
}

// instanceNamespace は per-user インスタンス用 Namespace 名を返す。
// Kubernetes の Namespace 名は 63 文字以内、かつ Namespace 作成時に
// 自動付与される "kubernetes.io/metadata.name" ラベルの値も同じ名前を
// 使うため 63 バイト以内でなければならない。userID+challengeID (UUID
// 2つ) を連結すると 78 文字になり超過するため、instances.id (UUID 1つ)
// のみを使う（inst- + 36 = 41 文字で常に安全）。
func instanceNamespace(instanceID string) string {
	return fmt.Sprintf("inst-%s", instanceID)
}

func (d *Driver) reconcileDeployment(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	cpuQty, err := resource.ParseQuantity(req.ResourceCPU)
	if err != nil {
		return fmt.Errorf("parse cpu quantity: %w", err)
	}
	memoryQty, err := resource.ParseQuantity(req.ResourceMemory)
	if err != nil {
		return fmt.Errorf("parse memory quantity: %w", err)
	}

	containerSecCtx, volumes, volumeMounts := containerHardeningForType(req.ChallengeType, d.webRequireNonRoot)

	podSpec := corev1.PodSpec{
		AutomountServiceAccountToken: boolPtr(false),
		EnableServiceLinks:           boolPtr(false),
		SecurityContext: &corev1.PodSecurityContext{
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
		Volumes: volumes,
		Containers: []corev1.Container{{
			Name:            "challenge",
			Image:           req.Image,
			Ports:           []corev1.ContainerPort{{ContainerPort: int32(req.InternalPort)}},
			Env:             mapToEnvVars(req.EnvVars),
			SecurityContext: containerSecCtx,
			VolumeMounts:    volumeMounts,
			Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceCPU:              cpuQty,
					corev1.ResourceMemory:           memoryQty,
					corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
				},
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    cpuQty,
					corev1.ResourceMemory: memoryQty,
				},
			},
			ImagePullPolicy: corev1.PullIfNotPresent,
		}},
	}

	runtimeClass := strings.TrimSpace(req.RuntimeClass)
	if runtimeClass == "" {
		runtimeClass = strings.TrimSpace(d.defaultRuntimeClass)
	}
	if runtimeClass != "" && runtimeClass != "none" {
		podSpec.RuntimeClassName = &runtimeClass
	}

	if d.challengeNodePool != "" {
		podSpec.NodeSelector = map[string]string{
			"ctf.io/pool": d.challengeNodePool,
		}
		podSpec.Tolerations = []corev1.Toleration{{
			Key:      "ctf.io/pool",
			Operator: corev1.TolerationOpEqual,
			Value:    d.challengeNodePool,
			Effect:   corev1.TaintEffectNoSchedule,
		}}
	}

	labels := map[string]string{"app": name}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       podSpec,
			},
		},
	}

	return d.applyDeployment(ctx, namespace, deployment)
}

func containerHardeningForType(challengeType runtime.ChallengeType, webRequireNonRoot bool) (*corev1.SecurityContext, []corev1.Volume, []corev1.VolumeMount) {
	switch challengeType {
	case runtime.TypePwn:
		tmpSizeLimit := resource.MustParse("64Mi")
		secCtx := &corev1.SecurityContext{
			RunAsNonRoot:             boolPtr(true),
			RunAsUser:                int64Ptr(1000),
			RunAsGroup:               int64Ptr(1000),
			ReadOnlyRootFilesystem:   boolPtr(true),
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		}
		volumes := []corev1.Volume{{
			Name: "tmp",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{
					SizeLimit: &tmpSizeLimit,
				},
			},
		}}
		volumeMounts := []corev1.VolumeMount{{
			Name:      "tmp",
			MountPath: "/tmp",
		}}
		return secCtx, volumes, volumeMounts

	case runtime.TypeWebShared, runtime.TypeWebPrivate:
		secCtx := &corev1.SecurityContext{
			ReadOnlyRootFilesystem:   boolPtr(false),
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  []corev1.Capability{"NET_BIND_SERVICE"},
			},
		}
		if webRequireNonRoot {
			secCtx.RunAsNonRoot = boolPtr(true)
		}
		return secCtx, nil, nil

	case runtime.TypeSSH:
		secCtx := &corev1.SecurityContext{
			RunAsNonRoot:             boolPtr(false),
			ReadOnlyRootFilesystem:   boolPtr(false),
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  sshCapabilities(),
			},
		}
		return secCtx, nil, nil

	case runtime.TypeBoot2Root:
		secCtx := &corev1.SecurityContext{
			RunAsNonRoot:             boolPtr(false),
			ReadOnlyRootFilesystem:   boolPtr(false),
			AllowPrivilegeEscalation: boolPtr(true),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  sshCapabilities(),
			},
		}
		return secCtx, nil, nil

	default:
		secCtx := &corev1.SecurityContext{
			ReadOnlyRootFilesystem:   boolPtr(false),
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		}
		return secCtx, nil, nil
	}
}

func sshCapabilities() []corev1.Capability {
	return []corev1.Capability{
		"SETUID",
		"SETGID",
		"SYS_CHROOT",
		"CHOWN",
		"DAC_OVERRIDE",
		"FOWNER",
		"AUDIT_WRITE",
		"KILL",
		"NET_BIND_SERVICE",
	}
}

func (d *Driver) applyDeployment(ctx context.Context, namespace string, deployment *appsv1.Deployment) error {
	existing, err := d.client.AppsV1().Deployments(namespace).Get(ctx, deployment.Name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.AppsV1().Deployments(namespace).Create(ctx, deployment, metav1.CreateOptions{})
			return err
		}
		return err
	}
	deployment.ResourceVersion = existing.ResourceVersion
	_, err = d.client.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
	return err
}

// reconcileService は web_shared 用の ClusterIP Service（Traefik IngressRoute 経由でのみ到達可能）。
func (d *Driver) reconcileService(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": name},
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       80,
				TargetPort: intstr.FromInt(req.InternalPort),
			}},
		},
	}

	return d.applyService(ctx, namespace, service)
}

// reconcileNodePortService は pwn/ssh/boot2root 用の NodePort Service。クラスタ外から
// req.NodePort へ直接 TCP 接続できるようにする。ExternalTrafficPolicy は設定値（既定 Local、
// マルチノードで外部 L4 LB がない場合は Cluster）に従う。
func (d *Driver) reconcileNodePortService(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	policy := d.nodePortTrafficPolicy
	if policy == "" {
		policy = corev1.ServiceExternalTrafficPolicyLocal
	}
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: corev1.ServiceSpec{
			Type:                  corev1.ServiceTypeNodePort,
			ExternalTrafficPolicy: policy,
			Selector:              map[string]string{"app": name},
			Ports: []corev1.ServicePort{{
				Name:       "tcp",
				Protocol:   corev1.ProtocolTCP,
				Port:       int32(req.InternalPort),
				TargetPort: intstr.FromInt(req.InternalPort),
				NodePort:   int32(req.NodePort),
			}},
		},
	}

	return d.applyService(ctx, namespace, service)
}

func (d *Driver) applyService(ctx context.Context, namespace string, service *corev1.Service) error {
	existing, err := d.client.CoreV1().Services(namespace).Get(ctx, service.Name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.CoreV1().Services(namespace).Create(ctx, service, metav1.CreateOptions{})
			return err
		}
		return err
	}
	service.ResourceVersion = existing.ResourceVersion
	// NodePort/ClusterIP は immutable なフィールドがあるため既存値を引き継ぐ。
	service.Spec.ClusterIP = existing.Spec.ClusterIP
	_, err = d.client.CoreV1().Services(namespace).Update(ctx, service, metav1.UpdateOptions{})
	return err
}

// reconcileNetworkPolicy は web_shared 用。Traefik からの Ingress は制限せず、
// Egress のみ DNS 解決に限定する（既存動作を変更しない）。
func (d *Driver) reconcileNetworkPolicy(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	_ = req
	networkPolicy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{
					{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
					},
					{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "coredns"}},
					},
				},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: protocolPtr(corev1.ProtocolUDP), Port: intstrPtr(53)}, {Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(53)}},
			}},
		},
	}

	return d.applyNetworkPolicy(ctx, namespace, networkPolicy)
}

// reconcileWebPrivateNetworkPolicy は web_private 用。Ingress は kube-system (Traefik)
// からのみ許可し、Egress は kube-system 向け DNS (UDP/TCP 53) のみに限定する。
func (d *Driver) reconcileWebPrivateNetworkPolicy(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	_ = req
	networkPolicy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"},
					},
				}},
			}},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"},
					},
				}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Protocol: protocolPtr(corev1.ProtocolUDP), Port: intstrPtr(53)},
					{Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(53)},
				},
			}},
		},
	}

	return d.applyNetworkPolicy(ctx, namespace, networkPolicy)
}

// reconcilePwnNetworkPolicy は pwn 用。NodePort で外部から直接到達するため
// Ingress を req.InternalPort のみに絞り、Egress は DNS 解決のみ許可する。
func (d *Driver) reconcilePwnNetworkPolicy(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	networkPolicy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(req.InternalPort)}},
			}},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{
					{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
					},
				},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: protocolPtr(corev1.ProtocolUDP), Port: intstrPtr(53)}, {Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(53)}},
			}},
		},
	}

	return d.applyNetworkPolicy(ctx, namespace, networkPolicy)
}

// reconcileSSHNetworkPolicy は ssh/boot2root 用。pwn 用と同じく Ingress を
// req.InternalPort のみに絞るが、entrypoint が起動時に資格情報を内部API
// (ctf-system の challenge-api:8080) へ通知するため、DNS に加えて
// challenge-api:8080 への Egress のみを許可し、DB/Registry 等への到達を遮断する。
func (d *Driver) reconcileSSHNetworkPolicy(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	networkPolicy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(req.InternalPort)}},
			}},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{
					To: []networkingv1.NetworkPolicyPeer{
						{
							NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
						},
					},
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: protocolPtr(corev1.ProtocolUDP), Port: intstrPtr(53)}, {Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(53)}},
				},
				{
					To: []networkingv1.NetworkPolicyPeer{
						{
							NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "ctf-system"}},
							PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "challenge-api"}},
						},
					},
					Ports: []networkingv1.NetworkPolicyPort{
						{Protocol: protocolPtr(corev1.ProtocolTCP), Port: intstrPtr(8080)},
					},
				},
			},
		},
	}

	return d.applyNetworkPolicy(ctx, namespace, networkPolicy)
}

func (d *Driver) applyNetworkPolicy(ctx context.Context, namespace string, networkPolicy *networkingv1.NetworkPolicy) error {
	existing, err := d.client.NetworkingV1().NetworkPolicies(namespace).Get(ctx, networkPolicy.Name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.NetworkingV1().NetworkPolicies(namespace).Create(ctx, networkPolicy, metav1.CreateOptions{})
			return err
		}
		return err
	}
	networkPolicy.ResourceVersion = existing.ResourceVersion
	_, err = d.client.NetworkingV1().NetworkPolicies(namespace).Update(ctx, networkPolicy, metav1.UpdateOptions{})
	return err
}

func (d *Driver) applyIngressRoute(ctx context.Context, namespace, name, host string) error {
	entryPoint := d.ingressEntryPoint
	if entryPoint == "" {
		entryPoint = "web"
	}

	spec := map[string]interface{}{
		"entryPoints": []interface{}{entryPoint},
		"routes": []interface{}{map[string]interface{}{
			"kind":  "Rule",
			"match": fmt.Sprintf("Host(`%s`)", host),
			"services": []interface{}{map[string]interface{}{
				"name": name,
				"port": int64(80),
			}},
		}},
	}
	if d.ingressTLSEnabled {
		spec["tls"] = map[string]interface{}{}
	}

	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "traefik.io/v1alpha1",
		"kind":       "IngressRoute",
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": namespace,
			"labels":    map[string]interface{}{"app": name},
		},
		"spec": spec,
	}}

	resourceClient := d.dynamic.Resource(ingressRouteGVR).Namespace(namespace)
	existing, err := resourceClient.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = resourceClient.Create(ctx, obj, metav1.CreateOptions{})
			return err
		}
		return err
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	_, err = resourceClient.Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func challengeName(id string) string {
	return "chall-" + id
}

func boolPtr(v bool) *bool {
	return &v
}

func int32Ptr(v int32) *int32 {
	return &v
}

func int64Ptr(v int64) *int64 {
	return &v
}

func intstrPtr(v int) *intstr.IntOrString {
	value := intstr.FromInt(v)
	return &value
}

func protocolPtr(v corev1.Protocol) *corev1.Protocol {
	return &v
}

func mapToEnvVars(values map[string]string) []corev1.EnvVar {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]corev1.EnvVar, 0, len(keys))
	for _, key := range keys {
		result = append(result, corev1.EnvVar{Name: key, Value: values[key]})
	}
	return result
}
