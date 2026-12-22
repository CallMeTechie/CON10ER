<script lang="ts">
	import {
		Check,
		Ellipsis,
		Eye,
		Info,
		KeyRound,
		Lock,
		Plus,
		RefreshCw,
		Search,
		X
	} from '@lucide/svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import CopyButton from './CopyButton.svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import StackExpectedVars from './StackExpectedVars.svelte';
	import VaultKindIcon from './vault/VaultKindIcon.svelte';
	import {
		api,
		call,
		errorMessage,
		type StackOperation,
		type StackSecret
	} from '#lib/api/client.ts';
	import type { StackVariable, VarPlace } from '#lib/stackvars.ts';
	import { SECRET_NAME_RE } from '#lib/stacks.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { expiryBadge, hasUsername, kindLabel, type VaultEntry } from '#lib/vault.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import '#lib/vault.css';

	let {
		stackId,
		environmentId = '',
		canWrite,
		canReveal,
		expected = [],
		onswitchvar,
		onchanged,
		onstarted,
		highlight = ''
	}: {
		stackId: string;
		environmentId?: string;
		canWrite: boolean;
		canReveal: boolean;
		/** Variables of the Compose file without value whose value belongs in a secret. */
		expected?: StackVariable[];
		/** Move an expected variable to the .env tab. */
		onswitchvar?: (name: string, to: VarPlace) => void;
		/** Secrets changed: the stack's validation may change too. */
		onchanged?: () => void;
		/** A restart for new vault values started. */
		onstarted?: (op: StackOperation) => void;
		/** A secret the assistant just set (0.8.0): reloaded and highlighted. */
		highlight?: string;
	} = $props();

	$effect(() => {
		if (highlight) void load();
	});

	const canVault = $derived(session.can('vault:manage'));
	const canVaultRead = $derived(session.can('vault:read'));
	const canDeploy = $derived(!!environmentId && session.canEnv('stack:deploy', environmentId));

	/** Saves the values filled in the "expected by the Compose file" box. */
	async function saveExpected(values: { name: string; value: string }[]) {
		const saved: string[] = [];
		try {
			for (const { name, value } of values) {
				await call(
					api.PUT('/stacks/{stackId}/secrets/{name}', {
						params: { path: { stackId, name } },
						body: { value }
					})
				);
				saved.push(name);
			}
		} finally {
			if (saved.length) {
				toasts.success(m.v041_secrets_saved({ names: saved.join(', ') }));
				await load();
				onchanged?.();
			}
		}
	}

	let secrets = $state<StackSecret[] | undefined>();
	let failure = $state('');

	async function load() {
		try {
			secrets = await call(api.GET('/stacks/{stackId}/secrets', { params: { path: { stackId } } }));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void stackId;
		void load();
	});

	// Banner: vault values changed after the last deploy.
	let laterDismissed = $state(false);
	const renewed = $derived((secrets ?? []).filter((s) => s.needsRestart));
	const renewedServices = $derived([...new Set(renewed.flatMap((s) => s.services ?? []))].sort());
	let restarting = $state(false);

	async function restartNow() {
		restarting = true;
		try {
			const op = await call(
				api.POST('/stacks/{stackId}/actions/{action}', {
					params: { path: { stackId, action: 'recreate' } },
					body: renewedServices.length ? { services: renewedServices } : {}
				})
			);
			toasts.success(m.v050_ss_restart_started());
			onstarted?.(op);
			laterDismissed = true;
		} catch (err) {
			toasts.error(m.v050_ss_restart_failed(), errorMessage(err));
		} finally {
			restarting = false;
		}
	}

	// Editor (inline card): own value or reference to the vault.
	let editOpen = $state(false);
	let editName = $state('');
	let editFixed = $state(false);
	let source = $state<'own' | 'vault'>('own');
	let editValue = $state('');
	let multiline = $state(false);
	let showValue = $state(false);
	let pick = $state('');
	let initialPick = $state('');
	let field = $state<'username' | 'password' | 'value'>('value');
	let search = $state('');
	let editBusy = $state(false);
	let editFailure = $state('');
	let nameTouched = $state(false);
	let entries = $state<VaultEntry[] | undefined>();
	let editorEl = $state<HTMLElement | undefined>();

	const nameError = $derived(
		nameTouched && editName && !SECRET_NAME_RE.test(editName) ? m.secret_name_invalid() : undefined
	);
	const nameExists = $derived(!editFixed && !!secrets?.some((s) => s.name === editName));
	const picked = $derived(entries?.find((e) => e.id === pick));
	// The entry the secret used when the editor opened first, then the others by name.
	const pickList = $derived(
		(entries ?? [])
			.filter((e) => {
				const q = search.trim().toLowerCase();
				return (
					!q || [e.name, kindLabel(e.kind), ...e.targets].some((s) => s.toLowerCase().includes(q))
				);
			})
			.sort((a, b) => Number(b.id === initialPick) - Number(a.id === initialPick))
	);

	async function loadEntries() {
		if (entries || !canVaultRead) return;
		try {
			entries = (await call(api.GET('/vault'))).entries;
		} catch {
			entries = [];
		}
	}

	function openEdit(s?: StackSecret, to?: 'own' | 'vault') {
		editName = s?.name ?? '';
		editFixed = !!s;
		source = to ?? (s?.source === 'vault' ? 'vault' : 'own');
		pick = s?.vaultEntryId ?? '';
		initialPick = pick;
		field = s?.vaultField ?? 'value';
		editValue = '';
		multiline = false;
		showValue = false;
		search = '';
		editFailure = '';
		nameTouched = false;
		editOpen = true;
		if (canVault) void loadEntries();
		queueMicrotask(() => editorEl?.scrollIntoView({ behavior: 'smooth', block: 'nearest' }));
	}

	function choose(e: VaultEntry) {
		pick = e.id;
		field = hasUsername(e) ? (field === 'username' ? 'username' : 'password') : 'value';
	}

	async function saveSecret(ev: SubmitEvent) {
		ev.preventDefault();
		nameTouched = true;
		if (!SECRET_NAME_RE.test(editName)) return;
		editBusy = true;
		editFailure = '';
		try {
			const body =
				source === 'vault' ? { vaultEntryId: pick, vaultField: field } : { value: editValue };
			await call(
				api.PUT('/stacks/{stackId}/secrets/{name}', {
					params: { path: { stackId, name: editName } },
					body
				})
			);
			toasts.success(m.secret_saved({ name: editName }));
			editOpen = false;
			editValue = '';
			await load();
			onchanged?.();
		} catch (err) {
			editFailure = errorMessage(err);
		} finally {
			editBusy = false;
		}
	}

	// Delete
	let deleteTarget = $state('');
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);

	async function confirmDelete() {
		deleteBusy = true;
		try {
			await call(
				api.DELETE('/stacks/{stackId}/secrets/{name}', {
					params: { path: { stackId, name: deleteTarget } }
				})
			);
			toasts.success(m.secret_deleted({ name: deleteTarget }));
			deleteOpen = false;
			await load();
			onchanged?.();
		} catch (err) {
			toasts.error(m.secret_delete_failed({ name: deleteTarget }), errorMessage(err));
		} finally {
			deleteBusy = false;
		}
	}

	// Reveal (own values only)
	let revealOpen = $state(false);
	let revealName = $state('');
	let revealed = $state<string | undefined>();
	let revealBusy = $state(false);
	let revealFailure = $state('');

	function openReveal(name: string) {
		revealName = name;
		revealed = undefined;
		revealFailure = '';
		revealOpen = true;
	}

	async function reveal() {
		revealBusy = true;
		revealFailure = '';
		try {
			const v = await call(
				api.POST('/stacks/{stackId}/secrets/{name}/reveal', {
					params: { path: { stackId, name: revealName } }
				})
			);
			revealed = v.value;
		} catch (err) {
			revealFailure = errorMessage(err);
		} finally {
			revealBusy = false;
		}
	}

	// Move an own value into the vault.
	let moveOpen = $state(false);
	let moveSecret = $state<StackSecret | undefined>();
	let moveName = $state('');
	let moveAll = $state(true);
	let moveBusy = $state(false);
	let moveFailure = $state('');

	function openMove(s: StackSecret) {
		moveSecret = s;
		moveName = s.name
			.toLowerCase()
			.split('_')
			.map((w) => w.charAt(0).toUpperCase() + w.slice(1))
			.join(' ');
		moveAll = true;
		moveFailure = '';
		moveOpen = true;
	}

	async function move() {
		if (!moveSecret) return;
		moveBusy = true;
		moveFailure = '';
		try {
			const res = await call(
				api.POST('/stacks/{stackId}/secrets/{name}/move-to-vault', {
					params: { path: { stackId, name: moveSecret.name } },
					body: { entryName: moveName.trim(), includeSameValue: moveAll }
				})
			);
			toasts.success(m.v050_ss_moved({ name: res.entry.name, count: res.converted.length }));
			moveOpen = false;
			entries = undefined;
			await load();
		} catch (err) {
			moveFailure = errorMessage(err);
		} finally {
			moveBusy = false;
		}
	}

	function action(s: StackSecret): { label: string; run?: () => void; href?: string } | undefined {
		if (!canWrite) return undefined;
		if (s.source === 'vault') {
			if (
				canVault &&
				s.vaultEntryId &&
				(s.vaultStatus === 'expiring' || s.vaultStatus === 'expired')
			)
				return {
					label: m.v050_ss_rotate_in_vault(),
					href: `/settings/tenant/tresor/${s.vaultEntryId}?erneuern=1`
				};
			return { label: m.v050_ss_change(), run: () => openEdit(s) };
		}
		if (canVault && s.sameValueIn?.length)
			return { label: m.v050_ss_move(), run: () => openMove(s) };
		return { label: m.secret_replace(), run: () => openEdit(s) };
	}

	function menu(s: StackSecret): MenuEntry[] {
		const items: MenuEntry[] = [];
		if (s.source === 'own' && canReveal)
			items.push({ label: m.secret_reveal(), icon: Eye, onselect: () => openReveal(s.name) });
		if (s.source === 'vault' && s.vaultEntryId && canVaultRead)
			items.push({
				label: m.v050_ss_open_entry(),
				href: `/settings/tenant/tresor/${s.vaultEntryId}`
			});
		if (canWrite) {
			items.push({
				label: s.source === 'vault' ? m.v050_ss_change() : m.secret_replace(),
				onselect: () => openEdit(s)
			});
			if (s.source === 'own' && canVault)
				items.push({ label: m.v050_ss_move(), onselect: () => openMove(s) });
			items.push('separator', {
				label: m.common_delete(),
				danger: true,
				onselect: () => {
					deleteTarget = s.name;
					deleteOpen = true;
				}
			});
		}
		return items;
	}
