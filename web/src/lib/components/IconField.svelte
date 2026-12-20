<script lang="ts">
	import { Eye, EyeOff } from '@lucide/svelte';
	import type { Component } from 'svelte';
	import type { HTMLInputAttributes } from 'svelte/elements';
	import { m } from '#lib/i18n.ts';

	/**
	 * An input with a leading icon; password inputs get a button that shows the
	 * typed value (sign-in pages, 0.10.0).
	 */
	let {
		label,
		icon: Icon,
		value = $bindable(''),
		type = 'text',
		invalid = false,
		hint,
		...rest
	}: {
		label: string;
		icon: Component<{ class?: string; 'aria-hidden'?: 'true' }>;
		value?: string;
		type?: string;
		invalid?: boolean;
		hint?: string;
	} & Omit<HTMLInputAttributes, 'value' | 'type'> = $props();

	const id = $props.id();
	let shown = $state(false);
	const isPassword = $derived(type === 'password');
</script>

<div class="flex flex-col gap-1.5">
	<label for={id} class="text-sm font-medium">{label}</label>
	<div class="relative">
		<Icon
			class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-faint"
			aria-hidden="true"
		/>
		<input
			{id}
			class="input w-full pl-9 {isPassword ? 'pr-10' : ''} {invalid
				? 'border-status-danger focus:border-status-danger'
				: ''}"
			type={isPassword && shown ? 'text' : type}
			bind:value
			aria-invalid={invalid ? 'true' : undefined}
			aria-describedby={hint ? `${id}-hint` : undefined}
			{...rest}
		/>
		{#if isPassword}
			<button
				type="button"
				class="absolute top-1/2 right-2 -translate-y-1/2 rounded p-1 text-ink-faint hover:text-ink"
				aria-label={shown ? m.email_login_pw_hide() : m.email_login_pw_show()}
				title={shown ? m.email_login_pw_hide() : m.email_login_pw_show()}
				aria-pressed={shown}
				onclick={() => (shown = !shown)}
			>
				{#if shown}<EyeOff class="size-4" aria-hidden="true" />{:else}<Eye
						class="size-4"
						aria-hidden="true"
					/>{/if}
			</button>
		{/if}
	</div>
	{#if hint}<p id="{id}-hint" class="text-xs text-ink-faint">{hint}</p>{/if}
</div>
