<script lang="ts">
	import { Upload } from '@lucide/svelte';
	import { tick } from 'svelte';
	import { m } from '#lib/i18n.ts';

	let {
		value = $bindable(''),
		label,
		hint,
		placeholder = '-----BEGIN CERTIFICATE-----',
		secret = false
	}: {
		value?: string;
		label: string;
		hint?: string;
		placeholder?: string;
		/** A private key: masked until focused. */
		secret?: boolean;
	} = $props();

	const id = $props.id();
	let fileInput = $state<HTMLInputElement | undefined>();
	let focused = $state(false);
	let area = $state<HTMLTextAreaElement | undefined>();

	async function reveal() {
		focused = true;
		await tick();
		area?.focus();
	}

	async function load(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const f = input.files?.[0];
		input.value = '';
		if (!f || f.size > 64 * 1024) return;
		value = (await f.text()).trim();
	}

	const masked = $derived(secret && !focused && value.trim() !== '');
</script>

<div class="flex flex-col gap-1.5">
	<div class="flex items-center justify-between gap-2">
		<label for={id} class="text-xs font-semibold text-ink-muted">{label}</label>
		<button
			type="button"
			class="inline-flex items-center gap-1 text-xs font-semibold text-brand-blue hover:underline"
			onclick={() => fileInput?.click()}
		>
			<Upload class="size-3" aria-hidden="true" />{m.rt_pem_file()}
		</button>
		<input
			bind:this={fileInput}
			type="file"
			class="hidden"
			accept=".pem,.crt,.cer,.key,text/plain"
			onchange={load}
			tabindex="-1"
			aria-hidden="true"
		/>
	</div>
	{#if masked}
		<button
			type="button"
			{id}
			class="h-10 rounded-lg border border-line-strong px-3 text-left font-mono text-[13px] tracking-widest text-ink"
			onclick={reveal}
		>
			{'•'.repeat(36)}
		</button>
	{:else}
		<textarea
			bind:this={area}
			{id}
			rows="3"
			class="input pem resize-none py-2.5 font-mono text-xs leading-[1.6]"
			bind:value
			spellcheck="false"
			autocomplete="off"
			{placeholder}
			onblur={() => {
				focused = false;
				// Show the start of the PEM block, as when it was empty.
				if (area) area.scrollTop = 0;
			}}></textarea>
	{/if}
	{#if hint}<span class="text-xs text-ink-muted">{hint}</span>{/if}
</div>

<style>
	/* .input fixes the height of single-line fields. */
	textarea.pem {
		height: auto;
	}
</style>
