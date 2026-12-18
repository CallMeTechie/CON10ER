<script lang="ts">
	import { GitFork, Key, LockKeyhole, Package, SquareTerminal, UserLock } from '@lucide/svelte';
	import type { VaultKind } from '#lib/vault.ts';
	import '#lib/vault.css';

	let { kind, size = 32 }: { kind: VaultKind; size?: 24 | 26 | 28 | 32 | 48 } = $props();

	const icons = {
		token: Key,
		userpass: UserLock,
		ssh: SquareTerminal,
		registry: Package,
		git: GitFork,
		secret: LockKeyhole
	};
	const box = {
		24: 'size-6',
		26: 'size-[26px]',
		28: 'size-7',
		32: 'size-8',
		48: 'size-12 rounded-xl'
	};
	const glyph = {
		24: 'size-3',
		26: 'size-3.5',
		28: 'size-[15px]',
		32: 'size-[17px]',
		48: 'size-6'
	};
	const Icon = $derived(icons[kind]);
</script>

<span class="vt-kt vt-k-{kind} {box[size]}" aria-hidden="true">
	<Icon class={glyph[size]} strokeWidth={1.9} />
</span>
