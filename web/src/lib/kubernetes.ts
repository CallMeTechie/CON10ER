/**
 * Kubernetes environments (M22): types, formatting and the RBAC manifest for a
 * least-privilege service account.
 */
import type { components } from './api/schema';
import type { Environment } from '#lib/api/client.ts';
import { getLocale, m } from '#lib/i18n.ts';

export type KubeWorkload = components['schemas']['KubernetesWorkload'];
export type KubePod = components['schemas']['KubernetesPod'];
export type KubeOverview = components['schemas']['KubernetesOverview'];
export type KubeService = components['schemas']['KubernetesService'];
export type KubeIngress = components['schemas']['KubernetesIngress'];
export type KubeConfigObject = components['schemas']['KubernetesConfigObject'];
export type KubeNode = components['schemas']['KubernetesNode'];
export type KubeConnection = components['schemas']['KubernetesConnection'];
export type KubeTestResult = components['schemas']['KubernetesConnectionTestResult'];
export type KubeManifestResult = components['schemas']['KubernetesManifestResult'];
export type KubeObjectChange = components['schemas']['KubernetesObjectChange'];
export type KubeContext = components['schemas']['KubeconfigContext'];
export type WorkloadKind = KubeWorkload['kind'];

export const WORKLOAD_KINDS: WorkloadKind[] = ['Deployment', 'StatefulSet', 'DaemonSet'];

/** Whether an environment is a Kubernetes cluster. */
export function isKubernetes(env: Pick<Environment, 'runtime'> | undefined): boolean {
	return env?.runtime === 'kubernetes';
}

/** Badge colours of the workload kinds (from the mockup). */
export const KIND_CLASS: Record<WorkloadKind, string> = {
	Deployment: 'bg-[#EAF1FC] text-[#1F4B99]',
	StatefulSet: 'bg-[#F3EEFC] text-[#5B21B6]',
	DaemonSet: 'bg-[#E8F7FD] text-[#075985]'
};

/** Plural label of a kind for the filter chips. */
export function kindPlural(kind: WorkloadKind): string {
	return `${kind}s`;
}

/** Text colour of the ready count: green when complete, amber when some are missing. */
export function readyClass(ready: number, desired: number): string {
	if (desired === 0) return 'text-ink-muted';
	if (ready >= desired) return 'text-[#0F766E]';
	if (ready === 0) return 'text-[#B91C1C]';
	return 'text-[#92400E]';
}

/** Age like kubectl, short: "45 s", "18 min", "5 h", "3 T". */
export function age(value: string | undefined, now = Date.now()): string {
	if (!value) return '–';
	const t = new Date(value).getTime();
	if (Number.isNaN(t)) return '–';
	const s = Math.max(0, Math.floor((now - t) / 1000));
	if (s < 60) return m.k8s_age_s({ n: s });
	if (s < 3600) return m.k8s_age_min({ n: Math.floor(s / 60) });
	if (s < 86400) return m.k8s_age_h({ n: Math.floor(s / 3600) });
	return m.k8s_age_d({ n: Math.floor(s / 86400) });
}

export type PodTone = 'ok' | 'warn' | 'error' | 'neutral';

/** Tone of a pod status. */
export function podTone(status: string): PodTone {
	if (status === 'Running' || status === 'Completed') return 'ok';
	if (status === 'Pending' || status === 'ContainerCreating' || status === 'Terminating')
		return 'warn';
	if (status.startsWith('Init:') && /^Init:\d+\/\d+$/.test(status)) return 'warn';
	if (status === 'Unknown') return 'neutral';
	return 'error';
}

export const POD_TONE_CLASS: Record<PodTone, { chip: string; dot: string }> = {
	ok: { chip: 'bg-[#E6FAF6] text-[#0F766E]', dot: 'bg-[#14B8A6]' },
	warn: { chip: 'bg-[#FEF3C7] text-[#92400E]', dot: 'bg-[#F59E0B]' },
	error: { chip: 'bg-[#FDECEC] text-[#B91C1C]', dot: 'bg-[#EF4444]' },
	neutral: { chip: 'bg-[#F1F3F7] text-[#344054]', dot: 'bg-[#94A3B8]' }
};

/** "1,5 GiB" */
export function bytes(n: number): string {
	const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
	let v = n;
	let i = 0;
	while (v >= 1024 && i < units.length - 1) {
		v /= 1024;
		i++;
	}
	return `${new Intl.NumberFormat(getLocale() === 'en' ? 'en' : 'de', { maximumFractionDigits: 1 }).format(v)} ${units[i]}`;
}

/** Namespace chosen on the Kubernetes pages, per environment ("" = all). */
const NS_KEY = 'con10er.k8sNamespace';

