<script lang="ts">
	import { page } from '$app/state';
	import ViewExplainPanel from './ViewExplainPanel.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { viewFrame } from '#lib/viewframe.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import {
		endView,
		extendView,
		minutesLeft,
		recordViewPage,
		viewClock,
		viewLevel,
		viewRoleLabel
	} from '#lib/viewas.svelte.ts';

	// Drives the frame, the bar and the support tool of a borrowed view (0.6.0).
	const v = $derived(session.view);
	let explain = $state(false);

	$effect(() => {
		if (!v) return;
		viewClock.start();
		return () => viewClock.stop();
	});

	// The view ends on its own: back to the own view.
	$effect(() => {
		if (v && minutesLeft(v) <= 0) void endView();
	});

	// Every page opened in the view is in the audit log.
	$effect(() => {
		if (v) recordViewPage(page.url.pathname);
	});

	async function extend() {
		try {
			await extendView();
		} catch (err) {
			toasts.error(m.vb06_extend_failed(), errorMessage(err));
		}
	}

	$effect(() => {
		if (!v) {
			viewFrame.current = undefined;
			return;
		}
		const left = minutesLeft(v);
		const tenant = v.activeTenantName ?? v.tenantName;
		const parts =
			v.kind === 'user'
				? [
						{ text: m.vb06_bar_as() + ' ' + viewRoleLabel(v) + ' ' },
						{ text: v.targetName, bold: true },
						{ text: ' · ' + m.vb06_bar_tenant() + ' ' },
						{ text: tenant, bold: true }
					]
				: v.kind === 'provider'
					? [
							{ text: m.vb06_bar_as() + ' ' },
							{ text: viewRoleLabel(v), bold: true },
							{ text: ' · ' },
							{ text: tenant, bold: true }
						]
					: [
							{ text: m.vb06_bar_as() + ' ' },
							{ text: viewRoleLabel(v), bold: true },
							{ text: ' · ' + m.vb06_bar_tenant() + ' ' },
							{ text: tenant, bold: true }
						];
		const actions: NonNullable<typeof viewFrame.current>['actions'] = [];
		const maxEnd = Date.now() + v.maxMinutes * 60_000;
		if (new Date(v.expiresAt).getTime() < maxEnd - 60_000)
			actions.push({ label: m.vb06_extend(), onclick: () => void extend() });
		if (v.kind === 'user')
			actions.push({
				label: m.vb06_why(),
				icon: 'wrench',
				solid: true,
				onclick: () => {
					explain = !explain;
				}
			});
		viewFrame.current = {
			level: viewLevel(v),
			label: parts.map((p) => p.text).join(''),
			parts,
			chips: [
				v.mode === 'read'
					? { icon: 'eye', text: m.vb06_mode_read() }
					: { icon: 'pencil', text: m.vb06_mode_write() },
				{ icon: 'clock', text: m.vb06_left({ minutes: left }) }
			],
			actions,
			end: () => void endView()
		};
	});
</script>

{#if v && v.kind === 'user'}
	<ViewExplainPanel view={v} bind:open={explain} />
{/if}
