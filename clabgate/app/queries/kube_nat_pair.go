package queries

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

const NATAddressPairAnnotation = "labs.cmslabs.ru/nat-address-pair"
const natPairAppliedAnnotation = "labs.cmslabs.ru/nat-address-pair-applied"
const defaultContainerAnnotation = "kubectl.kubernetes.io/default-container"

func natAddressPair(ingress []corev1.LoadBalancerIngress) (netip.Addr, netip.Addr) {
	for _, endpoint := range ingress {
		web, err := netip.ParseAddr(endpoint.IP)
		if err != nil || !web.Is4() {
			continue
		}
		octets := web.As4()
		if octets[0] == 10 && octets[1] == 40 && octets[2] == 83 && octets[3]%10 == 4 && octets[3] <= 244 {
			return web, web.Next()
		}
	}
	return netip.Addr{}, netip.Addr{}
}

func (k *KubernetesAdminQuery) syncNATAddressPair(ctx context.Context, namespace, topology string) (bool, error) {
	services := k.clientset.CoreV1().Services(namespace)
	service, err := services.Get(ctx, "isp", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ports := service.Spec.Ports
	if service.Labels["c9s.run/topologyOwner"] != topology ||
		service.Labels["c9s.run/topologyServiceType"] != "expose" ||
		service.Spec.Type != corev1.ServiceTypeLoadBalancer || len(ports) != 1 ||
		ports[0].Port != 8000 || ports[0].Protocol != corev1.ProtocolTCP {
		return false, fmt.Errorf("isp is not the topology's TCP/8000 LoadBalancer")
	}
	web, pat := natAddressPair(service.Status.LoadBalancer.Ingress)
	if !web.IsValid() {
		return false, nil
	}

	pod, container, err := k.natPairISPContainer(ctx, namespace)
	if pod == nil || err != nil {
		return false, err
	}
	applied := fmt.Sprintf("%s %s %s", web, pat, container.ContainerID)
	if pod.Annotations[natPairAppliedAnnotation] == applied {
		return true, nil
	}
	if err := k.applyNATAddressPair(ctx, pod, container.Name, web, pat); err != nil {
		return false, err
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"uid":         pod.UID,
			"annotations": map[string]string{natPairAppliedAnnotation: applied},
		},
	})
	if err != nil {
		return false, err
	}
	_, err = k.clientset.CoreV1().Pods(namespace).Patch(ctx, pod.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err == nil, err
}

func (k *KubernetesAdminQuery) natPairISPContainer(
	ctx context.Context,
	namespace string,
) (*corev1.Pod, corev1.ContainerStatus, error) {
	deployment, err := k.clientset.AppsV1().Deployments(namespace).Get(ctx, "isp", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, corev1.ContainerStatus{}, nil
	}
	if err != nil {
		return nil, corev1.ContainerStatus{}, err
	}
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil || selector.Empty() {
		return nil, corev1.ContainerStatus{}, fmt.Errorf("isp deployment has no valid selector")
	}
	pods, err := k.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, corev1.ContainerStatus{}, err
	}
	var selected *corev1.Pod
	var selectedContainer corev1.ContainerStatus
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning ||
			(selected != nil && !pod.CreationTimestamp.After(selected.CreationTimestamp.Time)) {
			continue
		}
		name := pod.Annotations[defaultContainerAnnotation]
		if name == "" && len(pod.Spec.Containers) == 1 {
			name = pod.Spec.Containers[0].Name
		}
		for _, container := range pod.Status.ContainerStatuses {
			if container.Name == name && container.Ready && container.ContainerID != "" {
				selected, selectedContainer = pod, container
				break
			}
		}
	}
	return selected, selectedContainer, nil
}

func (k *KubernetesAdminQuery) applyNATAddressPair(
	ctx context.Context,
	pod *corev1.Pod,
	container string,
	web, pat netip.Addr,
) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request := k.clientset.CoreV1().RESTClient().Post().
		Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container,
			Command:   []string{"/bin/sh", "/etc/cms-labs/nat-pair.sh", web.String(), pat.String()},
			Stderr:    true,
		}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(k.config, "POST", request.URL())
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stderr: &stderr}); err != nil {
		return fmt.Errorf("apply NAT address pair: %w: %s", err, stderr.String())
	}
	return nil
}
