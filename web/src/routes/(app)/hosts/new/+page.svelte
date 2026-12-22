<script lang="ts">
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { Check, CircleCheck, CircleX, TriangleAlert } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import HostEnrollPanel from '#lib/components/HostEnrollPanel.svelte';
	import HelpButton from '#lib/components/HelpButton.svelte';
	import KubernetesConnectForm from '#lib/components/KubernetesConnectForm.svelte';
	import LabelChipsInput from '#lib/components/LabelChipsInput.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PemField from '#lib/components/PemField.svelte';
	import RuntimeBadge from '#lib/components/RuntimeBadge.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import {
		AVAILABLE_RUNTIMES,
		badgeLabel,
		formatDay,
		shortFingerprint,
		type BadgeKind,
		type ConnectionTestResult
	} from '#lib/runtimes.ts';
	import { meCloud, planLimit } from '#lib/cloud.svelte.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { rbacManifest, type KubeTestResult } from '#lib/kubernetes.ts';
	import { downloadText } from '#lib/download.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	useBreadcrumbs(() => [{ label: m.nav_hosts(), href: '/hosts' }, { label: m.hosts_add() }]);

	type HostType = 'agent' | 'tcp' | 'podman' | 'swarm' | 'kubernetes';
	type PodmanVia = 'agent' | 'socket' | 'tcp';
	type SwarmVia = PodmanVia;

	const uid = $props.id();

	// 1 · Verbindungsart
	const initialType = page.url.searchParams.get('type');
	// CON10ER Cloud: hosts always connect through the agent.
	const agentOnly = !!meCloud();
	let type = $state<HostType>(
		!agentOnly &&
			(initialType === 'tcp' ||
				initialType === 'podman' ||
				initialType === 'swarm' ||
				initialType === 'kubernetes')
			? initialType
			: 'agent'
	);
	let podmanVia = $state<PodmanVia>('agent');
	let swarmVia = $state<SwarmVia>('agent');
	let agentRuntime = $state<'docker' | 'podman'>('docker');

	// 3 · Name und Labels
	let name = $state('');
	let location = $state('');
	let labels = $state<string[]>([]);
	let labelError = $state('');
	let labelInput = $state<LabelChipsInput | undefined>();

	// Direct connections
	let host = $state('');
	let port = $state(2376);
	let ca = $state('');
	let cert = $state('');
	let key = $state('');
	let socket = $state('/run/podman/podman.sock');

	let testing = $state(false);
	let creating = $state(false);
	let result = $state<ConnectionTestResult | undefined>();
	let failure = $state('');

	// Kubernetes (M22)
	let k8sForm = $state<KubernetesConnectForm | undefined>();
	let k8sAuth = $state<'kubeconfig' | 'token'>('token');
	let k8sServer = $state('');
	let k8sCa = $state('');
	let k8sToken = $state('');
	let k8sKubeconfig = $state('');
	let k8sContext = $state('');
	let k8sScope = $state<'all' | 'namespaces'>('namespaces');
	let k8sNamespaces = $state<string[]>([]);
	let k8sResult = $state<KubeTestResult | undefined>();

	// Agent: the host created in this flow (or a pending one opened from the hosts page).
	let enrollEnv = $state<Environment | undefined>();

	// The docked help leaves little room: compact kind buttons, one column.
	const compact = $derived(helpPanel.open);

	const allCards: {
		id: HostType;
		badge: BadgeKind;
		title: () => string;
		short: () => string;
		text: () => string;
		available: boolean;
	}[] = [
		{
			id: 'agent',
			short: m.rt_type_agent_title,
			badge: 'docker',
			title: m.rt_type_agent_title,
			text: m.rt_type_agent_text,
			available: true
		},
		{
			id: 'tcp',
			short: m.pa_kind_tcp_short,
			badge: 'tcp',
			title: m.rt_type_tcp_title,
			text: m.rt_type_tcp_text,
			available: true
		},
		{
			id: 'podman',
			short: m.rt_type_podman_title,
			badge: 'podman',
			title: m.rt_type_podman_title,
			text: m.rt_type_podman_text,
			available: AVAILABLE_RUNTIMES.podman
		},
		{
			id: 'swarm',
			short: m.pa_kind_swarm_short,
			badge: 'swarm',
			title: m.rt_type_swarm_title,
			text: m.rt_type_swarm_text,
			available: AVAILABLE_RUNTIMES.swarm
		},
		{
			id: 'kubernetes',
			short: m.rt_type_k8s_title,
			badge: 'kubernetes',
			title: m.rt_type_k8s_title,
			text: m.rt_type_k8s_text,
			available: AVAILABLE_RUNTIMES.kubernetes
		}
	];

	const cards = agentOnly ? allCards.filter((c) => c.id === 'agent') : allCards;

	/** What the current choice connects: an agent, a local socket or Docker TCP. */
	const mode = $derived<'agent' | 'socket' | 'tcp' | 'k8s' | 'other'>(
		type === 'agent'
			? 'agent'
			: type === 'tcp'
				? 'tcp'
				: type === 'podman'
					? podmanVia
					: type === 'swarm'
						? swarmVia
						: type === 'kubernetes'
							? 'k8s'
							: 'other'
	);
	const runtimeForAgent = $derived(
		type === 'podman' ? 'podman' : type === 'swarm' ? 'swarm' : agentRuntime
	);
	// A swarm needs a manager: the connection test says whether the engine is one.
	const notManager = $derived(type === 'swarm' && !!result?.ok && !result.swarmManager);

	// A changed connection makes an earlier test result stale.
	$effect(() => {
		void [mode, host, port, ca, cert, key, socket];
		void [k8sAuth, k8sServer, k8sCa, k8sToken, k8sKubeconfig, k8sContext, k8sScope, k8sNamespaces];
		untrack(() => {
			result = undefined;
			k8sResult = undefined;
			failure = '';
		});
	});

	// A pending agent opened from the hosts page ("Registrieren").
	$effect(() => {
		const id = page.url.searchParams.get('enroll');
		if (!id) return;
		untrack(async () => {
			try {
				const env = await call(
					api.GET('/environments/{envId}', { params: { path: { envId: id } } })
				);
				name = env.name;
				location = env.location ?? '';
				labels = env.labels ?? [];
				if (env.runtime === 'podman') {
					type = 'podman';
					podmanVia = 'agent';
				} else if (env.runtime === 'swarm') {
					type = 'swarm';
					swarmVia = 'agent';
				} else type = 'agent';
				enrollEnv = env;
			} catch (err) {
				failure = errorMessage(err);
			}
		});
	});

	const nameError = $derived(name.trim().length > 64 ? m.hosts_name_too_long() : '');
	const directReady = $derived(
		mode === 'socket'
			? socket.trim() !== ''
			: mode === 'tcp'
				? host.trim() !== '' && ca.trim() !== '' && cert.trim() !== '' && key.trim() !== ''
				: mode === 'k8s'
					? (k8sAuth === 'kubeconfig'
							? k8sKubeconfig.trim() !== ''
							: k8sServer.trim() !== '' && k8sToken.trim() !== '') &&
						(k8sScope === 'all' || k8sNamespaces.length > 0)
					: false
	);
	const canCreate = $derived(
		!!name.trim() &&
			!nameError &&
			!creating &&
			!enrollEnv &&
			!notManager &&
			(mode === 'agent' || (mode !== 'other' && directReady))
	);

	function directBody() {
		return mode === 'socket'
			? { connection: 'socket' as const, socket: socket.trim() }
			: {
					connection: 'tcp-tls' as const,
					host: host.trim(),
					port: Number(port) || 2376,
					tls: { ca: ca.trim(), cert: cert.trim(), key: key.trim() }
				};
	}

	/** Create request of a direct connection; a swarm asks for the Swarm runtime. */
	function createBody() {
		return type === 'swarm' ? { ...directBody(), runtime: 'swarm' as const } : directBody();
	}

	async function test() {
		if (mode === 'k8s' && k8sForm && k8sForm.ready()) {
			testing = true;
			failure = '';
			try {
				k8sResult = await call(
					api.POST('/kubernetes-connection-tests', { body: k8sForm.connection() })
				);
			} catch (err) {
				failure = errorMessage(err);
			} finally {
				testing = false;
			}
			return;
		}
		if (!directReady) return;
		testing = true;
		failure = '';
		try {
			result = await call(api.POST('/environment-connection-tests', { body: directBody() }));
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			testing = false;
		}
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (labelInput && !labelInput.commit()) return;
		if (!canCreate || labelError) return;
		creating = true;
		failure = '';
		const common = {
			name: name.trim(),
			location: location.trim() || undefined,
			labels: labels.length ? labels : undefined
		};
		try {
			if (mode === 'agent') {
				enrollEnv = await call(
					api.POST('/environments', {
						body: { ...common, connection: 'agent', runtime: runtimeForAgent }
					})
				);
			} else if (mode === 'k8s' && k8sForm) {
				const env = await call(
					api.POST('/kubernetes-environments', {
						body: { ...common, connection: k8sForm.connection() }
					})
				);
				toasts.success(m.k8s_created({ name: env.name }));
				await goto('/hosts');
			} else {
				const env = await call(api.POST('/environments', { body: { ...common, ...createBody() } }));
				toasts.success(
					type === 'swarm'
						? m.swarm_add_created({ name: env.name })
						: m.rt_created({ name: env.name })
				);
				await goto('/hosts');
			}
		} catch (err) {
			if (!planLimit.handle(err)) failure = errorMessage(err);
		} finally {
			creating = false;
		}
	}

	function startOver() {
		enrollEnv = undefined;
		name = '';
		location = '';
		labels = [];
		void goto('/hosts/new', { replaceState: true });
	}

	const okLine = $derived.by(() => {
		const r = result;
		if (!r?.ok) return '';
		const parts = [`${badgeLabel(r.runtime ?? 'docker')} ${r.version ?? ''}`.trim()];
		if (r.containers != null)
			parts.push(
				r.containers === 1
					? m.host_card_container_one()
					: m.host_card_containers({ count: r.containers })
			);
		if (r.swarmManager) parts.push(m.swarm_add_manager_ok({ count: r.swarmNodes ?? 0 }));
		if (r.os) parts.push(r.os);
		if (r.hostname) parts.push(r.hostname);
		return parts.join(' · ');
	});

	const k8sOkLine = $derived.by(() => {
		const r = k8sResult;
		if (!r?.ok) return '';
		const parts = [`Kubernetes ${r.version ?? ''}`.trim()];
		if (r.nodes != null)
			parts.push(r.nodes === 1 ? m.k8s_nodes_one() : m.k8s_nodes_count({ count: r.nodes }));
		const rights = (r.granted ?? []).join(', ');
		const scoped = (r.namespaces ?? []).filter((n) => n.namespace !== '').length;
		if (rights)
			parts.push(
				scoped
					? m.k8s_rights_checked_ns({ count: scoped, rights })
					: m.k8s_rights_checked_all({ rights })
			);
		return parts.join(' · ');
	});

	function downloadRbac() {
		downloadText('con10er-rbac.yaml', rbacManifest(k8sScope === 'all' ? [] : k8sNamespaces));
	}

	const segBase = 'h-8 rounded-[7px] px-3.5 text-[13px]';
	const segOn = 'bg-card font-semibold text-ink shadow-[0_1px_2px_rgba(16,24,40,.12)]';
	const segOff = 'font-medium text-ink-muted';
