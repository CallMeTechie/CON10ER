<script lang="ts">
	import { Building2, Headset, Network, Server, ShoppingBag, UserRound } from '@lucide/svelte';
	import { LEVELS, type Level } from '#lib/settings-nav.ts';

	// Coloured square (or circle) with the symbol of a settings level.
	let {
		level,
		size = 'md',
		round = false,
		muted = false
	}: { level: Level; size?: 'sm' | 'md' | 'lg'; round?: boolean; muted?: boolean } = $props();

	const Icon = $derived(
		{
			me: UserRound,
			tenant: Building2,
			provider: Network,
			server: Server,
			vendor: Headset,
			shop: ShoppingBag
		}[level]
	);
	const box = $derived(
		size === 'sm' ? 'size-5' : size === 'lg' ? 'size-8 rounded-lg' : 'size-7 rounded-lg'
	);
	const icon = $derived(size === 'sm' ? 'size-3' : size === 'lg' ? 'size-[18px]' : 'size-[15px]');
</script>

<span
	class="grid shrink-0 place-items-center text-white {box} {round || size === 'sm'
		? 'rounded-full'
		: ''} {muted ? 'bg-line-strong' : LEVELS[level].fill}"
	aria-hidden="true"
>
	<Icon class={icon} strokeWidth={2.2} />
</span>
