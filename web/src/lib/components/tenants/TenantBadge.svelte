<script lang="ts">
	import { tenantColor, tenantInitials } from '#lib/tenants.ts';

	/** Square with the initials of a tenant; "∗" for the platform view (all tenants). */
	let {
		id,
		name,
		all = false,
		size = 'md'
	}: { id: string; name: string; all?: boolean; size?: 'sm' | 'md' | 'lg' | 'xl' } = $props();

	const box = {
		sm: 'size-[26px] rounded-[7px] text-[11px]',
		md: 'size-[28px] rounded-[7px] text-[11px]',
		lg: 'size-[30px] rounded-lg text-[11px]',
		xl: 'size-[52px] rounded-xl text-lg'
	};
</script>

<span
	class="grid shrink-0 place-items-center font-bold text-white {box[size]} {all
		? 'bg-[#475467]'
		: tenantColor(id)}"
	aria-hidden="true"
>
	{all ? '∗' : tenantInitials(name)}
</span>
