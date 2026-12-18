<script lang="ts">
	import { Building2, Eye, Network, Pencil, UserRound } from '@lucide/svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { LEVELS, type Level } from '#lib/settings-nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { withStepUp } from '#lib/stepup.svelte.ts';
	import { tenantInitials } from '#lib/tenants.ts';
	import type { ViewTargets } from '#lib/viewas.svelte.ts';

	/**
	 * "Ansicht übernehmen" (0.6.0): whom (tenant administrator, a certain user, provider),
	 * reason, duration, mode and who is told. The server checks every rule again.
	 */
	let {
		open = $bindable(false),
		tenantId,
		tenantName,
		userId = '',
		reason: initialReason = ''
	}: {
		open?: boolean;
		tenantId: string;
		tenantName: string;
		userId?: string;
		/** Prefilled reason, e.g. "Anfrage #88" from a support request (0.6.0). */
		reason?: string;
	} = $props();

	type Kind = 'user' | 'tenant' | 'provider';
	let targets = $state<ViewTargets | undefined>();
	let failure = $state('');
	let kind = $state<Kind>('tenant');
	let user = $state('');
	let reason = $state('');
	let minutes = $state(30);
	let mode = $state<'read' | 'write'>('read');
	let password = $state('');
	let busy = $state(false);
	const id = $props.id();

	$effect(() => {
		if (!open) return;
		targets = undefined;
		failure = '';
		password = '';
		reason = initialReason;
		mode = 'read';
		kind = userId ? 'user' : 'tenant';
		user = userId;
		call(api.GET('/view-sessions/targets', { params: { query: { tenantId } } }))
			.then((t) => {
				targets = t;
				minutes = Math.min(30, t.rules.maxMinutes);
				if (!user) user = t.users[0]?.id ?? '';
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const durations = $derived(
		[15, 30, 60, 240].filter((d) => d <= (targets?.rules.maxMinutes ?? 60))
	);
	const person = $derived(targets?.users.find((u: ViewTargets['users'][number]) => u.id === user));
	const personName = $derived(person ? person.displayName || person.username : '');
	const level = $derived<Level>(
		kind === 'user' ? 'me' : kind === 'provider' ? 'provider' : 'tenant'
	);
	const startLabel = $derived(
		kind === 'user'
			? m.vb06_dlg_start_user({ name: personName })
			: kind === 'provider'
				? m.vb06_dlg_start_provider()
				: m.vb06_dlg_start_tenant()
	);
	const colour = $derived(
		{ me: m.vb06_colour_green(), tenant: m.vb06_colour_indigo(), provider: m.vb06_colour_purple() }[
			level as 'me' | 'tenant' | 'provider'
		]
	);
	const operator = $derived(session.user?.displayName || session.user?.username || '');
	const canStart = $derived(
		!!targets &&
			!busy &&
			(!targets.rules.reasonRequired || reason.trim() !== '') &&
			(kind !== 'user' || !!user) &&
			(mode === 'read' || targets.writeConfirm === 'mfa' || password !== '')
	);

	function dur(d: number): string {
		return d < 60 ? m.vb06_minutes({ n: d }) : m.vb06_hours({ n: d / 60 });
	}

	async function start(e: SubmitEvent) {
		e.preventDefault();
		if (!canStart) return;
		busy = true;
		failure = '';
		try {
			await withStepUp(
				() =>
					call(
						api.POST('/view-sessions', {
							body: {
								kind,
								tenantId,
								userId: kind === 'user' ? user : undefined,
								reason: reason.trim(),
								minutes,
								mode,
								password: mode === 'write' && password ? password : undefined
							}
						})
					),
				m.vb06_dlg_stepup()
			);
			// The whole interface starts again in the view.
			window.location.assign('/');
		} catch (err) {
			failure = errorMessage(err);
			busy = false;
		}
	}

	const kinds: { k: Kind; icon: typeof Eye; level: Level }[] = [
		{ k: 'tenant', icon: Building2, level: 'tenant' },
		{ k: 'user', icon: UserRound, level: 'me' },
		{ k: 'provider', icon: Network, level: 'provider' }
	];
</script>

<Modal
	bind:open
	title={m.vb06_dlg_title({ name: tenantName })}
	description={m.vb06_dlg_text()}
	size="dialog"
	top
>
	{#snippet leading()}
		<span class="grid size-9 shrink-0 place-items-center rounded-lg bg-lv-server-bg text-lv-server">
			<Eye class="size-5" aria-hidden="true" />
		</span>
	{/snippet}
	{#if failure}<div class="mb-4"><Notice kind="error">{failure}</Notice></div>{/if}
	{#if !targets}
		{#if !failure}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<form id="{id}-form" class="flex flex-col gap-5" onsubmit={start} novalidate>
			<fieldset class="flex flex-col gap-2">
				<legend class="mb-2 text-sm font-semibold">{m.vb06_dlg_whom()}</legend>
				{#each kinds as x (x.k)}
					{@const disabled = x.k === 'provider' && !targets.provider}
					{@const on = kind === x.k}
					<label
						class="flex items-start gap-3 rounded-[10px] border p-3.5 {on
							? `border-2 ${LEVELS[x.level].frame} ${LEVELS[x.level].bg}`
							: 'border-line'} {disabled ? 'opacity-50' : 'cursor-pointer'}"
					>
						<input
							type="radio"
							name="{id}-kind"
							value={x.k}
							class="mt-1 size-4 accent-ink"
							bind:group={kind}
							{disabled}
						/>
						<span
							class="grid size-7 shrink-0 place-items-center rounded-lg text-white {LEVELS[x.level]
								.fill}"
						>
							<x.icon class="size-4" aria-hidden="true" />
						</span>
						<span class="flex min-w-0 flex-1 flex-col gap-0.5">
							<b class="text-sm">
								{x.k === 'tenant'
									? m.vb06_dlg_kind_tenant({ name: tenantName })
									: x.k === 'user'
										? m.vb06_dlg_kind_user()
										: m.vb06_dlg_kind_provider()}
							</b>
							<span class="text-[13px] text-ink-muted">
								{x.k === 'tenant'
									? m.vb06_dlg_kind_tenant_text()
									: x.k === 'user'
										? m.vb06_dlg_kind_user_text()
										: disabled
											? m.vb06_dlg_kind_provider_off()
											: m.vb06_dlg_kind_provider_text()}
							</span>
							{#if x.k === 'user' && on}
								<span class="mt-2 flex items-center gap-2">
									{#if person}
										<span
											class="grid size-6 shrink-0 place-items-center rounded-full bg-lv-me text-[10px] font-semibold text-white"
											aria-hidden="true"
										>
											{tenantInitials(personName)}
										</span>
									{/if}
									<select class="input" bind:value={user} aria-label={m.vb06_dlg_kind_user()}>
										{#each targets.users as u (u.id)}
											<option value={u.id}>
												{u.displayName || u.username} · {roleLabel(u.role)}
											</option>
										{:else}
											<option value="">{m.vb06_dlg_no_users()}</option>
										{/each}
									</select>
								</span>
							{/if}
						</span>
					</label>
				{/each}
			</fieldset>

			<div class="flex flex-col gap-1.5">
				<label for="{id}-reason" class="text-sm font-semibold">
					{m.vb06_dlg_reason()}{#if targets.rules.reasonRequired}<span class="text-danger-ink">
							*
						</span>{/if}
				</label>
				<textarea
					id="{id}-reason"
					class="input min-h-[58px]"
					maxlength="500"
					placeholder={m.vb06_dlg_reason_placeholder()}
					bind:value={reason}></textarea>
				<p class="text-xs text-ink-muted">
					{kind === 'user' && personName
						? m.vb06_dlg_reason_hint_user({ name: personName.split(' ')[0] ?? personName })
						: m.vb06_dlg_reason_hint()}
				</p>
			</div>

			<div class="grid gap-5 sm:grid-cols-[1fr_1.9fr]">
				<fieldset class="flex flex-col gap-2">
					<legend class="mb-2 text-sm font-semibold">{m.vb06_dlg_duration()}</legend>
					<div
						class="inline-flex gap-0.5 self-start rounded-[9px] border border-line bg-[#f1f3f7] p-[3px]"
					>
						{#each durations as d (d)}
							<button
								type="button"
								class="rounded-[7px] px-3.5 py-1.5 text-[13px] {minutes === d
									? 'bg-white font-semibold text-ink shadow-sm'
									: 'font-medium text-ink-muted'}"
								aria-pressed={minutes === d}
								onclick={() => (minutes = d)}
							>
								{dur(d)}
							</button>
						{/each}
					</div>
					<p class="text-xs text-ink-muted">{m.vb06_dlg_duration_hint()}</p>
				</fieldset>
				<fieldset class="flex flex-col gap-2">
					<legend class="mb-2 text-sm font-semibold">{m.vb06_dlg_mode()}</legend>
					<label
						class="flex cursor-pointer items-start gap-3 rounded-[10px] border p-3 {mode === 'read'
							? 'border-2 border-brand-blue bg-chip-info/40'
							: 'border-line'}"
					>
						<input
							type="radio"
							name="{id}-mode"
							value="read"
							class="mt-1 size-4 accent-brand-blue"
							bind:group={mode}
						/>
						<span class="flex flex-col gap-0.5">
							<b class="flex items-center gap-1.5 text-sm">
								<Eye class="size-4" aria-hidden="true" />{m.vb06_mode_read()}
							</b>
							<span class="text-[13px] text-ink-muted">{m.vb06_dlg_read_text()}</span>
						</span>
					</label>
					<label
						class="flex items-start gap-3 rounded-[10px] border p-3 {mode === 'write'
							? 'border-2 border-brand-blue bg-chip-info/40'
							: 'border-line'} {targets.rules.allowChanges ? 'cursor-pointer' : 'opacity-50'}"
					>
						<input
							type="radio"
							name="{id}-mode"
							value="write"
							class="mt-1 size-4 accent-brand-blue"
							bind:group={mode}
							disabled={!targets.rules.allowChanges}
						/>
						<span class="flex flex-col gap-0.5">
							<b class="flex items-center gap-1.5 text-sm">
								<Pencil class="size-4" aria-hidden="true" />{m.vb06_mode_write()}
							</b>
							<span class="text-[13px] text-ink-muted">
								{targets.rules.allowChanges
									? m.vb06_dlg_write_text({
											operator,
											target: kind === 'user' ? personName : tenantName
										})
									: m.vb06_dlg_write_off()}
							</span>
						</span>
					</label>
					{#if mode === 'write' && targets.writeConfirm === 'password'}
						<label class="flex flex-col gap-1.5 text-sm">
							<span class="font-medium">{m.vb06_dlg_password()}</span>
							<input
								type="password"
								class="input"
								autocomplete="current-password"
								bind:value={password}
							/>
						</label>
					{/if}
				</fieldset>
			</div>

			<fieldset class="flex flex-col gap-2">
				<legend class="mb-2 text-sm font-semibold">{m.vb06_dlg_who_told()}</legend>
				<div class="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm">
					{#if kind === 'user' && personName}
						<label class="flex items-center gap-2">
							<input
								type="checkbox"
								class="size-4 accent-brand-blue"
								checked={targets.rules.notifyUser}
								disabled
							/>
							{personName}
						</label>
					{/if}
					<label class="flex items-center gap-2">
						<input
							type="checkbox"
							class="size-4 accent-brand-blue"
							checked={targets.rules.notifyAdmins}
							disabled
						/>
						{m.vb06_dlg_admins_of({ name: tenantName })}
					</label>
					<span class="text-[13px] text-ink-muted">{m.vb06_dlg_rule_source()}</span>
				</div>
			</fieldset>

			<div class="flex items-center gap-4 rounded-[10px] border border-line bg-page p-3.5">
				<span
					class="flex h-[70px] w-32 shrink-0 flex-col overflow-hidden rounded-md border-[3px] bg-white {LEVELS[
						level
					].frame}"
					aria-hidden="true"
				>
					<span class="h-3 shrink-0 {LEVELS[level].fill}"></span>
					<span class="flex flex-1">
						<span class="w-6 bg-nav"></span><span class="flex-1 bg-[#eef1f6]"></span>
					</span>
				</span>
				<p class="text-[13px]">
					<b>{m.vb06_dlg_preview_title()}</b>
					{m.vb06_dlg_preview_text({ colour })}
				</p>
			</div>
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn inline-flex items-center gap-2 text-white {LEVELS[level].fill}"
			disabled={!canStart}
		>
			<Eye class="size-4" aria-hidden="true" />{startLabel}
		</button>
	{/snippet}
</Modal>
