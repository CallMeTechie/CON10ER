<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import { addressLabel } from '#lib/cloudapps.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Address of a stack: the first part of the address in CON10ER Cloud, checked while typing,
	 * or an own domain. On an own host there is only the own domain.
	 */
	let {
		suggestion,
		suffix,
		domain = $bindable(''),
		ready = $bindable(false),
		custom = $bindable(false),
		showToggle = true
	}: {
		/** Label or domain to start with; replaced until the person types. */
		suggestion: string;
		/** "-lena.con10er.cloud"; without it an own domain is the only choice. */
		suffix?: string;
		domain?: string;
		/** Whether the address can be used (free, or a possible domain, or none). */
		ready?: boolean;
		custom?: boolean;
		showToggle?: boolean;
	} = $props();
	const id = $props.id();

	let label = $state('');
	let own = $state('');
	let touched = $state(false);
	let ownTouched = $state(false);
	let check = $state<'idle' | 'checking' | 'free' | 'taken' | 'invalid' | 'unknown'>('idle');
	let other = $state('');

	const useOwn = $derived(custom || !suffix);
	$effect(() => {
		const s = suggestion;
		untrack(() => {
			if (suffix) {
				if (!touched) label = addressLabel(s);
			} else if (!ownTouched) own = s;
		});
	});

	const HOST_RE =
		/^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])$/;
	const ownValue = $derived(own.trim().toLowerCase());
	const ownOk = $derived(!ownValue || HOST_RE.test(ownValue));

	let seq = 0;
	$effect(() => {
		const l = label.trim();
		const mine = ++seq;
		if (useOwn) return;
		other = '';
		if (!l) {
			check = 'invalid';
			return;
		}
		check = 'checking';
		const t = setTimeout(async () => {
			try {
				const a = await call(
					api.GET('/cloud/workspace/address-available', { params: { query: { label: l } } })
				);
				if (mine !== seq) return;
				check = a.available ? 'free' : a.reason === 'taken' ? 'taken' : 'invalid';
				other = a.suggestion ?? '';
			} catch {
				// The server checks again when the stack is created.
				if (mine === seq) check = 'unknown';
			}
		}, 300);
		return () => clearTimeout(t);
	});

	$effect(() => {
		domain = useOwn ? (ownOk ? ownValue : '') : `${label.trim()}${suffix}`;
		ready = useOwn ? ownOk : check === 'free' || check === 'unknown';
	});
</script>

<div class="flex flex-col gap-1.5">
	<label for="{id}-a" class="text-[13px] font-semibold">
		{useOwn ? m.cloud_own_domain() : m.cloud_address()}
	</label>
	{#if useOwn}
		<input
			id="{id}-a"
			class="input"
			placeholder="fotos.example.com"
			value={own}
			oninput={(e) => {
				own = e.currentTarget.value;
				ownTouched = true;
			}}
			autocomplete="off"
			autocapitalize="off"
			spellcheck="false"
			aria-invalid={ownOk ? undefined : 'true'}
			aria-describedby="{id}-h"
		/>
		<p id="{id}-h" class="text-xs {ownOk ? 'text-ink-faint' : 'font-medium text-danger-ink'}">
			{!ownOk
				? m.cloud_domain_invalid()
				: suffix
					? m.cloud_domain_hint()
					: m.cloud_domain_optional()}
		</p>
	{:else}
		<div
			class="flex min-h-[42px] items-center gap-2 rounded-lg border bg-card px-3 text-sm focus-within:outline-2 focus-within:outline-brand-blue
				{check === 'taken' || check === 'invalid' ? 'border-status-danger' : 'border-line-strong'}"
		>
			<span class="flex min-w-0 flex-1 items-center">
				<input
					id="{id}-a"
					class="max-w-full min-w-[2ch] bg-transparent font-semibold text-ink outline-none [field-sizing:content]"
					value={label}
					maxlength={50}
					oninput={(e) => {
						label = e.currentTarget.value.toLowerCase().replace(/[\s_.]+/g, '-');
						e.currentTarget.value = label;
						touched = true;
					}}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					aria-invalid={check === 'taken' || check === 'invalid' ? 'true' : undefined}
					aria-describedby="{id}-s {id}-e"
				/>
				<label for="{id}-a" id="{id}-s" class="min-w-0 truncate text-ink-faint" title={suffix}>
					{suffix}
				</label>
			</span>
			<span class="shrink-0 text-xs font-semibold" aria-live="polite">
				{#if check === 'free'}
					<span class="text-[#0F766E]">{m.cloud_addr_free()}</span>
				{:else if check === 'taken'}
					<span class="text-danger-ink">{m.cloud_addr_taken()}</span>
				{:else if check === 'checking'}
					<span class="text-ink-faint">{m.cloud_addr_checking()}</span>
				{/if}
			</span>
		</div>
		<div id="{id}-e" class="contents">
			{#if check === 'invalid'}
				<p class="text-xs font-medium text-danger-ink">{m.cloud_addr_invalid()}</p>
			{:else if check === 'taken' && other}
				<p class="text-xs text-ink-muted">
					{m.cloud_addr_try()}
					<button
						type="button"
						class="font-semibold text-brand-blue hover:underline"
						onclick={() => {
							label = other;
							touched = true;
						}}
					>
						{other}
					</button>
				</p>
			{/if}
		</div>
	{/if}
	{#if suffix && showToggle}
		<button
			type="button"
			class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
			onclick={() => (custom = !custom)}
		>
			{custom ? m.cloud_domain_back() : m.cloud_domain_other()}
		</button>
	{/if}
</div>
