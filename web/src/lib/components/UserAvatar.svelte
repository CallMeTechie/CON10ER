<script lang="ts">
	/**
	 * Profile picture of a user, or their initials on a colour derived from the username
	 * (the same person always gets the same colour).
	 */
	import { API_BASE } from '#lib/api/client.ts';

	let {
		user,
		size = 'md'
	}: {
		user: { id: string; username: string; displayName?: string; avatarAt?: string };
		size?: 'sm' | 'md' | 'lg';
	} = $props();

	const COLORS = [
		'bg-brand-blue',
		'bg-sky-700',
		'bg-teal-700',
		'bg-emerald-700',
		'bg-violet-700',
		'bg-fuchsia-700',
		'bg-rose-700',
		'bg-amber-700'
	];

	const name = $derived(user.displayName || user.username || '?');
	// "Admin" → "AD", "Anna Berg" → "AB".
	const initials = $derived.by(() => {
		const words = name.split(/\s+/).filter(Boolean);
		const raw = words.length > 1 ? words.map((p) => p[0]).join('') : (words[0] ?? '?');
		return raw.slice(0, 2).toUpperCase();
	});
	const color = $derived.by(() => {
		let h = 0;
		for (const c of user.username) h = (h * 31 + c.charCodeAt(0)) >>> 0;
		return COLORS[h % COLORS.length];
	});
	const box = $derived(
		{ sm: 'size-8 text-xs', md: 'size-10 text-sm', lg: 'size-20 text-2xl' }[size]
	);
	let broken = $state(false);
	const src = $derived(
		user.avatarAt && !broken
			? `${API_BASE}/users/${encodeURIComponent(user.id)}/avatar?v=${encodeURIComponent(user.avatarAt)}`
			: ''
	);
</script>

{#if src}
	<img
		{src}
		alt=""
		class="{box} shrink-0 rounded-full border border-line object-cover"
		onerror={() => (broken = true)}
	/>
{:else}
	<span
		class="grid {box} shrink-0 place-items-center rounded-full font-semibold text-white {color}"
		aria-hidden="true"
	>
		{initials}
	</span>
{/if}
