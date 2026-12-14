package k8s

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

func newTestDriver(cfg *config.Config) (*Driver, *k8sfake.Clientset, *dynamicfake.FakeDynamicClient) {
	if cfg == nil {
		cfg = &config.Config{
			BaseDomain:          "challs.example.com",
			ConnectHost:         "play.example.com",
			DefaultRuntimeClass: "gvisor",
			ChallengeNodePool:   "challenge",
		}
	}
	client := k8sfake.NewSimpleClientset()
	scheme := k8sruntime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		scheme,
		map[schema.GroupVersionResource]string{
			ingressRouteGVR: "IngressRouteList",
		},
	)
	return NewWithClients(client, dynClient, cfg), client, dynClient
}

func assertCommonPodHardening(t *testing.T, podSpec corev1.PodSpec, wantRuntimeClass *string, wantNodePool string) {
	t.Helper()

	if podSpec.AutomountServiceAccountToken == nil || *podSpec.AutomountServiceAccountToken {
		t.Fatalf("expected AutomountServiceAccountToken=false, got %v", podSpec.AutomountServiceAccountToken)
	}
	if podSpec.EnableServiceLinks == nil || *podSpec.EnableServiceLinks {
		t.Fatalf("expected EnableServiceLinks=false, got %v", podSpec.EnableServiceLinks)
	}
	if podSpec.SecurityContext == nil || podSpec.SecurityContext.SeccompProfile == nil {
		t.Fatal("expected Pod SecurityContext.SeccompProfile to be set")
	}
	if podSpec.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Fatalf("expected SeccompProfile RuntimeDefault, got %q", podSpec.SecurityContext.SeccompProfile.Type)
	}

	if wantRuntimeClass == nil {
		if podSpec.RuntimeClassName != nil {
			t.Fatalf("expected RuntimeClassName nil, got %q", *podSpec.RuntimeClassName)
		}
	} else {
		if podSpec.RuntimeClassName == nil || *podSpec.RuntimeClassName != *wantRuntimeClass {
			got := "<nil>"
			if podSpec.RuntimeClassName != nil {
				got = *podSpec.RuntimeClassName
			}
			t.Fatalf("expected RuntimeClassName=%q, got %s", *wantRuntimeClass, got)
		}
	}

	if wantNodePool != "" {
		if got := podSpec.NodeSelector["ctf.io/pool"]; got != wantNodePool {
			t.Fatalf("expected NodeSelector[ctf.io/pool]=%q, got %q", wantNodePool, got)
		}
		foundTol := false
		for _, tol := range podSpec.Tolerations {
			if tol.Key == "ctf.io/pool" &&
				tol.Operator == corev1.TolerationOpEqual &&
				tol.Value == wantNodePool &&
				tol.Effect == corev1.TaintEffectNoSchedule {
				foundTol = true
				break
			}
		}
		if !foundTol {
			t.Fatalf("expected NoSchedule toleration for ctf.io/pool=%q, got %+v", wantNodePool, podSpec.Tolerations)
		}
	}

	if len(podSpec.Containers) != 1 {
		t.Fatalf("expected 1 container, got %d", len(podSpec.Containers))
	}
	ephemeralLimit, ok := podSpec.Containers[0].Resources.Limits[corev1.ResourceEphemeralStorage]
	if !ok {
		t.Fatal("expected ephemeral-storage resource limit to be set")
	}
	wantEphemeral := resource.MustParse("1Gi")
	if ephemeralLimit.Cmp(wantEphemeral) != 0 {
		t.Fatalf("expected ephemeral-storage limit 1Gi, got %s", ephemeralLimit.String())
	}
}

func assertCapabilities(t *testing.T, caps *corev1.Capabilities, wantDrop, wantAdd []corev1.Capability) {
	t.Helper()
	if caps == nil {
		t.Fatal("expected Container SecurityContext.Capabilities to be non-nil")
	}

	gotDrop := append([]corev1.Capability(nil), caps.Drop...)
	sort.Slice(gotDrop, func(i, j int) bool { return gotDrop[i] < gotDrop[j] })
	expDrop := append([]corev1.Capability(nil), wantDrop...)
	sort.Slice(expDrop, func(i, j int) bool { return expDrop[i] < expDrop[j] })
	if !reflect.DeepEqual(gotDrop, expDrop) {
		t.Fatalf("capabilities.drop = %v, want %v", gotDrop, expDrop)
	}

	gotAdd := append([]corev1.Capability(nil), caps.Add...)
	sort.Slice(gotAdd, func(i, j int) bool { return gotAdd[i] < gotAdd[j] })
	expAdd := append([]corev1.Capability(nil), wantAdd...)
	sort.Slice(expAdd, func(i, j int) bool { return expAdd[i] < expAdd[j] })
	if len(gotAdd) == 0 && len(expAdd) == 0 {
		return
	}
	if !reflect.DeepEqual(gotAdd, expAdd) {
		t.Fatalf("capabilities.add = %v, want %v", gotAdd, expAdd)
	}
}

func assertIngressRouteHost(t *testing.T, obj *unstructured.Unstructured, wantHost string) {
	t.Helper()
	routes, found, err := unstructured.NestedSlice(obj.Object, "spec", "routes")
	if err != nil || !found || len(routes) == 0 {
		t.Fatalf("expected spec.routes on IngressRoute, found=%v err=%v", found, err)
	}
	routeMap, ok := routes[0].(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected route structure: %T", routes[0])
	}
	wantMatch := "Host(`" + wantHost + "`)"
	if gotMatch, _ := routeMap["match"].(string); gotMatch != wantMatch {
		t.Fatalf("IngressRoute match = %q, want %q", gotMatch, wantMatch)
	}
}

