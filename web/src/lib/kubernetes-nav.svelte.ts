/**
 * Sidebar entries of Kubernetes environments (M22). The sidebar shows them instead of
 * containers, stacks, images, networks and volumes when the host chosen in the
 * environment switcher is a Kubernetes cluster.
 */
import { api, call, type Environment } from '#lib/api/client.ts';
import ConfigIcon from '#lib/components/icons/ConfigIcon.svelte';
import NetworkIcon from '#lib/components/icons/NetworkIcon.svelte';
import NodesIcon from '#lib/components/icons/NodesIcon.svelte';
import PodIcon from '#lib/components/icons/PodIcon.svelte';
import WorkloadsIcon from '#lib/components/icons/WorkloadsIcon.svelte';
import { m } from '#lib/i18n.ts';
import type { KubeOverview } from '#lib/kubernetes.ts';
import type { NavItem } from '#lib/nav.ts';
import { session } from '#lib/session.svelte.ts';
import { environmentSelection, shellData } from '#lib/shell.svelte.ts';

/** The Kubernetes environment chosen in the sidebar, if the choice is one. */
export function selectedKubernetesEnv(): Environment | undefined {
	const id = environmentSelection.id;
	const env = id ? shellData.environments?.find((e) => e.id === id) : undefined;
	return env?.runtime === 'kubernetes' ? env : undefined;
}

/** Overview of the chosen cluster for the counters. */
class KubeNavState {
	envId = $state('');
	overview = $state<KubeOverview | undefined>();

	async refresh(): Promise<void> {
		const env = selectedKubernetesEnv();
		if (!env || env.status !== 'online' || !session.canEnv('container:read', env.id)) {
			this.envId = env?.id ?? '';
			this.overview = undefined;
			return;
		}
		try {
			const o = await call(
				api.GET('/environments/{envId}/kubernetes/overview', {
					params: { path: { envId: env.id } }
				})
			);
			this.envId = env.id;
			this.overview = o;
		} catch {
			// The counters are optional; the pages show the error.
		}
	}

	count(f: (o: KubeOverview) => number | undefined): number | undefined {
		const env = selectedKubernetesEnv();
		if (!env || env.id !== this.envId || !this.overview) return undefined;
		return f(this.overview);
	}
}

export const kubeNav = new KubeNavState();

/** Entries between "Dashboard" and "Hosts" for a Kubernetes cluster. */
export const kubernetesNav: NavItem[] = [
	{
		label: m.k8s_nav_workloads,
		href: '/kubernetes/workloads',
		icon: WorkloadsIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.workloads)
	},
	{
		label: m.k8s_nav_pods,
		href: '/kubernetes/pods',
		icon: PodIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.pods)
	},
	{
		label: m.k8s_nav_services,
		href: '/kubernetes/services',
		icon: NetworkIcon,
		envPermission: 'container:read'
	},
	{
		label: m.k8s_nav_config,
		href: '/kubernetes/config',
		icon: ConfigIcon,
		envPermission: 'container:read'
	},
	{
		label: m.k8s_nav_nodes,
		href: '/kubernetes/nodes',
		icon: NodesIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.nodes)
	}
];

/** Primary entries for a Kubernetes cluster: Dashboard, the entries above, Hosts. */
export function kubernetesPrimaryNav(primary: NavItem[]): NavItem[] {
	const dashboard = primary.filter((i) => i.href === '/');
	const hosts = primary.filter((i) => i.href === '/hosts');
	return [...dashboard, ...kubernetesNav, ...hosts];
}
