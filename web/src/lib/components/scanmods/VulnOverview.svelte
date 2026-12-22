<script lang="ts">
	import { ArrowRight, Lock, OctagonX, Settings, ShieldCheck, Sparkles } from '@lucide/svelte';
	import type {
		ScanModuleCard,
		ScanModuleOverview,
		ScanModuleStatus,
		UrgentFinding
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import {
		accessText,
		euro,
		moduleName,
		moduleShort,
		monthName,
		priceUnit,
		vulnTabHref
	} from '#lib/scanmods.ts';
	import { scanHref } from '#lib/jobs.ts';
	import { m } from '#lib/i18n.ts';
	import ModuleChip from './ModuleChip.svelte';
	import ModuleIcon from './ModuleIcon.svelte';
	import SevBadge from './SevBadge.svelte';

	let {
		status,
		overview,
		imageScanner
	}: {
		status: ScanModuleStatus;
		overview: ScanModuleOverview;
		/** Name of the effective image scanner ("Grype"). */
		imageScanner: string;
	} = $props();

	const card = (k: string) => overview.modules.find((c) => c.key === k);
	const info = (k: string) => status.modules.find((x) => x.key === k);
	const totalSev = $derived(
		overview.counts.critical + overview.counts.high + overview.counts.medium
	);
	const pct = (n: number) => (totalSev ? (n / totalSev) * 100 : 0);
	const urgent = $derived(overview.urgent.slice(0, 6));

	function findingHref(u: UrgentFinding): string {
		if (u.module === 'images') return u.scanId ? scanHref(u.scanId) : vulnTabHref('images');
		return vulnTabHref(u.module, { run: u.runId ?? '', seq: u.seq ? String(u.seq) : '' });
	}

	function askAssistant(u: UrgentFinding) {
		assistantDock.ask(
			m.sm_ask_fix({ title: u.title, target: u.target, module: moduleName(u.module) })
		);
	}

	function cardLines(c: ScanModuleCard): [string, string, string, string] {
		// value, unit, line 1, line 2
		switch (c.key) {
			case 'images':
				return [
					String(c.counts.critical),
					m.sm_card_critical(),
					m.sm_card_img_line({ high: c.counts.high, fixable: c.fixable ?? 0 }),
					m.sm_card_targets_images({ n: c.targets })
				];
			case 'secrets':
				return [
					String(c.total),
					m.sm_card_open(),
					m.sm_card_sev2({ critical: c.counts.critical, high: c.counts.high }),
					m.sm_card_sec_line2({ medium: c.counts.medium, fp: c.falseAlarms ?? 0 })
				];
			case 'config':
				return [
					String(c.total),
					m.sm_card_findings(),
					m.sm_card_blocking({ n: c.blocking }),
					m.sm_card_warning({ n: c.warning })
				];
			case 'sbom':
				return [
					String(c.total),
					m.sm_card_hints(),
					(c.reviewLicenses ?? []).slice(0, 3).join(', ') || m.sm_card_no_review(),
					m.sm_card_packages({ n: c.packages ?? 0 })
				];
			default:
				return [
					c.percent != null ? `${c.percent} %` : '–',
					m.sm_card_passed(),
					m.sm_card_failed_checks({ n: c.total }),
					c.hostName ?? ''
				];
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div
		class="grid grid-cols-2 items-stretch gap-3 @main-lg:grid-cols-3 @main-xl:grid-cols-[250px_repeat(5,minmax(0,1fr))]"
	>
		<section class="card col-span-2 flex flex-col @main-lg:col-span-1 gap-1.5 px-4 py-3.5">
			<span
				class="flex items-center gap-2 text-[12.5px] font-semibold whitespace-nowrap text-ink-muted"
			>
				<ShieldCheck class="size-[15px] text-brand-blue" aria-hidden="true" />{m.sm_ov_need()}
			</span>
			<div class="flex items-baseline gap-2.5">
				<span class="font-display text-[26px] leading-tight font-bold">{overview.open}</span>
				<span class="text-[13px] text-ink-muted">{m.sm_ov_open()}</span>
			</div>
			<div class="flex h-2 gap-0.5 overflow-hidden rounded bg-line-soft" aria-hidden="true">
				<i class="block h-2 bg-danger-strong" style="width:{pct(overview.counts.critical)}%"></i>
				<i class="block h-2 bg-[#f97316]" style="width:{pct(overview.counts.high)}%"></i>
				<i class="block h-2 bg-status-warning" style="width:{pct(overview.counts.medium)}%"></i>
			</div>
			<div class="flex gap-2.5 text-xs whitespace-nowrap text-ink-muted">
				<span>{overview.counts.critical} {m.sm_sev_critical()}</span>
				<span>{overview.counts.high} {m.sm_sev_high()}</span>
				<span>{overview.counts.medium} {m.sm_sev_medium()}</span>
			</div>
			{#if overview.blocking > 0}
				<span class="flex items-center gap-1 text-xs font-semibold text-danger-ink">
					<OctagonX class="size-3" strokeWidth={2.4} aria-hidden="true" />
					{overview.blocking === 1
						? m.sm_ov_blocking_one()
						: m.sm_ov_blocking({ n: overview.blocking })}
				</span>
			{/if}
		</section>
		{#each ['images', 'secrets', 'config', 'sbom', 'host'] as k (k)}
			{@const c = card(k)}
			{@const i = info(k)}
			{#if c && !c.locked}
				{@const [v, unit, l1, l2] = cardLines(c)}
				<a
					href={vulnTabHref(k)}
					class="card flex min-w-0 flex-col gap-1.5 px-4 py-3.5 hover:border-line-strong"
				>
					<span
						class="flex items-center gap-2 text-[12.5px] font-semibold whitespace-nowrap text-ink-muted"
					>
						<ModuleIcon module={k} size={22} />{moduleShort(k)}
					</span>
					<div class="flex items-baseline gap-2">
						<span class="font-display text-[26px] leading-tight font-bold">
							{c.targets ? v : '–'}
						</span>
						<span class="text-xs text-ink-muted">{c.targets ? unit : m.sm_card_no_result()}</span>
					</div>
					{#if c.targets}
						<span class="text-xs leading-[1.45] text-ink-faint">{l1}<br />{l2}</span>
					{/if}
				</a>
			{:else if c && i}
				<section class="card flex min-w-0 flex-col gap-1.5 border-dashed bg-[#fafbfd] px-4 py-3.5">
					<span
						class="flex items-center gap-2 text-[12.5px] font-semibold whitespace-nowrap text-[#6b7488]"
					>
						<ModuleIcon module={k} size={22} locked />{moduleShort(k)}
						<Lock class="size-3 text-[#98a2b3]" strokeWidth={2.2} aria-label={m.sm_locked()} />
					</span>
					<span class="text-xs leading-[1.45] text-[#344054]">
						{#if k === 'host' && c.hostName}{m.sm_card_locked_host({ host: c.hostName })}<br />{/if}
						{#if i.access.mode === 'flat' || i.access.mode === 'per_scan'}
							{euro(i.access.priceCents)} {priceUnit(i.access.mode, k)}
						{:else if !i.licensed}
							{m.sm_lk_not_in_licence()}
						{/if}
					</span>
					<a
						href={vulnTabHref(k)}
						class="mt-auto flex items-center gap-1 text-xs font-semibold whitespace-nowrap text-brand-blue"
					>
						{m.sm_card_view_book()}<ArrowRight class="size-3" aria-hidden="true" />
					</a>
				</section>
			{/if}
		{/each}
	</div>

	<div class="flex flex-col min-h-0 items-stretch gap-4 @main-lg:flex-row">
		<section class="card flex min-w-0 flex-1 flex-col overflow-hidden">
			<div class="flex items-center justify-between gap-3 px-4 py-3">
				<div class="flex flex-col gap-0.5">
					<h2 class="text-base font-bold">{m.sm_urgent_title()}</h2>
					<span class="text-xs text-ink-muted">{m.sm_urgent_sub()}</span>
				</div>
			</div>
			<table class="w-full border-t border-line-soft text-sm">
				<caption class="sr-only">{m.sm_urgent_title()}</caption>
				<tbody>
					{#each urgent as u, i (i)}
						<tr class="border-b border-line-soft last:border-b-0">
							<td class="w-px py-2.5 pr-1 pl-4"><SevBadge sev={u.severity} /></td>
							<td class="w-px py-2.5 pr-1 pl-2"><ModuleChip module={u.module} /></td>
							<td class="py-2.5 pl-3">
								<div class="flex flex-col gap-0.5">
									<span class="flex items-center gap-2">
										<b class="text-[13px]">{u.title}</b>
										{#if u.blocking}
											<span
												class="inline-flex items-center gap-1 rounded-full bg-chip-error px-2 py-px text-[10px] font-bold text-danger-ink uppercase"
											>
												<OctagonX
													class="size-2.5"
													strokeWidth={2.6}
													aria-hidden="true"
												/>{m.sm_blocks_deploy()}
											</span>
										{/if}
									</span>
									<span class="text-xs text-ink-muted">
										{#if u.targetKind === 'image'}<span class="font-mono">
												{u.target}
											</span>{:else}{u.detail}{/if}
										{#if u.targetKind === 'image' && u.detail}
											· {u.detail}{/if}
									</span>
								</div>
							</td>
							<td class="w-px py-2.5 pr-4 text-right whitespace-nowrap">
								{#if u.action === 'assistant'}
									<button
										type="button"
										class="btn btn-secondary btn-sm"
										onclick={() => askAssistant(u)}
									>
										<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_act_assistant()}
									</button>
								{:else}
									<a class="btn btn-secondary btn-sm" href={findingHref(u)}>
										{#if u.action === 'vault'}<Lock class="size-3.5" aria-hidden="true" />{/if}
										{u.action === 'update'
											? m.sm_act_update()
											: u.action === 'vault'
												? m.sm_act_vault()
												: m.sm_act_view()}
									</a>
								{/if}
							</td>
						</tr>
					{:else}
						<tr><td class="px-4 py-10 text-center text-ink-muted">{m.sm_urgent_empty()}</td></tr>
					{/each}
				</tbody>
			</table>
		</section>

		<section class="card flex shrink-0 @main-lg:w-[340px] flex-col overflow-hidden">
			<div class="flex flex-col gap-0.5 px-4 py-3">
				<h2 class="text-base font-bold">{m.sm_scanners_title({ tenant: status.tenantName })}</h2>
				<span class="text-xs text-ink-muted">
					{status.ownTenant ? m.sm_scanners_sub_own() : m.sm_scanners_sub()}
				</span>
			</div>
			{#each status.modules as i (i.key)}
				{@const soon = i.soon}
				{@const lk =
					!i.included && !i.usable && i.reason !== 'quota_empty' && i.reason !== 'cap_reached'}
				{#if i.reason !== 'no_access'}
					<div
						class="flex items-center gap-2.5 border-t border-line-soft px-4 py-2.5 {soon
							? 'opacity-55'
							: ''}"
					>
						<ModuleIcon module={i.key} size={28} locked={lk || soon} />
						<div class="flex min-w-0 grow flex-col gap-px">
							<span class="flex items-center gap-1.5">
								<b class="text-[13px] {lk || soon ? 'text-[#6b7488]' : ''}">{i.name}</b>
								{#if soon}
									<span
										class="rounded-full bg-chip-neutral px-2 py-px text-[10.5px] font-bold tracking-[.05em] text-[#6b7488] uppercase"
									>
										{m.sm_soon()}
									</span>
								{/if}
							</span>
							<span class="truncate text-xs text-ink-muted">
								{#if soon}
									{i.key === 'kubernetes' ? m.sm_k8s_desc() : m.sm_ext_desc()}
								{:else if i.included}
									{m.sm_mode_included()} · {imageScanner}
								{:else if lk}
									{i.licensed ? m.sm_not_booked() : m.sm_lk_not_in_licence()}{i.access.mode ===
										'flat' || i.access.mode === 'per_scan'
										? ' · ' + euro(i.access.priceCents) + ' ' + priceUnit(i.access.mode, i.key)
										: ''}
								{:else}
									{accessText(i)}{i.access.mode === 'per_scan'
										? ' · ' + m.sm_scans_in_month({ n: i.month.scans, month: monthName() })
										: ''}
								{/if}
							</span>
						</div>
						{#if lk && i.licensed && status.canBook}
							<a class="btn btn-secondary btn-sm" href={vulnTabHref(i.key)}>{m.sm_book()}</a>
						{/if}
					</div>
				{/if}
			{/each}
			<a
				href={SETTINGS.tenantScanning}
				class="mt-auto flex items-center gap-1.5 border-t border-line-soft px-4 py-3 text-[13px] font-semibold text-brand-blue"
			>
				<Settings class="size-3.5" aria-hidden="true" />{m.sm_settings_link()}
			</a>
		</section>
	</div>
</div>