func TestDriver_LifecycleAllTypes(t *testing.T) {
	ctx := context.Background()
	gvisor := "gvisor"

	tests := []struct {
		name              string
		challengeType     runtime.ChallengeType
		instanceID        string
		challengeID       string
		internalPort      int
		nodePort          int
		wantConnType      runtime.ConnectionType
		wantURL           string
		wantCmd           string
		wantNamespace     string
		wantDeployName    string
		expectPerUserNS   bool
		expectIngressHost string
		expectNodePort    bool
	}{
		{
			name:              "web_shared",
			challengeType:     runtime.TypeWebShared,
			instanceID:        "chall-web1",
			challengeID:       "chall-web1",
			internalPort:      8080,
			wantConnType:      runtime.ConnectionTypeURL,
			wantURL:           "https://web-chall-web1.challs.example.com",
			wantNamespace:     sharedNamespace,
			wantDeployName:    "chall-chall-web1",
			expectPerUserNS:   false,
			expectIngressHost: "web-chall-web1.challs.example.com",
		},
		{
			name:              "web_private",
			challengeType:     runtime.TypeWebPrivate,
			instanceID:        "inst-webpriv-1",
			challengeID:       "chall-web2",
			internalPort:      8000,
			wantConnType:      runtime.ConnectionTypeURL,
			wantURL:           "https://inst-inst-webpriv-1.challs.example.com",
			wantNamespace:     "inst-inst-webpriv-1",
			wantDeployName:    perUserResourceName,
			expectPerUserNS:   true,
			expectIngressHost: "inst-inst-webpriv-1.challs.example.com",
		},
		{
			name:            "pwn",
			challengeType:   runtime.TypePwn,
			instanceID:      "inst-pwn-1",
			challengeID:     "chall-pwn1",
			internalPort:    9999,
			nodePort:        30100,
			wantConnType:    runtime.ConnectionTypeTCP,
			wantCmd:         "nc play.example.com 30100",
			wantNamespace:   "inst-inst-pwn-1",
			wantDeployName:  perUserResourceName,
			expectPerUserNS: true,
			expectNodePort:  true,
		},
		{
			name:            "ssh",
			challengeType:   runtime.TypeSSH,
			instanceID:      "inst-ssh-1",
			challengeID:     "chall-ssh1",
			internalPort:    22,
			nodePort:        32010,
			wantConnType:    runtime.ConnectionTypeSSH,
			wantCmd:         "ssh ctf@play.example.com -p 32010",
			wantNamespace:   "inst-inst-ssh-1",
			wantDeployName:  perUserResourceName,
			expectPerUserNS: true,
			expectNodePort:  true,
		},
		{
			name:            "boot2root",
			challengeType:   runtime.TypeBoot2Root,
			instanceID:      "inst-b2r-1",
			challengeID:     "chall-b2r1",
			internalPort:    22,
			nodePort:        32020,
			wantConnType:    runtime.ConnectionTypeSSH,
			wantCmd:         "ssh ctf@play.example.com -p 32020",
			wantNamespace:   "inst-inst-b2r-1",
			wantDeployName:  perUserResourceName,
			expectPerUserNS: true,
			expectNodePort:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, dynClient := newTestDriver(nil)

			req := runtime.SpawnRequest{
				InstanceID:     tc.instanceID,
				UserID:         "user-1",
				ChallengeID:    tc.challengeID,
				ChallengeType:  tc.challengeType,
				Image:          "zot.ctf-system.svc.cluster.local:5000/challenges/" + tc.challengeID + "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				InternalPort:   tc.internalPort,
				NodePort:       tc.nodePort,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			}

			conn, err := driver.Spawn(ctx, req)
			if err != nil {
				t.Fatalf("Spawn(%s) failed: %v", tc.name, err)
			}
			if conn.Type != tc.wantConnType {
				t.Fatalf("conn.Type = %q, want %q", conn.Type, tc.wantConnType)
			}
			if tc.wantURL != "" && conn.URL != tc.wantURL {
				t.Fatalf("conn.URL = %q, want %q", conn.URL, tc.wantURL)
			}
			if tc.wantCmd != "" && conn.Command != tc.wantCmd {
				t.Fatalf("conn.Command = %q, want %q", conn.Command, tc.wantCmd)
			}

			// Verify Namespace exists.
			if _, err := client.CoreV1().Namespaces().Get(ctx, tc.wantNamespace, metav1.GetOptions{}); err != nil {
				t.Fatalf("expected namespace %q to exist: %v", tc.wantNamespace, err)
			}

			// Verify Deployment & common pod hardening.
			deploy, err := client.AppsV1().Deployments(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("expected deployment %s/%s: %v", tc.wantNamespace, tc.wantDeployName, err)
			}
			assertCommonPodHardening(t, deploy.Spec.Template.Spec, &gvisor, "challenge")

			// Verify Service (and ExternalTrafficPolicy=Local for NodePort).
			svc, err := client.CoreV1().Services(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("expected service %s/%s: %v", tc.wantNamespace, tc.wantDeployName, err)
			}
			if tc.expectNodePort {
				if svc.Spec.Type != corev1.ServiceTypeNodePort {
					t.Fatalf("expected NodePort service, got %q", svc.Spec.Type)
				}
				if svc.Spec.ExternalTrafficPolicy != corev1.ServiceExternalTrafficPolicyLocal {
					t.Fatalf("expected ExternalTrafficPolicy=Local, got %q", svc.Spec.ExternalTrafficPolicy)
				}
			} else if svc.Spec.Type != "" && svc.Spec.Type != corev1.ServiceTypeClusterIP {
				t.Fatalf("expected ClusterIP service, got %q", svc.Spec.Type)
			}

			// Verify Traefik IngressRoute for web_shared and web_private.
			if tc.expectIngressHost != "" {
				ir, err := dynClient.Resource(ingressRouteGVR).Namespace(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{})
				if err != nil {
					t.Fatalf("expected IngressRoute %s/%s: %v", tc.wantNamespace, tc.wantDeployName, err)
				}
				assertIngressRouteHost(t, ir, tc.expectIngressHost)
			}

			// Verify NetworkPolicy exists for every type.
			if _, err := client.NetworkingV1().NetworkPolicies(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{}); err != nil {
				t.Fatalf("expected NetworkPolicy %s/%s: %v", tc.wantNamespace, tc.wantDeployName, err)
			}

			ref := runtime.InstanceRef{
				InstanceID:    tc.instanceID,
				ChallengeID:   tc.challengeID,
				UserID:        "user-1",
				ChallengeType: tc.challengeType,
			}

			// Status before AvailableReplicas > 0 => PhaseCreating.
			st, err := driver.Status(ctx, ref)
			if err != nil {
				t.Fatalf("Status(creating) failed: %v", err)
			}
			if st.Phase != runtime.PhaseCreating || st.Ready {
				t.Fatalf("expected PhaseCreating/Ready=false, got phase=%q ready=%v", st.Phase, st.Ready)
			}
			if tc.wantURL != "" {
				if st.Connection == nil || st.Connection.URL != tc.wantURL {
					t.Fatalf("expected Status Connection.URL=%q, got %+v", tc.wantURL, st.Connection)
				}
			}

			// Simulate Deployment becoming ready => PhaseRunning.
			deploy.Status.AvailableReplicas = 1
			if _, err := client.AppsV1().Deployments(tc.wantNamespace).UpdateStatus(ctx, deploy, metav1.UpdateOptions{}); err != nil {
				t.Fatalf("update deployment status: %v", err)
			}
			st, err = driver.Status(ctx, ref)
			if err != nil {
				t.Fatalf("Status(running) failed: %v", err)
			}
			if st.Phase != runtime.PhaseRunning || !st.Ready {
				t.Fatalf("expected PhaseRunning/Ready=true, got phase=%q ready=%v", st.Phase, st.Ready)
			}
			if tc.wantURL != "" {
				if st.Connection == nil || st.Connection.URL != tc.wantURL {
					t.Fatalf("expected Status Connection.URL=%q when running, got %+v", tc.wantURL, st.Connection)
				}
			}

			// Restart annotates pod template with kubectl.kubernetes.io/restartedAt.
			if err := driver.Restart(ctx, ref); err != nil {
				t.Fatalf("Restart failed: %v", err)
			}
			restarted, err := client.AppsV1().Deployments(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get deployment after restart: %v", err)
			}
			if restarted.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] == "" {
				t.Fatal("expected kubectl.kubernetes.io/restartedAt annotation after Restart")
			}

			// Destroy cleans up resources / namespace.
			if err := driver.Destroy(ctx, ref); err != nil {
				t.Fatalf("Destroy failed: %v", err)
			}
			if tc.expectPerUserNS {
				if _, err := client.CoreV1().Namespaces().Get(ctx, tc.wantNamespace, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("expected per-user namespace %q to be deleted, err=%v", tc.wantNamespace, err)
				}
			} else {
				if _, err := client.AppsV1().Deployments(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("expected shared deployment %q to be deleted, err=%v", tc.wantDeployName, err)
				}
				if _, err := dynClient.Resource(ingressRouteGVR).Namespace(tc.wantNamespace).Get(ctx, tc.wantDeployName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("expected shared IngressRoute %q to be deleted, err=%v", tc.wantDeployName, err)
				}
			}
		})
	}
}

