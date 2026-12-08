<script lang="ts">
	import type { Role } from '#lib/api/client.ts';
	import { roleDescription } from '#lib/access.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let {
		value = $bindable('viewer'),
		label = m.field_role(),
		environmentScoped = false
	}: {
		value?: Role;
		label?: string;
		/**
		 * The role is bound to one environment. Otherwise (global use) roles with
		 * environment-only permissions such as host:shell are not offered.
		 */
		environmentScoped?: boolean;
	} = $props();
	const id = $props.id();

	$effect(() => {
		void roles.load().catch(() => undefined);
	});

	const fallback = ['administrator', 'operator', 'deployer', 'viewer', 'auditor', 'assistant'].map(
		(name) => ({ name, builtin: true, description: '', permissions: [] as string[] })
	);
	const options = $derived(
		(roles.list ?? fallback).filter(
			(r) => r.name === value || environmentScoped || !r.permissions.includes('host:shell')
		)
	);
	const current = $derived(options.find((r) => r.name === value));
</script>

<div class="flex flex-col gap-1.5">
	<label for={id} class="text-sm font-medium">{label}</label>
	<select {id} class="input" bind:value aria-describedby="{id}-hint">
		{#each options as r (r.name)}
			<option value={r.name}>{roleLabel(r.name)}</option>
		{/each}
		{#if !current}<option {value}>{roleLabel(value)}</option>{/if}
	</select>
	<p id="{id}-hint" class="text-xs text-ink-faint">{current ? roleDescription(current) : ''}</p>
</div>
