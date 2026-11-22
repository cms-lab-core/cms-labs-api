package queries

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/cms-lab-core/cms-labs-api/clabgate/pkg/configs"
	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	SessionManagedByLabel = "app.kubernetes.io/managed-by"
	SessionManagedByValue = "clabgate"
	SessionIDLabel        = "labs.cmslabs.ru/session-id"
	SessionOwnerLabel     = "labs.cmslabs.ru/owner-id"
	SessionComponentLabel = "labs.cmslabs.ru/component"

	SessionAttemptAnnotation      = "labs.cmslabs.ru/attempt-id"
	SessionUsernameAnnotation     = "labs.cmslabs.ru/username"
	SessionTestPathAnnotation     = "labs.cmslabs.ru/test-path"
	SessionTitleAnnotation        = "labs.cmslabs.ru/title"
	SessionTopologyAnnotation     = "labs.cmslabs.ru/topology-required"
	SessionRuntimeAnnotation      = "labs.cmslabs.ru/runtime"
	SessionTaskRepoAnnotation     = "labs.cmslabs.ru/task-repository-url"
	SessionTaskRefAnnotation      = "labs.cmslabs.ru/task-repository-ref"
	SessionTaskRevisionAnnotation = "labs.cmslabs.ru/task-revision"
	SessionPhaseAnnotation        = "labs.cmslabs.ru/session-phase"
	SessionReadyAtAnnotation      = "labs.cmslabs.ru/ready-at"
	SessionProvisionedAnnotation  = "labs.cmslabs.ru/desired-resources-accepted"
	CheckerSyncedAnnotation       = "labs.cmslabs.ru/checker-result-synced"
	CheckerIDAnnotation           = "labs.cmslabs.ru/check-id"
	CheckerStartedAtAnnotation    = "labs.cmslabs.ru/check-started-at"

	SessionComponentWorkspace = "workspace"
	SessionComponentChecker   = "checker"
	SessionLabResourceLabel   = "labs.cmslabs.ru/lab-resource"

	workspaceName = "jupyter"
)

var topologyGVR = schema.GroupVersionResource{
	Group: "c9s.run", Version: "v1alpha1", Resource: "topologies",
}

type SessionPhase string

const (
	SessionPhasePending      SessionPhase = "pending"
	SessionPhaseProvisioning SessionPhase = "provisioning"
	SessionPhaseReady        SessionPhase = "ready"
	SessionPhaseDegraded     SessionPhase = "degraded"
	SessionPhaseFailed       SessionPhase = "failed"
	SessionPhaseStopping     SessionPhase = "stopping"
	SessionPhaseActive       SessionPhase = "active"
)

type SessionRecord struct {
	ID                string       `json:"id"`
	AttemptID         string       `json:"attempt_id"`
	Namespace         string       `json:"namespace"`
	OwnerID           string       `json:"owner_id"`
	Username          string       `json:"username"`
	Title             string       `json:"title,omitempty"`
	TestPath          string       `json:"test_path,omitempty"`
	TaskRevision      string       `json:"task_revision,omitempty"`
	Phase             SessionPhase `json:"phase"`
	Message           string       `json:"message,omitempty"`
	WorkspaceURL      string       `json:"workspace_url,omitempty"`
	TopologyReady     bool         `json:"topology_ready"`
	WorkspaceReady    bool         `json:"workspace_ready"`
	LabResourcesReady bool         `json:"lab_resources_ready"`
	DesiredAccepted   bool         `json:"desired_resources_accepted"`
	CheckerRunning    bool         `json:"checker_running"`
	CheckerSuccessful *bool        `json:"checker_successful,omitempty"`
	Checker           *CheckerRun  `json:"checker,omitempty"`
	CreatedAt         time.Time    `json:"created_at"`
}

type CheckerRun struct {
	JobName       string              `json:"job_name"`
	CheckID       string              `json:"check_id,omitempty"`
	Status        string              `json:"status"`
	StartedAt     *time.Time          `json:"started_at,omitempty"`
	CompletedAt   *time.Time          `json:"completed_at,omitempty"`
	MaxScore      float64             `json:"max_score,omitempty"`
	CurrentScore  float64             `json:"current_score,omitempty"`
	ResultDisplay string              `json:"result_display,omitempty"`
	Report        string              `json:"report,omitempty"`
	Logs          string              `json:"logs,omitempty"`
	Tasks         []CheckerTaskResult `json:"tasks,omitempty"`
	Error         string              `json:"error,omitempty"`
}

type CheckerTaskResult struct {
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Logs        []CheckerTaskLog `json:"logs,omitempty"`
	Complete    bool             `json:"complete"`
}

