<script lang="ts">
	// Explains why a Swarm page has nothing to show: no Swarm environment, the manager is
	// offline, or the engine is no longer a manager.
	import { Plus } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import type { Environment } from '#lib/api/client.ts';
	import { envStatusReason } from '#lib/environments.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		environments,
		env,
		failure = ''
	}: {
		environments: Environment[] | undefined;
		env: Environment | undefined;
		failure?: string;
	} = $props();
</script>

{#if environments && !env}
	<div class="card flex flex-col items-start gap-3 px-6 py-8">
		<h2 class="font-display text-lg font-bold">{m.swarm_no_env_title()}</h2>
		<p class="max-w-xl text-sm text-ink-muted">{m.swarm_no_env_text()}</p>
		{#if session.can('environment:manage')}
			<a href="/hosts/new?type=swarm" class="btn btn-primary">
				<Plus class="size-4" aria-hidden="true" />{m.swarm_no_env_add()}
			</a>
		{/if}
	</div>
{:else if env && env.status !== 'online'}
	<Notice kind="warning" title={m.swarm_not_online({ name: env.name })}>
		{envStatusReason(env)}
		<a href="/hosts" class="ml-1 font-semibold text-brand-blue underline">
			{m.containers_to_hosts()}
		</a>
	</Notice>
{:else if env && env.swarm && !env.swarm.controlAvailable}
	<Notice kind="warning">{m.swarm_not_manager()}</Notice>
{/if}
{#if failure}
	<Notice kind="error" title={m.swarm_load_failed()}>{failure}</Notice>
{/if}