func TestDriver_RuntimeClassOverrides(t *testing.T) {
	ctx := context.Background()
	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name         string
		defaultClass string
		reqClass     string
		want         *string
	}{
		{
			name:         "default gvisor",
			defaultClass: "gvisor",
			reqClass:     "",
			want:         strPtr("gvisor"),
		},
		{
			name:         "per-request override kata",
			defaultClass: "gvisor",
			reqClass:     "kata",
			want:         strPtr("kata"),
		},
		{
			name:         "per-request override runc",
			defaultClass: "gvisor",
			reqClass:     "runc",
			want:         strPtr("runc"),
		},
		{
			name:         "default none omits RuntimeClassName",
			defaultClass: "none",
			reqClass:     "",
			want:         nil,
		},
		{
			name:         "request none omits RuntimeClassName",
			defaultClass: "gvisor",
			reqClass:     "none",
			want:         nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, _ := newTestDriver(&config.Config{
				BaseDomain:          "challs.example.com",
				ConnectHost:         "play.example.com",
				DefaultRuntimeClass: tc.defaultClass,
				ChallengeNodePool:   "challenge",
			})

			req := runtime.SpawnRequest{
				InstanceID:     "inst-rc-1",
				UserID:         "user-1",
				ChallengeID:    "chall-rc",
				ChallengeType:  runtime.TypePwn,
				Image:          "registry.local/challenges/pwn@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				InternalPort:   9999,
				NodePort:       30111,
				ResourceCPU:    "250m",
				ResourceMemory: "128Mi",
				RuntimeClass:   tc.reqClass,
			}

			if _, err := driver.Spawn(ctx, req); err != nil {
				t.Fatalf("Spawn failed: %v", err)
			}

			deploy, err := client.AppsV1().Deployments("inst-inst-rc-1").Get(ctx, perUserResourceName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get deployment: %v", err)
			}
			assertCommonPodHardening(t, deploy.Spec.Template.Spec, tc.want, "challenge")
		})
	}
}

