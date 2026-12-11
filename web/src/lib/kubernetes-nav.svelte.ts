/**
 * Counters of the Kubernetes sidebar set (M22): the overview of the cluster chosen in the
 * environment switcher. The entries themselves are `kubernetesNav` in nav.ts.
 */
import { api, call, type Environment } from '#lib/api/client.ts';
import type { KubeOverview } from '#lib/kubernetes.ts';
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
