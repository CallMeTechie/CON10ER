<script lang="ts">
	import { ArrowLeft, Sparkles } from '@lucide/svelte';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { tenantInitials } from '#lib/tenants.ts';
	import { m } from '#lib/i18n.ts';
	import { endView, VIEW_LIGHT, viewLevel, type ViewSession } from '#lib/viewas.svelte.ts';

	// Bottom of the sidebar in a borrowed view (0.6.0): the assistant is off (in remote support the
	// vendor's own assistant, 0.8.0), and whose view it is with the way back, in place of the
	// operator's own user menu.
	let { view }: { view: ViewSession } = $props();
	const level = $derived(viewLevel(view));
	const title = $derived(
		view.kind === 'vendor'
			? (view.remote?.vendorName ?? view.operatorName)
			: view.kind === 'user'
				? view.targetName
				: view.kind === 'provider'
					? m.vb06_card_provider()
					: m.vb06_card_tenant()
	);
	const sub = $derived(
		view.kind === 'vendor'
			? m.rs06_card_vendor_sub()
			: view.kind === 'user'
				? m.vb06_card_user_sub({ role: m.vb06_role_user(), tenant: view.tenantName })
				: view.kind === 'provider'
					? m.vb06_role_provider()
					: m.vb06_role_tenant()
	);
	const initials = $derived(
		tenantInitials(
			view.kind === 'vendor'
				? (view.remote?.vendorName ?? view.operatorName)
				: view.kind === 'user'
					? view.targetName
					: view.tenantName
		)
	);
	let busy = $state(false);
</script>

{#if view.kind === 'vendor'}
	<!-- Remote support (0.8.0): the vendor's own assistant, with the rights of the grant. -->
	<button
		type="button"
		class="flex w-full items-center gap-2.5 rounded-[10px] border-2 border-[#be123c] bg-[#1a1020] px-3 py-2.5 text-left leading-snug"
		onclick={() => assistantDock.show('assistant')}
		data-testid="vendor-assistant-card"
	>
		<Sparkles class="size-[18px] shrink-0 text-brand-cyan" strokeWidth={1.8} aria-hidden="true" />
		<span class="flex min-w-0 flex-col">
			<span class="truncate text-[13px] font-semibold text-brand-light">
				{m.dock_vendor_card_title()}
			</span>
			<span class="truncate text-xs text-nav-muted">
				{view.mode === 'read'
					? m.dock_vendor_card_read()
					: m.dock_vendor_card_write({ name: view.remote?.vendorName ?? view.operatorName })}
			</span>
		</span>
	</button>
{:else}
	<div
		class="flex items-center gap-2.5 rounded-[10px] border border-dashed border-[#344563] bg-[#162238] px-3 py-2.5 text-xs leading-snug text-nav-muted"
	>
		<Sparkles class="size-[18px] shrink-0" strokeWidth={1.8} aria-hidden="true" />
		{m.vb06_assistant_off()}
	</div>
{/if}
<div class="flex flex-col gap-2 rounded-[10px] border-2 bg-[#0b1220] p-3 {LEVELS[level].frame}">
	<span class="text-[10.5px] font-bold tracking-[.08em] {VIEW_LIGHT[level]}">
		{m.vb06_card_label()}
	</span>
	<span class="flex items-center gap-2.5">
		<span
			class="grid size-[30px] shrink-0 place-items-center rounded-full text-xs font-semibold text-white {LEVELS[
				level
			].fill}"
			aria-hidden="true"
		>
			{initials}
		</span>
		<span class="flex min-w-0 flex-col text-[13px]">
			<span class="truncate font-semibold text-brand-light">{title}</span>
			<span class="text-xs text-nav-muted">{sub}</span>
		</span>
	</span>
	<button
		type="button"
		class="flex h-[34px] items-center justify-center gap-1.5 rounded-lg text-[13px] font-semibold text-white disabled:opacity-60 {LEVELS[
			level
		].fill}"
		disabled={busy}
		onclick={() => {
			busy = true;
			void endView();
		}}
	>
		<ArrowLeft class="size-[15px]" strokeWidth={2.2} aria-hidden="true" />{m.vb06_back()}
	</button>
</div>
