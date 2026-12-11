/**
 * Shared state of the Kubernetes pages: the cluster (from `?env=`, the sidebar or the first
 * Kubernetes environment), its overview and the chosen namespace.
 */
import { page } from '$app/state';
import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
import { environmentSelection } from '#lib/shell.svelte.ts';
import { loadNamespace, saveNamespace, type KubeOverview } from '#lib/kubernetes.ts';

export class KubePage {
	environments = $state<Environment[] | undefined>();
	overview = $state<KubeOverview | undefined>();
	failure = $state('');
	namespace = $state('');
	#nsFor = '';

	/** Kubernetes environments the user can see. */
	clusters = $derived((this.environments ?? []).filter((e) => e.runtime === 'kubernetes'));

	envId = $derived.by(() => {
		const param = page.url.searchParams.get('env');
		if (param) return param;
		const chosen = this.clusters.find((e) => e.id === environmentSelection.id);
		return (
			(chosen ?? this.clusters.find((e) => e.status === 'online') ?? this.clusters[0])?.id ?? ''
		);
	});

	env = $derived(this.environments?.find((e) => e.id === this.envId));

	/** Path parameters of the chosen cluster. */
	get path() {
		return { params: { path: { envId: this.envId } } };
	}

	/** Query with the chosen namespace ("" = all of the scope). */
	get nsQuery() {
		return {
			params: {
				path: { envId: this.envId },
				query: this.namespace ? { namespace: this.namespace } : {}
			}
		};
	}

	setNamespace(ns: string) {
		this.namespace = ns;
		saveNamespace(this.envId, ns);
	}

	/** Loads environments and the overview; false when there is no usable cluster. */
	async loadBase(): Promise<boolean> {
		try {
			this.environments = await call(api.GET('/environments'));
		} catch (err) {
			this.failure = errorMessage(err);
			return false;
		}
		if (this.envId && this.#nsFor !== this.envId) {
			this.#nsFor = this.envId;
			this.namespace = loadNamespace(this.envId);
		}
		if (!this.env || this.env.runtime !== 'kubernetes' || this.env.status !== 'online') {
			this.overview = undefined;
			return false;
		}
		try {
			this.overview = await call(api.GET('/environments/{envId}/kubernetes/overview', this.path));
			if (this.namespace && !this.overview.namespaces.includes(this.namespace)) {
				this.namespace = '';
			}
			this.failure = '';
			return true;
		} catch (err) {
			this.failure = errorMessage(err);
			return false;
		}
	}
}
