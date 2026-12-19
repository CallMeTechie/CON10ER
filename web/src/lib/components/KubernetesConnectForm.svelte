<script lang="ts">
	import { IGNORE_MANAGERS, secretField } from '#lib/autofill.ts';
	/**
	 * Connection form for Kubernetes clusters (M22): API server URL, CA and service account
	 * token, or an uploaded kubeconfig with its context; scope all namespaces or a list.
	 */
	import { Upload, X } from '@lucide/svelte';
	import HelpButton from './HelpButton.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { validNamespace, type KubeConnection, type KubeContext } from '#lib/kubernetes.ts';
	import { formatDay, shortFingerprint } from '#lib/runtimes.ts';
	import { m } from '#lib/i18n.ts';

	let {
		auth = $bindable('token'),
		server = $bindable(''),
		ca = $bindable(''),
		token = $bindable(''),
		kubeconfig = $bindable(''),
		context = $bindable(''),
		scope = $bindable('namespaces'),
		namespaces = $bindable([]),
		caFingerprint,
		caExpiresAt
	}: {
		auth?: 'kubeconfig' | 'token';
		server?: string;
		ca?: string;
		token?: string;
		kubeconfig?: string;
		context?: string;
		scope?: 'all' | 'namespaces';
		namespaces?: string[];
		/** From the last connection test. */
		caFingerprint?: string;
		caExpiresAt?: string;
	} = $props();

	const uid = $props.id();
	const segBase = 'h-8 rounded-[7px] px-3.5 text-[13px]';
	const segOn = 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]';
	const segOff = 'font-medium text-ink-muted';

	let nsInput = $state('');
	let nsError = $state('');
	let nsLoading = $state(false);
	let available = $state<string[]>([]);
	let contexts = $state<KubeContext[]>([]);
	let kcMessage = $state('');
	let kcFile: HTMLInputElement | undefined = $state();

	/** The connection as the API expects it. */
	export function connection(): KubeConnection {
		const base: KubeConnection =
			auth === 'kubeconfig'
				? { auth, kubeconfig: kubeconfig.trim(), ...(context ? { context } : {}) }
				: { auth, server: server.trim(), ca: ca.trim(), token: token.trim() };
		commitNamespace();
		return { ...base, namespaces: scope === 'all' ? [] : namespaces };
	}

	/** Whether the fields are filled enough for a test. */
	export function ready(): boolean {
		const creds =
			auth === 'kubeconfig'
				? kubeconfig.trim() !== ''
				: server.trim() !== '' && token.trim() !== '';
		return creds && (scope === 'all' || namespaces.length > 0 || nsInput.trim() !== '');
	}

	function commitNamespace(): boolean {
		const v = nsInput.trim().replace(/,$/, '');
		if (!v) return true;
		if (!validNamespace(v)) {
			nsError = m.k8s_ns_invalid({ name: v });
			return false;
		}
		if (!namespaces.includes(v)) namespaces = [...namespaces, v];
		nsInput = '';
		nsError = '';
		return true;
	}

	function onNsKey(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',' || e.key === ' ') {
			e.preventDefault();
			commitNamespace();
		} else if (e.key === 'Backspace' && !nsInput && namespaces.length) {
			namespaces = namespaces.slice(0, -1);
		}
	}

	async function fetchNamespaces() {
		nsLoading = true;
		nsError = '';
		try {
			const conn = connection();
			const r = await call(
				api.POST('/kubernetes-namespace-lists', { body: { ...conn, namespaces: [] } })
			);
			if (r.ok) {
				available = r.namespaces.filter((n) => !namespaces.includes(n));
				if (!available.length) nsError = m.k8s_ns_none_more();
			} else nsError = r.message ?? '';
		} catch (err) {
			nsError = errorMessage(err);
		} finally {
			nsLoading = false;
		}
	}

	async function inspectKubeconfig() {
		kcMessage = '';
		contexts = [];
		if (!kubeconfig.trim()) return;
		try {
			const r = await call(api.POST('/kubernetes-kubeconfig-contexts', { body: { kubeconfig } }));
			contexts = r.contexts;
			kcMessage = r.message ?? '';
			if (!contexts.some((c) => c.name === context)) {
				context = (contexts.find((c) => c.current) ?? contexts[0])?.name ?? '';
			}
		} catch (err) {
			kcMessage = errorMessage(err);
		}
	}

	async function loadKubeconfig(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const f = input.files?.[0];
		input.value = '';
		if (!f || f.size > 256 * 1024) return;
		kubeconfig = await f.text();
		await inspectKubeconfig();
	}
