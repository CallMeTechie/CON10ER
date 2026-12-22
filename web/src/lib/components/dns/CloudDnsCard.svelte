<script lang="ts">
	import { m } from '#lib/i18n.ts';

	/** Customers of CON10ER Cloud need no DNS zone; how a domain of their own gets to a stack. */
</script>

<section class="card flex flex-col items-start gap-3 p-6 text-sm">
	<h2 class="text-base font-semibold">{m.cloud_dns_title()}</h2>
	<p class="text-ink-muted">{m.cloud_dns_text()}</p>
	<ol class="flex list-decimal flex-col gap-2 pl-5 text-ink-muted">
		<li>{m.cloud_dns_step1()}</li>
		<li>{m.cloud_dns_step2()}</li>
		<li>{m.cloud_dns_step3()}</li>
	</ol>
	<a href="/stacks" class="btn btn-primary">{m.cloud_dns_stacks()}</a>
</section>