func TestDriver_PwnSecurityContextAndTmpVolume(t *testing.T) {
	ctx := context.Background()
	driver, client, _ := newTestDriver(nil)

	_, err := driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     "pwn-sec-1",
		UserID:         "user-1",
		ChallengeID:    "chall-pwn-sec",
		ChallengeType:  runtime.TypePwn,
		Image:          "registry.local/challenges/pwn@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		InternalPort:   9999,
		NodePort:       30200,
		ResourceCPU:    "500m",
		ResourceMemory: "256Mi",
	})
	if err != nil {
		t.Fatalf("Spawn pwn failed: %v", err)
	}

	deploy, err := client.AppsV1().Deployments("inst-pwn-sec-1").Get(ctx, perUserResourceName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pwn deployment: %v", err)
	}

	podSpec := deploy.Spec.Template.Spec
	container := podSpec.Containers[0]
	sc := container.SecurityContext
	if sc == nil {
		t.Fatal("expected pwn container SecurityContext to be non-nil")
	}

	if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
		t.Fatalf("expected pwn RunAsNonRoot=true, got %v", sc.RunAsNonRoot)
	}
	if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
		t.Fatalf("expected pwn RunAsUser=1000, got %v", sc.RunAsUser)
	}
	if sc.RunAsGroup == nil || *sc.RunAsGroup != 1000 {
		t.Fatalf("expected pwn RunAsGroup=1000, got %v", sc.RunAsGroup)
	}
	if sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem {
		t.Fatalf("expected pwn ReadOnlyRootFilesystem=true, got %v", sc.ReadOnlyRootFilesystem)
	}
	if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
		t.Fatalf("expected pwn AllowPrivilegeEscalation=false, got %v", sc.AllowPrivilegeEscalation)
	}
	assertCapabilities(t, sc.Capabilities, []corev1.Capability{"ALL"}, nil)

	// Verify /tmp emptyDir volume with 64Mi SizeLimit is mounted at /tmp.
	var tmpVolName string
	for _, vm := range container.VolumeMounts {
		if vm.MountPath == "/tmp" {
			tmpVolName = vm.Name
			break
		}
	}
	if tmpVolName == "" {
		t.Fatalf("expected /tmp volumeMount on pwn container, got %+v", container.VolumeMounts)
	}

	var foundVol *corev1.Volume
	for i := range podSpec.Volumes {
		if podSpec.Volumes[i].Name == tmpVolName {
			foundVol = &podSpec.Volumes[i]
			break
		}
	}
	if foundVol == nil || foundVol.EmptyDir == nil {
		t.Fatalf("expected emptyDir volume %q for /tmp, got %+v", tmpVolName, podSpec.Volumes)
	}
	if foundVol.EmptyDir.SizeLimit == nil {
		t.Fatal("expected /tmp emptyDir SizeLimit to be set")
	}
	wantTmpSize := resource.MustParse("64Mi")
	if foundVol.EmptyDir.SizeLimit.Cmp(wantTmpSize) != 0 {
		t.Fatalf("expected /tmp emptyDir SizeLimit=64Mi, got %s", foundVol.EmptyDir.SizeLimit.String())
	}
}

func TestDriver_WebSecurityContext(t *testing.T) {
	ctx := context.Background()

	for _, chType := range []runtime.ChallengeType{runtime.TypeWebShared, runtime.TypeWebPrivate} {
		t.Run(string(chType), func(t *testing.T) {
			driver, client, _ := newTestDriver(nil)

			req := runtime.SpawnRequest{
				InstanceID:     "web-sec-1",
				UserID:         "user-1",
				ChallengeID:    "web-sec-1",
				ChallengeType:  chType,
				Image:          "registry.local/challenges/web@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
				InternalPort:   8080,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			}
			if _, err := driver.Spawn(ctx, req); err != nil {
				t.Fatalf("Spawn %s failed: %v", chType, err)
			}

			ns := sharedNamespace
			name := challengeName(req.ChallengeID)
			if chType == runtime.TypeWebPrivate {
				ns = instanceNamespace(req.InstanceID)
				name = perUserResourceName
			}

			deploy, err := client.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get deployment %s/%s: %v", ns, name, err)
			}
			sc := deploy.Spec.Template.Spec.Containers[0].SecurityContext
			if sc == nil {
				t.Fatal("expected container SecurityContext to be non-nil")
			}
			if sc.ReadOnlyRootFilesystem == nil || *sc.ReadOnlyRootFilesystem {
				t.Fatalf("expected ReadOnlyRootFilesystem=false, got %v", sc.ReadOnlyRootFilesystem)
			}
			if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
				t.Fatalf("expected AllowPrivilegeEscalation=false, got %v", sc.AllowPrivilegeEscalation)
			}
			assertCapabilities(t, sc.Capabilities, []corev1.Capability{"ALL"}, []corev1.Capability{"NET_BIND_SERVICE"})
		})
	}
}

