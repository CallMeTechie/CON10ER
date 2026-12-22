<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { Info, X } from '@lucide/svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import Toggle from '../Toggle.svelte';
	import LiveHelp from './LiveHelp.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import type { components } from '../../api/schema';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { ruleText, ruleTitle, type ApprovalRule, type ApprovalRuleList } from '#lib/tenants.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Freigaben → Vier-Augen-Regeln (ApprovalSettings, until 0.4.2 under Einstellungen): where four eyes apply in the active
	 * tenant. Off everywhere by default; only administrators (approval:manage) switch.
	 */
	type Approval = components['schemas']['ApprovalRequest'];
	let data = $state<ApprovalRuleList | undefined>();
	let hosts = $state<Environment[]>([]);
	let pending = $state<Approval[]>([]);
	let failure = $state('');
	let busy = $state(false);
	let addTag = $state('');
	const canEdit = $derived(session.can('approval:manage'));
	/** Without own hosts a customer of CON10ER Cloud has no host a terminal could open on. */
	const rules = $derived(
		(data?.rules ?? []).filter((r) => r.rule !== 'host_terminal' || !shellData.cloudOnly)
	);

	async function load() {
		try {
			data = await call(api.GET('/approval-rules'));
			hosts = pickable(await call(api.GET('/environments')));
			pending = (
				await call(api.GET('/approvals', { params: { query: { status: 'pending' } } }))
			).filter((a) => a.fourEyes);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void load();
	});

	async function save(r: ApprovalRule, patch: Partial<ApprovalRule>) {
		busy = true;
		const next = { ...r, ...patch };
		try {
			await call(
				api.PUT('/approval-rules/{rule}', {
					params: { path: { rule: r.rule } },
					body: {
						enabled: next.enabled,
						hosts: next.hosts,
						tags: next.tags,
						expiryMinutes: next.expiryMinutes
					}
				})
			);
			toasts.success(m.fe_saved({ rule: ruleTitle(r.rule) }));
			await load();
		} catch (err) {
			toasts.error(m.fe_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function addScope(r: ApprovalRule, e: SubmitEvent) {
		e.preventDefault();
		const v = addTag.trim();
		if (!v) return;
		const host = hosts.find((h) => h.name === v || h.id === v);
		addTag = '';
		if (host) void save(r, { hosts: [...r.hosts, host.id] });
		else void save(r, { tags: [...r.tags, v] });
	}

	const hostName = (id: string) => hosts.find((h) => h.id === id)?.name ?? id;
	const expiries = [60, 240, 1440, 4320];
	const expiryText = (min: number) =>
		min % 1440 === 0
			? m.fe_days_hours({ hours: min / 60 })
			: m.fe_hours({ hours: Math.round(min / 60) });
	const left = (at: string) =>
		Math.max(0, Math.round((new Date(at).getTime() - Date.now()) / 3_600_000));
	const approvers = $derived(data?.approvers ?? []);
</script>

<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
	<div class="flex min-w-0 flex-col gap-4">
		{#if failure}<Notice kind="error" title={m.fe_load_failed()}>{failure}</Notice>{/if}
		<section class="card flex flex-col gap-3.5 px-5 py-[18px]">
			<div class="flex items-center justify-between gap-3">
				<h2 class="font-display text-base font-bold">{m.fe_where()}</h2>
				<span
					class="rounded bg-[#eef2ff] px-1.5 py-0.5 text-[10.5px] font-bold tracking-[.05em] text-[#3730a3]"
				>
					PRO
				</span>
			</div>
			<div
				class="flex items-center gap-2.5 rounded-lg border border-chip-info-line bg-chip-info px-3.5 py-2.5 text-[13px]"
			>
				<Info class="size-4 shrink-0 text-brand-blue" aria-hidden="true" />
				<span>{m.fe_default_a()} <b>{m.fe_default_b()}</b>{m.fe_default_c()}</span>
			</div>
			{#if data && !data.licensed}<Notice kind="info">{m.fe_not_licensed()}</Notice>{/if}
			{#if !data}
				<Spinner label={m.common_loading()} />
			{:else}
				{#each rules as r (r.rule)}
					<div
						class="flex gap-4 rounded-xl px-4 py-3.5 {r.enabled
							? 'border-2 border-brand-blue'
							: 'border border-line'}"
					>
						<div class="pt-0.5">
							<Toggle
								checked={r.enabled}
								label={ruleTitle(r.rule)}
								disabled={!canEdit || busy || (!data.licensed && !r.enabled)}
								onchange={(on) => save(r, { enabled: on })}
							/>
						</div>
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<span class="flex items-center justify-between gap-3">
								<b class="text-[14px]">{ruleTitle(r.rule)}</b>
								<span
									class="text-xs font-semibold {r.enabled ? 'text-success-ink' : 'text-ink-muted'}"
								>
									{r.enabled ? m.fe_on() : m.fe_off()}
								</span>
							</span>
							<span class="text-[13px] text-ink-muted">{ruleText(r.rule)}</span>
							{#if r.enabled}
								<div
									class="mt-3 grid grid-cols-[160px_1fr] items-center gap-x-4 gap-y-2.5 text-[13px]"
								>
									{#if r.rule === 'deploy'}
										<span class="text-ink-muted">{m.fe_applies_to()}</span>
										<form
											class="flex min-h-9 flex-wrap items-center gap-1.5 rounded-lg border border-line px-2 py-1"
											onsubmit={(e) => addScope(r, e)}
										>
											{#each r.tags as tag (tag)}
												<span
													class="inline-flex items-center gap-1 rounded-md bg-chip-info px-2 py-0.5 text-xs text-brand-blue"
												>
													{m.fe_tag({ tag })}
													{#if canEdit}
														<button
															type="button"
															aria-label={m.fe_remove({ item: tag })}
															onclick={() => save(r, { tags: r.tags.filter((t) => t !== tag) })}
														>
															<X class="size-3" aria-hidden="true" />
														</button>
													{/if}
												</span>
											{/each}
											{#each r.hosts as h (h)}
												<span
													class="inline-flex items-center gap-1 rounded-md bg-chip-info px-2 py-0.5 text-xs text-brand-blue"
												>
													{m.fe_host({ host: hostName(h) })}
													{#if canEdit}
														<button
															type="button"
															aria-label={m.fe_remove({ item: hostName(h) })}
															onclick={() => save(r, { hosts: r.hosts.filter((x) => x !== h) })}
														>
															<X class="size-3" aria-hidden="true" />
														</button>
													{/if}
												</span>
											{/each}
											{#if canEdit}
												<input
													class="min-w-[140px] flex-1 border-0 bg-transparent text-xs outline-none"
													list="fe-hosts"
													bind:value={addTag}
													placeholder={r.tags.length || r.hosts.length
														? ''
														: m.fe_scope_placeholder()}
													aria-label={m.fe_scope_add()}
												/>
												<datalist id="fe-hosts">
													{#each hosts as h (h.id)}<option value={h.name}></option>{/each}
												</datalist>
											{/if}
										</form>
									{/if}
									<span class="text-ink-muted">{m.fe_expires()}</span>
									{#if canEdit}
										<select
											class="input h-8 w-[140px] py-0 text-[13px]"
											aria-label={m.fe_expires()}
											value={r.expiryMinutes}
											onchange={(e) =>
												save(r, {
													expiryMinutes: Number((e.currentTarget as HTMLSelectElement).value)
												})}
										>
											{#each expiries as x (x)}<option value={x}>{expiryText(x)}</option>{/each}
										</select>
									{:else}
										<span>{expiryText(r.expiryMinutes)}</span>
									{/if}
									<span class="text-ink-muted">{m.fe_approvers()}</span>
									<span>
										{m.fe_persons({ count: approvers.length })} ·
										<a
											href="/settings/tenant/users?tab=users"
											class="font-semibold text-brand-blue"
										>
											{m.fe_in_profile()}
										</a>
									</span>
								</div>
							{/if}
						</div>
					</div>
				{/each}
			{/if}
		</section>

		<section class="card flex flex-col gap-3 px-5 py-[18px]">
			<div class="flex items-center justify-between gap-3">
				<h2 class="font-display text-base font-bold">{m.fe_open()}</h2>
				<a href="/approvals" class="text-[13px] font-semibold text-brand-blue">
					{m.fe_all_approvals()}
				</a>
			</div>
			{#if pending.length === 0}
				<p class="text-[13px] text-ink-muted">{m.fe_open_none()}</p>
			{/if}
			{#each pending as a (a.id)}
				<a
					href="/approvals/{a.id}"
					class="flex items-center justify-between gap-3 rounded-lg border border-[#f5d9a8] bg-[#fffbeb] px-3 py-2.5 text-[13px] text-ink"
				>
					<span>{a.title} · {m.fe_by({ name: a.requestedBy })}</span>
					<span class="shrink-0 text-[#92400e]">{m.fe_left({ hours: left(a.expiresAt) })}</span>
				</a>
			{/each}
		</section>
	</div>

	<LiveHelp
		text={m.fe_help()}
		bullets={[m.fe_help_b1(), m.fe_help_b2()]}
		handbook="zugriff/vier-augen"
		handbookLabel={m.fe_help_link()}
		question={m.fe_ai_q()}
		answer={m.fe_ai_a()}
		prompt={m.fe_ai_q()}
	/>
</div>
