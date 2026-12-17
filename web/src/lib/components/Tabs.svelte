<script lang="ts" module>
	export interface TabItem {
		id: string;
		label: string;
		disabled?: boolean;
		/** Short note next to a disabled tab, e.g. the milestone. */
		note?: string;
		/** Number shown after the label, e.g. entries of a list. */
		count?: number;
		/** Small orange dot after the label, e.g. for unsaved changes. */
		dot?: boolean;
		/** Short warning after the count, e.g. "5 missing". */
		alert?: string;
	}

	/** Ids for a tab and its panel, so pages can label their panels. */
	export function tabIds(prefix: string, id: string) {
		return { tab: `${prefix}-tab-${id}`, panel: `${prefix}-panel-${id}` };
	}
</script>

<script lang="ts">
	let {
		items,
		value = $bindable(),
		prefix,
		label,
		onchange
	}: {
		items: TabItem[];
		value: string;
		prefix: string;
		label: string;
		onchange?: (id: string) => void;
	} = $props();

	let list: HTMLDivElement | undefined = $state();

	function pick(id: string) {
		value = id;
		onchange?.(id);
	}

	// Arrow keys move between tabs (automatic activation), Home/End jump to the ends.
	function onKeydown(e: KeyboardEvent) {
		const enabled = items.filter((t) => !t.disabled);
		const i = enabled.findIndex((t) => t.id === value);
		let next: TabItem | undefined;
		if (e.key === 'ArrowRight') next = enabled[(i + 1) % enabled.length];
		else if (e.key === 'ArrowLeft') next = enabled[(i - 1 + enabled.length) % enabled.length];
		else if (e.key === 'Home') next = enabled[0];
		else if (e.key === 'End') next = enabled[enabled.length - 1];
		if (!next) return;
		e.preventDefault();
		pick(next.id);
		list?.querySelector<HTMLElement>(`#${CSS.escape(tabIds(prefix, next.id).tab)}`)?.focus();
	}
</script>

<div
	bind:this={list}
	role="tablist"
	aria-label={label}
	tabindex="-1"
	class="flex gap-1 overflow-x-auto border-b border-line"
	onkeydown={onKeydown}
>
	{#each items as t (t.id)}
		{@const ids = tabIds(prefix, t.id)}
		<button
			type="button"
			role="tab"
			id={ids.tab}
			aria-controls={ids.panel}
			aria-selected={value === t.id}
			aria-disabled={t.disabled ? 'true' : undefined}
			tabindex={value === t.id ? 0 : -1}
			class="flex items-center gap-2 px-3.5 py-2.5 text-sm whitespace-nowrap
				{value === t.id
				? 'font-semibold text-brand-blue shadow-[inset_0_-2px_0_var(--color-brand-blue)]'
				: t.disabled
					? 'cursor-not-allowed font-medium text-ink-faint'
					: 'font-medium text-ink-muted hover:text-ink'}"
			onclick={() => !t.disabled && pick(t.id)}
		>
			{t.label}
			{#if t.dot}
				<span class="-ml-1 size-[7px] rounded-full bg-status-warning" aria-hidden="true"></span>
			{/if}
			{#if t.count != null}
				<span class="-ml-1 text-xs font-normal text-ink-faint tabular-nums">{t.count}</span>
			{/if}
			{#if t.alert}
				<span class="-ml-1 text-xs font-semibold text-warning-ink tabular-nums">· {t.alert}</span>
			{/if}
			{#if t.note}
				<span class="rounded border border-line px-1.5 text-[10px] font-medium">{t.note}</span>
			{/if}
		</button>
	{/each}
</div>
