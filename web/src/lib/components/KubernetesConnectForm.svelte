<script lang="ts">
	/**
	 * Connection form for Kubernetes clusters (M22). Only the markup: it is shown once
	 * AVAILABLE_RUNTIMES.kubernetes is switched on and wired to the API by that milestone.
	 */
	import { m } from '#lib/i18n.ts';

	let {
		auth = $bindable('token'),
		server = $bindable(''),
		ca = $bindable(''),
		token = $bindable(''),
		kubeconfig = $bindable(''),
		scope = $bindable('namespaces'),
		namespaces = $bindable([])
	}: {
		auth?: 'kubeconfig' | 'token';
		server?: string;
		ca?: string;
		token?: string;
		kubeconfig?: string;
		scope?: 'all' | 'namespaces';
		namespaces?: string[];
	} = $props();

	const uid = $props.id();
	const segBase = 'h-8 rounded-[7px] px-3.5 text-[13px]';
	const segOn = 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]';
	const segOff = 'font-medium text-ink-muted';
</script>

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
{#if auth === 'kubeconfig'}
	<div class="flex flex-col gap-1.5">
		<label for="{uid}-kc" class="text-xs font-semibold text-ink-muted">Kubeconfig</label>
		<textarea
			id="{uid}-kc"
			rows="6"
			class="input pem resize-none py-2.5 font-mono text-xs leading-[1.6]"
			bind:value={kubeconfig}></textarea>
	</div>
{:else}
	<div class="flex flex-col gap-1.5">
		<label for="{uid}-srv" class="text-xs font-semibold text-ink-muted">{m.rt_k8s_server()}</label>
		<input
			id="{uid}-srv"
			class="input h-10 font-mono text-[13px]"
			bind:value={server}
			placeholder="https://k8s.example.de:6443"
		/>
	</div>
	<div class="flex flex-col gap-1.5">
		<label for="{uid}-ca" class="text-xs font-semibold text-ink-muted">{m.rt_k8s_ca()}</label>
		<textarea
			id="{uid}-ca"
			rows="3"
			class="input pem resize-none py-2.5 font-mono text-xs leading-[1.6]"
			bind:value={ca}></textarea>
	</div>
	<div class="flex flex-col gap-1.5">
		<label for="{uid}-tok" class="text-xs font-semibold text-ink-muted">{m.rt_k8s_token()}</label>
		<input id="{uid}-tok" type="password" class="input h-10" bind:value={token} />
		<span class="text-xs text-ink-muted">{m.rt_tcp_key_hint()}</span>
	</div>
{/if}
<fieldset class="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
	<legend class="mb-2 p-0 text-xs font-semibold text-ink-muted">{m.rt_k8s_scope()}</legend>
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
			class="ml-6 flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-line-strong px-2 py-[5px]"
		>
			{#each namespaces as ns (ns)}
				<span class="rounded-md bg-[#EEF2FF] px-2 py-1 font-mono text-xs text-[#3730A3]">{ns}</span>
			{/each}
		</div>
	{/if}
</fieldset>

<style>
	/* .input fixes the height of single-line fields. */
	textarea.pem {
		height: auto;
	}
</style>