func TestDriver_SSHVsBoot2RootSecurityContextAndNetworkPolicy(t *testing.T) {
	ctx := context.Background()
	wantSSHCaps := []corev1.Capability{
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

	cases := []struct {
		name             string
		chType           runtime.ChallengeType
		instanceID       string
		nodePort         int
		wantAllowPrivEsc bool
	}{
		{
			name:             "ssh disallows privilege escalation",
			chType:           runtime.TypeSSH,
			instanceID:       "ssh-sec-1",
			nodePort:         32100,
			wantAllowPrivEsc: false,
		},
		{
			name:             "boot2root allows privilege escalation for SUID",
			chType:           runtime.TypeBoot2Root,
			instanceID:       "b2r-sec-1",
			nodePort:         32101,
			wantAllowPrivEsc: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, _ := newTestDriver(nil)

			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     tc.instanceID,
				UserID:         "user-1",
				ChallengeID:    "chall-ssh",
				ChallengeType:  tc.chType,
				Image:          "registry.local/challenges/ssh@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
				InternalPort:   22,
				NodePort:       tc.nodePort,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn %s failed: %v", tc.chType, err)
			}

			ns := instanceNamespace(tc.instanceID)
			deploy, err := client.AppsV1().Deployments(ns).Get(ctx, perUserResourceName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get deployment: %v", err)
			}

			sc := deploy.Spec.Template.Spec.Containers[0].SecurityContext
			if sc == nil {
				t.Fatal("expected container SecurityContext to be non-nil")
			}
			if sc.RunAsNonRoot == nil || *sc.RunAsNonRoot {
				t.Fatalf("expected RunAsNonRoot=false for %s, got %v", tc.chType, sc.RunAsNonRoot)
			}
			if sc.ReadOnlyRootFilesystem == nil || *sc.ReadOnlyRootFilesystem {
				t.Fatalf("expected ReadOnlyRootFilesystem=false for %s, got %v", tc.chType, sc.ReadOnlyRootFilesystem)
			}
			if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation != tc.wantAllowPrivEsc {
				t.Fatalf("expected AllowPrivilegeEscalation=%v for %s, got %v", tc.wantAllowPrivEsc, tc.chType, sc.AllowPrivilegeEscalation)
			}
			assertCapabilities(t, sc.Capabilities, []corev1.Capability{"ALL"}, wantSSHCaps)

			// Verify SSH NetworkPolicy restricts ctf-system egress ONLY to app=challenge-api on TCP/8080.
			np, err := client.NetworkingV1().NetworkPolicies(ns).Get(ctx, perUserResourceName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get network policy: %v", err)
			}

			ctfSystemRules := 0
			for _, rule := range np.Spec.Egress {
				targetsCTFSystem := false
				for _, peer := range rule.To {
					if peer.NamespaceSelector != nil && peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "ctf-system" {
						targetsCTFSystem = true
						if peer.PodSelector == nil || peer.PodSelector.MatchLabels["app"] != "challenge-api" {
							t.Fatalf("ctf-system egress peer must restrict PodSelector to app=challenge-api, got %+v", peer.PodSelector)
						}
					}
				}
				if targetsCTFSystem {
					ctfSystemRules++
					if len(rule.Ports) != 1 {
						t.Fatalf("ctf-system egress rule must allow exactly 1 port (TCP/8080), got %+v", rule.Ports)
					}
					p := rule.Ports[0]
					if p.Protocol == nil || *p.Protocol != corev1.ProtocolTCP {
						t.Fatalf("ctf-system egress port must be TCP, got %+v", p.Protocol)
					}
					if p.Port == nil || p.Port.IntVal != 8080 {
						t.Fatalf("ctf-system egress port must be 8080, got %+v", p.Port)
					}
				}
			}
			if ctfSystemRules != 1 {
				t.Fatalf("expected exactly 1 restricted ctf-system egress rule, got %d", ctfSystemRules)
			}
		})
	}
}

