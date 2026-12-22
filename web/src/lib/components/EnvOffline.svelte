<script lang="ts">
	import Notice from './Notice.svelte';
	import type { Environment } from '#lib/api/client.ts';
	import { isCloud } from '#lib/cloudenv.ts';
	import { envStatusReason } from '#lib/environments.ts';
	import { m } from '#lib/i18n.ts';

	/** Why a list stays empty: the host, or CON10ER Cloud, cannot be reached. */
	let { env }: { env: Environment } = $props();
</script>

{#if isCloud(env)}
	<Notice kind="warning" title={m.cloud_err_offline()}>{m.cloud_offline_text()}</Notice>
{:else}
	<Notice kind="warning" title={m.containers_host_not_online({ name: env.name })}>
		{envStatusReason(env)}
		<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
			{m.containers_to_hosts()}
		</a>
	</Notice>
{/if}
