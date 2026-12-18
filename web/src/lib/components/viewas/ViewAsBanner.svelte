<script lang="ts">
	import { Eye, Pencil } from '@lucide/svelte';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { vendorNotes, viewLevel } from '#lib/viewas.svelte.ts';

	// Above every page of a borrowed view (0.6.0): what the mode means.
	const v = $derived(session.view);
	const who = $derived(
		v ? (v.kind === 'user' ? v.targetName : m.vb06_banner_admin_of({ name: v.tenantName })) : ''
	);
</script>

{#if v}
	{@const level = viewLevel(v)}
	<div
		class="mb-5 flex items-start gap-2.5 rounded-[10px] border px-3.5 py-2.5 text-[13px] {LEVELS[
			level
		].bg} {LEVELS[level].line}"
		role="note"
	>
		{#if v.kind === 'vendor'}
			{#if v.mode === 'read'}
				<Eye class="mt-0.5 size-4 shrink-0 {LEVELS[level].text}" aria-hidden="true" />
			{:else}
				<Pencil class="mt-0.5 size-4 shrink-0 {LEVELS[level].text}" aria-hidden="true" />
			{/if}
			<p>
				<b>{v.mode === 'read' ? m.vb06_mode_read() : m.vb06_mode_write()}</b>
				– {v.mode === 'read' ? m.rs06_banner_read() : m.rs06_banner_write()}
				{#if vendorNotes.last}{m.rs06_banner_note({ text: vendorNotes.last })}{/if}
			</p>
		{:else if v.mode === 'read'}
			<Eye class="mt-0.5 size-4 shrink-0 {LEVELS[level].text}" aria-hidden="true" />
			<p><b>{m.vb06_mode_read()}:</b> {m.vb06_banner_read({ who })}</p>
		{:else}
			<Pencil class="mt-0.5 size-4 shrink-0 {LEVELS[level].text}" aria-hidden="true" />
			<p>
				<b>{m.vb06_mode_write()}</b>
				{m.vb06_banner_write({
					operator: v.operatorName,
					target: v.targetName,
					tenant: v.tenantName
				})}
			</p>
		{/if}
	</div>
{/if}