func TestDriver_CleanupOrphanNamespaces(t *testing.T) {
	var _ runtime.OrphanNamespaceCleaner = (*Driver)(nil)

	ctx := context.Background()
	now := time.Now()
	delTime := metav1.NewTime(now.Add(-1 * time.Minute))

	const (
		orphanPwnID    = "11111111-1111-4111-8111-111111111111"
		orphanWebID    = "11111111-1111-4111-8111-111111111112"
		recentID       = "22222222-2222-4222-8222-222222222222"
		unlabeledID    = "33333333-3333-4333-8333-333333333333"
		activeID       = "44444444-4444-4444-8444-444444444444"
		terminatingID  = "55555555-5555-4555-8555-555555555555"
	)

	seedNamespaces := []*corev1.Namespace{
		// Case 1a: Managed inst-<uuid> with ctf/type label, created > 5m ago, NOT in activeIDs -> DELETED.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + orphanPwnID,
				Labels:            map[string]string{"ctf/type": "per-user-pwn"},
				CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute)),
			},
		},
		// Case 1b: Second managed orphan -> DELETED (verifies count increments).
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + orphanWebID,
				Labels:            map[string]string{"ctf/type": "per-user-web"},
				CreationTimestamp: metav1.NewTime(now.Add(-6 * time.Minute)),
			},
		},
		// Case 2: Managed inst-<uuid> with ctf/type label, created < 5m ago (2m ago), NOT in activeIDs -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + recentID,
				Labels:            map[string]string{"ctf/type": "per-user-web"},
				CreationTimestamp: metav1.NewTime(now.Add(-2 * time.Minute)),
			},
		},
		// Case 3a: Unmanaged manual namespace inst-vap-test WITHOUT ctf/type label, created > 10m ago -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-vap-test",
				CreationTimestamp: metav1.NewTime(now.Add(-15 * time.Minute)),
			},
		},
		// Case 3b: Unmanaged inst-<uuid> WITHOUT ctf/type label, created > 10m ago -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + unlabeledID,
				CreationTimestamp: metav1.NewTime(now.Add(-15 * time.Minute)),
			},
		},
		// Case 4: Managed inst-<uuid> with ctf/type label, created > 10m ago, PRESENT in activeIDs -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + activeID,
				Labels:            map[string]string{"ctf/type": "per-user-ssh"},
				CreationTimestamp: metav1.NewTime(now.Add(-15 * time.Minute)),
			},
		},
		// Case 5: Managed inst-<uuid> with ctf/type label, created > 10m ago, NOT in activeIDs,
		// but already has non-nil DeletionTimestamp -> SKIPPED (not counted as newly deleted).
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-" + terminatingID,
				Labels:            map[string]string{"ctf/type": "per-user-pwn"},
				CreationTimestamp: metav1.NewTime(now.Add(-15 * time.Minute)),
				DeletionTimestamp: &delTime,
			},
		},
		// Case 6: Non-UUID inst-not-a-uuid even with ctf/type label, created > 10m ago -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "inst-not-a-uuid",
				Labels:            map[string]string{"ctf/type": "per-user-pwn"},
				CreationTimestamp: metav1.NewTime(now.Add(-15 * time.Minute)),
			},
		},
		// Non-inst namespace -> KEPT.
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "ctf-system",
				CreationTimestamp: metav1.NewTime(now.Add(-1 * time.Hour)),
			},
		},
	}

	driver, client, _ := newTestDriver(nil)
	for _, ns := range seedNamespaces {
		if _, err := client.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed namespace %q: %v", ns.Name, err)
		}
	}

	activeIDs := map[string]struct{}{
		activeID: {},
	}

	deleted, err := driver.CleanupOrphanNamespaces(ctx, activeIDs, 5*time.Minute)
	if err != nil {
		t.Fatalf("CleanupOrphanNamespaces returned unexpected error: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("CleanupOrphanNamespaces deleted = %d, want 2", deleted)
	}

	wantDeleted := []string{
		"inst-" + orphanPwnID,
		"inst-" + orphanWebID,
	}
	for _, name := range wantDeleted {
		if _, err := client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("expected orphan namespace %q to be deleted, got err=%v", name, err)
		}
	}

	wantKept := []string{
		"inst-" + recentID,
		"inst-vap-test",
		"inst-" + unlabeledID,
		"inst-" + activeID,
		"inst-" + terminatingID,
		"inst-not-a-uuid",
		"ctf-system",
	}
	for _, name := range wantKept {
		if _, err := client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{}); err != nil {
			t.Fatalf("expected namespace %q to be kept, got err=%v", name, err)
		}
	}
}

func TestDriver_IngressRouteEntryPointsTLSAndURL(t *testing.T) {
	ctx := context.Background()

	assertEntryPointsAndTLS := func(t *testing.T, ir *unstructured.Unstructured, wantEntryPoint string, wantTLS bool) {
		t.Helper()
		eps, found, err := unstructured.NestedStringSlice(ir.Object, "spec", "entryPoints")
		if err != nil || !found {
			t.Fatalf("expected spec.entryPoints, found=%v err=%v", found, err)
		}
		if !reflect.DeepEqual(eps, []string{wantEntryPoint}) {
			t.Fatalf("spec.entryPoints = %v, want [%q]", eps, wantEntryPoint)
		}

		tlsVal, tlsFound, err := unstructured.NestedFieldNoCopy(ir.Object, "spec", "tls")
		if err != nil {
			t.Fatalf("inspect spec.tls: %v", err)
		}
		if wantTLS {
			if !tlsFound {
				t.Fatal("expected spec.tls to be present when IngressTLSEnabled=true")
			}
			if _, ok := tlsVal.(map[string]interface{}); !ok {
				t.Fatalf("expected spec.tls to be a map, got %T (%v)", tlsVal, tlsVal)
			}
		} else if tlsFound {
			t.Fatalf("expected spec.tls to be omitted when IngressTLSEnabled=false, got %v", tlsVal)
		}
	}

	t.Run("default uses web entrypoint without tls", func(t *testing.T) {
		driver, _, dynClient := newTestDriver(nil)

		for _, tc := range []struct {
			chType runtime.ChallengeType
			ns     string
			name   string
		}{
			{runtime.TypeWebShared, sharedNamespace, "chall-web-def"},
			{runtime.TypeWebPrivate, "inst-priv-def", perUserResourceName},
		} {
			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     "priv-def",
				UserID:         "user-1",
				ChallengeID:    "web-def",
				ChallengeType:  tc.chType,
				Image:          "registry.local/challenges/web@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
				InternalPort:   8080,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn %s failed: %v", tc.chType, err)
			}

			ir, err := dynClient.Resource(ingressRouteGVR).Namespace(tc.ns).Get(ctx, tc.name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get IngressRoute %s/%s: %v", tc.ns, tc.name, err)
			}
			assertEntryPointsAndTLS(t, ir, "web", false)
		}
	})

	t.Run("websecure entrypoint with tls enabled", func(t *testing.T) {
		driver, _, dynClient := newTestDriver(&config.Config{
			BaseDomain:          "challs.example.com",
			ConnectHost:         "play.example.com",
			DefaultRuntimeClass: "gvisor",
			ChallengeNodePool:   "challenge",
			IngressEntryPoint:   "websecure",
			IngressTLSEnabled:   true,
			IngressURLScheme:    "https",
		})

		for _, tc := range []struct {
			chType runtime.ChallengeType
			ns     string
			name   string
		}{
			{runtime.TypeWebShared, sharedNamespace, "chall-web-tls"},
			{runtime.TypeWebPrivate, "inst-priv-tls", perUserResourceName},
		} {
			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     "priv-tls",
				UserID:         "user-1",
				ChallengeID:    "web-tls",
				ChallengeType:  tc.chType,
				Image:          "registry.local/challenges/web@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
				InternalPort:   8080,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn %s failed: %v", tc.chType, err)
			}

			ir, err := dynClient.Resource(ingressRouteGVR).Namespace(tc.ns).Get(ctx, tc.name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get IngressRoute %s/%s: %v", tc.ns, tc.name, err)
			}
			assertEntryPointsAndTLS(t, ir, "websecure", true)
		}
	})

	t.Run("http scheme with public port 8080", func(t *testing.T) {
		driver, _, _ := newTestDriver(&config.Config{
			BaseDomain:          "127.0.0.1.nip.io",
			ConnectHost:         "127.0.0.1",
			DefaultRuntimeClass: "none",
			IngressEntryPoint:   "web",
			IngressTLSEnabled:   false,
			IngressURLScheme:    "http",
			IngressPublicPort:   8080,
		})

		sharedConn, err := driver.Spawn(ctx, runtime.SpawnRequest{
			InstanceID:     "c123",
			UserID:         "user-1",
			ChallengeID:    "c123",
			ChallengeType:  runtime.TypeWebShared,
			Image:          "registry.local/challenges/web@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			InternalPort:   8080,
			ResourceCPU:    "500m",
			ResourceMemory: "256Mi",
		})
		if err != nil {
			t.Fatalf("Spawn web_shared failed: %v", err)
		}
		wantSharedURL := "http://web-c123.127.0.0.1.nip.io:8080"
		if sharedConn.URL != wantSharedURL {
			t.Fatalf("web_shared URL = %q, want %q", sharedConn.URL, wantSharedURL)
		}

		privConn, err := driver.Spawn(ctx, runtime.SpawnRequest{
			InstanceID:     "i456",
			UserID:         "user-1",
			ChallengeID:    "c456",
			ChallengeType:  runtime.TypeWebPrivate,
			Image:          "registry.local/challenges/web@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			InternalPort:   8000,
			ResourceCPU:    "500m",
			ResourceMemory: "256Mi",
		})
		if err != nil {
			t.Fatalf("Spawn web_private failed: %v", err)
		}
		wantPrivURL := "http://inst-i456.127.0.0.1.nip.io:8080"
		if privConn.URL != wantPrivURL {
			t.Fatalf("web_private URL = %q, want %q", privConn.URL, wantPrivURL)
		}

		st, err := driver.Status(ctx, runtime.InstanceRef{
			InstanceID:    "i456",
			ChallengeID:   "c456",
			UserID:        "user-1",
			ChallengeType: runtime.TypeWebPrivate,
		})
		if err != nil {
			t.Fatalf("Status web_private failed: %v", err)
		}
		if st.Connection == nil || st.Connection.URL != wantPrivURL {
			t.Fatalf("Status web_private URL = %+v, want %q", st.Connection, wantPrivURL)
		}
	})
}

