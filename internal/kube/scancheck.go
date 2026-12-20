package kube

import (
	"context"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/callmetechie/con10er/internal/scanmods"
)

// Kubernetes check (scanner module "kubernetes"): CON10ER reads the
// objects the rules need with the access of the environment – nothing is
// changed, nothing is installed in the cluster. Parts the account may not
// read are left out and named in the notes of the run.

var (
	gvrCronJobs            = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}
	gvrRoles               = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"}
	gvrRoleBindings        = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"}
	gvrClusterRoles        = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"}
	gvrClusterRoleBindings = schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"}
)

// ingressImages mark the pods of ingress controllers.
var ingressImages = []string{"ingress-nginx", "traefik", "haproxy-ingress", "ingress-controller", "kong", "contour"}

// ScanSnapshot reads what the Kubernetes check needs, in the scope of the
// environment.
func (c *Client) ScanSnapshot(ctx context.Context) (*scanmods.K8sSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	s := &scanmods.K8sSnapshot{}
	note := func(what string, err error) {
		s.Notes = append(s.Notes, what+": "+firstLine(err.Error()))
	}
	// skip reports whether an error of a list only leaves out a part.
	skip := func(what string, err error) bool {
		if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err) {
			note(what, err)
			return true
		}
		return false
	}
	if c.Creds.AllNamespaces() {
		ns, err := c.ListNamespaces(ctx)
		if err != nil {
			return nil, err
		}
		s.Namespaces = ns
	} else {
		s.Namespaces = slices.Clone(c.Creds.Namespaces)
	}
	owned := map[string]bool{} // pods counted by their workload
	err := c.eachNamespace("", func(n string) error {
		ds, err := listAs[appsv1.Deployment](ctx, c, gvrDeployments, n, "")
		if err != nil {
			return err
		}
		for _, d := range ds {
			s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: KindDeployment, Namespace: d.Namespace, Name: d.Name,
				Pods: int(d.Status.Replicas), Spec: d.Spec.Template.Spec})
		}
		ss, err := listAs[appsv1.StatefulSet](ctx, c, gvrStatefulSet, n, "")
		if err != nil {
			return err
		}
		for _, x := range ss {
			s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: KindStatefulSet, Namespace: x.Namespace, Name: x.Name,
				Pods: int(x.Status.Replicas), Spec: x.Spec.Template.Spec})
		}
		dss, err := listAs[appsv1.DaemonSet](ctx, c, gvrDaemonSets, n, "")
		if err != nil {
			return err
		}
		for _, x := range dss {
			s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: KindDaemonSet, Namespace: x.Namespace, Name: x.Name,
				Pods: int(x.Status.CurrentNumberScheduled), Spec: x.Spec.Template.Spec})
		}
		if cjs, err := listAs[batchv1.CronJob](ctx, c, gvrCronJobs, n, ""); err == nil {
			for _, x := range cjs {
				s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: "CronJob", Namespace: x.Namespace, Name: x.Name,
					Spec: x.Spec.JobTemplate.Spec.Template.Spec})
			}
		} else if !skip("CronJobs", err) {
			return err
		}
		pods, err := listAs[corev1.Pod](ctx, c, gvrPods, n, "")
		if err != nil {
			return err
		}
		for _, p := range pods {
			if len(p.OwnerReferences) > 0 {
				owned[p.Namespace] = true
				continue
			}
			if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: "Pod", Namespace: p.Namespace, Name: p.Name, Pods: 1, Spec: p.Spec})
		}
		svcs, err := listAs[corev1.Service](ctx, c, gvrServices, n, "")
		if err != nil {
			return err
		}
		s.Services = append(s.Services, svcs...)
		if sas, err := listAs[corev1.ServiceAccount](ctx, c, gvrServiceAccounts, n, ""); err == nil {
			s.ServiceAccounts = append(s.ServiceAccounts, sas...)
		} else if !skip("ServiceAccounts", err) {
			return err
		}
		if nps, err := listAs[networkingv1.NetworkPolicy](ctx, c, gvrNetworkPolicies, n, ""); err == nil {
			s.NetworkPolicies = append(s.NetworkPolicies, nps...)
		} else if !skip("NetworkPolicies", err) {
			return err
		}
		if rs, err := listAs[rbacv1.Role](ctx, c, gvrRoles, n, ""); err == nil {
			s.Roles = append(s.Roles, rs...)
		} else if !skip("Roles", err) {
			return err
		}
		if rbs, err := listAs[rbacv1.RoleBinding](ctx, c, gvrRoleBindings, n, ""); err == nil {
			s.RoleBindings = append(s.RoleBindings, rbs...)
		} else if !skip("RoleBindings", err) {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if crs, err := listAs[rbacv1.ClusterRole](ctx, c, gvrClusterRoles, "", ""); err == nil {
		s.ClusterRoles = crs
	} else if !skip("ClusterRoles", err) {
		return nil, err
	}
	if crbs, err := listAs[rbacv1.ClusterRoleBinding](ctx, c, gvrClusterRoleBindings, "", ""); err == nil {
		s.ClusterRoleBindings = crbs
	} else if !skip("ClusterRoleBindings", err) {
		return nil, err
	}
	// Namespaces in which only owned pods were seen still count (pods of
	// Jobs and ReplicaSets without a listed workload).
	for ns := range owned {
		if !slices.ContainsFunc(s.Workloads, func(w scanmods.K8sWorkload) bool { return w.Namespace == ns }) {
			s.Workloads = append(s.Workloads, scanmods.K8sWorkload{Kind: "Job", Namespace: ns, Name: "(Pods ohne Workload)", Pods: 1,
				Spec: corev1.PodSpec{AutomountServiceAccountToken: ptrBool(false), ServiceAccountName: "-"}})
		}
	}
	for _, w := range s.Workloads {
		for _, ct := range w.Spec.Containers {
			for _, m := range ingressImages {
				if strings.Contains(ct.Image, m) && !slices.Contains(s.IngressNamespaces, w.Namespace) {
					s.IngressNamespaces = append(s.IngressNamespaces, w.Namespace)
				}
			}
		}
	}
	slices.Sort(s.IngressNamespaces)
	return s, nil
}

func ptrBool(b bool) *bool { return &b }
