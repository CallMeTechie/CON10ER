<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronDown, Ellipsis, Info, Plus, Search, Sparkles, X } from '@lucide/svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import VaultAIBadge from '#lib/components/vault/VaultAIBadge.svelte';
	import VaultKindIcon from '#lib/components/vault/VaultKindIcon.svelte';
	import VaultStatusCell from '#lib/components/vault/VaultStatusCell.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { meTenant } from '#lib/tenants.ts';
	import {
		VAULT_KINDS,
		dismissNews,
		kindFilterLabel,
		kindLabel,
		newsDismissed,
		usedByLines,
		usedStacks,
		type VaultAIAccess,
		type VaultEntry,
		type VaultKind,
		type VaultOverview,
		VENDOR_VAULT_KINDS
	} from '#lib/vault.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	useBreadcrumbs(() => [{ label: m.v050_title() }]);

	const canManage = $derived(session.can('vault:manage'));
	const tenantName = $derived(meTenant()?.activeName ?? '');

	let data = $state<VaultOverview | undefined>();
	let failure = $state('');

	async function load() {
		try {
			data = await call(api.GET('/vault'));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void load();
	});

	let showNews = $state(!newsDismissed());

	// Filters; ?art=git (old Git credentials page) preselects a kind.
	const initialKind = page.url.searchParams.get('art');
	let kind = $state<VaultKind | 'all'>(
		VAULT_KINDS.includes(initialKind as VaultKind) ? (initialKind as VaultKind) : 'all'
	);
	let query = $state('');
	let ai = $state<VaultAIAccess | 'all'>('all');
	let status = $state<'all' | 'ok' | 'expiring' | 'expired' | 'unused'>('all');

	const shown = $derived(
		(data?.entries ?? []).filter((e) => {
			if (kind !== 'all' && e.kind !== kind) return false;
			if (ai !== 'all' && e.aiAccess !== ai) return false;
			if (status !== 'all' && e.status !== status) return false;
			const q = query.trim().toLowerCase();
			if (!q) return true;
			return [e.name, e.description ?? '', e.host ?? '', ...e.targets, ...usedStacks(e)].some((s) =>
				s.toLowerCase().includes(q)
			);
		})
	);

	function menu(e: VaultEntry): MenuEntry[] {
		const items: MenuEntry[] = [{ label: m.v050_open(), href: `/settings/tenant/tresor/${e.id}` }];
		if (canManage && (!session.vendorView || VENDOR_VAULT_KINDS.includes(e.kind))) {
			items.push(
				{ label: m.v050_edit(), href: `/settings/tenant/tresor/${e.id}/bearbeiten` },
				{ label: m.v050_rotate(), href: `/settings/tenant/tresor/${e.id}?erneuern=1` }
			);
		}
		return items;
	}

	const assistantHref = `/assistant?prompt=${encodeURIComponent(m.v050_ask_prompt())}`;