func TestDriver_NodePortExternalTrafficPolicy(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name       string
		cfgPolicy  string
		wantPolicy corev1.ServiceExternalTrafficPolicy
	}{
		{
			name:       "default is Local",
			cfgPolicy:  "",
			wantPolicy: corev1.ServiceExternalTrafficPolicyLocal,
		},
		{
			name:       "Cluster when configured",
			cfgPolicy:  "Cluster",
			wantPolicy: corev1.ServiceExternalTrafficPolicyCluster,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, _ := newTestDriver(&config.Config{
				BaseDomain:                    "challs.example.com",
				ConnectHost:                   "play.example.com",
				DefaultRuntimeClass:           "gvisor",
				ChallengeNodePool:             "challenge",
				NodePortExternalTrafficPolicy: tc.cfgPolicy,
			})

			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     "np-test-1",
				UserID:         "user-1",
				ChallengeID:    "chall-np",
				ChallengeType:  runtime.TypePwn,
				Image:          "registry.local/challenges/pwn@sha256:3333333333333333333333333333333333333333333333333333333333333333",
				InternalPort:   9999,
				NodePort:       30300,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn failed: %v", err)
			}

			svc, err := client.CoreV1().Services("inst-np-test-1").Get(ctx, perUserResourceName, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get service: %v", err)
			}
			if svc.Spec.ExternalTrafficPolicy != tc.wantPolicy {
				t.Fatalf("ExternalTrafficPolicy = %q, want %q", svc.Spec.ExternalTrafficPolicy, tc.wantPolicy)
			}
		})
	}
}

func TestDriver_DestroyPerUserDeletesServiceBeforeNamespace(t *testing.T) {
	ctx := context.Background()
	driver, client, _ := newTestDriver(nil)

	_, err := driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     "destroy-order-1",
		UserID:         "user-1",
		ChallengeID:    "chall-ssh",
		ChallengeType:  runtime.TypeSSH,
		Image:          "registry.local/challenges/ssh@sha256:4444444444444444444444444444444444444444444444444444444444444444",
		InternalPort:   22,
		NodePort:       32000,
		ResourceCPU:    "500m",
		ResourceMemory: "256Mi",
	})
	if err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}

	client.ClearActions()

	if err := driver.Destroy(ctx, runtime.InstanceRef{
		InstanceID:    "destroy-order-1",
		ChallengeID:   "chall-ssh",
		ChallengeType: runtime.TypeSSH,
	}); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}

	var deleteOrder []string
	for _, act := range client.Actions() {
		if act.GetVerb() == "delete" {
			deleteOrder = append(deleteOrder, act.GetResource().Resource)
		}
	}
	wantOrder := []string{"services", "namespaces"}
	if !reflect.DeepEqual(deleteOrder, wantOrder) {
		t.Fatalf("delete order = %v, want %v", deleteOrder, wantOrder)
	}

	// Service / Namespace が既に存在しない場合（NotFound）でも成功すること。
	if err := driver.Destroy(ctx, runtime.InstanceRef{
		InstanceID:    "destroy-order-1",
		ChallengeID:   "chall-ssh",
		ChallengeType: runtime.TypeSSH,
	}); err != nil {
		t.Fatalf("second Destroy should ignore NotFound, got: %v", err)
	}
}

