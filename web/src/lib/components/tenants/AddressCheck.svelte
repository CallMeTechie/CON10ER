<script lang="ts">
	import { m } from '#lib/i18n.ts';

	/** Result of the interface check of an own IP: ok / am Interface, fehlt am Interface, ungeprüft. */
	let { status, short = false }: { status: 'ok' | 'missing' | 'unchecked'; short?: boolean } =
		$props();
	const text = $derived(
		status === 'ok'
			? short
				? m.ten_ip_ok()
				: m.ten_ip_on_interface()
			: status === 'missing'
				? m.ten_ip_missing()
				: m.ten_ip_unchecked()
	);
</script>

<span
	class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {status === 'ok'
		? 'text-success-ink'
		: status === 'missing'
			? short
				? 'text-[#92400e]'
				: 'text-danger-ink'
			: 'text-ink-muted'}"
>
	<span
		class="size-[7px] shrink-0 rounded-full {status === 'ok'
			? 'bg-dot-ok'
			: status === 'missing'
				? short
					? 'bg-status-warning'
					: 'bg-status-danger'
				: 'bg-dot-neutral'}"
		aria-hidden="true"
	></span>{text}
</span>
