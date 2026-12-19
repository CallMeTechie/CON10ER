<script lang="ts">
	import MyRequestsCard from './MyRequestsCard.svelte';
	import RequestForm from './RequestForm.svelte';
	import RequestUserView from './RequestUserView.svelte';
	import RouteCard from './RouteCard.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import type {
		SupportRequest,
		SupportRequestSummary,
		SupportRoute
	} from '#lib/supportrequests.ts';

	// Hilfe & Support › Anfragen (0.6.0): a new request, or one of the person's own; on the right
	// who helps and the own requests.
	let { number }: { number?: string } = $props();

	let route = $state<SupportRoute | undefined>();
	let mine = $state<SupportRequestSummary[]>([]);
	let current = $state<SupportRequest | undefined>();
	let failure = $state('');

	async function load() {
		try {
			const [r, list, cur] = await Promise.all([
				route ? Promise.resolve(route) : call(api.GET('/support/requests/route')),
				call(api.GET('/support/requests', { params: { query: { scope: 'mine' } } })),
				number
					? call(api.GET('/support/requests/{number}', { params: { path: { number } } }))
					: Promise.resolve(undefined)
			]);
			route = r;
			mine = list;
			current = cur;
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
<div class="grid items-start gap-5 @main-xl:grid-cols-[minmax(0,1fr)_380px]">
	<div class="flex min-w-0 flex-col gap-4">
		{#if number}
			{#if current}
				<RequestUserView
					request={current}
					onchange={(r) => {
						if (r) current = r;
						void refresh();
					}}
				/>
			{:else if !failure}
				<Spinner label={m.common_loading()} />
			{/if}
		{:else}
			<RequestForm {route} oncreated={() => void refresh()} />
		{/if}
	</div>
	<div class="flex flex-col gap-4">
		{#if route}<RouteCard {route} />{/if}
		<MyRequestsCard items={mine} current={number ? Number(number) : undefined} />
	</div>
</div>
