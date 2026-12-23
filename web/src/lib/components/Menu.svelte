<script lang="ts" module>
	import type { Component } from 'svelte';

	export interface MenuItem {
		label: string;
		/** Small second line under the label. */
		sub?: string;
		icon?: Component;
		onselect?: () => void;
		href?: string;
		/** Opens `href` in a new tab. */
		external?: boolean;
		danger?: boolean;
		disabled?: boolean;
		/** Shown after the label as a reason when the item is disabled. */
		hint?: string;
	}
	/** `'separator'` draws a line between groups. */
	export type MenuEntry = MenuItem | 'separator';
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';

	let {
		label,
		items,
		trigger,
		header,
		align = 'end',
		triggerClass = 'btn-ghost grid size-8 place-items-center rounded-md',
		dark = false
	}: {
		/** Accessible name of the trigger button. */
		label: string;
		items: MenuEntry[];
		trigger: Snippet;
		header?: Snippet;
		align?: 'start' | 'end';
		triggerClass?: string;
		dark?: boolean;
	} = $props();

	const id = $props.id();
	let button: HTMLButtonElement | undefined = $state();
	let popup: HTMLDivElement | undefined = $state();
	let expanded = $state(false);
	let position = $state('');

	function place() {
		if (!button) return;
		const r = button.getBoundingClientRect();
		// Open upwards when there is not enough room below the trigger.
		// Long lists scroll inside instead of running out of the window.
		const vertical =
			window.innerHeight - r.bottom < 320 && r.top > 320
				? `bottom:${window.innerHeight - r.top + 4}px;max-height:${r.top - 12}px`
				: `top:${r.bottom + 4}px;max-height:${window.innerHeight - r.bottom - 12}px`;
		const horizontal =
			align === 'end'
				? `right:${Math.max(8, window.innerWidth - r.right)}px`
				: `left:${Math.max(8, r.left)}px`;
		position = `inset:auto;${vertical};${horizontal}`;
	}

	function menuItems(): HTMLElement[] {
		return popup
			? Array.from(
					popup.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])')
				)
			: [];
	}

	function onToggle(e: ToggleEvent) {
		expanded = e.newState === 'open';
		if (expanded) {
			requestAnimationFrame(() => menuItems()[0]?.focus());
		} else if (popup?.contains(document.activeElement)) {
			button?.focus();
		}
	}

	function onBeforeToggle(e: ToggleEvent) {
		if (e.newState === 'open') place();
	}

	function close() {
		popup?.hidePopover();
	}

	function onKeydown(e: KeyboardEvent) {
		const list = menuItems();
		const i = list.indexOf(document.activeElement as HTMLElement);
		let next: HTMLElement | undefined;
		if (e.key === 'ArrowDown') next = list[(i + 1) % list.length];
		else if (e.key === 'ArrowUp') next = list[(i - 1 + list.length) % list.length];
		else if (e.key === 'Home') next = list[0];
		else if (e.key === 'End') next = list[list.length - 1];
		else if (e.key === 'Tab') close();
		if (next) {
			e.preventDefault();
			next.focus();
		}
	}

	function select(item: MenuItem) {
		if (item.disabled) return;
		close();
		item.onselect?.();
	}

	// A fixed popup would drift away from its trigger while the page scrolls.
	$effect(() => {
		if (!expanded) return;
		const onScroll = (e: Event) => {
			if (!popup?.contains(e.target as Node)) close();
		};
		window.addEventListener('scroll', onScroll, true);
		window.addEventListener('resize', close);
		return () => {
			window.removeEventListener('scroll', onScroll, true);
			window.removeEventListener('resize', close);
		};
	});

	const itemBase =
		'flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-left text-sm outline-none';
</script>

{#snippet text(item: MenuItem)}
	{#if item.sub}
		<span class="flex flex-col">
			{item.label}
			<span class="text-[11.5px] {dark ? 'text-nav-muted' : 'text-ink-muted'}">{item.sub}</span>
		</span>
	{:else}{item.label}{/if}
{/snippet}

<button
	bind:this={button}
	type="button"
	class={triggerClass}
	aria-label={label}
	aria-haspopup="menu"
	aria-expanded={expanded}
	aria-controls="{id}-menu"
	popovertarget="{id}-menu"
>
	{@render trigger()}
</button>

<div
	bind:this={popup}
	id="{id}-menu"
	popover="auto"
	role="menu"
	aria-label={label}
	tabindex="-1"
	class="fixed m-0 min-w-52 rounded-lg border p-1 shadow-lg
		{dark ? 'on-dark border-nav-line bg-nav-raised text-nav-ink' : 'border-line bg-card text-ink'}"
	style={position}
	ontoggle={onToggle}
	onbeforetoggle={onBeforeToggle}
	onkeydown={onKeydown}
>
	{#if header}{@render header()}{/if}
	{#each items as item, i (i)}
		{#if item === 'separator'}
			<div class="my-1 h-px {dark ? 'bg-nav-line' : 'bg-line'}" role="separator"></div>
		{:else if item.href && !item.disabled}
			<a
				href={item.href}
				target={item.external ? '_blank' : undefined}
				rel={item.external ? 'noopener' : undefined}
				role="menuitem"
				tabindex="-1"
				class="{itemBase} {dark
					? 'hover:bg-nav-line focus:bg-nav-line'
					: 'hover:bg-line-soft focus:bg-line-soft'}"
				onclick={() => select(item)}
			>
				{#if item.icon}<item.icon class="size-4 shrink-0" aria-hidden="true" />{/if}
				{@render text(item)}
			</a>
		{:else}
			<button
				type="button"
				role="menuitem"
				tabindex="-1"
				aria-disabled={item.disabled ? 'true' : undefined}
				class="{itemBase}
					{item.disabled
					? 'cursor-not-allowed opacity-50'
					: dark
						? 'hover:bg-nav-line focus:bg-nav-line'
						: 'hover:bg-line-soft focus:bg-line-soft'}
					{item.danger && !item.disabled ? 'text-danger-ink' : ''}"
				onclick={() => select(item)}
			>
				{#if item.icon}<item.icon class="size-4 shrink-0" aria-hidden="true" />{/if}
				<span class="flex-1">{@render text(item)}</span>
				{#if item.disabled && item.hint}
					<span class="text-xs text-ink-faint">{item.hint}</span>
				{/if}
			</button>
		{/if}
	{/each}
</div>
