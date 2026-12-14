<script lang="ts">
	import { ChevronDown } from '@lucide/svelte';
	import { MODES, modeLabel, type DomainMode } from '#lib/stack-domains.ts';

	let {
		value,
		label,
		disabled = false,
		wide = false,
		onchange
	}: {
		value: DomainMode;
		label: string;
		disabled?: boolean;
		wide?: boolean;
		onchange: (mode: DomainMode) => void;
	} = $props();
</script>

<label class="mode {wide ? 'mode-wide' : ''}">
	<span class="sr-only">{label}</span>
	<select {value} {disabled} onchange={(e) => onchange(e.currentTarget.value as DomainMode)}>
		{#each MODES as mo (mo)}
			<option value={mo}>{modeLabel(mo)}</option>
		{/each}
	</select>
	<ChevronDown class="pointer-events-none size-[11px] text-ink-muted" aria-hidden="true" />
</label>

<style>
	.mode {
		position: relative;
		display: inline-flex;
		align-items: center;
		min-width: 128px;
	}
	.mode-wide {
		min-width: 140px;
	}
	.mode select {
		appearance: none;
		width: 100%;
		height: 32px;
		padding: 0 28px 0 10px;
		border-radius: 8px;
		border: 1px solid var(--color-line-strong);
		background: #fff;
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink);
		cursor: pointer;
	}
	.mode select:disabled {
		cursor: default;
		opacity: 0.7;
	}
	.mode :global(svg) {
		position: absolute;
		right: 10px;
	}
</style>