</script>

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-4 @main-xl:flex-nowrap">
		<div class="max-w-[780px] min-w-0">
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.v050_title()}</h1>
			<p class="mt-1.5 text-sm leading-[1.55] text-ink-muted">
				{m.v050_subtitle_before()}<b class="text-ink">{tenantName}</b>{m.v050_subtitle_after()}
			</p>
		</div>
		<div class="flex shrink-0 gap-2">
			{#if session.can('assistant:use')}
				<a class="btn btn-neutral h-[38px] font-semibold" href={assistantHref}>
					<Sparkles class="size-4 text-brand-blue" aria-hidden="true" />{m.v050_ask_assistant()}
				</a>
			{/if}
			{#if canManage}
				<a class="btn btn-primary h-[38px]" href="/settings/tenant/tresor/neu">
					<Plus class="size-4" aria-hidden="true" />{m.v050_new_entry()}
				</a>
			{/if}
		</div>
	</div>

	{#if showNews}
		<div class="vt-info" role="status">
			<Info class="mt-0.5 size-4 shrink-0 text-[#075985]" aria-hidden="true" />
			<span>
				<b>{m.v050_news_label()}</b>
				{m.v050_news_text()}
				{#if data && data.takenOver > 0}{data.takenOver === 1
						? m.fx050_news_taken_one()
						: m.v050_news_taken({ count: data.takenOver })}{/if}
			</span>
			<a
				href="/handbook/tresor/ueberblick"
				class="ml-auto font-semibold whitespace-nowrap text-brand-blue"
			>
				{m.v050_news_link()}
			</a>
			<button
				type="button"
				class="-my-1 grid size-7 shrink-0 place-items-center rounded-md text-[#075985] hover:bg-[#d4f0fb]"
				aria-label={m.v050_news_dismiss()}
				onclick={() => {
					dismissNews();
					showNews = false;
				}}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
	{/if}

	{#if failure}
		<Notice kind="error" title={m.v050_load_failed()}>{failure}</Notice>
	{/if}

	{#if !data}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else}
		<div class="grid grid-cols-2 gap-4 @main-xl:grid-cols-4">
			<div class="card px-[18px] py-4">
				<div class="vt-section-label">{m.v050_tile_entries()}</div>
				<div class="mt-1.5 font-display text-2xl font-bold">{data.total}</div>
				<div class="mt-0.5 text-xs text-[#6b7488]">{m.v050_tile_entries_note()}</div>
			</div>
			<div class="card px-[18px] py-4">
				<div class="vt-section-label">{m.v050_tile_expiring()}</div>
				<div
					class="mt-1.5 font-display text-2xl font-bold {data.expiringCount
						? 'text-[#b45309]'
						: ''}"
				>
					{data.expiringCount}
				</div>
				<div class="mt-0.5 text-xs text-[#6b7488]">
					{#if data.nextExpiring}
						{data.nextExpiring.daysLeft > 0
							? m.v050_tile_expiring_note({
									name: data.nextExpiring.name,
									days: data.nextExpiring.daysLeft
								})
							: m.v050_tile_expired_note({ name: data.nextExpiring.name })}
					{:else}
						{m.v050_tile_expiring_none()}
					{/if}
				</div>
			</div>
			<div class="card px-[18px] py-4">
				<div class="vt-section-label">{m.v050_tile_ai()}</div>
				<div class="mt-1.5 font-display text-2xl font-bold">{data.aiCount}</div>
				<div class="mt-0.5 text-xs text-[#6b7488]">
					{m.v050_tile_ai_note({ count: data.aiWriteCount })}
				</div>
			</div>
			<div class="card px-[18px] py-4">
				<div class="vt-section-label">{m.v050_tile_uses()}</div>
				<div class="mt-1.5 font-display text-2xl font-bold">{data.usesToday}</div>
				<div class="mt-0.5 text-xs text-[#6b7488]">{m.v050_tile_uses_note()}</div>
			</div>
		</div>

		<section class="card overflow-hidden">
			<div class="flex flex-wrap items-center gap-2.5 border-b border-line px-4 py-3.5">
				<label class="relative w-[320px] max-w-full">
					<span class="sr-only">{m.v050_search_label()}</span>
					<Search
						class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-[#6b7488]"
						aria-hidden="true"
					/>
					<input
						class="input h-[38px] w-full pl-9"
						type="search"
						placeholder={m.v050_search_placeholder()}
						bind:value={query}
					/>
				</label>
				<div class="vt-seg" role="group" aria-label={m.v050_filter_kind()}>
					<button type="button" aria-pressed={kind === 'all'} onclick={() => (kind = 'all')}>
						{m.v050_filter_all()}
					</button>
					{#each VAULT_KINDS as k (k)}
						<button type="button" aria-pressed={kind === k} onclick={() => (kind = k)}>
							{kindFilterLabel(k)}
						</button>
					{/each}
				</div>
				<span class="grow"></span>
				<label class="relative">
					<span class="sr-only">{m.v050_filter_ai()}</span>
					<select
						class="input h-[38px] w-[152px] truncate appearance-none pr-8 text-[13px]"
						bind:value={ai}
					>
						<option value="all">{m.v050_filter_ai_all()}</option>
						<option value="off">{m.v050_filter_ai_off()}</option>
						<option value="read">{m.v050_filter_ai_read()}</option>
						<option value="write">{m.v050_filter_ai_write()}</option>
					</select>
					<ChevronDown
						class="pointer-events-none absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 text-ink-muted"
						aria-hidden="true"
					/>
				</label>
				<label class="relative">
					<span class="sr-only">{m.v050_filter_status()}</span>
					<select
						class="input h-[38px] w-[124px] truncate appearance-none pr-8 text-[13px]"
						bind:value={status}
					>
						<option value="all">{m.v050_filter_status_all()}</option>
						<option value="ok">{m.v050_filter_status_ok()}</option>
						<option value="expiring">{m.v050_filter_status_expiring()}</option>
						<option value="expired">{m.v050_filter_status_expired()}</option>
						<option value="unused">{m.v050_filter_status_unused()}</option>
					</select>
					<ChevronDown
						class="pointer-events-none absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 text-ink-muted"
						aria-hidden="true"
					/>
				</label>
			</div>
			<div class="overflow-x-auto">
				<table class="vt-table min-w-[1000px]">
					<caption class="sr-only">{m.v050_title()}</caption>
					<thead>
						<tr>
							<th scope="col" class="w-[27%]">{m.v050_col_name()}</th>
							<th scope="col" class="w-[19%]">{m.v050_col_targets()}</th>
							<th scope="col" class="w-[13%]">{m.v050_col_ai()}</th>
							<th scope="col" class="w-[18%]">{m.v050_col_used()}</th>
							<th scope="col">{m.v050_col_status()}</th>
							<th scope="col" class="w-10"><span class="sr-only">{m.col_actions()}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each shown as e (e.id)}
							{@const used = usedByLines(e)}
							<tr>
								<td>
									<span class="flex items-center gap-3">
										<VaultKindIcon kind={e.kind} />
										<span class="flex min-w-0 flex-col gap-1">
											<a
												href="/settings/tenant/tresor/{e.id}"
												class="text-sm font-semibold text-ink hover:underline"
											>
												{e.name}
											</a>
											<span class="text-xs text-[#6b7488]">
												{kindLabel(e.kind)}{e.description ? ' · ' + e.description : ''}
											</span>
										</span>
									</span>
								</td>
								<td>
									{#if e.targets.length}
										<span class="flex flex-wrap gap-1">
											{#each e.targets as t (t)}<span class="vt-chip">{t}</span>{/each}
										</span>
									{:else}
										<span class="text-xs text-[#6b7488]">{m.v050_targets_stacks_only()}</span>
									{/if}
								</td>
								<td><VaultAIBadge ai={e.aiAccess} approval={e.writeNeedsApproval} /></td>
								<td class="text-[#1f2937]">
									{#if used.first}
										<span class="flex flex-col gap-1">
											<span>{used.first}</span>
											{#if used.second}<span class="text-xs text-[#6b7488]">
													{used.second}
												</span>{/if}
										</span>
									{:else}
										<span class="text-[#6b7488]">{m.v050_used_none()}</span>
									{/if}
								</td>
								<td><VaultStatusCell entry={e} /></td>
								<td class="text-right">
									<Menu label={m.v050_more({ name: e.name })} items={menu(e)}>
										{#snippet trigger()}<Ellipsis
												class="size-[18px] text-ink-muted"
												aria-hidden="true"
											/>{/snippet}
									</Menu>
								</td>
							</tr>
						{:else}
							<tr>
								<td colspan="6" class="py-10 text-center text-ink-muted">
									{data.total ? m.v050_empty_filtered() : m.v050_empty()}
									{#if !data.total && canManage}
										<div class="mt-3">
											<button
												type="button"
												class="btn btn-primary"
												onclick={() => goto('/settings/tenant/tresor/neu')}
											>
												<Plus class="size-4" aria-hidden="true" />{m.v050_new_entry()}
											</button>
										</div>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
			<div class="flex justify-between border-t border-line px-4 py-3 text-[13px] text-ink-muted">
				<span>{m.v050_count({ count: shown.length })}</span>
				<span>{m.v050_footer()}</span>
			</div>
		</section>

		<section class="card flex flex-col gap-3.5 p-5">
			<h2 class="font-display text-base font-bold">{m.v050_how_title()}</h2>
			<div class="grid grid-cols-1 gap-4 md:grid-cols-3">
				{#each [[m.v050_how1_title(), m.v050_how1_text()], [m.v050_how2_title(), m.v050_how2_text()], [m.v050_how3_title(), meCloud() ? m.cloud_v050_how3_text() : m.v050_how3_text()]] as [title, text], i (i)}
					<div class="flex items-start gap-3">
						<span class="vt-kt size-[30px] bg-[#eaf1fc] text-[13px] font-bold text-brand-blue">
							{i + 1}
						</span>
						<span class="flex flex-col gap-1">
							<b class="text-[13px]">{title}</b>
							<span class="vt-hint">{text}</span>
						</span>
					</div>
				{/each}
			</div>
		</section>
	{/if}
</div>