</script>

<div class="flex items-center gap-2">
	<div
		role="radiogroup"
		aria-label={m.rt_k8s_auth()}
		class="inline-flex gap-0.5 self-start rounded-[9px] bg-[#f1f3f7] p-[3px]"
	>
		<button
			type="button"
			role="radio"
			aria-checked={auth === 'kubeconfig'}
			class="{segBase} {auth === 'kubeconfig' ? segOn : segOff}"
			onclick={() => (auth = 'kubeconfig')}
		>
			{m.rt_k8s_auth_kubeconfig()}
		</button>
		<button
			type="button"
			role="radio"
			aria-checked={auth === 'token'}
			class="{segBase} {auth === 'token' ? segOn : segOff}"
			onclick={() => (auth = 'token')}
		>
			{m.rt_k8s_auth_token()}
		</button>
	</div>
	<HelpButton id="hosts.add.k8s.auth" label={m.rt_k8s_auth()} />
</div>
{#if auth === 'kubeconfig'}
	<div class="flex flex-col gap-1.5">
		<div class="flex items-center justify-between gap-2">
			<span class="flex items-center gap-1.5">
				<label for="{uid}-kc" class="text-xs font-semibold text-ink-muted">Kubeconfig</label>
				<HelpButton id="hosts.add.k8s.kubeconfig" label="Kubeconfig" />
			</span>
			<button
				type="button"
				class="inline-flex items-center gap-1 text-xs font-semibold text-brand-blue hover:underline"
				onclick={() => kcFile?.click()}
			>
				<Upload class="size-3" aria-hidden="true" />{m.k8s_kubeconfig_file()}
			</button>
			<input
				bind:this={kcFile}
				type="file"
				class="hidden"
				accept=".yaml,.yml,.conf,.config,text/plain"
				onchange={loadKubeconfig}
				tabindex="-1"
				aria-hidden="true"
			/>
		</div>
		<textarea
			id="{uid}-kc"
			rows="6"
			class="input pem resize-none py-2.5 font-mono text-xs leading-[1.6]"
			spellcheck="false"
			placeholder="apiVersion: v1&#10;kind: Config&#10;clusters: …"
			bind:value={kubeconfig}
			onblur={inspectKubeconfig}></textarea>
		<span class="text-xs text-ink-muted">{m.k8s_kubeconfig_hint()}</span>
		{#if kcMessage}<span class="text-xs text-danger-ink">{kcMessage}</span>{/if}
	</div>
	{#if contexts.length}
		<div class="flex flex-col gap-1.5">
			<label for="{uid}-ctx" class="text-xs font-semibold text-ink-muted">{m.k8s_context()}</label>
			<select id="{uid}-ctx" class="input h-10" bind:value={context}>
				{#each contexts as c (c.name)}
					<option value={c.name}>
						{c.name} · {c.server}{c.current ? ` (${m.k8s_context_current()})` : ''}
					</option>
				{/each}
			</select>
		</div>
	{/if}
{:else}
	<div class="flex flex-col gap-1.5">
		<span class="flex items-center gap-1.5">
			<label for="{uid}-srv" class="text-xs font-semibold text-ink-muted">
				{m.rt_k8s_server()}
			</label>
			<HelpButton id="hosts.add.k8s.server" label={m.rt_k8s_server()} />
		</span>
		<input
			id="{uid}-srv"
			class="input h-10 font-mono text-[13px]"
			bind:value={server}
			placeholder="https://k8s.example.de:6443"
			autocomplete="off"
			{...IGNORE_MANAGERS}
			spellcheck="false"
		/>
	</div>
	<div class="flex flex-col gap-1.5">
		<span class="flex items-center gap-1.5">
			<label for="{uid}-ca" class="text-xs font-semibold text-ink-muted">{m.rt_k8s_ca()}</label>
			<HelpButton id="hosts.add.k8s.ca" label={m.rt_k8s_ca()} />
		</span>
		<textarea
			id="{uid}-ca"
			rows="3"
			wrap="off"
			class="input pem resize-none py-2.5 font-mono text-xs leading-[1.6]"
			onblur={(e) => e.currentTarget.scrollTo(0, 0)}
			spellcheck="false"
			placeholder="-----BEGIN CERTIFICATE-----"
			bind:value={ca}></textarea>
		{#if caFingerprint}
			<span class="text-xs text-ink-muted">
				{[
					m.k8s_ca_fingerprint({ fp: shortFingerprint(caFingerprint) }),
					caExpiresAt ? m.rt_tcp_valid_until({ date: formatDay(caExpiresAt) }) : ''
				]
					.filter(Boolean)
					.join(' · ')}
			</span>
		{:else}
			<span class="text-xs text-ink-muted">{m.k8s_ca_hint()}</span>
		{/if}
	</div>
	<div class="flex flex-col gap-1.5">
		<span class="flex items-center gap-1.5">
			<label for="{uid}-tok" class="text-xs font-semibold text-ink-muted">{m.rt_k8s_token()}</label>
			<HelpButton id="hosts.add.k8s.token" label={m.rt_k8s_token()} />
		</span>
		<input
			id="{uid}-tok"
			class="input h-10 font-mono"
			bind:value={token}
			placeholder={m.k8s_token_placeholder()}
			{...secretField('k8s-token')}
		/>
		<span class="text-xs text-ink-muted">{m.rt_tcp_key_hint()}</span>
	</div>
{/if}
<fieldset class="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
	<legend class="mb-2 flex items-center gap-1.5 p-0 text-xs font-semibold text-ink-muted">
		{m.rt_k8s_scope()}
		<HelpButton id="hosts.add.k8s.scope" label={m.rt_k8s_scope()} />
	</legend>
	<label class="flex items-center gap-2.5 text-[13px]">
		<input type="radio" bind:group={scope} value="all" class="accent-brand-blue" />
		{m.rt_k8s_scope_all()}
		<span class="text-ink-muted">{m.rt_k8s_scope_all_hint()}</span>
	</label>
	<label class="flex items-center gap-2.5 text-[13px]">
		<input type="radio" bind:group={scope} value="namespaces" class="accent-brand-blue" />
		<b>{m.rt_k8s_scope_ns()}</b>
	</label>
	{#if scope === 'namespaces'}
		<div
			class="ml-6 flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px] focus-within:outline-2 focus-within:outline-brand-blue"
		>
			{#each namespaces as ns (ns)}
				<span
					class="inline-flex items-center gap-1 rounded-md bg-[#EEF2FF] px-2 py-1 font-mono text-xs text-[#3730A3]"
				>
					{ns}
					<button
						type="button"
						class="text-[#3730A3]/70 hover:text-[#3730A3]"
						aria-label={m.k8s_ns_remove({ name: ns })}
						onclick={() => (namespaces = namespaces.filter((n) => n !== ns))}
					>
						<X class="size-3" aria-hidden="true" />
					</button>
				</span>
			{/each}
			<input
				class="h-7 w-16 min-w-0 flex-1 border-0 bg-transparent font-mono text-xs outline-none"
				aria-label={m.k8s_ns_add()}
				placeholder={namespaces.length ? '' : m.k8s_ns_placeholder()}
				bind:value={nsInput}
				onkeydown={onNsKey}
				onblur={commitNamespace}
				autocomplete="off"
				{...IGNORE_MANAGERS}
				spellcheck="false"
			/>
			<button
				type="button"
				class="ml-auto h-7 shrink-0 rounded-md border border-line-strong bg-card px-2.5 text-xs font-medium text-ink hover:bg-page disabled:opacity-60"
				disabled={nsLoading ||
					(auth === 'kubeconfig' ? !kubeconfig.trim() : !server.trim() || !token.trim())}
				onclick={fetchNamespaces}
			>
				{nsLoading ? m.k8s_ns_fetching() : m.k8s_ns_fetch()}
			</button>
		</div>
		{#if nsError}<span class="ml-6 text-xs text-danger-ink">{nsError}</span>{/if}
		{#if available.length}
			<div class="ml-6 flex flex-wrap items-center gap-1.5 text-xs">
				<span class="text-ink-muted">{m.k8s_ns_available()}</span>
				{#each available as ns (ns)}
					<button
						type="button"
						class="rounded-md border border-line bg-card px-2 py-0.5 font-mono text-xs hover:border-brand-blue"
						onclick={() => {
							namespaces = [...namespaces, ns];
							available = available.filter((n) => n !== ns);
						}}
					>
						+ {ns}
					</button>
				{/each}
			</div>
		{/if}
	{/if}
</fieldset>

<style>
	/* .input fixes the height of single-line fields. */
	textarea.pem {
		height: auto;
	}
</style>
