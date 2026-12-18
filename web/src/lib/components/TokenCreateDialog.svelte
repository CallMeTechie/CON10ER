<script lang="ts">
	import { tick } from 'svelte';
	import { BookOpen, ExternalLink, Terminal } from '@lucide/svelte';
	import CopyButton from './CopyButton.svelte';
	import Field from './Field.svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import TokenPermissionPicker from './TokenPermissionPicker.svelte';
	import {
		api,
		call,
		errorMessage,
		type ApiTokenCreated,
		type CreateTokenRequest,
		type PermissionInfo
	} from '#lib/api/client.ts';
	import { groupPermissions, permissionLabel } from '#lib/access.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import {
		TOKEN_GUIDE,
		TOKEN_TEMPLATES,
		isReadPermission,
		ownerHas,
		templateMissing,
		templatePermissions,
		tokenTemplate,
		type TokenTemplateId
	} from '#lib/token-templates.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		title,
		description,
		create,
		allowed,
		service = false,
		ondone
	}: {
		open?: boolean;
		title: string;
		description?: string;
		create: (body: CreateTokenRequest) => Promise<ApiTokenCreated>;
		/** Rights of the owner; others are shown but cannot be chosen (undefined: unknown, all). */
		allowed?: string[];
		/** The token belongs to a service account (texts say so). */
		service?: boolean;
		ondone: () => void;
	} = $props();

	type Expiry = '30' | '90' | '365' | 'never' | 'custom';
	let name = $state('');
	let expiry = $state<Expiry>('90');
	let customDate = $state('');
	let template = $state<TokenTemplateId | undefined>();
	let custom = $state<string[]>([]);
	let catalog = $state<PermissionInfo[] | undefined>();
	let catalogFailure = $state('');
	let busy = $state(false);
	let failure = $state('');
	let created = $state<ApiTokenCreated | undefined>();
	let secretHeading: HTMLHeadingElement | undefined = $state();
	let picker: HTMLDivElement | undefined = $state();
	const id = $props.id();

	const minDate = new Date(Date.now() + 86_400_000).toISOString().slice(0, 10);
	const items = $derived(catalog ?? []);

	async function loadCatalog() {
		if (catalog) return;
		try {
			catalog = await call(api.GET('/permissions'));
		} catch (err) {
			catalogFailure = errorMessage(err);
		}
	}

	onOpen(
		() => open,
		() => {
			name = '';
			expiry = '90';
			customDate = '';
			template = undefined;
			custom = [];
			failure = '';
			created = undefined;
			void loadCatalog();
		}
	);

	function expiresAt(): string | undefined {
		if (expiry === 'never') return undefined;
		if (expiry === 'custom') {
			if (!customDate) return undefined;
			const d = new Date(`${customDate}T23:59:59`);
			return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
		}
		return new Date(Date.now() + Number(expiry) * 86_400_000).toISOString();
	}

	function formatDay(iso: string): string {
		return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
			day: '2-digit',
			month: '2-digit',
			year: 'numeric'
		}).format(new Date(iso));
	}

	const validity = $derived.by(() => {
		if (expiry === 'never') return m.tok06_valid_forever();
		const at = expiresAt();
		return at ? m.tok06_valid_until({ date: formatDay(at) }) : '';
	});

	/** The restriction sent to the server: undefined = all rights of the owner. */
	const permissions = $derived(
		template ? templatePermissions(tokenTemplate(template), items, allowed, custom) : []
	);

	const readCount = $derived(
		items.filter((p) => isReadPermission(p.name) && ownerHas(p.name, allowed)).length
	);

	const texts: Record<TokenTemplateId, { title: () => string; text: () => string }> = {
		all: {
			title: () => (service ? m.tok06_tpl_all_sa() : m.tok06_tpl_all()),
			text: () => (service ? m.tok06_tpl_all_sa_text() : m.tok06_tpl_all_text())
		},
		read: { title: m.tok06_tpl_read, text: () => m.tok06_tpl_read_text({ count: readCount }) },
		deploy: { title: m.tok06_tpl_deploy, text: m.tok06_tpl_deploy_text },
		proxy: { title: m.tok06_tpl_proxy, text: m.tok06_tpl_proxy_text },
		server: { title: m.tok06_tpl_server, text: m.tok06_tpl_server_text },
		ci: { title: m.tok06_tpl_ci, text: m.tok06_tpl_ci_text },
		custom: { title: m.tok06_tpl_custom, text: m.tok06_tpl_custom_text }
	};

	const summaries: Partial<Record<TokenTemplateId, () => string>> = {
		all: () => (service ? m.tok06_summary_all_sa() : m.tok06_summary_all()),
		read: m.tok06_summary_read,
		deploy: m.tok06_summary_deploy,
		proxy: m.tok06_summary_proxy,
		server: m.tok06_summary_server,
		ci: m.tok06_summary_ci
	};

	/** One line about what the token may do and how long. */
	const summary = $derived.by(() => {
		if (!template || (permissions && permissions.length === 0)) return m.tok06_summary_choose();
		let what = summaries[template]?.() ?? '';
		if (template === 'custom' && permissions) {
			// One right by name, more by area: "Stacks (2), Domains & GateControl (1)".
			const chosen = items.filter((p) => permissions.includes(p.name));
			what =
				chosen.length === 1
					? permissionLabel(chosen[0]!.name, chosen[0]!.description)
					: groupPermissions(chosen)
							.map((g) => m.tok06_summary_group({ group: g.label, count: g.items.length }))
							.join(', ');
		}
		return [m.tok06_summary({ what }), validity].filter(Boolean).join(' · ');
	});

	function choose(t: TokenTemplateId) {
		// Switching to a custom choice starts from the rights of the template chosen before.
		if (t === 'custom' && custom.length === 0 && template && template !== 'custom') {
			custom = templatePermissions(tokenTemplate(template), items, allowed) ?? [];
		}
		template = t;
		// Bring the list into view, with the "custom" card (last of the templates) above it.
		if (t === 'custom')
			void tick().then(() =>
				(picker?.previousElementSibling?.lastElementChild ?? picker)?.scrollIntoView({
					block: 'start'
				})
			);
	}

	const invalid = $derived(
		!name.trim() ||
			(expiry === 'custom' && !customDate) ||
			!template ||
			(permissions !== undefined && permissions.length === 0)
	);

	const origin = typeof location === 'undefined' ? '' : location.origin;
	const testCommand = `curl -H "Authorization: Bearer $(cat /root/.con10er-token)" ${origin}/api/v1/auth/me`;

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (invalid) return;
		busy = true;
		failure = '';
		try {
			created = await create({ name: name.trim(), expiresAt: expiresAt(), permissions });
			toasts.success(m.token_created({ name: created.token.name }));
			ondone();
			await tick();
			secretHeading?.focus();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const stepBadge =
		'grid size-6 shrink-0 place-items-center rounded-full bg-brand-blue text-xs font-bold text-white';
</script>

<Modal bind:open {title} description={created ? undefined : description} size="dialog">
	{#if created}
		<div class="flex flex-col gap-4">
			<h3 bind:this={secretHeading} tabindex="-1" class="font-semibold">
				{m.token_secret_heading({ name: created.token.name })}
			</h3>
			<Notice kind="warning" title={m.token_secret_once_title()}>{m.token_secret_once()}</Notice>
			<code
				class="rounded-md border border-line bg-page px-3 py-2.5 font-mono text-[13px] break-all select-all"
				aria-label={m.token_secret_label()}
			>
				{created.secret}
			</code>
			<div><CopyButton text={created.secret} label={m.token_copy()} /></div>
			<section
				class="flex flex-col gap-2.5 rounded-lg border border-line bg-page px-4 py-3.5"
				aria-labelledby="{id}-howto"
			>
				<h4 id="{id}-howto" class="flex items-center gap-2 text-sm font-semibold">
					<Terminal class="size-4 text-brand-blue" aria-hidden="true" />{m.tok06_howto_title()}
				</h4>
				<p class="text-[13px] leading-relaxed text-ink-muted">{m.tok06_howto_store()}</p>
				<pre
					class="overflow-x-auto rounded-md bg-term px-3 py-2.5 font-mono text-xs leading-relaxed whitespace-pre-wrap text-term-ink">{testCommand}</pre>
				<div class="flex flex-wrap items-center gap-x-4 gap-y-2">
					<CopyButton text={testCommand} label={m.tok06_howto_copy()} />
					<a
						href={handbookHref(TOKEN_GUIDE)}
						target="_blank"
						rel="noopener"
						class="inline-flex items-center gap-1.5 text-[13px] font-semibold text-brand-blue hover:underline"
					>
						<BookOpen class="size-4" aria-hidden="true" />{m.tok06_howto_guide()}
						<ExternalLink class="size-3.5" aria-hidden="true" />
						<span class="sr-only">({m.tok06_howto_guide_hint()})</span>
					</a>
				</div>
				<p class="text-xs text-ink-faint">
					{m.token_usage()}
					<code class="font-mono">Authorization: Bearer {created.token.prefix}…</code>
				</p>
			</section>
		</div>
	{:else}
		<form id="{id}-form" class="flex flex-col gap-6" onsubmit={submit} novalidate>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<section class="flex flex-col gap-4" aria-labelledby="{id}-s1">
				<h3 id="{id}-s1" class="flex items-center gap-2.5 text-[15px] font-semibold">
					<span class={stepBadge} aria-hidden="true">1</span>{m.tok06_step_basics()}
				</h3>
				<div class="grid gap-4 sm:grid-cols-2">
					<Field
						label={m.token_name()}
						hint={m.token_name_hint()}
						bind:value={name}
						maxlength={64}
						autocomplete="off"
						required
					/>
					<div class="flex flex-col gap-1.5">
						<label for="{id}-expiry" class="text-sm font-medium">{m.token_expiry()}</label>
						<select id="{id}-expiry" class="input" bind:value={expiry}>
							<option value="30">{m.token_expiry_days({ days: 30 })}</option>
							<option value="90">{m.token_expiry_days({ days: 90 })}</option>
							<option value="365">{m.token_expiry_days({ days: 365 })}</option>
							<option value="custom">{m.token_expiry_custom()}</option>
							<option value="never">{m.token_expiry_never()}</option>
						</select>
						{#if expiry === 'custom'}
							<label for="{id}-date" class="sr-only">{m.token_expiry_date()}</label>
							<input
								id="{id}-date"
								type="date"
								class="input"
								min={minDate}
								bind:value={customDate}
							/>
						{/if}
						{#if validity}<p class="text-xs text-ink-faint">{validity}</p>{/if}
					</div>
				</div>
				{#if expiry === 'never'}<Notice kind="warning">
						{m.token_expiry_never_warning()}
					</Notice>{/if}
			</section>

			<section class="flex flex-col gap-3" aria-labelledby="{id}-s2">
				<div>
					<h3 id="{id}-s2" class="flex items-center gap-2.5 text-[15px] font-semibold">
						<span class={stepBadge} aria-hidden="true">2</span>{m.tok06_step_scope()}
					</h3>
					<p class="mt-1 pl-[34px] text-[13px] text-ink-muted">
						{m.tok06_step_scope_hint()}
						<a
							href={handbookHref(TOKEN_GUIDE)}
							target="_blank"
							rel="noopener"
							class="font-medium text-brand-blue hover:underline"
						>
							{m.tok06_handbook_link()}
						</a>
					</p>
				</div>
				{#if catalogFailure}
					<Notice kind="error">{catalogFailure}</Notice>
				{:else if !catalog}
					<Spinner label={m.common_loading()} />
				{:else}
					<fieldset class="grid gap-2.5 sm:grid-cols-2">
						<legend class="sr-only">{m.tok06_templates()}</legend>
						{#each TOKEN_TEMPLATES as t (t.id)}
							{@const missing = templateMissing(t, items, allowed)}
							{@const off = missing.length > 0}
							<label
								class="flex items-start gap-3 rounded-lg border border-line px-3.5 py-3 transition-colors has-[:checked]:border-brand-blue has-[:checked]:bg-select has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-brand-blue/40 {off
									? 'cursor-not-allowed opacity-60'
									: 'cursor-pointer hover:border-line-strong'} {t.id === 'custom'
									? 'sm:col-span-2'
									: ''}"
							>
								<input
									type="radio"
									name="{id}-template"
									class="mt-0.5 size-4 shrink-0 accent-brand-blue"
									value={t.id}
									checked={template === t.id}
									disabled={off}
									onchange={() => choose(t.id)}
								/>
								<span class="flex min-w-0 flex-col gap-0.5">
									<span class="flex flex-wrap items-center gap-2 text-sm font-semibold">
										{texts[t.id].title()}
										{#if t.id === 'server'}
											<span
												class="rounded-full bg-chip-ok px-2 py-px text-[11px] font-semibold text-success-ink"
											>
												{m.tok06_recommended()}
											</span>
										{/if}
									</span>
									<span class="text-[13px] leading-snug text-ink-muted">{texts[t.id].text()}</span>
									{#if Array.isArray(t.permissions)}
										<span class="font-mono text-[11px] text-ink-faint">
											{t.permissions.join(' · ')}
										</span>
									{/if}
									{#if off}
										<span class="text-xs font-semibold text-warning-ink">
											{service
												? m.tok06_tpl_missing_sa({ perms: missing.join(', ') })
												: m.tok06_tpl_missing({ perms: missing.join(', ') })}
										</span>
									{/if}
								</span>
							</label>
						{/each}
					</fieldset>
					{#if template === 'all'}
						<Notice kind="warning">{m.tok06_tpl_all_warning()}</Notice>
					{:else if template === 'custom'}
						<div bind:this={picker}>
							<TokenPermissionPicker catalog={items} {allowed} {service} bind:value={custom} />
						</div>
					{/if}
				{/if}
			</section>
		</form>
	{/if}
	{#snippet footer()}
		{#if created}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
				{m.common_done()}
			</button>
		{:else}
			<p
				class="mr-auto min-w-0 basis-full text-[13px] sm:flex-1 {invalid
					? 'text-ink-faint'
					: 'font-medium text-ink'}"
				aria-live="polite"
			>
				{summary}
			</p>
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
				{m.common_cancel()}
			</button>
			<button type="submit" form="{id}-form" class="btn btn-primary" disabled={busy || invalid}>
				{m.token_create()}
			</button>
		{/if}
	{/snippet}
</Modal>
