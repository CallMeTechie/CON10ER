<script lang="ts">
	import { m } from '#lib/i18n.ts';
	import { tenantState, type Tenant } from '#lib/tenants.ts';

	/** AKTIV, PRÜFEN (an own IP is not on the interface) or GESPERRT. */
	let { tenant }: { tenant: Pick<Tenant, 'status' | 'addresses'> } = $props();
	const state = $derived(tenantState(tenant as Tenant));
	const cls = {
		active: 'bg-chip-ok text-success-ink',
		check: 'bg-chip-warn text-[#92400e]',
		suspended: 'bg-chip-error text-danger-ink'
	};
	const dot = { active: 'bg-dot-ok', check: 'bg-status-warning', suspended: 'bg-status-danger' };
	const label = $derived(
		state === 'active'
			? m.ten_status_active()
			: state === 'check'
				? m.ten_status_check()
				: m.ten_status_suspended()
	);
</script>

<span
	class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {cls[
		state
	]}"
>
	<span class="size-1.5 rounded-full {dot[state]}" aria-hidden="true"></span>{label}
</span>
