<script lang="ts">
	import { statusClass, statusLabel, type SupportRequestStatus } from '#lib/supportrequests.ts';

	// Status of a request as a small badge (Neu, Offen, Wartet auf Rückmeldung, Beim Hersteller, Erledigt).
	let { status }: { status: SupportRequestStatus } = $props();
</script>

<span
	class="inline-flex items-center rounded-full px-2 py-[3px] text-[11px] leading-tight font-bold tracking-[.04em] whitespace-nowrap uppercase {statusClass(
		status
	)}"
>
	{statusLabel(status)}
</span>
