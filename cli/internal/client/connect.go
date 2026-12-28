package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/portforward"
)

// Service is the Service of the Supervisors that a chart installs, and the
// name of its port of the API.
const (
	Service     = "aviary-supervisor"
	servicePort = "http"
)

// Cluster says how to reach the API in a cluster: through the Service of the
// Supervisors in Namespace, in the cluster of a kubeconfig file and context.
// Empty fields mean the kubeconfig's defaults, as kubectl has them.
type Cluster struct {
	Kubeconfig, Context, Namespace string
}

// Supervisor is a Supervisor of a cluster to which a local port is forwarded.
type Supervisor struct {
	// Address is the API's address at the port.
	Address string

	stop      chan struct{}
	clientset kubernetes.Interface
	pod       corev1.Pod
}

// Stop stops the forwarding, if there is any.
func (s *Supervisor) Stop() {
	if s != nil {
		close(s.stop)
	}
}

// masterKeys is the volume of a Supervisor that has the installation's master keys.
const masterKeys = "master-keys"

// MasterKey reads a master key of the installation from the Secret that the
// Supervisor has them from.
func (s *Supervisor) MasterKey(ctx context.Context) (string, error) {
	for _, volume := range s.pod.Spec.Volumes {
		if volume.Name != masterKeys || volume.Secret == nil {
			continue
		}
		secret, err := s.clientset.CoreV1().Secrets(s.pod.Namespace).Get(ctx, volume.Secret.SecretName, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("read the installation's master key: %w", err)
		}
		if names := slices.Sorted(maps.Keys(secret.Data)); len(names) > 0 {
			return strings.TrimSpace(string(secret.Data[names[0]])), nil
		}
	}
	return "", errors.New("the installation has no Secret of master keys")
}

// Forward forwards a local port to a ready Supervisor of the cluster, as
// kubectl port-forward does. The port is on the loopback interface only.
func Forward(ctx context.Context, cluster Cluster) (*Supervisor, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = cluster.Kubeconfig
	loaded := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: cluster.Context})
	config, err := loaded.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	namespace := cluster.Namespace
	if namespace == "" {
		namespace = "aviary-system"
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	pod, port, err := supervisor(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}
	request := clientset.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name(pod.Name).SubResource("portforward")
	dialer, err := portforward.NewSPDYOverWebsocketDialer(request.URL(), config)
	if err != nil {
		return nil, err
	}
	stop, ready := make(chan struct{}), make(chan struct{})
	forwarder, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{fmt.Sprintf("0:%d", port)}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	failed := make(chan error, 1)
	go func() { failed <- forwarder.ForwardPorts() }()
	select {
	case <-ready:
	case err := <-failed:
		return nil, fmt.Errorf("forward a port to the Supervisor %s: %w", pod.Name, err)
	case <-ctx.Done():
		close(stop)
		return nil, ctx.Err()
	}
	ports, err := forwarder.GetPorts()
	if err != nil || len(ports) == 0 {
		close(stop)
		return nil, fmt.Errorf("forward a port to the Supervisor %s: %w", pod.Name, err)
	}
	return &Supervisor{Address: fmt.Sprintf("http://127.0.0.1:%d", ports[0].Local), stop: stop, clientset: clientset, pod: pod}, nil
}

// supervisor returns a ready pod of the Supervisors' Service and its port of
// the API.
func supervisor(ctx context.Context, clientset kubernetes.Interface, namespace string) (corev1.Pod, int32, error) {
	service, err := clientset.CoreV1().Services(namespace).Get(ctx, Service, metav1.GetOptions{})
	if err != nil {
		return corev1.Pod{}, 0, fmt.Errorf("find the Supervisors of Aviary in the namespace %s: %w", namespace, err)
	}
	var target string
	for _, port := range service.Spec.Ports {
		if port.Name == servicePort {
			target = port.TargetPort.String()
		}
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(service.Spec.Selector).String(),
	})
	if err != nil {
		return corev1.Pod{}, 0, err
	}
	for _, pod := range pods.Items {
		if !ready(pod) {
			continue
		}
		for _, container := range pod.Spec.Containers {
			for _, port := range container.Ports {
				if port.Name == target || fmt.Sprint(port.ContainerPort) == target {
					return pod, port.ContainerPort, nil
				}
			}
		}
	}
	return corev1.Pod{}, 0, fmt.Errorf("no Supervisor of Aviary is ready in the namespace %s", namespace)
}

func ready(pod corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning || pod.DeletionTimestamp != nil {
		return false
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// Server returns the API's address that a flag or the environment gives, in
// the form http[s]://host[:port], or "" if neither gives one.
func Server(flag, environment string) (string, error) {
	address := flag
	if address == "" {
		address = environment
	}
	if address == "" {
		return "", nil
	}
	if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") {
		return "", fmt.Errorf("the server %q is not an address that begins with http:// or https://", address)
	}
	return strings.TrimSuffix(address, "/"), nil
}
