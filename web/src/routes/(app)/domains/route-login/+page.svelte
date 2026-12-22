<script lang="ts">
	import { X } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import DomainsNav from '#lib/components/domains/DomainsNav.svelte';
	import LiveHelp from '#lib/components/tenants/LiveHelp.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { canAnywhere } from '#lib/git.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatDateTime, getLocale, m } from '#lib/i18n.ts';
	import { ingress, type RouteUser } from '#lib/ingress.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type { ProxyRoute, ProxyRouteInput } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Domains › Routen-Login (mock-RouteLogin, M30): per route no login, own route users or the
	 * sign-in through CON10ER (2FA, OIDC, groups); the route users of the tenant.
	 */
	type Method = 'none' | 'users' | 'con10er';
	type Group = { id: string; name: string };
	type Provider = components['schemas']['LoginProvider'];

	let routes = $state<ProxyRoute[]>([]);
	let users = $state<RouteUser[]>([]);
	let groups = $state<Group[]>([]);
	let providers = $state<Provider[]>([]);
	let loaded = $state(false);
	let failure = $state('');
	const canManage = $derived(canAnywhere('proxy:manage'));
	const edge = $derived(ingress.value?.mode === 'edge');
	const sessionHours = $derived(ingress.value?.edge.sessionHours ?? 12);
	const defaultRate = $derived(ingress.value?.edge.rateLimit ?? 100);

	useBreadcrumbs(() => [{ label: m.px_title(), href: '/domains' }, { label: m.rl_label() }]);

	let firstLoad = true;
	async function load() {
		try {
			const [r, u] = await Promise.all([
				call(api.GET('/proxy/routes')),
				call(api.GET('/edge/route-users')),
				ingress.load(true)
			]);
			routes = r.filter((x) => x.kind === 'http');
			users = u;
			if (firstLoad) {
				firstLoad = false;
				providers = await call(api.GET('/auth/providers')).catch(() => []);
				if (session.can('user:manage')) {
					groups = await call(api.GET('/groups'))
						.then((g) => g.map((x) => ({ id: x.id, name: x.name })))
						.catch(() => []);
				}
				const first =
					routes.find((x) => x.routeLogin && x.loginGroups?.length) ??
					routes.find((x) => x.routeLogin) ??
					routes[0];
				if (first && canManage) edit(first);
			}
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			loaded = true;
		}
	}
	usePolling(load, 15_000);

	// ---- editor of one route ----
	let editing = $state<ProxyRoute | undefined>();
	let method = $state<Method>('none');
	let chosen = $state<string[]>([]);
	let mfa = $state(false);
	let ipAllow = $state('');
	let rate = $state('');
	let busy = $state(false);

	function methodOf(r: ProxyRoute): Method {
		if (!r.routeLogin) return 'none';
		return r.loginMethod === 'users' ? 'users' : 'con10er';
	}

	function edit(r: ProxyRoute) {
		editing = r;
		method = methodOf(r);
		chosen = [...(r.loginGroups ?? [])];
		mfa = r.loginMfa ?? false;
		ipAllow = r.ipAllow.join(', ');
		rate = r.rateLimit ? String(r.rateLimit) : '';
	}

	function toInput(r: ProxyRoute): ProxyRouteInput {
		return {
			environmentId: r.environmentId,
			kind: r.kind,
			hostname: r.hostname,
			pathPrefix: r.pathPrefix || undefined,
			stripPrefix: r.pathPrefix ? r.stripPrefix : undefined,
			target: r.target,
			tls: r.tls,
			redirectHttps: r.redirectHttps,
			hsts: r.hsts,
			maxUploadMb: r.maxUploadMb,
			backendHttps: r.backendHttps,
			waf: r.waf,
			enabled: r.enabled,
			note: r.note,
			source: r.source,
			ipAllow: r.ipAllow
		};
	}

	async function saveRoute(e: SubmitEvent) {
		e.preventDefault();
		if (!editing || busy) return;
		busy = true;
		const body = toInput(editing);
		body.routeLogin = method !== 'none';
		if (method !== 'none') body.loginMethod = method;
		body.loginGroups = method === 'con10er' ? chosen : [];
		body.loginMfa = method === 'con10er' && mfa;
		body.ipAllow = ipAllow
			.split(/[\s,]+/)
			.map((s) => s.trim())
			.filter(Boolean);
		const n = rate.trim() === '' ? 0 : Number(rate);
		body.rateLimit = Number.isFinite(n) ? n : 0;
		try {
			const saved = await call(
				api.PUT('/proxy/routes/{routeId}', { params: { path: { routeId: editing.id } }, body })
			);
			toasts.success(m.rl_saved());
			routes = routes.map((x) => (x.id === saved.id ? saved : x));
			edit(saved);
		} catch (err) {
			toasts.error(m.rl_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const groupName = (id: string) => groups.find((g) => g.id === id)?.name ?? id;
	const signIn = $derived(
		[m.rl_local(), ...providers.map((p) => `${p.kind.toUpperCase()} (${p.name})`)].join(', ')
	);
	const routeLabel = (r: ProxyRoute) => r.hostname + (r.pathPrefix || '');
	const targetLabel = (r: ProxyRoute) =>
		r.target.kind === 'ui'
			? 'CON10ER'
			: `${r.target.project} · ${r.target.service}:${r.target.port}`;
	const usersOf = (r: ProxyRoute) => users.filter((u) => u.routes.some((x) => x.id === r.id));

	function kindText(r: ProxyRoute): string {
		const k = methodOf(r);
		return k === 'none' ? m.rl_none() : k === 'users' ? m.rl_users() : m.rl_con10er();
	}

	function whoText(r: ProxyRoute): string {
		switch (methodOf(r)) {
			case 'none':
				return m.rl_public();
			case 'users': {
				const list = usersOf(r).map((u) => u.username);
				return list.length ? list.join(', ') : m.rl_no_route_users();
			}
			default: {
				const g = (r.loginGroups ?? []).map(groupName);
				const who = g.length ? g.join(', ') : m.rl_groups_all();
				return r.loginMfa ? `${who} · ${m.rl_2fa()}` : who;
			}
		}
	}

	// ---- route users ----
	let userOpen = $state(false);
	let userEdit = $state<RouteUser | undefined>();
	let uName = $state('');
	let uNote = $state('');
	let uPassword = $state('');
	let uRoutes = $state<string[]>([]);
	let uValid = $state('');
	let uDisabled = $state(false);
	let deleteOpen = $state(false);

	function openUser(u?: RouteUser) {
		userEdit = u;
		uName = u?.username ?? '';
		uNote = u?.note ?? '';
		uPassword = '';
		uRoutes = u?.routes.map((r) => r.id) ?? (editing && method === 'users' ? [editing.id] : []);
		uValid = u?.validUntil ? u.validUntil.slice(0, 10) : '';
		uDisabled = u?.disabled ?? false;
		userOpen = true;
	}

	async function saveUser(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		const validUntil = uValid ? new Date(`${uValid}T23:59:59`).toISOString() : undefined;
		try {
			if (userEdit) {
				await call(
					api.PATCH('/edge/route-users/{userId}', {
						params: { path: { userId: userEdit.id } },
						body: {
							note: uNote,
							routeIds: uRoutes,
							password: uPassword || undefined,
							validUntil,
							unlimited: !uValid,
							disabled: uDisabled
						}
					})
				);
			} else {
				await call(
					api.POST('/edge/route-users', {
						body: {
							username: uName.trim().toLowerCase(),
							note: uNote,
							password: uPassword,
							routeIds: uRoutes,
							validUntil
						}
					})
				);
			}
			toasts.success(m.rl_user_saved());
			userOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.rl_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function deleteUser() {
		if (!userEdit) return;
		busy = true;
		try {
			await call(
				api.DELETE('/edge/route-users/{userId}', { params: { path: { userId: userEdit.id } } })
			);
			toasts.success(m.rl_deleted());
			deleteOpen = false;
			userOpen = false;
			await load();
		} catch (err) {
			toasts.error(m.rl_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	function lastText(u: RouteUser): string {
		if (!u.lastUsedAt) return m.rl_never();
		const min = Math.round((Date.now() - Date.parse(u.lastUsedAt)) / 60000);
		if (min < 60) return m.rl_ago_minutes({ n: Math.max(min, 1) });
		return formatDateTime(u.lastUsedAt);
	}

	function validText(u: RouteUser): string {
		if (u.disabled) return m.rl_disabled();
		if (!u.validUntil) return m.rl_unlimited();
		if (!u.active) return m.rl_expired();
		return new Date(u.validUntil).toLocaleDateString(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
			day: '2-digit',
			month: '2-digit',
			year: 'numeric'
		});
	}

	const cards = $derived([
		{ k: 'none' as Method, title: m.rl_none(), text: m.rl_none_text() },
		{ k: 'users' as Method, title: m.rl_users(), text: m.rl_users_text() },
		{ k: 'con10er' as Method, title: m.rl_con10er(), text: m.rl_con10er_text() }
	]);
</script>

<svelte:head><title>{m.rl_label()} · {m.px_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.px_title()} subtitle={m.rl_subtitle()} />
	<DomainsNav />

	<div class="grid items-start gap-4 @main-xl:grid-cols-[minmax(0,1fr)_300px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if failure}<Notice kind="error" title={m.edge_load_failed()}>{failure}</Notice>{/if}
			{#if ingress.value && !edge}<Notice kind="info">{m.rl_not_edge()}</Notice>{/if}

			{#if editing}
				<section
					aria-label={m.rl_edit_title()}
					class="flex flex-col rounded-xl border border-line-strong bg-card shadow-[0_12px_32px_rgba(16,24,40,.10)]"
				>
					<div
						class="flex items-start justify-between gap-3 border-b border-line px-5 pt-[18px] pb-3.5"
					>
						<div>
							<h2 class="font-display text-base font-bold">{m.rl_edit_title()}</h2>
							<p class="mt-1 text-[13px] text-ink-muted">
								<span class="font-mono text-[13px]">{routeLabel(editing)}</span> → {targetLabel(
									editing
								)}
								· {m.edge_mode_edge()}
							</p>
						</div>
						<button
							type="button"
							class="grid size-8 place-items-center rounded-lg border border-line bg-card"
							aria-label={m.rl_close()}
							onclick={() => (editing = undefined)}
						>
							<X class="size-4" aria-hidden="true" />
						</button>
					</div>
					<form id="route-login" class="flex flex-col gap-3 px-5 py-4" onsubmit={saveRoute}>
						<span class="text-[13px] font-semibold">{m.rl_label()}</span>
						<div role="radiogroup" aria-label={m.rl_label()} class="grid gap-2.5 md:grid-cols-3">
							{#each cards as c (c.k)}
								{@const on = method === c.k}
								<label
									class="flex cursor-pointer flex-col gap-2 rounded-[10px] {on
										? 'border-2 border-brand-blue bg-[#f4f7fc] p-[13px]'
										: 'border border-line p-3.5'}"
								>
									<span class="flex items-center gap-2.5">
										<input
											type="radio"
											name="login"
											class="m-0 accent-brand-blue"
											checked={on}
											onchange={() => (method = c.k)}
										/>
										<b class="text-sm">{c.title}</b>
									</span>
									<span class="text-[12.5px] leading-[1.5] text-ink-muted">{c.text}</span>
								</label>
							{/each}
						</div>
						{#if method === 'con10er'}
							<div
								class="grid grid-cols-[160px_minmax(0,1fr)] items-center gap-x-3 gap-y-2.5 pt-1 text-[13px]"
							>
								<span class="text-ink-muted">{m.rl_groups()}</span>
								<span
									class="flex min-h-9 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong bg-white px-2 py-1"
								>
									{#each chosen as g (g)}
										<span
											class="inline-flex items-center gap-1.5 rounded-md bg-[#eaf1fc] px-2 py-[3px] text-xs text-brand-blue"
										>
											{groupName(g)}
											<button
												type="button"
												aria-label={m.rl_remove_group({ name: groupName(g) })}
												onclick={() => (chosen = chosen.filter((x) => x !== g))}
											>
												×
											</button>
										</span>
									{/each}
									{#if groups.some((g) => !chosen.includes(g.id))}
										<select
											class="min-w-0 flex-1 border-0 bg-transparent text-xs text-ink-muted outline-none"
											aria-label={m.rl_groups_add()}
											value=""
											onchange={(e) => {
												const v = (e.currentTarget as HTMLSelectElement).value;
												if (v) chosen = [...chosen, v];
												(e.currentTarget as HTMLSelectElement).value = '';
											}}
										>
											<option value="">{chosen.length ? '' : m.rl_groups_all()}</option>
											{#each groups.filter((g) => !chosen.includes(g.id)) as g (g.id)}
												<option value={g.id}>{g.name}</option>
											{/each}
										</select>
									{:else if !chosen.length}
										<span class="text-xs text-ink-muted">{m.rl_groups_all()}</span>
									{/if}
								</span>
								<span class="text-ink-muted">{m.rl_mfa()}</span>
								<span class="flex items-center gap-2.5">
									<button
										type="button"
										role="switch"
										aria-checked={mfa}
										aria-label={m.rl_mfa()}
										class="relative inline-block h-[22px] w-10 flex-none rounded-full {mfa
											? 'bg-brand-blue'
											: 'bg-line-strong'}"
										onclick={() => (mfa = !mfa)}
									>
										<span
											class="absolute top-[3px] size-4 rounded-full bg-white transition-all {mfa
												? 'left-[21px]'
												: 'left-[3px]'}"
										></span>
									</button>
									{m.rl_mfa_text()}
								</span>
								<span class="text-ink-muted">{m.rl_session()}</span>
								<span>{m.rl_hours({ n: sessionHours })}</span>
								<span class="text-ink-muted">{m.rl_signin()}</span>
								<span>
									{signIn}
									{#if providers.length}
										<span
											class="ml-0.5 inline-flex items-center rounded bg-[#eef2ff] px-[7px] py-0.5 text-[10.5px] font-bold tracking-[.05em] text-[#3730a3]"
										>
											PRO
										</span>
									{/if}
								</span>
							</div>
						{:else if method === 'users'}
							<div class="grid grid-cols-[160px_minmax(0,1fr)] items-center gap-3 pt-1 text-[13px]">
								<span class="text-ink-muted">{m.rl_route_users()}</span>
								<span>
									{usersOf(editing)
										.map((u) => u.username)
										.join(', ') || m.rl_no_route_users()}
								</span>
								<span class="text-ink-muted">{m.rl_session()}</span>
								<span>{m.rl_hours({ n: sessionHours })}</span>
							</div>
						{/if}
						<div class="grid gap-3 border-t border-line-soft pt-1.5 md:grid-cols-2">
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">{m.rl_ip()}</span>
								<input
									class="input h-10 font-mono text-[13px]"
									bind:value={ipAllow}
									placeholder="198.51.100.0/24"
									autocomplete="off"
								/>
							</label>
							<label class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold text-ink-muted">{m.rl_rate()}</span>
								<input
									class="input h-10"
									inputmode="numeric"
									bind:value={rate}
									placeholder={defaultRate > 0
										? m.rl_rate_default({ n: defaultRate })
										: m.rel040_rate_default_off()}
									autocomplete="off"
								/>
							</label>
						</div>
					</form>
					<div
						class="flex justify-end gap-2 rounded-b-xl border-t border-line bg-[#f8fafc] px-5 py-3.5"
					>
						<button type="button" class="btn btn-neutral" onclick={() => (editing = undefined)}>
							{m.rl_cancel()}
						</button>
						<button
							type="submit"
							form="route-login"
							class="btn btn-primary"
							disabled={busy || !canManage}
						>
							{m.rl_save()}
						</button>
					</div>
				</section>
			{/if}

			<section class="card overflow-hidden">
				<div class="border-b border-line px-[18px] py-3.5">
					<h2 class="font-display text-base font-bold">{m.rl_table_title()}</h2>
					<p class="mt-1 text-[13px] text-ink-muted">{m.rl_table_text()}</p>
				</div>
				{#if !loaded}
					<div class="p-6"><Spinner label={m.common_loading()} /></div>
				{:else if !routes.length}
					<p class="px-[18px] py-4 text-sm text-ink-muted">{m.rl_empty()}</p>
				{:else}
					<div class="overflow-x-auto">
						<table class="data-table w-full">
							<caption class="sr-only">{m.rl_table_title()}</caption>
							<thead>
								<tr>
									<th scope="col" class="w-[34%]">{m.rl_col_route()}</th>
									<th scope="col" class="w-[28%]">{m.rl_col_kind()}</th>
									<th scope="col" class="w-[38%]">{m.rl_col_who()}</th>
								</tr>
							</thead>
							<tbody>
								{#each routes as r (r.id)}
									<tr class={editing?.id === r.id ? 'bg-[#f4f7fc]' : ''}>
										<th
											scope="row"
											class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
										>
											{#if canManage}
												<button
													type="button"
													class="font-mono text-xs text-ink hover:text-brand-blue"
													onclick={() => edit(r)}
												>
													{routeLabel(r)}
												</button>
											{:else}
												<span class="font-mono text-xs">{routeLabel(r)}</span>
											{/if}
										</th>
										<td class="text-[13px]">{kindText(r)}</td>
										<td class="text-xs text-ink-muted">{whoText(r)}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
			</section>

			<section class="card overflow-hidden">
				<div class="flex items-center justify-between gap-3 border-b border-line px-[18px] py-3.5">
					<div>
						<h2 class="font-display text-base font-bold">{m.rl_users_title()}</h2>
						<p class="mt-1 text-[13px] text-ink-muted">{m.rl_users_sub()}</p>
					</div>
					{#if canManage}
						<button
							type="button"
							class="btn btn-secondary text-brand-blue"
							onclick={() => openUser()}
						>
							{m.rl_add_user()}
						</button>
					{/if}
				</div>
				{#if !users.length}
					<p class="px-[18px] py-4 text-sm text-ink-muted">{m.rl_no_users()}</p>
				{:else}
					<div class="overflow-x-auto">
						<table class="data-table w-full">
							<caption class="sr-only">{m.rl_users_title()}</caption>
							<thead>
								<tr>
									<th scope="col" class="w-[32%]">{m.rl_col_user()}</th>
									<th scope="col" class="w-[14%]">{m.rl_col_routes()}</th>
									<th scope="col" class="w-[18%]">{m.rl_col_last()}</th>
									<th scope="col" class="w-[18%]">{m.rl_col_valid()}</th>
									<th scope="col" class="w-[18%]"><span class="sr-only">{m.rl_change()}</span></th>
								</tr>
							</thead>
							<tbody>
								{#each users as u (u.id)}
									<tr>
										<th
											scope="row"
											class="border-b border-line-soft text-sm font-normal tracking-normal normal-case"
										>
											<span class="flex flex-col">
												<b class="text-[13px]">{u.username}</b>
												{#if u.note}<span class="text-xs text-ink-muted">{u.note}</span>{/if}
											</span>
										</th>
										<td class="text-xs">
											{u.routes.map((r) => r.hostname.split('.')[0]).join(', ')}
										</td>
										<td class="text-xs text-ink-muted">{lastText(u)}</td>
										<td class="text-xs">{validText(u)}</td>
										<td class="text-right">
											{#if canManage}
												<button
													type="button"
													class="text-[13px] font-semibold text-brand-blue"
													onclick={() => openUser(u)}
												>
													{m.rl_change()}
												</button>
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
			</section>
		</div>

		<LiveHelp
			text={m.rl_help_text()}
			bullets={meCloud() ? [m.rl_help_b1()] : [m.rl_help_b1(), m.rl_help_b2()]}
			handbook="domains/routen-login"
			handbookLabel={m.rl_help_link()}
			question={m.rl_ai_q()}
			answer={m.rl_ai_a()}
			prompt={m.rl_ai_q()}
		/>
	</div>
</div>

<Modal bind:open={userOpen} title={userEdit ? m.rl_dlg_edit() : m.rl_dlg_new()} size="form">
	<form id="route-user" class="flex flex-col gap-3" onsubmit={saveUser}>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.rl_f_name()}
			<input
				class="input font-mono"
				bind:value={uName}
				disabled={!!userEdit}
				required
				pattern="[a-z0-9][a-z0-9._\-]{'{'}1,63{'}'}"
				autocomplete="off"
			/>
		</label>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.rl_f_note()}
			<input class="input" bind:value={uNote} maxlength="200" autocomplete="off" />
		</label>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.rl_f_password()}
			<input
				class="input"
				type="password"
				bind:value={uPassword}
				required={!userEdit}
				minlength="12"
				autocomplete="new-password"
			/>
			{#if userEdit}<span class="text-xs font-normal text-ink-muted">
					{m.rl_f_password_keep()}
				</span>{/if}
		</label>
		<fieldset class="flex flex-col gap-1.5 text-sm">
			<legend class="mb-1 font-medium">{m.rl_f_routes()}</legend>
			{#each routes as r (r.id)}
				<label class="flex items-center gap-2">
					<input
						type="checkbox"
						class="accent-brand-blue"
						checked={uRoutes.includes(r.id)}
						onchange={(e) =>
							(uRoutes = (e.currentTarget as HTMLInputElement).checked
								? [...uRoutes, r.id]
								: uRoutes.filter((x) => x !== r.id))}
					/>
					<span class="font-mono text-xs">{routeLabel(r)}</span>
				</label>
			{/each}
		</fieldset>
		<label class="flex flex-col gap-1 text-sm font-medium">
			{m.rl_f_valid()}
			<input class="input" type="date" bind:value={uValid} />
		</label>
		{#if userEdit}
			<label class="flex items-center gap-2 text-sm">
				<input
					type="checkbox"
					class="accent-brand-blue"
					bind:checked={uDisabled}
				/>{m.rl_f_disabled()}
			</label>
		{/if}
	</form>
	{#snippet footer()}
		{#if userEdit}
			<button type="button" class="btn btn-danger mr-auto" onclick={() => (deleteOpen = true)}>
				{m.rl_delete()}
			</button>
		{/if}
		<button type="button" class="btn btn-ghost" onclick={() => (userOpen = false)}>
			{m.rl_cancel()}
		</button>
		<button
			type="submit"
			form="route-user"
			class="btn btn-primary"
			disabled={busy || !uRoutes.length}
		>
			{m.rl_save()}
		</button>
	{/snippet}
</Modal>

<ConfirmDialog
	bind:open={deleteOpen}
	title={m.rl_delete_confirm({ name: userEdit?.username ?? '' })}
	description={m.rl_delete_text()}
	confirmLabel={m.rl_delete()}
	danger
	{busy}
	onconfirm={deleteUser}
/>