</script>

<svelte:head><title>{m.hosts_add()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="min-w-0">
			<h1 class="font-display text-[28px] leading-tight font-bold">{m.hosts_add()}</h1>
			<p class="mt-1.5 text-sm text-ink-muted">{m.rt_add_subtitle()}</p>
		</div>
		<a href="/hosts" class="text-sm font-semibold text-brand-blue hover:underline">
			{m.common_cancel()}
		</a>
	</div>

	<section aria-labelledby="{uid}-kind" class="flex flex-col gap-2.5">
		<h2 id="{uid}-kind" class="flex items-center gap-1.5 text-[13px] font-semibold text-ink-muted">
			{m.rt_step_kind()}
			<HelpButton id="hosts.add.kind" label={m.rt_step_kind()} />
		</h2>
		{#if compact}
			<!-- Next to the docked help the cards give way to a row of buttons. -->
			<div role="radiogroup" aria-labelledby="{uid}-kind" class="flex flex-wrap gap-1.5">
				{#each cards as c (c.id)}
					{@const on = type === c.id}
					<button
						type="button"
						role="radio"
						aria-checked={on}
						aria-disabled={!c.available || !!enrollEnv}
						class="h-[38px] rounded-lg px-3 text-[13px] {on
							? 'border-2 border-brand-blue bg-select font-semibold text-brand-blue'
							: 'border border-line bg-card font-medium hover:bg-page'} {c.available
							? ''
							: 'cursor-not-allowed opacity-70'}"
						onclick={() => {
							if (c.available && !enrollEnv) type = c.id;
						}}
					>
						{c.short()}
					</button>
				{/each}
			</div>
		{:else}
			<div
				role="radiogroup"
				aria-labelledby="{uid}-kind"
				class="grid grid-cols-2 gap-3 md:grid-cols-3 @main-xl:grid-cols-5"
			>
				{#each cards as c (c.id)}
					{@const on = type === c.id}
					<button
						type="button"
						role="radio"
						aria-checked={on}
						aria-disabled={!c.available || !!enrollEnv}
						class="flex flex-col gap-2 rounded-xl text-left {on
							? 'border-2 border-brand-blue bg-[#F4F7FC] p-[13px]'
							: 'border border-line bg-card p-3.5'} {c.available
							? enrollEnv && !on
								? 'opacity-60'
								: 'hover:border-line-strong'
							: 'cursor-not-allowed opacity-70'}"
						onclick={() => {
							if (c.available && !enrollEnv) type = c.id;
						}}
					>
						<span class="flex w-full items-center justify-between gap-2">
							<RuntimeBadge kind={c.badge} />
							{#if !c.available}
								<span class="text-[10px] font-bold tracking-[.05em] text-ink-faint uppercase">
									{m.rt_coming_soon()}
								</span>
							{:else if on}
								<CircleCheck class="size-[18px] fill-brand-blue text-white" aria-hidden="true" />
							{:else if c.id === 'agent'}
								<span class="text-[10px] font-bold tracking-[.05em] text-success-ink uppercase">
									{m.rt_recommended()}
								</span>
							{/if}
						</span>
						<b class="text-sm {c.available ? '' : 'text-ink-muted'}">{c.title()}</b>
						<span class="text-xs leading-normal text-ink-muted">{c.text()}</span>
					</button>
				{/each}
			</div>
		{/if}
	</section>

	<div
		class="grid items-start gap-4 {compact
			? ''
			: '@main-lg:grid-cols-[minmax(0,1.6fr)_minmax(300px,1fr)]'}"
	>
		<div class="flex min-w-0 flex-col gap-4">
			{#if mode === 'agent' && enrollEnv}
				<HostEnrollPanel
					target={enrollEnv}
					runtime={enrollEnv.runtime === 'podman' ? 'podman' : 'docker'}
					onchange={() => undefined}
					onreset={startOver}
				/>
			{/if}

			{#if !(mode === 'agent' && enrollEnv)}
				<section aria-labelledby="{uid}-conn" class="card flex flex-col">
					<div class="flex flex-col gap-1 px-5 pt-[18px]">
						<h2 id="{uid}-conn" class="font-display text-base font-bold">
							{type === 'tcp'
								? m.rt_tcp_title()
								: type === 'podman'
									? m.rt_podman_title()
									: type === 'swarm'
										? m.swarm_add_title()
										: type === 'kubernetes'
											? m.rt_k8s_title()
											: m.rt_agent_title()}
						</h2>
						<p class="text-[13px] text-ink-muted">
							{type === 'swarm'
								? m.swarm_add_intro()
								: mode === 'agent'
									? m.rt_agent_intro()
									: mode === 'socket'
										? m.rt_socket_intro()
										: mode === 'tcp'
											? m.rt_tcp_intro()
											: m.rt_k8s_intro()}
						</p>
					</div>
					<div class="flex flex-col gap-4 px-5 pt-4 pb-5">
						{#if type === 'podman'}
							<div
								role="radiogroup"
								aria-label={m.rt_podman_via()}
								class="inline-flex gap-0.5 self-start rounded-[9px] bg-[#f1f3f7] p-[3px]"
							>
								{#each [['agent', m.rt_podman_via_agent()], ['socket', m.rt_podman_via_socket()], ['tcp', m.rt_podman_via_tcp()]] as [v, label] (v)}
									<button
										type="button"
										role="radio"
										aria-checked={podmanVia === v}
										class="{segBase} {podmanVia === v ? segOn : segOff}"
										onclick={() => (podmanVia = v as PodmanVia)}
									>
										{label}
									</button>
								{/each}
							</div>
						{/if}

						{#if type === 'swarm'}
							<div class="flex flex-col gap-1.5">
								<span
									class="flex items-center gap-1.5 text-xs font-semibold text-ink-muted"
									id="{uid}-swvia"
								>
									{m.swarm_add_via()}
									<HelpButton id="hosts.add.swarm.{swarmVia}" label={m.swarm_add_via()} />
								</span>
								<div
									role="radiogroup"
									aria-labelledby="{uid}-swvia"
									class="inline-flex gap-0.5 self-start rounded-[9px] bg-[#f1f3f7] p-[3px]"
								>
									{#each [['agent', m.swarm_add_via_agent()], ['socket', m.swarm_add_via_socket()], ['tcp', m.swarm_add_via_tcp()]] as [v, label] (v)}
										<button
											type="button"
											role="radio"
											aria-checked={swarmVia === v}
											class="{segBase} {swarmVia === v ? segOn : segOff}"
											onclick={() => {
												swarmVia = v as SwarmVia;
												if (v === 'socket' && socket === '/run/podman/podman.sock') {
													socket = '/var/run/docker.sock';
												}
											}}
										>
											{label}
										</button>
									{/each}
								</div>
							</div>
						{/if}

						{#if mode === 'agent'}
							{#if type === 'swarm'}
								<p
									class="rounded-lg bg-chip-info px-3 py-2.5 text-[13px] leading-normal text-[#075985]"
								>
									{m.swarm_add_agent_note()}
								</p>
							{/if}
							{#if type === 'agent'}
								<div class="flex flex-col gap-1.5">
									<span class="text-xs font-semibold text-ink-muted" id="{uid}-rt">
										{m.rt_agent_engine()}
									</span>
									<div
										role="radiogroup"
										aria-labelledby="{uid}-rt"
										class="inline-flex gap-0.5 self-start rounded-[9px] bg-[#f1f3f7] p-[3px]"
									>
										<button
											type="button"
											role="radio"
											aria-checked={agentRuntime === 'docker'}
											class="{segBase} {agentRuntime === 'docker' ? segOn : segOff}"
											onclick={() => (agentRuntime = 'docker')}
										>
											Docker
										</button>
										<button
											type="button"
											role="radio"
											aria-checked={agentRuntime === 'podman'}
											class="{segBase} {agentRuntime === 'podman' ? segOn : segOff}"
											onclick={() => (agentRuntime = 'podman')}
										>
											Podman
										</button>
									</div>
								</div>
							{/if}
							<ol class="list-decimal pl-5 text-[13px] leading-[1.8]">
								<li>{m.rt_agent_step_name()}</li>
								<li>{m.rt_agent_step_run()}</li>
								<li>{m.rt_agent_step_connect()}</li>
							</ol>
							{#if runtimeForAgent === 'podman'}
								<div
									class="flex flex-col gap-1.5 rounded-lg bg-[#F3EEFC] px-3 py-2.5 text-[13px] leading-normal text-[#5B21B6]"
								>
									<b>{m.rt_podman_agent_title()}</b>
									<span>
										{m.rt_podman_agent_rootless_before()}
										<code class="font-mono text-xs">
											$XDG_RUNTIME_DIR/podman/podman.sock
										</code>{m.rt_podman_agent_rootless_after()}
									</span>
									<span>
										{m.rt_podman_agent_restart_before()}
										<code class="font-mono text-xs">
											podman-restart.service
										</code>{m.rt_podman_agent_restart_after()}
									</span>
								</div>
							{/if}
						{:else if mode === 'socket'}
							<div class="flex flex-col gap-1.5">
								<label for="{uid}-sock" class="text-xs font-semibold text-ink-muted">
									{m.rt_socket_path()}
								</label>
								<input
									id="{uid}-sock"
									class="input h-10 font-mono text-[13px]"
									bind:value={socket}
									autocomplete="off"
									spellcheck="false"
								/>
								<div class="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
									<span>{m.rt_socket_common()}</span>
									{#each [['rootful', '/run/podman/podman.sock'], ['rootless', '/run/user/1000/podman/podman.sock']] as [label, path] (path)}
										<button
											type="button"
											class="h-[26px] rounded-md border border-line bg-card px-2 font-mono text-xs text-ink hover:border-brand-blue"
											onclick={() => (socket = path ?? '')}
											title={path}
										>
											{label}
										</button>
									{/each}
								</div>
							</div>
							<p class="rounded-lg bg-page px-3 py-2.5 text-xs leading-normal text-ink-muted">
								{m.rt_socket_mount_before()}
								<code class="font-mono">-v {socket}:{socket}</code>{m.rt_socket_mount_after()}
							</p>
						{:else if mode === 'tcp'}
							<div class="grid grid-cols-[minmax(0,1fr)_120px] gap-3">
								<div class="flex flex-col gap-1.5">
									<label for="{uid}-host" class="text-xs font-semibold text-ink-muted">
										{m.rt_tcp_host()}
									</label>
									<input
										id="{uid}-host"
										class="input h-10 font-mono text-[13px]"
										bind:value={host}
										placeholder="build-vm.example.de"
										autocomplete="off"
										spellcheck="false"
									/>
								</div>
								<div class="flex flex-col gap-1.5">
									<label for="{uid}-port" class="text-xs font-semibold text-ink-muted">
										{m.rt_tcp_port()}
									</label>
									<input
										id="{uid}-port"
										class="input h-10 font-mono text-[13px]"
										type="number"
										min="1"
										max="65535"
										bind:value={port}
									/>
								</div>
							</div>
							<PemField
								bind:value={ca}
								label={m.rt_tcp_ca()}
								hint={result?.caFingerprint
									? m.rt_tcp_fingerprint({ fp: shortFingerprint(result.caFingerprint) })
									: m.rt_tcp_ca_hint()}
							/>
							<PemField
								bind:value={cert}
								label={m.rt_tcp_cert()}
								hint={result?.clientCertExpiresAt
									? m.rt_tcp_valid_until({ date: formatDay(result.clientCertExpiresAt) })
									: undefined}
							/>
							<PemField
								bind:value={key}
								label={m.rt_tcp_key()}
								placeholder="-----BEGIN PRIVATE KEY-----"
								secret
								hint={m.rt_tcp_key_hint()}
							/>
							{#if type === 'podman'}
								<p class="rounded-lg bg-page px-3 py-2.5 text-xs leading-normal text-ink-muted">
									{m.rt_podman_tcp_note()}
								</p>
							{/if}
						{:else if type === 'kubernetes'}
							<KubernetesConnectForm
								bind:this={k8sForm}
								bind:auth={k8sAuth}
								bind:server={k8sServer}
								bind:ca={k8sCa}
								bind:token={k8sToken}
								bind:kubeconfig={k8sKubeconfig}
								bind:context={k8sContext}
								bind:scope={k8sScope}
								bind:namespaces={k8sNamespaces}
								caFingerprint={k8sResult?.caFingerprint}
								caExpiresAt={k8sResult?.caExpiresAt}
							/>
						{/if}

						{#if failure}
							<Notice kind="error">{failure}</Notice>
						{/if}
						{#if testing}
							<Spinner label={m.rt_testing()} />
						{:else if k8sResult?.ok}
							<div
								class="flex items-start gap-2.5 rounded-lg bg-chip-ok px-3 py-2.5 text-[13px] leading-normal text-success-ink"
								role="status"
							>
								<Check class="mt-0.5 size-4 shrink-0" strokeWidth={2.4} aria-hidden="true" />
								<span><b>{m.rt_connected()}</b> · {k8sOkLine}</span>
							</div>
							{#each k8sResult.warnings ?? [] as w (w)}
								<div
									class="flex items-start gap-2.5 rounded-lg bg-chip-warn px-3 py-2.5 text-[13px] leading-normal text-warning-ink"
								>
									<TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
									<span>{w}</span>
								</div>
							{/each}
						{:else if k8sResult}
							<div
								class="flex items-start gap-2.5 rounded-lg bg-chip-error px-3 py-2.5 text-[13px] leading-normal text-danger-ink"
								role="alert"
							>
								<CircleX class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								<span><b>{m.rt_not_connected()}</b> · {k8sResult.message}</span>
							</div>
						{:else if notManager}
							<div
								class="flex items-start gap-2.5 rounded-lg bg-chip-error px-3 py-2.5 text-[13px] leading-normal text-danger-ink"
								role="alert"
							>
								<CircleX class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								<span><b>{okLine}</b> · {m.swarm_add_not_manager()}</span>
							</div>
						{:else if result?.ok}
							<div
								class="flex items-start gap-2.5 rounded-lg bg-chip-ok px-3 py-2.5 text-[13px] leading-normal text-success-ink"
								role="status"
							>
								<CircleCheck class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								<span><b>{m.rt_connected()}</b> · {okLine}</span>
							</div>
							{#each (result.warnings ?? []).filter((w) => type !== 'swarm' || !result?.swarmManager || !w.includes('Swarm')) as w (w)}
								<div
									class="flex items-start gap-2.5 rounded-lg bg-chip-warn px-3 py-2.5 text-[13px] leading-normal text-warning-ink"
								>
									<TriangleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
									<span>{w}</span>
								</div>
							{/each}
						{:else if result}
							<div
								class="flex items-start gap-2.5 rounded-lg bg-chip-error px-3 py-2.5 text-[13px] leading-normal text-danger-ink"
								role="alert"
							>
								<CircleX class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
								<span><b>{m.rt_not_connected()}</b> · {result.message}</span>
							</div>
						{/if}

						{#if type === 'swarm'}
							<div
								class="flex flex-col gap-1.5 rounded-lg border border-line p-3 text-xs leading-[1.6]"
							>
								<b class="text-[13px]">{m.swarm_add_features_title()}</b>
								<ul class="flex flex-col gap-1 text-ink-muted">
									{#each [m.swarm_add_feature_services(), m.swarm_add_feature_stacks(), m.swarm_add_feature_nodes(), m.swarm_add_feature_objects()] as f (f)}
										<li class="flex gap-2">
											<CircleCheck
												class="mt-0.5 size-3.5 shrink-0 text-success-ink"
												aria-hidden="true"
											/>{f}
										</li>
									{/each}
									<li class="flex gap-2">
										<CircleX
											class="mt-0.5 size-3.5 shrink-0 text-danger-ink"
											aria-hidden="true"
										/>{m.swarm_add_feature_no_backup()}
									</li>
								</ul>
							</div>
						{:else if mode === 'tcp' || mode === 'socket'}
							<div
								class="flex flex-col gap-1.5 rounded-lg border border-line p-3 text-xs leading-[1.6]"
							>
								<b class="text-[13px]">{m.rt_features_title()}</b>
								<ul class="flex flex-col gap-1 text-ink-muted">
									<li class="flex gap-2">
										<CircleCheck
											class="mt-0.5 size-3.5 shrink-0 text-success-ink"
											aria-hidden="true"
										/>{m.rt_feature_containers()}
									</li>
									<li class="flex gap-2">
										<CircleCheck
											class="mt-0.5 size-3.5 shrink-0 text-success-ink"
											aria-hidden="true"
										/>{m.rt_feature_stacks()}
									</li>
									<li class="flex gap-2">
										<CircleCheck
											class="mt-0.5 size-3.5 shrink-0 text-success-ink"
											aria-hidden="true"
										/>{m.rt_feature_files()}
									</li>
									<li class="flex gap-2">
										<CircleCheck
											class="mt-0.5 size-3.5 shrink-0 text-success-ink"
											aria-hidden="true"
										/>{m.rt_feature_scans()}
									</li>
									{#if mode === 'tcp'}
										<li class="flex gap-2">
											<CircleX
												class="mt-0.5 size-3.5 shrink-0 text-danger-ink"
												aria-hidden="true"
											/>{m.rt_feature_no_host()}
										</li>
									{:else}
										<li class="flex gap-2">
											<CircleCheck
												class="mt-0.5 size-3.5 shrink-0 text-success-ink"
												aria-hidden="true"
											/>{m.rt_feature_host_stats()}
										</li>
										<li class="flex gap-2">
											<CircleX
												class="mt-0.5 size-3.5 shrink-0 text-danger-ink"
												aria-hidden="true"
											/>{m.rt_feature_no_shell()}
										</li>
									{/if}
								</ul>
							</div>
						{/if}
					</div>
				</section>
			{/if}
		</div>

		<form class="flex flex-col gap-4" onsubmit={create} novalidate>
			<section aria-labelledby="{uid}-name-title" class="card flex flex-col gap-3.5 px-5 py-[18px]">
				<h2 id="{uid}-name-title" class="font-display text-base font-bold">{m.rt_step_name()}</h2>
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-name" class="text-xs font-semibold text-ink-muted">
						{m.host2_field_name()}
					</label>
					<input
						id="{uid}-name"
						class="input h-10"
						bind:value={name}
						maxlength={64}
						autocomplete="off"
						disabled={!!enrollEnv}
						placeholder={m.host_enroll_name_placeholder()}
						aria-invalid={!!nameError}
					/>
					{#if nameError}<span class="text-xs text-danger-ink">{nameError}</span>{/if}
				</div>
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-loc" class="text-xs font-semibold text-ink-muted">
						{m.host2_field_location()}
					</label>
					<input
						id="{uid}-loc"
						class="input h-10"
						bind:value={location}
						maxlength={100}
						autocomplete="off"
						disabled={!!enrollEnv}
						placeholder={m.host2_location_placeholder()}
					/>
				</div>
				<div class="flex flex-col gap-1.5">
					<label for="{uid}-labels" class="text-xs font-semibold text-ink-muted">
						{m.host2_field_labels()}
					</label>
					<LabelChipsInput
						bind:this={labelInput}
						bind:labels
						bind:error={labelError}
						id="{uid}-labels"
					/>
					{#if labelError}<span class="text-xs text-danger-ink">{labelError}</span>{/if}
				</div>
			</section>

			<section class="card flex flex-col gap-2.5 px-5 py-[18px]" aria-labelledby="{uid}-help">
				{#if mode === 'k8s'}
					<h2 id="{uid}-help" class="font-display text-base font-bold">{m.k8s_sa_title()}</h2>
					<p class="text-[13px] leading-[1.55] text-ink-muted">
						{m.k8s_sa_text_before()}
						<code class="font-mono text-xs">con10er-operator</code>
						{k8sScope === 'all' ? m.k8s_sa_text_cluster() : m.k8s_sa_text_ns()}
					</p>
					<pre
						class="on-dark overflow-x-auto rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-[11.5px] leading-[1.7] text-[#e2e8f0]">kubectl apply -f con10er-rbac.yaml
kubectl -n con10er create token con10er \
  --duration=8760h</pre>
					<button
						type="button"
						class="self-start text-[13px] font-semibold text-brand-blue hover:underline"
						onclick={downloadRbac}
					>
						{m.k8s_rbac_download()}
					</button>
				{:else if type === 'swarm'}
					<h2 id="{uid}-help" class="font-display text-base font-bold">
						{m.swarm_add_help_title()}
					</h2>
					<p class="text-[13px] leading-[1.55] text-ink-muted">{m.swarm_add_help_text()}</p>
					<pre
						class="on-dark overflow-x-auto rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-[11.5px] leading-[1.7] text-[#e2e8f0]">docker swarm init --advertise-addr &lt;IP&gt;
docker swarm join --token &lt;TOKEN&gt; &lt;IP&gt;:2377
docker node ls</pre>
					<p class="text-xs leading-normal text-ink-muted">{m.swarm_add_help_note()}</p>
				{:else if mode === 'tcp' && type === 'tcp'}
					<h2 id="{uid}-help" class="font-display text-base font-bold">{m.rt_help_tcp_title()}</h2>
					<p class="text-[13px] leading-[1.55] text-ink-muted">{m.rt_help_tcp_text()}</p>
					<pre
						class="on-dark overflow-x-auto rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-[11.5px] leading-[1.7] text-[#e2e8f0]">dockerd -H unix:///var/run/docker.sock \
  -H tcp://0.0.0.0:2376 --tlsverify \
  --tlscacert=ca.pem \
  --tlscert=server-cert.pem \
  --tlskey=server-key.pem</pre>
					<p class="text-xs leading-normal text-ink-muted">{m.rt_help_tcp_note()}</p>
				{:else if type === 'podman'}
					<h2 id="{uid}-help" class="font-display text-base font-bold">
						{m.rt_help_podman_title()}
					</h2>
					<p class="text-[13px] leading-[1.55] text-ink-muted">{m.rt_help_podman_text()}</p>
					<pre
						class="on-dark overflow-x-auto rounded-lg bg-brand-anthracite px-3 py-2.5 font-mono text-[11.5px] leading-[1.7] text-[#e2e8f0]">sudo systemctl enable --now podman.socket
# rootless:
systemctl --user enable --now podman.socket</pre>
					<b class="text-[13px]">{m.rt_help_podman_diff()}</b>
					<ul class="list-disc pl-5 text-xs leading-[1.6] text-ink-muted">
						<li>{m.rt_help_podman_diff_compose()}</li>
						<li>{m.rt_help_podman_diff_scans()}</li>
						<li>{m.rt_help_podman_diff_rootless()}</li>
						<li>{m.rt_help_podman_diff_shell()}</li>
					</ul>
				{:else}
					<h2 id="{uid}-help" class="font-display text-base font-bold">{m.host_rights_title()}</h2>
					<p class="text-[13px] leading-relaxed text-ink-muted">{m.host_rights_text()}</p>
					<dl class="flex flex-col gap-2 text-[13px]">
						<div class="flex justify-between gap-3">
							<dt>{m.host_rights_docker()}</dt>
							<dd class="font-semibold text-success-ink">{m.host_rights_allowed()}</dd>
						</div>
						<div class="flex justify-between gap-3">
							<dt>{m.host_rights_exec()}</dt>
							<dd class="font-semibold text-success-ink">{m.host_rights_allowed_logged()}</dd>
						</div>
						<div class="flex justify-between gap-3">
							<dt>{m.host_rights_files()}</dt>
							<dd class="font-semibold text-success-ink">{m.host_rights_allowed()}</dd>
						</div>
						<div class="flex justify-between gap-3">
							<dt>{m.host_rights_shell()}</dt>
							<dd class="font-semibold text-ink-muted">{m.rt_rights_shell_optional()}</dd>
						</div>
					</dl>
				{/if}
			</section>

			{#if !enrollEnv}
				<div class="flex justify-end gap-2">
					{#if mode === 'tcp' || mode === 'socket' || mode === 'k8s'}
						<button
							type="button"
							class="btn h-10 border border-line-strong bg-card font-semibold text-brand-blue hover:bg-page"
							disabled={!directReady || testing}
							onclick={test}
						>
							{result || k8sResult ? m.rt_test_again() : m.rt_test()}
						</button>
					{/if}
					<button type="submit" class="btn btn-primary h-10" disabled={!canCreate}>
						{creating
							? m.hosts_creating()
							: mode === 'k8s'
								? m.k8s_add_cluster_button()
								: type === 'swarm'
									? m.swarm_add_submit()
									: m.hosts_add()}
					</button>
				</div>
			{/if}
		</form>
	</div>
</div>
