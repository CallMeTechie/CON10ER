<script lang="ts">
	// Thin blue bar of the Swarm pages (node load, update progress). A native progress
	// element needs no inline style for its fill (CSP).
	let {
		value,
		label,
		text,
		cls = 'w-full'
	}: { value: number | undefined; label: string; text?: string; cls?: string } = $props();
</script>

<progress
	class="swarm-bar {cls}"
	max="100"
	value={value ?? 0}
	aria-label={label}
	aria-valuetext={text}
></progress>

<style>
	.swarm-bar {
		display: block;
		height: 5px;
		border: 0;
		border-radius: 3px;
		overflow: hidden;
		appearance: none;
		background: var(--color-line-soft);
	}
	.swarm-bar::-webkit-progress-bar {
		background: var(--color-line-soft);
		border-radius: 3px;
	}
	.swarm-bar::-webkit-progress-value {
		background: var(--color-brand-blue);
		border-radius: 3px;
		transition: width 0.5s;
	}
	.swarm-bar::-moz-progress-bar {
		background: var(--color-brand-blue);
		border-radius: 3px;
	}
</style>
