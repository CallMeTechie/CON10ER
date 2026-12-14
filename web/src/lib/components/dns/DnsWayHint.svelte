<script lang="ts">
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';

	/** Side card "Welcher Weg passt?" of "DNS & Zertifikate" (M28). */
</script>

<section class="card flex flex-col gap-2.5 px-[18px] py-4 text-[13px] leading-[1.6]">
	<h2 class="font-display text-[17px] font-bold">{m.dns_which_title()}</h2>
	<p><b>{m.dns_way_provider_short()}:</b> {m.dns_which_provider()}</p>
	<p><b>{m.dns_way_auth_title()}:</b> {m.dns_which_auth()}</p>
	<a href={handbookHref('dns/weg-waehlen')} class="font-semibold text-brand-blue">
		{m.dns_which_handbook()}
	</a>
</section>