func TestDriver_WebRequireNonRootToggle(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name           string
		requireNonRoot bool
		wantNonRoot    *bool
	}{
		{name: "default false leaves RunAsNonRoot nil", requireNonRoot: false, wantNonRoot: nil},
		{name: "true enforces RunAsNonRoot=true", requireNonRoot: true, wantNonRoot: boolPtr(true)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, _ := newTestDriver(&config.Config{
				BaseDomain:        "challs.example.com",
				WebRequireNonRoot: tc.requireNonRoot,
			})
			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     "web-nonroot-test",
				ChallengeID:    "web-nonroot-test",
				ChallengeType:  runtime.TypeWebShared,
				Image:          "reg:5000/challenges/web@sha256:5555555555555555555555555555555555555555555555555555555555555555",
				InternalPort:   8080,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn failed: %v", err)
			}
			dep, err := client.AppsV1().Deployments(sharedNamespace).Get(ctx, challengeName("web-nonroot-test"), metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get deployment: %v", err)
			}
			got := dep.Spec.Template.Spec.Containers[0].SecurityContext.RunAsNonRoot
			if tc.wantNonRoot == nil && got != nil {
				t.Fatalf("expected RunAsNonRoot nil, got %v", *got)
			}
			if tc.wantNonRoot != nil && (got == nil || *got != *tc.wantNonRoot) {
				t.Fatalf("expected RunAsNonRoot=%v, got %v", *tc.wantNonRoot, got)
			}
		})
	}
}

func TestDriver_NamespacePSAndCTFTypeLabels(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name          string
		challengeType runtime.ChallengeType
		instanceID    string
		challengeID   string
		internalPort  int
		nodePort      int
		wantNamespace string
		wantCTFType   string
	}{
		{
			name:          "web_shared sets ctf/type=shared and PSA baseline on ctf-shared",
			challengeType: runtime.TypeWebShared,
			instanceID:    "chall-shared-1",
			challengeID:   "chall-shared-1",
			internalPort:  8080,
			wantNamespace: sharedNamespace,
			wantCTFType:   "shared",
		},
		{
			name:          "web_private sets ctf/type=per-user-web and PSA baseline",
			challengeType: runtime.TypeWebPrivate,
			instanceID:    "ns-webpriv-1",
			challengeID:   "chall-webpriv-1",
			internalPort:  8000,
			wantNamespace: "inst-ns-webpriv-1",
			wantCTFType:   "per-user-web",
		},
		{
			name:          "pwn sets ctf/type=per-user-pwn and PSA baseline",
			challengeType: runtime.TypePwn,
			instanceID:    "ns-pwn-1",
			challengeID:   "chall-pwn-1",
			internalPort:  9999,
			nodePort:      30400,
			wantNamespace: "inst-ns-pwn-1",
			wantCTFType:   "per-user-pwn",
		},
		{
			name:          "ssh sets ctf/type=per-user-ssh and PSA baseline",
			challengeType: runtime.TypeSSH,
			instanceID:    "ns-ssh-1",
			challengeID:   "chall-ssh-1",
			internalPort:  22,
			nodePort:      32200,
			wantNamespace: "inst-ns-ssh-1",
			wantCTFType:   "per-user-ssh",
		},
		{
			name:          "boot2root sets ctf/type=per-user-ssh and PSA baseline",
			challengeType: runtime.TypeBoot2Root,
			instanceID:    "ns-b2r-1",
			challengeID:   "chall-b2r-1",
			internalPort:  22,
			nodePort:      32201,
			wantNamespace: "inst-ns-b2r-1",
			wantCTFType:   "per-user-ssh",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver, client, _ := newTestDriver(nil)

			_, err := driver.Spawn(ctx, runtime.SpawnRequest{
				InstanceID:     tc.instanceID,
				UserID:         "user-psa-1",
				ChallengeID:    tc.challengeID,
				ChallengeType:  tc.challengeType,
				Image:          "reg:5000/challenges/test@sha256:6666666666666666666666666666666666666666666666666666666666666666",
				InternalPort:   tc.internalPort,
				NodePort:       tc.nodePort,
				ResourceCPU:    "500m",
				ResourceMemory: "256Mi",
			})
			if err != nil {
				t.Fatalf("Spawn(%s) failed: %v", tc.challengeType, err)
			}

			ns, err := client.CoreV1().Namespaces().Get(ctx, tc.wantNamespace, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get namespace %q: %v", tc.wantNamespace, err)
			}
			if got := ns.Labels["ctf/type"]; got != tc.wantCTFType {
				t.Fatalf("namespace %q label ctf/type = %q, want %q", tc.wantNamespace, got, tc.wantCTFType)
			}
			if got := ns.Labels["pod-security.kubernetes.io/enforce"]; got != "baseline" {
				t.Fatalf("namespace %q label pod-security.kubernetes.io/enforce = %q, want %q", tc.wantNamespace, got, "baseline")
			}
		})
	}
}