</script>

<div class="flex flex-col gap-5">
	{#if renewed.length && !laterDismissed}
		<div class="vt-warnbox items-center">
			<RefreshCw class="size-[18px] shrink-0 text-[#b45309]" aria-hidden="true" />
			<span class="grow">
				<b>{m.v050_ss_banner_title({ names: renewed.map((s) => s.name).join(', ') })}</b>
				{m.v050_ss_banner_text()}
				{#if renewedServices.length}
					{m.v050_ss_banner_affected()}
					{#each renewedServices as svc, i (svc)}<b>{svc}</b>{i < renewedServices.length - 1
							? ', '
							: ''}{/each}.
				{/if}
			</span>
			<button
				type="button"
				class="btn btn-neutral btn-sm font-semibold"
				onclick={() => (laterDismissed = true)}
			>
				{m.v050_ss_later()}
			</button>
			{#if canDeploy}
				<button
					type="button"
					class="btn btn-sm bg-[#b45309] text-white hover:bg-[#92400e]"
					disabled={restarting}
					onclick={restartNow}
				>
					{m.v050_ss_restart_now()}
				</button>
			{/if}
		</div>
	{/if}

	<div class="flex flex-wrap items-end justify-between gap-4">
		<p class="max-w-[760px] text-[13px] leading-[1.6] text-ink-muted">
			{m.v050_ss_intro_1()}<b>{m.v050_ss_intro_own()}</b>{m.v050_ss_intro_2()}<b>
				{m.v050_ss_intro_vault()}
			</b>{m.v050_ss_intro_3()}
		</p>
		{#if canWrite}
			<button type="button" class="btn btn-primary h-[38px]" onclick={() => openEdit()}>
				<Plus class="size-4" aria-hidden="true" />{m.secret_add()}
			</button>
		{/if}
	</div>

	{#if failure}
		<Notice kind="error" title={m.secrets_load_failed()}>{failure}</Notice>
	{/if}

	<StackExpectedVars
		kind="secret"
		vars={expected}
		{canWrite}
		onswitch={(name, to) => onswitchvar?.(name, to)}
		onsave={saveExpected}
	/>

	<section class="card relative overflow-x-auto">
		{#if !secrets}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="vt-table min-w-[820px]">
				<caption class="sr-only">{m.secrets_table_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.col_name()}</th>
						<th scope="col">{m.v050_ss_col_source()}</th>
						<th scope="col">{m.v050_ss_col_status()}</th>
						<th scope="col">{m.v050_ss_col_changed()}</th>
						<th scope="col"><span class="sr-only">{m.col_actions()}</span></th>
					</tr>
				</thead>
				<tbody>
					{#each secrets as s (s.name)}
						{@const act = action(s)}
						{@const items = menu(s)}
						<tr
							class={highlight === s.name
								? 'bg-[#ecfdf3] shadow-[inset_3px_0_0_#16a34a]'
								: editOpen && editFixed && editName === s.name
									? 'bg-[#f4f7fc]'
									: ''}
							data-assistant-highlight={highlight === s.name || undefined}
						>
							<td>
								<span class="vt-mono flex items-center gap-2 text-[13px] font-semibold">
									<KeyRound class="size-3.5 text-[#98a2b3]" aria-hidden="true" />{s.name}
								</span>
							</td>
							<td>
								{#if s.source === 'vault'}
									<span class="flex items-center gap-2">
										{#if s.vaultEntryKind}<VaultKindIcon kind={s.vaultEntryKind} size={24} />{/if}
										<span class="flex flex-col gap-1">
											<span class="text-[13px]">
												{m.v050_ss_from_vault()}
												{#if s.vaultEntryName && canVaultRead}
													<a
														href="/settings/tenant/tresor/{s.vaultEntryId}"
														class="font-semibold text-brand-blue"
													>
														{s.vaultEntryName}
													</a>
												{:else}
													<b>{s.vaultEntryName ?? '?'}</b>
												{/if}
											</span>
											{#if s.vaultField && s.vaultField !== 'value'}
												<span class="text-xs text-[#6b7488]">
													{m.v050_ss_field({
														field:
															s.vaultField === 'username'
																? m.v050_ss_field_user()
																: m.v050_ss_field_password()
													})}
												</span>
											{/if}
										</span>
									</span>
								{:else}
									<span class="flex items-center gap-2">
										<span class="vt-kt vt-k-neutral size-6">
											<Lock class="size-[13px] text-ink-muted" aria-hidden="true" />
										</span>
										<span class="text-[13px]">{m.v050_ss_own()}</span>
									</span>
									{#if s.sameValueIn?.length}
										<span class="mt-1 block text-xs text-[#92400e]">
											{m.v050_ss_same({ stacks: s.sameValueIn.join(', ') })}
										</span>
									{/if}
								{/if}
							</td>
							<td>
								{#if s.needsRestart}
									<span class="flex flex-col items-start gap-1">
										<span class="vt-bd vt-b-info">{m.v050_ss_new_value()}</span>
										<span class="text-xs text-[#6b7488]">{m.v050_restart_needed()}</span>
									</span>
								{:else if s.source === 'vault' && (s.vaultStatus === 'expiring' || s.vaultStatus === 'expired')}
									<span class="vt-bd {s.vaultStatus === 'expired' ? 'vt-b-err' : 'vt-b-warn'}">
										{expiryBadge(s.vaultStatus, s.vaultDaysLeft)}
									</span>
								{:else}
									<span class="vt-st">
										<span class="vt-dot"></span>{s.source === 'vault'
											? m.v050_ss_current()
											: m.v050_ss_set()}
									</span>
								{/if}
							</td>
							<td class="whitespace-nowrap text-[#6b7488]">
								<time datetime={s.updatedAt} title={formatDateTime(s.updatedAt)}>
									{formatRelative(s.updatedAt)}
								</time>
							</td>
							<td class="text-right whitespace-nowrap">
								<span class="inline-flex items-center gap-1">
									{#if act?.href}
										<a class="btn btn-neutral btn-sm font-semibold" href={act.href}>{act.label}</a>
									{:else if act}
										<button
											type="button"
											class="btn btn-neutral btn-sm font-semibold"
											onclick={act.run}
										>
											{act.label}<span class="sr-only">: {s.name}</span>
										</button>
									{/if}
									{#if items.length}
										<Menu label={m.v050_more({ name: s.name })} {items}>
											{#snippet trigger()}<Ellipsis
													class="size-4 text-ink-muted"
													aria-hidden="true"
												/>{/snippet}
										</Menu>
									{/if}
								</span>
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="5" class="py-10 text-center text-ink-muted">{m.secrets_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</section>

	{#if editOpen}
		<div
			class="grid grid-cols-1 items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_360px]"
			bind:this={editorEl}
		>
			<form class="card flex flex-col gap-4 p-5" onsubmit={saveSecret} novalidate>
				<div class="flex items-center justify-between">
					<h2 class="font-display text-base font-bold">
						{#if editFixed}
							{m.v050_ss_edit_before()}<span class="vt-mono text-[15px]">
								{editName}
							</span>{m.v050_ss_edit_after()}
						{:else}
							{m.secret_add_title()}
						{/if}
					</h2>
					<button
						type="button"
						class="btn btn-ghost btn-sm px-1.5"
						aria-label={m.common_close()}
						onclick={() => (editOpen = false)}
					>
						<X class="size-4" aria-hidden="true" />
					</button>
				</div>
				{#if editFailure}<Notice kind="error">{editFailure}</Notice>{/if}
				{#if !editFixed}
					<div class="flex flex-col gap-1.5">
						<label for="ss-name" class="vt-lbl">{m.secret_field_name()}</label>
						<input
							id="ss-name"
							class="input font-mono"
							bind:value={editName}
							maxlength="128"
							autocomplete="off"
							spellcheck="false"
							aria-invalid={nameError ? 'true' : undefined}
							oninput={() => (nameTouched = true)}
						/>
						<span class="vt-hint {nameError ? 'text-danger-ink' : ''}">
							{nameError ?? (nameExists ? m.secret_name_exists() : m.secret_name_rule())}
						</span>
					</div>
				{/if}
				{#if canVault || source === 'vault'}
					<div class="flex flex-col gap-1.5">
						<span class="vt-lbl">{m.v050_ss_where()}</span>
						<span class="vt-seg self-start" role="group" aria-label={m.v050_ss_where()}>
							<button
								type="button"
								class="!px-3.5 !py-[7px]"
								aria-pressed={source === 'own'}
								onclick={() => (source = 'own')}
							>
								{m.v050_ss_own()}
							</button>
							<button
								type="button"
								class="!px-3.5 !py-[7px]"
								aria-pressed={source === 'vault'}
								disabled={!canVault}
								onclick={() => {
									source = 'vault';
									void loadEntries();
								}}
							>
								{m.v050_ss_from_vault_tab()}
							</button>
						</span>
					</div>
				{/if}
				{#if source === 'own'}
					<div class="flex flex-col gap-1.5">
						<label for="ss-value" class="vt-lbl">{m.secret_field_value()}</label>
						{#if multiline}
							<textarea
								id="ss-value"
								class="input h-36 resize-y py-2 font-mono text-[13px]"
								autocomplete="off"
								spellcheck="false"
								bind:value={editValue}></textarea>
						{:else}
							<input
								id="ss-value"
								class="input font-mono"
								type={showValue ? 'text' : 'password'}
								autocomplete="new-password"
								spellcheck="false"
								bind:value={editValue}
							/>
						{/if}
						<span class="vt-hint">{m.secret_value_hint()}</span>
						<div class="flex flex-wrap gap-x-5 gap-y-2 text-sm">
							{#if !multiline}
								<label class="flex items-center gap-2">
									<input
										type="checkbox"
										class="size-4 accent-brand-blue"
										bind:checked={showValue}
									/>
									{m.secret_show_input()}
								</label>
							{/if}
							<label class="flex items-center gap-2">
								<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={multiline} />
								{m.secret_multiline()}
							</label>
						</div>
					</div>
				{:else}
					<div class="flex flex-col gap-1.5">
						<span class="vt-lbl" id="ss-entry">{m.v050_ss_entry()}</span>
						<div
							class="card overflow-hidden border-brand-blue shadow-[0_8px_24px_rgba(16,24,40,.12)]"
						>
							<label class="flex items-center gap-2 border-b border-line px-3 py-2">
								<Search class="size-[15px] text-[#6b7488]" aria-hidden="true" />
								<span class="sr-only">{m.v050_ss_entry_search()}</span>
								<input
									class="grow border-0 bg-transparent text-[13px] outline-none"
									bind:value={search}
									placeholder={m.v050_ss_entry_search()}
								/>
								<span class="text-xs text-[#6b7488]">
									{m.v050_count({ count: entries?.length ?? 0 })}
								</span>
							</label>
							<div class="max-h-[260px] overflow-y-auto" role="listbox" aria-labelledby="ss-entry">
								{#if !entries}
									<div class="p-3"><Spinner label={m.common_loading()} /></div>
								{/if}
								{#each pickList as e (e.id)}
									{@const blocked = e.aiAccess === 'write'}
									<button
										type="button"
										role="option"
										aria-selected={pick === e.id}
										disabled={blocked}
										class="flex w-full items-center gap-2.5 px-3 py-[9px] text-left disabled:opacity-60 {pick ===
										e.id
											? 'bg-select'
											: 'hover:bg-[#f8fafc]'}"
										onclick={() => choose(e)}
									>
										<VaultKindIcon kind={e.kind} size={26} />
										<span class="flex grow flex-col">
											<b class="text-[13px]">{e.name}</b>
											<span class="text-xs text-[#6b7488]">
												{kindLabel(e.kind)} · {e.targets.length
													? e.targets.join(', ')
													: m.v050_targets_stacks_only()}
											</span>
										</span>
										{#if blocked}
											<span class="text-xs text-[#6b7488]">{m.v050_ss_ai_write_blocked()}</span>
										{:else if e.status === 'expiring' || e.status === 'expired'}
											<span class="text-xs text-[#6b7488]">
												{expiryBadge(e.status, e.daysLeft)}
											</span>
										{:else if pick === e.id}
											<Check class="size-4 text-brand-blue" strokeWidth={2.4} aria-hidden="true" />
										{/if}
									</button>
								{/each}
							</div>
							<div class="border-t border-line px-3 py-2 text-xs text-[#6b7488]">
								{m.v050_ss_not_there()}
								<a href="/settings/tenant/tresor/neu" class="font-semibold text-brand-blue">
									{m.v050_ss_new_entry()}
								</a>
							</div>
						</div>
					</div>
					{#if picked}
						<div class="grid grid-cols-1 gap-4 md:grid-cols-2">
							<div class="flex flex-col gap-1.5">
								<span class="vt-lbl" id="ss-field">{m.v050_ss_which_field()}</span>
								<div class="flex gap-1.5" role="radiogroup" aria-labelledby="ss-field">
									{#if hasUsername(picked)}
										{#each [['username', m.v050_ss_field_user()], ['password', m.v050_ss_field_password()]] as [f, label] (f)}
											<button
												type="button"
												role="radio"
												aria-checked={field === f}
												class="vt-opt flex-1 items-center !px-3 !py-2"
												onclick={() => (field = f as 'username' | 'password')}
											>
												<span class="vt-radio {field === f ? 'on' : ''} !mt-0"></span>
												<span class="text-[13px] {field === f ? 'font-bold' : ''}">{label}</span>
											</button>
										{/each}
									{:else}
										<span class="vt-opt sel flex-1 items-center !px-3 !py-2">
											<span class="vt-radio on !mt-0"></span>
											<span class="text-[13px] font-bold">{m.v050_ss_field_value()}</span>
										</span>
									{/if}
								</div>
							</div>
							<div class="flex flex-col gap-1.5">
								<span class="vt-lbl">{m.secret_field_value()}</span>
								<span
									class="flex h-10 items-center justify-between rounded-lg border border-line-strong bg-[#f8fafc] px-3"
								>
									<span class="vt-lock">
										<Lock class="size-3 text-brand-cyan" strokeWidth={2.2} aria-hidden="true" />
										{m.v050_value_set()}
									</span>
									<span class="text-xs text-[#6b7488]">
										{m.v050_ss_changed({ when: formatRelative(picked.valueChangedAt) })}
									</span>
								</span>
							</div>
						</div>
					{/if}
				{/if}
				<div class="flex justify-end gap-2">
					<button
						type="button"
						class="btn btn-neutral h-[38px] font-semibold"
						onclick={() => (editOpen = false)}
					>
						{m.common_cancel()}
					</button>
					<button
						type="submit"
						class="btn btn-primary h-[38px]"
						disabled={editBusy || !editName || !!nameError || (source === 'vault' && !pick)}
					>
						{m.common_save()}
					</button>
				</div>
			</form>
			<aside class="flex flex-col gap-4">
				<section class="card flex flex-col gap-2.5 px-[18px] py-4">
					<b class="text-[13px]">{m.v050_ss_aside_title()}</b>
					<ul class="list-disc pl-[18px] text-[13px] leading-[1.65] text-[#1f2937]">
						<li><b>{m.v050_ss_own()}</b>: {m.v050_ss_aside_own()}</li>
						<li><b>{m.v050_ss_aside_vault()}</b>: {m.v050_ss_aside_vault_text()}</li>
					</ul>
				</section>
				<section class="card flex flex-col gap-2.5 px-[18px] py-4">
					<b class="flex items-center gap-2 text-[13px]">
						<Info class="size-[15px] text-brand-blue" aria-hidden="true" />{m.v050_ss_good_title()}
					</b>
					<p class="vt-hint">{m.v050_ss_good_text()}</p>
				</section>
			</aside>
		</div>
	{/if}
</div>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.secret_delete_title({ name: deleteTarget })}
	description={m.secret_delete_description()}
	confirmLabel={m.common_delete()}
	danger
	busy={deleteBusy}
	onconfirm={confirmDelete}
/>

<Modal
	bind:open={moveOpen}
	title={m.v050_ss_move_title({ name: moveSecret?.name ?? '' })}
	description={m.v050_ss_move_text()}
>
	<div class="flex flex-col gap-4">
		{#if moveFailure}<Notice kind="error">{moveFailure}</Notice>{/if}
		<div class="flex flex-col gap-1.5">
			<label for="ss-move-name" class="vt-lbl">{m.v050_form_name()}</label>
			<input id="ss-move-name" class="input" bind:value={moveName} maxlength="100" />
		</div>
		{#if moveSecret?.sameValueIn?.length}
			<label class="flex items-start gap-2 text-sm">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={moveAll} />
				{m.v050_ss_move_all({ stacks: moveSecret.sameValueIn.join(', ') })}
			</label>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (moveOpen = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="button"
			class="btn btn-primary"
			disabled={moveBusy || !moveName.trim()}
			onclick={move}
		>
			{m.v050_ss_move()}
		</button>
	{/snippet}
</Modal>

<Modal
	bind:open={revealOpen}
	title={m.secret_reveal_title({ name: revealName })}
	onclose={() => (revealed = undefined)}
>
	<div class="flex flex-col gap-4">
		<Notice kind="warning">{m.secret_reveal_audited()}</Notice>
		{#if revealFailure}<Notice kind="error">{revealFailure}</Notice>{/if}
		{#if revealed !== undefined}
			<div class="flex flex-col gap-2">
				<span class="text-sm font-medium" id="secret-revealed-label">{m.secret_field_value()}</span>
				<pre
					class="max-h-60 overflow-auto rounded-lg border border-line bg-line-soft px-3 py-2 font-mono text-[13px] break-all whitespace-pre-wrap"
					aria-labelledby="secret-revealed-label">{revealed || m.secret_empty_value()}</pre>
				<div><CopyButton text={revealed} /></div>
			</div>
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (revealOpen = false)}>
			{m.common_close()}
		</button>
		{#if revealed === undefined}
			<button type="button" class="btn btn-primary" disabled={revealBusy} onclick={reveal}>
				<Eye class="size-4" aria-hidden="true" />{m.secret_reveal()}
			</button>
		{/if}
	{/snippet}
</Modal>
