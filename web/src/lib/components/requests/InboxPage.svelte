<script lang="ts">
	import InboxDetail from './InboxDetail.svelte';
	import InboxList from './InboxList.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { supportInbox } from '#lib/supportinbox.svelte.ts';
	import type {
		SupportRequest,
		SupportRequestSummary,
		VendorSupport
	} from '#lib/supportrequests.ts';

	// Hilfe & Support › Support-Eingang (0.6.0): the list on the left, the request on the right.
	let { number }: { number?: string } = $props();

	let items = $state<SupportRequestSummary[] | undefined>();
	let current = $state<SupportRequest | undefined>();
	let vendor = $state<VendorSupport | undefined>();
	let failure = $state('');

	async function load() {
		try {
			const [list, cur, v] = await Promise.all([
				call(api.GET('/support/requests', { params: { query: { scope: 'inbox' } } })),
				number
					? call(api.GET('/support/requests/{number}', { params: { path: { number } } }))
					: Promise.resolve(undefined),
				vendor ? Promise.resolve(vendor) : call(api.GET('/support/vendor'))
			]);
			items = list;
			current = cur;
			vendor = v;
			supportInbox.set(list);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 30_000);
	$effect(() => {
		void number;
		current = undefined;
		void refresh();
	});
</script>

{#if failure}<Notice kind="error">{failure}</Notice>{/if}
{#if !items}
	{#if !failure}<Spinner label={m.common_loading()} />{/if}
{:else}
	<div class="flex flex-col items-start gap-5 @main-lg:flex-row">
		<InboxList {items} current={number ? Number(number) : undefined} />
		{#if current}
			<InboxDetail
				request={current}
				{vendor}
				onchange={(r) => {
					if (r) current = r;
					void refresh();
				}}
			/>
		{:else if number}
			<Spinner label={m.common_loading()} />
		{:else}
			<div class="card flex-1 px-6 py-10 text-center text-sm text-ink-muted">
				{items.length ? m.sr06_inbox_pick() : m.sr06_inbox_empty()}
			</div>
		{/if}
	</div>
{/if}
