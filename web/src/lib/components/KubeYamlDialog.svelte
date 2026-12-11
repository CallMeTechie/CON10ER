<script lang="ts">
	/** Shows an object of a cluster as YAML (read-only). */
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import CopyButton from './CopyButton.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	type YamlKind =
		| 'Deployment'
		| 'StatefulSet'
		| 'DaemonSet'
		| 'Pod'
		| 'Service'
		| 'Ingress'
		| 'ConfigMap'
		| 'Node';

	let {
		open = $bindable(false),
		envId,
		kind,
		namespace = '',
		name
	}: {
		open?: boolean;
		envId: string;
		kind: YamlKind;
		namespace?: string;
		name: string;
	} = $props();

	let yaml = $state('');
	let failure = $state('');
	let loading = $state(false);

	$effect(() => {
		if (!open) return;
		const query = { kind, name, ...(namespace ? { namespace } : {}) };
		loading = true;
		failure = '';
		yaml = '';
		call(api.GET('/environments/{envId}/kubernetes/yaml', { params: { path: { envId }, query } }))
			.then((r) => (yaml = r.yaml))
			.catch((err) => (failure = errorMessage(err)))
			.finally(() => (loading = false));
	});
</script>

<Modal bind:open title="{kind} {name}" description={namespace || undefined} size="wide">
	{#if loading}
		<Spinner label={m.k8s_yaml_loading()} />
	{:else if failure}
		<Notice kind="error">{failure}</Notice>
	{:else}
		<div class="relative">
			<div class="absolute top-2 right-2"><CopyButton text={yaml} /></div>
			<pre
				class="max-h-[60vh] overflow-auto rounded-lg border border-line bg-page p-3 font-mono text-xs leading-[1.6]">{yaml}</pre>
		</div>
	{/if}
</Modal>