export function loadNamespace(envId: string): string {
	try {
		const raw = JSON.parse(localStorage.getItem(NS_KEY) ?? '{}') as Record<string, unknown>;
		const v = raw[envId];
		return typeof v === 'string' ? v : '';
	} catch {
		return '';
	}
}

export function saveNamespace(envId: string, ns: string) {
	try {
		const raw = JSON.parse(localStorage.getItem(NS_KEY) ?? '{}') as Record<string, string>;
		raw[envId] = ns;
		localStorage.setItem(NS_KEY, JSON.stringify(raw));
	} catch {
		// Private browsing: the choice lasts for this page only.
	}
}

/** URL path of namespace, kind and name parts. */
export function encodeK8sPath(...parts: string[]): string {
	return parts.map(encodeURIComponent).join('/');
}

/**
 * RBAC manifest for a service account "con10er" with the role "con10er-operator" in each
 * namespace of the scope (or cluster-wide), plus read access to nodes and namespaces.
 */
export function rbacManifest(namespaces: string[]): string {
	const head = `# CON10ER: Dienstkonto mit den Rechten, die CON10ER braucht.
# Anwenden: kubectl apply -f con10er-rbac.yaml
# Token:    kubectl -n con10er create token con10er --duration=8760h
apiVersion: v1
kind: Namespace
metadata:
  name: con10er
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: con10er
  namespace: con10er
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: con10er-operator
rules:
  - apiGroups: [""]
    resources: [pods, pods/log, services, endpoints, events, configmaps, secrets, persistentvolumeclaims, serviceaccounts]
    verbs: [get, list, watch]
  - apiGroups: [""]
    resources: [pods/exec]
    verbs: [create, get]
  - apiGroups: [""]
    resources: [services, configmaps, secrets, persistentvolumeclaims, serviceaccounts]
    verbs: [create, update, patch]
  - apiGroups: [apps]
    resources: [deployments, statefulsets, daemonsets, replicasets]
    verbs: [get, list, watch, create, update, patch]
  - apiGroups: [apps]
    resources: [deployments/scale, statefulsets/scale]
    verbs: [get, update, patch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses]
    verbs: [get, list, watch, create, update, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: con10er-cluster-read
rules:
  - apiGroups: [""]
    resources: [nodes, namespaces]
    verbs: [get, list]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: con10er-cluster-read
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: con10er-cluster-read
subjects:
  - kind: ServiceAccount
    name: con10er
    namespace: con10er
---
# CON10ER Edge (0.4): der Edge-Agent im eigenen Namespace con10er-system.
apiVersion: v1
kind: Namespace
metadata:
  name: con10er-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: con10er-edge
  namespace: con10er-system
rules:
  - apiGroups: [""]
    resources: [pods, secrets, serviceaccounts]
    verbs: [get, list, watch, create, update, patch, delete]
  - apiGroups: [""]
    resources: [pods/portforward]
    verbs: [create, get]
  - apiGroups: [apps]
    resources: [deployments]
    verbs: [get, list, watch, create, update, patch, delete]
  - apiGroups: [networking.k8s.io]
    resources: [networkpolicies]
    verbs: [get, list, watch, create, update, patch, delete]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: con10er-edge
  namespace: con10er-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: con10er-edge
subjects:
  - kind: ServiceAccount
    name: con10er
    namespace: con10er
`;
	const subject = `subjects:
  - kind: ServiceAccount
    name: con10er
    namespace: con10er
`;
	if (namespaces.length === 0) {
		return `${head}---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: con10er-operator
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: con10er-operator
${subject}`;
	}
	return (
		head +
		namespaces
			.map(
				(ns) => `---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: con10er-operator
  namespace: ${ns}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: con10er-operator
${subject}`
			)
			.join('')
	);
}

/** Valid namespace name (DNS-1123 label). */
export function validNamespace(ns: string): boolean {
	return /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(ns);
}

/**
 * Workloads by kind (Deployments, StatefulSets, DaemonSets), within a kind the namespaces with
 * the most workloads first, within a namespace in the order they were created.
 */
export function orderWorkloads(list: KubeWorkload[]): KubeWorkload[] {
	const perNs = new Map<string, number>();
	for (const w of list) perNs.set(w.namespace, (perNs.get(w.namespace) ?? 0) + 1);
	const kindRank = (k: string) => {
		const i = (WORKLOAD_KINDS as readonly string[]).indexOf(k);
		return i < 0 ? WORKLOAD_KINDS.length : i;
	};
	return [...list].sort(
		(a, b) =>
			kindRank(a.kind) - kindRank(b.kind) ||
			(perNs.get(b.namespace) ?? 0) - (perNs.get(a.namespace) ?? 0) ||
			a.namespace.localeCompare(b.namespace) ||
			(a.createdAt ?? '').localeCompare(b.createdAt ?? '') ||
			a.name.localeCompare(b.name)
	);
}