type CheckerTaskLog struct {
	Node      string `json:"node,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Message   string `json:"message"`
}

type EnsureSessionParams struct {
	AttemptID               string
	OwnerID                 string
	Username                string
	Title                   string
	TestPath                string
	LabManifest             string
	JupyterImage            string
	JupyterPod              configs.JupyterPodConfig
	StorageSize             string
	WorkspacePrefix         string
	TaskRepository          string
	TaskRef                 string
	TaskRevision            string
	WorkspaceProxyNamespace string
}

type RunCheckerParams struct {
	SessionID      string
	Namespace      string
	AttemptID      string
	OwnerID        string
	LabPath        string
	TestPath       string
	Image          string
	TimeoutSeconds int64
}

type CheckerResult struct {
	JobName    string
	Namespace  string
	AttemptID  string
	CheckID    string
	Payload    string
	Logs       string
	CreatedAt  time.Time `json:"created_at"`
	OutboxName string    `json:"-"`
	Error      error     `json:"-"`
}

func SessionNamespace(sessionID string) string {
	normalized := strings.ToLower(sessionID)
	var b strings.Builder
	for _, r := range normalized {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	normalized = strings.Trim(b.String(), "-")
	if normalized == "" || len(validation.IsDNS1123Label("lab-"+normalized)) != 0 {
		sum := sha256.Sum256([]byte(sessionID))
		normalized = hex.EncodeToString(sum[:16])
	}
	if len(normalized) > 59 {
		normalized = strings.TrimRight(normalized[:59], "-")
	}
	return "lab-" + normalized
}

func (k *KubernetesAdminQuery) EnsureSession(ctx context.Context, params EnsureSessionParams) (SessionRecord, error) {
	if params.AttemptID == "" || params.OwnerID == "" || params.Username == "" {
		return SessionRecord{}, fmt.Errorf("attempt ID, owner ID and username are required")
	}
	if params.JupyterImage == "" {
		return SessionRecord{}, fmt.Errorf("JUPYTER_IMAGE is not configured")
	}

	namespaceName := SessionNamespace(params.AttemptID)
	namespace, err := k.ensureNamespace(ctx, namespaceName, params)
	if err != nil {
		return SessionRecord{}, err
	}

	topologyRequired := strings.TrimSpace(params.LabManifest) != ""
	if topologyRequired {
		if err := k.ensureLabManifest(ctx, namespaceName, params); err != nil {
			return SessionRecord{}, err
		}
	}
	if err := k.ensureWorkspace(ctx, namespaceName, params); err != nil {
		return SessionRecord{}, err
	}

	// The annotation is written after all desired resources have been accepted. This lets status
	// distinguish an empty namespace from a session being reconciled by Kubernetes.
	if namespace.Annotations[SessionTopologyAnnotation] != fmt.Sprintf("%t", topologyRequired) ||
		namespace.Annotations[SessionProvisionedAnnotation] != "true" {
		copy := namespace.DeepCopy()
		copy.Annotations[SessionTopologyAnnotation] = fmt.Sprintf("%t", topologyRequired)
		copy.Annotations[SessionProvisionedAnnotation] = "true"
		if _, err := k.clientset.CoreV1().Namespaces().Update(ctx, copy, metav1.UpdateOptions{}); err != nil {
			return SessionRecord{}, fmt.Errorf("mark session topology requirement: %w", err)
		}
	}

	return k.GetSession(ctx, params.AttemptID, params.WorkspacePrefix)
}

func (k *KubernetesAdminQuery) ensureNamespace(
	ctx context.Context,
	name string,
	params EnsureSessionParams,
) (*corev1.Namespace, error) {
	namespace, err := k.clientset.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if namespace.Labels[SessionIDLabel] != params.AttemptID || namespace.Labels[SessionOwnerLabel] != params.OwnerID {
			return nil, fmt.Errorf("session namespace %q belongs to another session or owner", name)
		}
		copy := namespace.DeepCopy()
		if copy.Annotations == nil {
			copy.Annotations = map[string]string{}
		}
		desiredAnnotations := map[string]string{
			SessionAttemptAnnotation:      params.AttemptID,
			SessionUsernameAnnotation:     params.Username,
			SessionTestPathAnnotation:     params.TestPath,
			SessionTitleAnnotation:        params.Title,
			SessionRuntimeAnnotation:      "jupyter",
			SessionTaskRepoAnnotation:     params.TaskRepository,
			SessionTaskRefAnnotation:      params.TaskRef,
			SessionTaskRevisionAnnotation: params.TaskRevision,
		}
		changed := false
		for key, value := range desiredAnnotations {
			if copy.Annotations[key] != value {
				copy.Annotations[key] = value
				changed = true
			}
		}
		if changed {
			updated, updateErr := k.clientset.CoreV1().Namespaces().Update(ctx, copy, metav1.UpdateOptions{})
			if updateErr != nil {
				return nil, fmt.Errorf("update session namespace metadata: %w", updateErr)
			}
			return updated, nil
		}
		return namespace, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get session namespace: %w", err)
	}

	namespace = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				SessionManagedByLabel:                SessionManagedByValue,
				SessionIDLabel:                       params.AttemptID,
				SessionOwnerLabel:                    params.OwnerID,
				"pod-security.kubernetes.io/enforce": "privileged",
				"pod-security.kubernetes.io/warn":    "privileged",
				"pod-security.kubernetes.io/audit":   "privileged",
			},
			Annotations: map[string]string{
				SessionAttemptAnnotation:      params.AttemptID,
				SessionUsernameAnnotation:     params.Username,
				SessionTestPathAnnotation:     params.TestPath,
				SessionTitleAnnotation:        params.Title,
				SessionRuntimeAnnotation:      "jupyter",
				SessionTopologyAnnotation:     "unknown",
				SessionTaskRepoAnnotation:     params.TaskRepository,
				SessionTaskRefAnnotation:      params.TaskRef,
				SessionTaskRevisionAnnotation: params.TaskRevision,
				SessionPhaseAnnotation:        string(SessionPhaseProvisioning),
			},
		},
	}
	created, err := k.clientset.CoreV1().Namespaces().Create(ctx, namespace, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("create session namespace: %w", err)
	}
	return created, nil
}

func (k *KubernetesAdminQuery) ensureWorkspace(
	ctx context.Context,
	namespace string,
	params EnsureSessionParams,
) error {
	quantity, err := resource.ParseQuantity(params.StorageSize)
	if err != nil {
		return fmt.Errorf("invalid Jupyter storage size %q: %w", params.StorageSize, err)
	}
	labelsMap := map[string]string{
		SessionManagedByLabel: SessionManagedByValue,
		SessionIDLabel:        params.AttemptID,
		SessionOwnerLabel:     params.OwnerID,
		SessionComponentLabel: SessionComponentWorkspace,
	}

	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: workspaceName, Namespace: namespace, Labels: labelsMap},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: quantity}},
		},
	}
	if _, err := k.clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, workspaceName, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		if _, err = k.clientset.CoreV1().PersistentVolumeClaims(namespace).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Jupyter PVC: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("get Jupyter PVC: %w", err)
	}

	one := int32(1)
	baseURL := strings.TrimRight(params.WorkspacePrefix, "/") + "/" + params.AttemptID
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: workspaceName, Namespace: namespace, Labels: labelsMap},
		Spec: appsv1.DeploymentSpec{
			Replicas: &one,
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: labelsMap},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labelsMap, Annotations: maps.Clone(params.JupyterPod.ExtraAnnotations)},
				Spec: corev1.PodSpec{
					NodeSelector:                 maps.Clone(params.JupyterPod.NodeSelector),
					Affinity:                     params.JupyterPod.Affinity.DeepCopy(),
					AutomountServiceAccountToken: boolPtr(false),
					EnableServiceLinks:           boolPtr(false),
					SecurityContext:              &corev1.PodSecurityContext{RunAsUser: int64Ptr(1000), RunAsGroup: int64Ptr(100), FSGroup: int64Ptr(100)},
					Containers: []corev1.Container{{
						Name:  workspaceName,
						Image: params.JupyterImage,
						Args: []string{
							"start-notebook.py",
							"--ServerApp.base_url=" + baseURL,
							"--ServerApp.allow_remote_access=True",
							"--ServerApp.identity_provider_class=cms_labs_jupyter.identity.ProxyIdentityProvider",
						},
						Env: []corev1.EnvVar{
							{Name: "ATTEMPT_ID", Value: params.AttemptID},
							{Name: "CMS_LABS_SESSION_ID", Value: params.AttemptID},
							{Name: "CMS_LABS_CAPTURE_URL", Value: "http://cms-labs-capture:8080"},
							{Name: "CMS_LABS_TASK_URL", Value: params.TaskRepository},
							{Name: "CMS_LABS_TASK_REF", Value: params.TaskRef},
							{Name: "CMS_LABS_TASK_DIR", Value: SessionWorkspaceTaskDirectory},
							{Name: "JUPYTER_ENABLE_LAB", Value: "yes"},
						},
						Ports:          []corev1.ContainerPort{{Name: "http", ContainerPort: 8888}},
						ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(8888)}}, InitialDelaySeconds: 2, PeriodSeconds: 3},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")},
						},
						VolumeMounts: []corev1.VolumeMount{{Name: "workspace", MountPath: "/home/jovyan"}},
					}},
					Volumes: []corev1.Volume{{Name: "workspace", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: workspaceName}}}},
				},
			},
		},
	}
	deployment.Spec.Template.Spec.Containers[0].Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{
		Exec: &corev1.ExecAction{Command: []string{"sh", "-c", "if [ -x /usr/local/bin/notebook.entrypoint.sh ]; then /usr/local/bin/notebook.entrypoint.sh; fi"}},
	}}
	existingDeployment, err := k.clientset.AppsV1().Deployments(namespace).Get(ctx, workspaceName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, err = k.clientset.AppsV1().Deployments(namespace).Create(ctx, deployment, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Jupyter deployment: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("get Jupyter deployment: %w", err)
	} else {
		deployment.ResourceVersion = existingDeployment.ResourceVersion
		if _, err = k.clientset.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update Jupyter deployment: %w", err)
		}
	}

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: workspaceName, Namespace: namespace, Labels: labelsMap},
		Spec:       corev1.ServiceSpec{Selector: labelsMap, Ports: []corev1.ServicePort{{Name: "http", Port: 8888, TargetPort: intstr.FromInt32(8888)}}},
	}
	existingService, err := k.clientset.CoreV1().Services(namespace).Get(ctx, workspaceName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, err = k.clientset.CoreV1().Services(namespace).Create(ctx, service, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Jupyter service: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("get Jupyter service: %w", err)
	} else {
		service.ResourceVersion = existingService.ResourceVersion
		service.Spec.ClusterIP = existingService.Spec.ClusterIP
		service.Spec.ClusterIPs = existingService.Spec.ClusterIPs
		service.Spec.IPFamilies = existingService.Spec.IPFamilies
		service.Spec.IPFamilyPolicy = existingService.Spec.IPFamilyPolicy
		if _, err = k.clientset.CoreV1().Services(namespace).Update(ctx, service, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update Jupyter service: %w", err)
		}
	}
	return nil
}

func (k *KubernetesAdminQuery) GetSession(ctx context.Context, sessionID, workspacePrefix string) (SessionRecord, error) {
	selector := labels.Set{SessionManagedByLabel: SessionManagedByValue, SessionIDLabel: sessionID}.AsSelector().String()
	namespaces, err := k.clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return SessionRecord{}, fmt.Errorf("list session namespaces: %w", err)
	}
	if len(namespaces.Items) == 0 {
		return SessionRecord{}, apierrors.NewNotFound(schema.GroupResource{Group: "labs.cmslabs.ru", Resource: "sessions"}, sessionID)
	}
	if len(namespaces.Items) > 1 {
		return SessionRecord{}, fmt.Errorf("more than one namespace found for session %q", sessionID)
	}
	return k.sessionFromNamespace(ctx, &namespaces.Items[0], workspacePrefix)
}

func (k *KubernetesAdminQuery) ListSessions(ctx context.Context, ownerID, workspacePrefix string) ([]SessionRecord, error) {
	selectorSet := labels.Set{SessionManagedByLabel: SessionManagedByValue}
	if ownerID != "" {
		selectorSet[SessionOwnerLabel] = ownerID
	}
	namespaces, err := k.clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: selectorSet.AsSelector().String()})
	if err != nil {
		return nil, fmt.Errorf("list session namespaces: %w", err)
	}
	result := make([]SessionRecord, 0, len(namespaces.Items))
	for index := range namespaces.Items {
		record, recordErr := k.sessionFromNamespace(ctx, &namespaces.Items[index], workspacePrefix)
		if recordErr != nil {
			return nil, recordErr
		}
		result = append(result, record)
	}
	return result, nil
}

func (k *KubernetesAdminQuery) sessionFromNamespace(
	ctx context.Context,
	namespace *corev1.Namespace,
	workspacePrefix string,
) (SessionRecord, error) {
	record := SessionRecord{
		ID:              namespace.Labels[SessionIDLabel],
		AttemptID:       namespace.Annotations[SessionAttemptAnnotation],
		Namespace:       namespace.Name,
		OwnerID:         namespace.Labels[SessionOwnerLabel],
		Username:        namespace.Annotations[SessionUsernameAnnotation],
		Title:           namespace.Annotations[SessionTitleAnnotation],
		TestPath:        namespace.Annotations[SessionTestPathAnnotation],
		TaskRevision:    namespace.Annotations[SessionTaskRevisionAnnotation],
		Phase:           SessionPhaseProvisioning,
		CreatedAt:       namespace.CreationTimestamp.Time,
		DesiredAccepted: namespace.Annotations[SessionProvisionedAnnotation] == "true",
	}
	if namespace.DeletionTimestamp != nil {
		record.Phase = SessionPhaseStopping
		return record, nil
	}

	workspace, err := k.clientset.AppsV1().Deployments(namespace.Name).Get(ctx, workspaceName, metav1.GetOptions{})
	if err == nil {
		record.WorkspaceReady = workspace.Status.ReadyReplicas > 0 && workspace.Status.ReadyReplicas == workspace.Status.Replicas
	} else if !apierrors.IsNotFound(err) {
		return SessionRecord{}, fmt.Errorf("get workspace deployment: %w", err)
	}

	topologyRequired := namespace.Annotations[SessionTopologyAnnotation] == "true"
	record.TopologyReady = !topologyRequired
	if topologyRequired {
		topologies, listErr := k.dynamicClient.Resource(topologyGVR).Namespace(namespace.Name).List(ctx, metav1.ListOptions{})
		if listErr != nil {
			return SessionRecord{}, fmt.Errorf("list session topology: %w", listErr)
		}
		if len(topologies.Items) > 0 {
			topology := &topologies.Items[0]
			ready, _, _ := unstructured.NestedBool(topology.Object, "status", "topologyReady")
			state, _, _ := unstructured.NestedString(topology.Object, "status", "topologyState")
			record.TopologyReady = ready
			if ready && topology.GetAnnotations()[NATAddressPairAnnotation] == "true" {
				var syncErr error
				record.TopologyReady, syncErr = k.syncNATAddressPair(ctx, namespace.Name, topology.GetName())
				if !record.TopologyReady {
					record.Message = "waiting for the lab NAT address pair"
				}
				if syncErr != nil && k.Logger != nil {
					k.Logger.Warn().Err(syncErr).Str("namespace", namespace.Name).Msg("configure lab NAT address pair")
				}
			}
			switch state {
			case "deployfailed":
				record.Phase = SessionPhaseFailed
				record.Message = "topology deployment failed"
			case "degraded":
				record.Phase = SessionPhaseDegraded
				record.Message = "topology is degraded"
			}
		}
	}

	record.LabResourcesReady = true
	labDeployments, labDeploymentsErr := k.clientset.AppsV1().Deployments(namespace.Name).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{SessionLabResourceLabel: "true"}.AsSelector().String(),
	})
	if labDeploymentsErr != nil {
		return SessionRecord{}, fmt.Errorf("list lab deployments: %w", labDeploymentsErr)
	}
	for index := range labDeployments.Items {
		deployment := &labDeployments.Items[index]
		if deployment.Status.ReadyReplicas == 0 || deployment.Status.ReadyReplicas != deployment.Status.Replicas {
			record.LabResourcesReady = false
			break
		}
	}

	jobs, err := k.checkerJobsForLab(ctx, namespace.Name)
	if err == nil && len(jobs.Items) > 0 {
		sort.Slice(jobs.Items, func(i, j int) bool {
			return jobs.Items[i].CreationTimestamp.Before(&jobs.Items[j].CreationTimestamp)
		})
		job := jobs.Items[len(jobs.Items)-1]
		record.CheckerRunning = job.Status.Succeeded == 0 && job.Status.Failed == 0
		checker, checkerErr := k.checkerRun(ctx, job.Namespace, &job)
		if checkerErr != nil {
			return SessionRecord{}, fmt.Errorf("read latest checker run: %w", checkerErr)
		}
		record.Checker = checker
		if checker.Status == "passed" || checker.Status == "failed" {
			value := checker.Status == "passed"
			record.CheckerSuccessful = &value
		}
	}

	if record.Phase != SessionPhaseFailed && record.Phase != SessionPhaseDegraded {
		if record.WorkspaceReady && record.TopologyReady && record.LabResourcesReady {
			record.Phase = SessionPhaseReady
		} else if namespace.Annotations[SessionTopologyAnnotation] == "unknown" {
			record.Phase = SessionPhasePending
		}
	}
	if record.WorkspaceReady {
		// nbgitpuller's branch parameter only accepts a remote branch name. The
		// resolved commit is intentionally kept as session metadata and used to
		// pin the Kubernetes lab bundle, but passing that SHA as branch makes
		// nbgitpuller reject an otherwise valid GitHub repository.
		taskRef := namespace.Annotations[SessionTaskRefAnnotation]
		if taskRef == "" {
			taskRef = namespace.Annotations[SessionTaskRevisionAnnotation]
		}
		record.WorkspaceURL = buildWorkspaceURL(
			workspacePrefix,
			record.ID,
			namespace.Annotations[SessionTaskRepoAnnotation],
			taskRef,
		)
	}
	return record, nil
}

func (k *KubernetesAdminQuery) checkerRun(
	ctx context.Context,
	namespace string,
	job *batchv1.Job,
) (*CheckerRun, error) {
	run := &CheckerRun{
		JobName: job.Name,
		CheckID: job.Annotations[CheckerIDAnnotation],
		Status:  "pending",
	}
	if job.Status.StartTime != nil {
		startedAt := job.Status.StartTime.Time
		run.StartedAt = &startedAt
	}
	if job.Status.CompletionTime != nil {
		completedAt := job.Status.CompletionTime.Time
		run.CompletedAt = &completedAt
	}
	if job.Status.Succeeded == 0 && job.Status.Failed == 0 {
		if job.Status.Active > 0 || job.Status.StartTime != nil {
			run.Status = "running"
		}
		return run, nil
	}

	pods, err := k.clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{"batch.kubernetes.io/job-name": job.Name}.AsSelector().String(),
	})
	if err != nil {
		return nil, fmt.Errorf("list checker pods for %s: %w", job.Name, err)
	}
	run.Status = "failed"
	for _, pod := range pods.Items {
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != "checker" || status.State.Terminated == nil {
				continue
			}
			terminated := status.State.Terminated
			if run.CompletedAt == nil && !terminated.FinishedAt.IsZero() {
				completedAt := terminated.FinishedAt.Time
				run.CompletedAt = &completedAt
			}

			payload, logs, readErr := k.readCheckerPodResult(ctx, namespace, pod.Name)
			run.Logs = logs
			if readErr != nil {
				run.Error = "checker result unavailable: " + readErr.Error()
				continue
			}
			if strings.TrimSpace(payload) == "" {
				if terminated.Reason != "" {
					run.Error = terminated.Reason
				} else {
					run.Error = "checker did not return a result"
				}
				continue
			}
			if decodeErr := json.Unmarshal([]byte(payload), run); decodeErr != nil {
				run.Error = "checker returned an invalid result"
				continue
			}
			// Only the platform may set these fields. Never trust them from JSON.
			run.JobName = job.Name
			run.CheckID = job.Annotations[CheckerIDAnnotation]
			run.Logs = logs
			run.StartedAt = timePointer(job.Status.StartTime)
			if job.Status.CompletionTime != nil {
				completedAt := job.Status.CompletionTime.Time
				run.CompletedAt = &completedAt
			}
			run.Error = ""
			run.Status = checkerResultStatus(run, job.Status.Succeeded > 0)
		}
	}
	if run.Error == "" && run.Status == "failed" && job.Status.Failed > 0 {
		run.Error = "checker job failed"
	}
	return run, nil
}

func checkerResultStatus(run *CheckerRun, jobSucceeded bool) string {
	if !jobSucceeded || run.MaxScore <= 0 || run.CurrentScore < 0 || run.CurrentScore > run.MaxScore {
		return "failed"
	}
	for _, task := range run.Tasks {
		if !task.Complete {
			return "failed"
		}
	}
	if run.CurrentScore < run.MaxScore {
		return "failed"
	}
	return "passed"
}

func timePointer(value *metav1.Time) *time.Time {
	if value == nil {
		return nil
	}
	timestamp := value.Time
	return &timestamp
}

func (k *KubernetesAdminQuery) RunChecker(ctx context.Context, params RunCheckerParams) (string, error) {
	if params.Image == "" {
		return "", errors.New("CHECKER_IMAGE is not configured")
	}
	if err := k.checkSessionAcceptsCheck(ctx, params.Namespace); err != nil {
		return "", err
	}
	activeJobs, err := k.checkerJobsForLab(ctx, params.Namespace)
	if err != nil {
		return "", fmt.Errorf("list checker jobs: %w", err)
	}
	for _, job := range activeJobs.Items {
		// A newly accepted Job can have all counters at zero until its controller
		// creates a Pod. Treat it as in progress to make repeated clicks idempotent.
		if job.Status.Succeeded == 0 && job.Status.Failed == 0 {
			return job.Name, nil
		}
	}

	backoffLimit := int32(0)
	checkID := uuid.NewString()
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "checker-",
			Namespace:    k.checkerJobNamespace(params.Namespace),
			Labels: map[string]string{
				SessionManagedByLabel:       SessionManagedByValue,
				SessionIDLabel:              params.SessionID,
				SessionOwnerLabel:           params.OwnerID,
				SessionComponentLabel:       SessionComponentChecker,
				CheckerTargetNamespaceLabel: params.Namespace,
			},
			Annotations: map[string]string{CheckerSyncedAnnotation: "false", CheckerIDAnnotation: checkID, CheckerStartedAtAnnotation: time.Now().UTC().Format(time.RFC3339Nano)},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:          &backoffLimit,
			ActiveDeadlineSeconds: &params.TimeoutSeconds,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
					SessionManagedByLabel:       SessionManagedByValue,
					SessionIDLabel:              params.SessionID,
					SessionOwnerLabel:           params.OwnerID,
					SessionComponentLabel:       SessionComponentChecker,
					CheckerTargetNamespaceLabel: params.Namespace,
				}},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken: boolPtr(true),
					ServiceAccountName:           k.checkerAccountName(),
					RestartPolicy:                corev1.RestartPolicyNever,
					Containers: []corev1.Container{{
						Name:  "checker",
						Image: params.Image,
						Env: []corev1.EnvVar{
							{Name: "SESSION_ID", Value: params.SessionID},
							{Name: "ATTEMPT_ID", Value: params.AttemptID},
							{Name: "TEST_PATH", Value: params.TestPath},
							{Name: "SESSION_NAMESPACE", Value: params.Namespace},
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
						},
					}},
				},
			},
		},
	}
	created, err := k.clientset.BatchV1().Jobs(k.checkerJobNamespace(params.Namespace)).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("create checker job: %w", err)
	}
	if err := k.checkSessionAcceptsCheck(ctx, params.Namespace); err != nil {
		_ = k.clientset.BatchV1().Jobs(created.Namespace).Delete(ctx, created.Name, metav1.DeleteOptions{})
		return "", err
	}
	return created.Name, nil
}

func (k *KubernetesAdminQuery) checkSessionAcceptsCheck(ctx context.Context, namespace string) error {
	ns, err := k.clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read checker target namespace: %w", err)
	}
	if ns.DeletionTimestamp != nil || ns.Annotations[SessionPhaseAnnotation] == string(SessionPhaseStopping) {
		return errors.New("session is stopping")
	}
	return nil
}

func (k *KubernetesAdminQuery) PendingCheckerResults(ctx context.Context, namespace string) ([]CheckerResult, error) {
	var jobs *batchv1.JobList
	var err error
	if namespace == "" {
		jobs, err = k.clientset.BatchV1().Jobs("").List(ctx, metav1.ListOptions{LabelSelector: labels.Set{SessionManagedByLabel: SessionManagedByValue, SessionComponentLabel: SessionComponentChecker}.AsSelector().String()})
	} else {
		jobs, err = k.checkerJobsForLab(ctx, namespace)
	}
	if err != nil {
		return nil, fmt.Errorf("list checker jobs: %w", err)
	}
	results := make([]CheckerResult, 0)
	for _, job := range jobs.Items {
		if job.Status.Succeeded == 0 || job.Annotations[CheckerSyncedAnnotation] == "true" {
			continue
		}
		result := CheckerResult{
			JobName: job.Name, Namespace: job.Namespace,
			AttemptID: job.Labels[SessionIDLabel], CheckID: job.Annotations[CheckerIDAnnotation],
		}
		result.CreatedAt = job.CreationTimestamp.Time
		if startedAt, err := time.Parse(time.RFC3339Nano, job.Annotations[CheckerStartedAtAnnotation]); err == nil {
			result.CreatedAt = startedAt
		}
		if result.CheckID == "" {
			result.CheckID = checkerOutboxName(result)
		}
		if stored, err := k.readCheckerOutbox(ctx, result); err == nil {
			results = append(results, stored)
			continue
		} else if !apierrors.IsNotFound(err) {
			result.Error = err
			results = append(results, result)
			continue
		}
		pods, podErr := k.clientset.CoreV1().Pods(job.Namespace).List(ctx, metav1.ListOptions{
			LabelSelector: labels.Set{"batch.kubernetes.io/job-name": job.Name}.AsSelector().String(),
		})
		if podErr != nil {
			result.Error = fmt.Errorf("list checker pods: %w", podErr)
			results = append(results, result)
			continue
		}
		for _, pod := range pods.Items {
			for _, status := range pod.Status.ContainerStatuses {
				if status.Name != "checker" || status.State.Terminated == nil {
					continue
				}
				terminated := status.State.Terminated
				if terminated.ExitCode != 0 {
					continue
				}
				payload, logs, readErr := k.readCheckerPodResult(ctx, job.Namespace, pod.Name)
				if readErr != nil {
					result.Error = fmt.Errorf("read checker pod %s result: %w", pod.Name, readErr)
					result.Logs = logs
					results = append(results, result)
					continue
				}
				if strings.TrimSpace(payload) == "" {
					continue
				}
				result.Payload, result.Logs = payload, logs
				results = append(results, result)
			}
		}
	}
	return results, nil
}

func (k *KubernetesAdminQuery) MarkCheckerResultSynced(ctx context.Context, namespace, jobName string) error {
	job, err := k.clientset.BatchV1().Jobs(namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	copy := job.DeepCopy()
	if copy.Annotations == nil {
		copy.Annotations = map[string]string{}
	}
	copy.Annotations[CheckerSyncedAnnotation] = "true"
	ttlSeconds := int32(86400)
	copy.Spec.TTLSecondsAfterFinished = &ttlSeconds
	_, err = k.clientset.BatchV1().Jobs(namespace).Update(ctx, copy, metav1.UpdateOptions{})
	return err
}

func (k *KubernetesAdminQuery) DeleteSession(ctx context.Context, sessionID, ownerID string, allowAnyOwner bool) error {
	record, err := k.GetSession(ctx, sessionID, "")
	if err != nil {
		return err
	}
	if !allowAnyOwner && record.OwnerID != ownerID {
		return errors.New("session belongs to another user")
	}
	if _, err := k.CaptureCheckerResults(ctx, record.Namespace); err != nil {
		return fmt.Errorf("persist checker results before cleanup: %w", err)
	}
	jobs, err := k.checkerJobsForLab(ctx, record.Namespace)
	if err != nil {
		return err
	}
	for _, job := range jobs.Items {
		if job.Status.Succeeded == 0 && job.Status.Failed == 0 {
			return ErrCheckerRunning
		}
		if job.Status.Succeeded > 0 && job.Annotations[CheckerSyncedAnnotation] != "true" {
			identity := CheckerResult{Namespace: job.Namespace, JobName: job.Name, CheckID: job.Annotations[CheckerIDAnnotation]}
			if identity.CheckID == "" {
				identity.CheckID = checkerOutboxName(identity)
			}
			if _, err := k.readCheckerOutbox(ctx, identity); err != nil {
				return fmt.Errorf("checker result is not durable: %w", err)
			}
		}
	}
	policy := metav1.DeletePropagationBackground
	for _, job := range jobs.Items {
		if err := k.clientset.BatchV1().Jobs(job.Namespace).Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete session checker job: %w", err)
		}
	}
	return k.clientset.CoreV1().Namespaces().Delete(ctx, record.Namespace, metav1.DeleteOptions{})
}

func (k *KubernetesAdminQuery) MarkSessionPhase(ctx context.Context, namespaceName string, phase SessionPhase) error {
	namespace, err := k.clientset.CoreV1().Namespaces().Get(ctx, namespaceName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	copy := namespace.DeepCopy()
	if copy.Annotations == nil {
		copy.Annotations = map[string]string{}
	}
	if copy.Annotations[SessionPhaseAnnotation] == string(phase) {
		return nil
	}
	copy.Annotations[SessionPhaseAnnotation] = string(phase)
	if phase == SessionPhaseReady || phase == SessionPhaseActive {
		if copy.Annotations[SessionReadyAtAnnotation] == "" {
			copy.Annotations[SessionReadyAtAnnotation] = time.Now().UTC().Format(time.RFC3339)
		}
	}
	_, err = k.clientset.CoreV1().Namespaces().Update(ctx, copy, metav1.UpdateOptions{})
	return err
}

// SessionWorkspaceTaskDirectory is the single directory gitpuller clones the
// lab repository into before JupyterLab starts. A fixed name keeps the workspace
// stable across routing changes and hides the repository basename.
const SessionWorkspaceTaskDirectory = "task"

// buildWorkspaceURL opens the task directory that the image startup hook has
// synchronized before JupyterLab starts. Avoiding the browser git-pull handler
// ensures the generated task launcher exists on the first page load.
func buildWorkspaceURL(prefix, sessionID, repository, ref string) string {
	base := strings.TrimRight(prefix, "/") + "/" + sessionID
	if strings.TrimSpace(repository) == "" || strings.TrimSpace(ref) == "" {
		return base + "/lab"
	}
	return base + "/lab/tree/" + SessionWorkspaceTaskDirectory
}

func int64Ptr(value int64) *int64 { return &value }
func boolPtr(value bool) *bool    { return &value }
