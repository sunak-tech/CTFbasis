package k8s

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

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

const sharedNamespace = "ctf-shared"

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

type Driver struct {
	client      kubernetes.Interface
	dynamic     dynamic.Interface
	baseDomain  string
	connectHost string
}

func New(cfg *config.Config) (*Driver, error) {
	var (
		restCfg *rest.Config
		err    error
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

	return &Driver{
		client:      clientset,
		dynamic:     dynamicClient,
		baseDomain:  cfg.BaseDomain,
		connectHost: cfg.ConnectHost,
	}, nil
}

func (d *Driver) Spawn(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	switch req.ChallengeType {
	case runtime.TypeWebShared:
		return d.spawnWebShared(ctx, req)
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
	case runtime.TypePwn, runtime.TypeSSH, runtime.TypeBoot2Root:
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
	if err := d.applyIngressRoute(ctx, name, req); err != nil {
		return nil, err
	}

	return &runtime.ConnectionInfo{
		Type: runtime.ConnectionTypeURL,
		URL:  fmt.Sprintf("https://web-%s.%s", req.ChallengeID, d.baseDomain),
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
		"ctf/type":      "per-user-pwn",
		"ctf/user":      req.UserID,
		"ctf/challenge": req.ChallengeID,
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
		"ctf/type":      "per-user-ssh",
		"ctf/user":      req.UserID,
		"ctf/challenge": req.ChallengeID,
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

	_ = d.client.AppsV1().Deployments(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.client.CoreV1().Services(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.dynamic.Resource(ingressRouteGVR).Namespace(sharedNamespace).Delete(ctx, name, deleteOpts)

	return nil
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
			}
			if ref.ChallengeType == runtime.TypeWebShared {
				status.Connection = &runtime.ConnectionInfo{Type: runtime.ConnectionTypeURL, URL: fmt.Sprintf("https://web-%s.%s", ref.InstanceID, d.baseDomain)}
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
	}
	if ref.ChallengeType == runtime.TypeWebShared {
		status.Connection = &runtime.ConnectionInfo{Type: runtime.ConnectionTypeURL, URL: fmt.Sprintf("https://web-%s.%s", ref.InstanceID, d.baseDomain)}
	}
	return status, nil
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

func (d *Driver) ensureNamespace(ctx context.Context) error {
	return d.ensureNamespaceNamed(ctx, sharedNamespace, nil)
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

	labels := map[string]string{"app": name}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "challenge",
						Image: req.Image,
						Ports: []corev1.ContainerPort{{ContainerPort: int32(req.InternalPort)}},
						Env:   mapToEnvVars(req.EnvVars),
						Resources: corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    cpuQty,
								corev1.ResourceMemory: memoryQty,
							},
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    cpuQty,
								corev1.ResourceMemory: memoryQty,
							},
						},
						ImagePullPolicy: corev1.PullIfNotPresent,
					}},
				},
			},
		},
	}

	return d.applyDeployment(ctx, namespace, deployment)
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

// reconcileNodePortService は pwn 用の NodePort Service。クラスタ外から
// req.NodePort へ直接 TCP 接続できるようにする。
func (d *Driver) reconcileNodePortService(ctx context.Context, namespace, name string, req runtime.SpawnRequest) error {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeNodePort,
			Selector: map[string]string{"app": name},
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
// (ctf-system namespace) へ通知するため、DNS に加えて ctf-system への
// Egress も許可する。ctf-system 側の実ポートを確認できる manifest が
// リポジトリに無いため、ポート番号では絞らず namespace 単位で許可する。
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
						},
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

func (d *Driver) applyIngressRoute(ctx context.Context, name string, req runtime.SpawnRequest) error {
	host := fmt.Sprintf("web-%s.%s", req.ChallengeID, d.baseDomain)
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "traefik.io/v1alpha1",
		"kind":       "IngressRoute",
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace":  sharedNamespace,
			"labels":     map[string]interface{}{"app": name},
		},
		"spec": map[string]interface{}{
			"entryPoints": []interface{}{"websecure"},
			"routes": []interface{}{map[string]interface{}{
				"kind":  "Rule",
				"match": fmt.Sprintf("Host(`%s`)", host),
				"services": []interface{}{map[string]interface{}{
					"name": name,
					"port": int64(80),
				}},
			}},
			"tls": map[string]interface{}{},
		},
	}}

	resourceClient := d.dynamic.Resource(ingressRouteGVR).Namespace(sharedNamespace)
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

func int32Ptr(v int32) *int32 {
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
	result := make([]corev1.EnvVar, 0, len(values))
	for key, value := range values {
		result = append(result, corev1.EnvVar{Name: key, Value: value})
	}
	return result
}
