package k8s

import (
	"context"
	"errors"
	"fmt"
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

var ErrNotImplemented = errors.New("kubernetes runtime: not implemented")

var ingressRouteGVR = schema.GroupVersionResource{
	Group:    "traefik.io",
	Version:  "v1alpha1",
	Resource: "ingressroutes",
}

type Driver struct {
	client     kubernetes.Interface
	dynamic    dynamic.Interface
	baseDomain string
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
		client:     clientset,
		dynamic:    dynamicClient,
		baseDomain: cfg.BaseDomain,
	}, nil
}

func (d *Driver) Spawn(ctx context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	if req.ChallengeType != runtime.TypeWebShared {
		return nil, ErrNotImplemented
	}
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

	if err := d.reconcileDeployment(ctx, name, req); err != nil {
		return nil, err
	}
	if err := d.reconcileService(ctx, name, req); err != nil {
		return nil, err
	}
	if err := d.reconcileNetworkPolicy(ctx, name, req); err != nil {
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

func (d *Driver) Destroy(ctx context.Context, instanceID string) error {
	name := challengeName(instanceID)
	propagation := metav1.DeletePropagationBackground
	deleteOpts := metav1.DeleteOptions{PropagationPolicy: &propagation}

	_ = d.client.AppsV1().Deployments(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.client.CoreV1().Services(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Delete(ctx, name, deleteOpts)
	_ = d.dynamic.Resource(ingressRouteGVR).Namespace(sharedNamespace).Delete(ctx, name, deleteOpts)

	return nil
}

func (d *Driver) Status(ctx context.Context, instanceID string) (*runtime.InstanceStatus, error) {
	name := challengeName(instanceID)
	deploy, err := d.client.AppsV1().Deployments(sharedNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return &runtime.InstanceStatus{
				InstanceID: instanceID,
				Phase:      runtime.PhaseFailed,
				Ready:      false,
				Connection: &runtime.ConnectionInfo{Type: runtime.ConnectionTypeURL, URL: fmt.Sprintf("https://web-%s.%s", instanceID, d.baseDomain)},
			}, nil
		}
		return nil, err
	}

	ready := deploy.Status.AvailableReplicas > 0
	phase := runtime.PhaseCreating
	if ready {
		phase = runtime.PhaseRunning
	}

	return &runtime.InstanceStatus{
		InstanceID: instanceID,
		Phase:      phase,
		Ready:      ready,
		Connection: &runtime.ConnectionInfo{Type: runtime.ConnectionTypeURL, URL: fmt.Sprintf("https://web-%s.%s", instanceID, d.baseDomain)},
	}, nil
}

func (d *Driver) Restart(ctx context.Context, instanceID string) error {
	name := challengeName(instanceID)
	deploy, err := d.client.AppsV1().Deployments(sharedNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	if deploy.Spec.Template.Annotations == nil {
		deploy.Spec.Template.Annotations = map[string]string{}
	}
	deploy.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().UTC().Format(time.RFC3339Nano)

	_, err = d.client.AppsV1().Deployments(sharedNamespace).Update(ctx, deploy, metav1.UpdateOptions{})
	return err
}

func (d *Driver) ensureNamespace(ctx context.Context) error {
	_, err := d.client.CoreV1().Namespaces().Get(ctx, sharedNamespace, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}

	_, err = d.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: sharedNamespace},
	}, metav1.CreateOptions{})
	return err
}

func (d *Driver) reconcileDeployment(ctx context.Context, name string, req runtime.SpawnRequest) error {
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
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: sharedNamespace},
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

	existing, err := d.client.AppsV1().Deployments(sharedNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.AppsV1().Deployments(sharedNamespace).Create(ctx, deployment, metav1.CreateOptions{})
			return err
		}
		return err
	}
	deployment.ResourceVersion = existing.ResourceVersion
	_, err = d.client.AppsV1().Deployments(sharedNamespace).Update(ctx, deployment, metav1.UpdateOptions{})
	return err
}

func (d *Driver) reconcileService(ctx context.Context, name string, req runtime.SpawnRequest) error {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: sharedNamespace},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": name},
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       80,
				TargetPort: intstr.FromInt(req.InternalPort),
			}},
		},
	}

	existing, err := d.client.CoreV1().Services(sharedNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.CoreV1().Services(sharedNamespace).Create(ctx, service, metav1.CreateOptions{})
			return err
		}
		return err
	}
	service.ResourceVersion = existing.ResourceVersion
	_, err = d.client.CoreV1().Services(sharedNamespace).Update(ctx, service, metav1.UpdateOptions{})
	return err
}

func (d *Driver) reconcileNetworkPolicy(ctx context.Context, name string, req runtime.SpawnRequest) error {
	_ = req
	networkPolicy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: sharedNamespace},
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

	existing, err := d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Create(ctx, networkPolicy, metav1.CreateOptions{})
			return err
		}
		return err
	}
	networkPolicy.ResourceVersion = existing.ResourceVersion
	_, err = d.client.NetworkingV1().NetworkPolicies(sharedNamespace).Update(ctx, networkPolicy, metav1.UpdateOptions{})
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
