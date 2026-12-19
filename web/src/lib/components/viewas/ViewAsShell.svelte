<script lang="ts">
	import { page } from '$app/state';
	import ViewExplainPanel from './ViewExplainPanel.svelte';
	import Modal from '../Modal.svelte';
	import { errorMessage } from '#lib/api/client.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { viewFrame } from '#lib/viewframe.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import {
		endView,
		extendView,
		leftLabel,
		minutesLeft,
		recordViewPage,
		sendVendorNote,
		vendorNotes,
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

	// Every page opened in the view is in the audit log; for the vendor's support with the page
	// title, so the customer's live log can name it.
	$effect(() => {
		if (!v) return;
		const path = page.url.pathname;
		if (v.kind !== 'vendor') {
			recordViewPage(path);
			return;
		}
		const t = setTimeout(() => recordViewPage(path, document.title), 400);
		return () => clearTimeout(t);
	});

	// "Notiz an Kunden" (Fernsupport); the assistant's suggestions open it too (0.8.0).
	let noteOpen = $state(false);
	let note = $state('');
	$effect(() => {
		if (!vendorNotes.open) return;
		note = vendorNotes.draft;
		noteOpen = true;
		vendorNotes.open = false;
	});
	let noteBusy = $state(false);
	async function sendNote() {
		const text = note.trim();
		if (!text) return;
		noteBusy = true;
		try {
			await sendVendorNote(text);
			toasts.success(m.rs06_note_sent());
			note = '';
			noteOpen = false;
		} catch (err) {
			toasts.error(m.rs06_note_failed(), errorMessage(err));
		} finally {
			noteBusy = false;
		}
	}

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
		const tenant = v.activeTenantName ?? v.tenantName;
		if (v.kind === 'vendor') {
			// Fernsupport: whose server, through which relay; the customer decided the mode.
			viewFrame.current = {
				level: 'vendor',
				label: m.rs06_bar({ customer: v.remote?.customer ?? '', host: v.remote?.relayHost ?? '' }),
				parts: [
					{ text: m.rs06_bar_at() + ' ' },
					{ text: v.remote?.customer ?? '', bold: true },
					{ text: ' · ' + m.rs06_bar_via({ host: v.remote?.relayHost ?? '' }) }
				],
				chips: [
					v.mode === 'read'
						? { icon: 'eye', text: m.vb06_mode_read() }
						: { icon: 'pencil', text: m.vb06_mode_write() },
					{ icon: 'clock', text: leftLabel(v) }
				],
				actions: [{ label: m.rs06_note(), icon: 'mail', onclick: () => (noteOpen = true) }],
				end: () => void endView(),
				endLabel: m.rs06_bar_end()
			};
			return;
		}
		const left = minutesLeft(v);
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
{#if v && v.kind === 'vendor'}
	<Modal bind:open={noteOpen} title={m.rs06_note()} description={m.rs06_note_text()} size="sm">
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.rs06_note_label()}</span>
			<textarea class="input min-h-24" maxlength="500" bind:value={note}></textarea>
		</label>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (noteOpen = false)}>
				{m.common_cancel()}
			</button>
			<button
				type="button"
				class="btn btn-primary"
				disabled={noteBusy || !note.trim()}
				onclick={sendNote}
			>
				{m.rs06_note_send()}
			</button>
		{/snippet}
	</Modal>
{/if}
