<script lang="ts">
	import { ExternalLink, Plus } from '@lucide/svelte';
	import CopyButton from '#lib/components/CopyButton.svelte';
	import StatusDot from '#lib/components/monitoring/StatusDot.svelte';
	import StatusPageDialog from '#lib/components/monitoring/StatusPageDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import type { StatusPage, UptimeCheck } from '#lib/monitoring.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	useBreadcrumbs(() => [
		{ label: m.mon_title(), href: '/monitoring' },
		{ label: m.mon_tab_status() }
	]);

	let pages = $state<StatusPage[] | undefined>();
	let checks = $state<UptimeCheck[]>([]);
	let failure = $state('');
	let dialogOpen = $state(false);
	let editing = $state<StatusPage | undefined>();

	async function load() {
		try {
			[pages, checks] = await Promise.all([
				call(api.GET('/monitoring/status-pages')),
				call(api.GET('/monitoring/uptime-checks'))
			]);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 60_000);
	const canManage = $derived(session.can('monitoring:manage'));
	const origin = typeof location === 'undefined' ? '' : location.origin;

	function edit(p?: StatusPage) {
		editing = p;
		dialogOpen = true;
	}

	async function remove(p: StatusPage) {
		if (!confirm(m.mon_sp_delete_confirm({ title: p.title }))) return;
		try {
			await call(
				api.DELETE('/monitoring/status-pages/{pageId}', { params: { path: { pageId: p.id } } })
			);
			await refresh();
		} catch (err) {
			toasts.error(m.mon_save_failed(), errorMessage(err));
		}
	}
</script>

<svelte:head><title>{m.mon_tab_status()} · {m.mon_title()} · CON10ER</title></svelte:head>

{#if failure}<Notice kind="error" title={m.mon_load_failed()}>{failure}</Notice>{/if}

<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_340px]">
	<section class="card overflow-hidden">
		<div
			class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
		>
			<div>
				<h2 class="font-display text-lg font-bold">{m.mon_sp_title()}</h2>
				<p class="mt-1 text-[13px] text-ink-muted">{m.mon_sp_desc()}</p>
			</div>
			{#if canManage}
				<button type="button" class="btn btn-primary shrink-0" onclick={() => edit()}>
					<Plus class="size-4" aria-hidden="true" />{m.mon_sp_add()}
				</button>
			{/if}
		</div>
		{#if !pages}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else if !pages.length}
			<p class="px-[18px] py-5 text-sm text-ink-muted">{m.mon_sp_empty()}</p>
		{:else}
			<ul>
				{#each pages as p, i (p.id)}
					<li
						class="flex flex-wrap items-start justify-between gap-3 px-[18px] py-4 {i
							? 'border-t border-line-soft'
							: ''}"
					>
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<span class="flex flex-wrap items-center gap-2.5">
								<b class="text-sm">{p.title}</b>
								<StatusDot
									tone={p.enabled ? 'ok' : 'neutral'}
									label={p.enabled ? m.mon_sp_public() : m.mon_sp_off()}
								/>
								{#if p.stackName}
									<span class="text-xs text-ink-muted">
										{m.mon_stack_name({ name: p.stackName })}
									</span>
								{/if}
							</span>
							<span class="flex flex-wrap items-center gap-1.5">
								<a
									href="{p.path}?preview=1"
									target="_blank"
									rel="noopener"
									class="inline-flex items-center gap-1 font-mono text-xs break-all text-brand-blue hover:underline"
								>
									{p.url ?? origin + p.path}<ExternalLink
										class="size-3 shrink-0"
										aria-hidden="true"
									/>
								</a>
								<CopyButton text={p.url ?? origin + p.path} class="btn btn-ghost btn-sm h-7 px-2" />
							</span>
							{#if p.domain}
								<span class="text-xs text-ink-muted">
									{m.mon_sp_domain_label()} <span class="font-mono">{p.domain}</span>
								</span>
							{/if}
							<span class="text-[13px] text-ink-muted">
								{m.mon_sp_col_services()}: {p.entries.map((e) => e.label).join(' · ') || '–'}
							</span>
						</div>
						{#if canManage}
							<span class="flex gap-2">
								<button type="button" class="btn btn-neutral btn-sm" onclick={() => edit(p)}>
									{m.mon_edit()}
								</button>
								<button type="button" class="btn btn-ghost btn-sm" onclick={() => remove(p)}>
									{m.mon_delete()}
								</button>
							</span>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</section>
	<LiveHelp
		text={m.mon_sp_help_text()}
		bullets={meCloud() ? [m.mon_sp_help_b1()] : [m.mon_sp_help_b1(), m.mon_sp_help_b2()]}
		handbook="monitoring/statusseiten"
		handbookLabel={m.mon_sp_help_link()}
	/>
</div>

<StatusPageDialog bind:open={dialogOpen} statusPage={editing} {checks} onsaved={refresh} />
