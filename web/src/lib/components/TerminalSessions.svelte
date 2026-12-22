<script lang="ts">
	import { Download, Play } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RecordingPlayer from './RecordingPlayer.svelte';
	import Spinner from './Spinner.svelte';
	import StatusChip from './StatusChip.svelte';
	import {
		API_BASE,
		api,
		call,
		errorMessage,
		type Environment,
		type TerminalSession
	} from '#lib/api/client.ts';
	import { formatClock } from '#lib/asciicast.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	const PAGE = 100;
	const MAX = 500;

	let sessions = $state<TerminalSession[] | undefined>();
	let envNames = $state<Record<string, string>>({});
	let limit = $state(PAGE);
	let failure = $state('');
	let loading = $state(false);
	let playing = $state<TerminalSession | undefined>();
	let playerOpen = $state(false);
	let kindFilter = $state<'' | 'container' | 'host'>('');
	const filterId = $props.id();

	const visible = $derived(
		(sessions ?? []).filter((s) => !kindFilter || (s.kind ?? 'container') === kindFilter)
	);

	function isHost(s: TerminalSession): boolean {
		return s.kind === 'host';
	}

	/** Name of what the session ran in: the container, or the host for host terminals. */
	function target(s: TerminalSession): string {
		return isHost(s)
			? m.sessions_host_target({ name: envNames[s.environmentId] ?? s.environmentId.slice(0, 8) })
			: s.containerName;
	}

	async function load() {
		loading = true;
		try {
			const [list, envs] = await Promise.all([
				call(api.GET('/terminal-sessions', { params: { query: { limit } } })),
				call(api.GET('/environments')).catch(() => [] as Environment[])
			]);
			sessions = list;
			envNames = Object.fromEntries(envs.map((e) => [e.id, e.name]));
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
			sessions ??= [];
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		void limit;
		void load();
	});

	function duration(s: TerminalSession): string {
		if (!s.endedAt) return m.sessions_running();
		const secs = (new Date(s.endedAt).getTime() - new Date(s.startedAt).getTime()) / 1000;
		return Number.isFinite(secs) ? formatClock(secs) : '–';
	}

	function fileName(s: TerminalSession): string {
		const stamp = s.startedAt.replace(/[:.]/g, '-');
		const base = isHost(s)
			? `host-${envNames[s.environmentId] ?? s.environmentId}`
			: s.containerName;
		return `${base.replace(/[^\w.-]+/g, '_')}-${stamp}.cast`;
	}

	function play(s: TerminalSession) {
		playing = s;
		playerOpen = true;
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex flex-wrap items-end justify-between gap-3">
		<p class="text-sm text-ink-muted">{m.sessions_intro()}</p>
		<div class="flex flex-col gap-1">
			<label for="{filterId}-kind" class="text-xs font-medium text-ink-muted">
				{m.sessions_col_kind()}
			</label>
			<select id="{filterId}-kind" class="input h-10" bind:value={kindFilter}>
				<option value="">{m.bindings_filter_all()}</option>
				<option value="container">{m.sessions_kind_container()}</option>
				<option value="host">{m.sessions_kind_host()}</option>
			</select>
		</div>
	</div>

	{#if failure}
		<Notice kind="error" title={m.sessions_load_failed()}>{failure}</Notice>
	{/if}

	<div class="card relative overflow-x-auto">
		{#if !sessions}
			<div class="p-6"><Spinner label={m.common_loading()} /></div>
		{:else}
			<table class="data-table min-w-[960px]">
				<caption class="sr-only">{m.sessions_caption()}</caption>
				<thead>
					<tr>
						<th scope="col">{m.sessions_col_started()}</th>
						<th scope="col">{m.sessions_col_kind()}</th>
						<th scope="col">{m.sessions_col_user()}</th>
						<th scope="col">{m.sessions_col_host()}</th>
						<th scope="col">{m.sessions_col_container()}</th>
						<th scope="col">{m.sessions_col_command()}</th>
						<th scope="col">{m.sessions_col_duration()}</th>
						<th scope="col">{m.sessions_col_exit()}</th>
						<th scope="col">{m.sessions_col_recording()}</th>
					</tr>
				</thead>
				<tbody>
					{#each visible as s (s.id)}
						<tr>
							<td class="whitespace-nowrap">
								<time datetime={s.startedAt}>{formatDateTime(s.startedAt)}</time>
							</td>
							<td>
								<StatusChip
									small
									tone={isHost(s) ? 'warn' : 'neutral'}
									label={isHost(s) ? m.sessions_kind_host() : m.sessions_kind_container()}
								/>
							</td>
							<td>{s.username}</td>
							<td class="whitespace-nowrap">
								{envNames[s.environmentId] ?? s.environmentId.slice(0, 8)}
							</td>
							<td>
								{#if isHost(s)}
									<span class="text-ink-muted">{m.sessions_host_shell()}</span>
								{:else}
									<a
										href="/containers/{encodeURIComponent(s.environmentId)}/{encodeURIComponent(
											s.containerId
										)}"
										class="font-semibold text-ink hover:text-brand-blue hover:underline"
									>
										{s.containerName}
									</a>
								{/if}
							</td>
							<td class="max-w-48 truncate font-mono text-xs" title={s.command}>{s.command}</td>
							<td class="font-mono text-xs whitespace-nowrap tabular-nums">{duration(s)}</td>
							<td class="font-mono text-xs tabular-nums">
								{#if s.exitCode == null}–{:else}
									<span class={s.exitCode === 0 ? '' : 'font-semibold text-danger-ink'}>
										{s.exitCode}
									</span>
								{/if}
							</td>
							<td class="whitespace-nowrap">
								{#if s.hasRecording}
									<div class="flex items-center gap-1">
										<button
											type="button"
											class="btn btn-ghost btn-sm px-2"
											aria-label={m.sessions_play_label({ name: target(s) })}
											onclick={() => play(s)}
										>
											<Play class="size-3.5" aria-hidden="true" />{m.sessions_play()}
										</button>
										<a
											class="btn btn-ghost btn-sm px-2"
											href="{API_BASE}/terminal-sessions/{encodeURIComponent(s.id)}/recording"
											download={fileName(s)}
											aria-label={m.sessions_download_label({ name: target(s) })}
										>
											<Download class="size-3.5" aria-hidden="true" />{m.sessions_download()}
										</a>
									</div>
								{:else}
									<span class="text-ink-faint">{m.sessions_no_recording()}</span>
								{/if}
							</td>
						</tr>
					{:else}
						<tr>
							<td colspan="9" class="py-10 text-center text-ink-muted">{m.sessions_empty()}</td>
						</tr>
					{/each}
				</tbody>
			</table>
			{#if sessions.length >= limit && limit < MAX}
				<div class="flex justify-center border-t border-line p-3">
					<button
						type="button"
						class="btn btn-secondary btn-sm"
						disabled={loading}
						onclick={() => (limit = Math.min(MAX, limit + PAGE * 4))}
					>
						{loading ? m.common_loading() : m.audit_load_more()}
					</button>
				</div>
			{/if}
		{/if}
	</div>
</div>

<Modal
	bind:open={playerOpen}
	title={m.recording_title({ name: playing ? target(playing) : '' })}
	description={playing
		? `${playing.username} · ${formatDateTime(playing.startedAt)} · ${playing.command}`
		: undefined}
	size="xl"
>
	{#if playing}
		<RecordingPlayer sessionId={playing.id} title={m.recording_title({ name: target(playing) })} />
	{/if}
</Modal>
