<script lang="ts">
	import type { Role } from '#lib/api/client.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	let { value = $bindable('viewer') }: { value?: Role } = $props();
	const id = $props.id();
	const roles: Role[] = ['administrator', 'operator', 'viewer', 'auditor'];
	const hints: Record<Role, () => string> = {
		administrator: m.role_administrator_hint,
		operator: m.role_operator_hint,
		viewer: m.role_viewer_hint,
		auditor: m.role_auditor_hint
	};
</script>

<div class="flex flex-col gap-1.5">
	<label for={id} class="text-sm font-medium">{m.field_role()}</label>
	<select {id} class="input" bind:value aria-describedby="{id}-hint">
		{#each roles as r (r)}
			<option value={r}>{roleLabel(r)}</option>
		{/each}
	</select>
	<p id="{id}-hint" class="text-xs text-ink-faint">{hints[value]?.() ?? ''}</p>
</div>
