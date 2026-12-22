<script lang="ts">
	import { ownHosts } from '#lib/cloudenv.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ChevronDown, Download, ShieldCheck } from '@lucide/svelte';
	import Menu, { type MenuEntry } from '#lib/components/Menu.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ScanPoliciesPanel from '#lib/components/ScanPoliciesPanel.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import ConfigFindings from '#lib/components/scanmods/ConfigFindings.svelte';
	import ExternalScan from '#lib/components/scanmods/ExternalScan.svelte';
	import K8sFindings from '#lib/components/scanmods/K8sFindings.svelte';
	import HostCheck from '#lib/components/scanmods/HostCheck.svelte';
	import ImageScansPanel from '#lib/components/scanmods/ImageScansPanel.svelte';
	import ModuleLocked from '#lib/components/scanmods/ModuleLocked.svelte';
	import ModuleScanDialog from '#lib/components/scanmods/ModuleScanDialog.svelte';
	import SbomLicenses from '#lib/components/scanmods/SbomLicenses.svelte';
	import SecretFindings from '#lib/components/scanmods/SecretFindings.svelte';
	import VulnOverview from '#lib/components/scanmods/VulnOverview.svelte';
	import VulnTabs from '#lib/components/scanmods/VulnTabs.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type ModuleRun,
		type ScanModuleOverview,
		type ScanModuleStatus
	} from '#lib/api/client.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { scannerLabel } from '#lib/jobs.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import {
		downloadModuleExport,
		formatLabel,
		isPaid,
		moduleName,
		moduleShort,
		vulnTabHref,
		type ModuleExportFormat
	} from '#lib/scanmods.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Tabs (0.9.0): overview, the image scans, one tab per scanner module, policies.
	const TABS = [
		'overview',
		'images',
		'secrets',
		'config',
		'host',
		'sbom',
		'kubernetes',
		'external',
		'policies'
	];
	const tab = $derived.by(() => {
		const t = page.url.searchParams.get('tab') ?? 'overview';
		if (t === 'results') return 'images';
		return TABS.includes(t) ? t : 'overview';
	});
	let createPolicy = $state(0);

	useBreadcrumbs(() =>
		tab === 'overview'
			? [{ label: m.sm_title(), href: '/scans' }, { label: m.sm_tab_overview() }]
			: [
					{ label: m.sm_title(), href: '/scans' },
					{ label: tab === 'policies' ? m.sm_tab_policies() : moduleShort(tab) }
				]
	);

	let status = $state<ScanModuleStatus | undefined>();
	let overview = $state<ScanModuleOverview | undefined>();
	let environments = $state<Environment[]>([]);
	let imageScanner = $state('Grype');
	let failure = $state('');
	let report = $state<ModuleRun | undefined>();
	let scanModule = $state('');
	let scanOpen = $state(false);
	let scanPreset = $state<{ envId?: string }>({});

	async function load() {
		try {
			const [s, o, e, t] = await Promise.all([
				call(api.GET('/scan-modules')),
				call(api.GET('/scan-modules/overview')),
				environments.length ? Promise.resolve(environments) : call(api.GET('/environments')),
				call(api.GET('/settings/scanning/tenant')).catch(() => undefined)
			]);
			status = s;
			overview = o;
			environments = ownHosts(e);
			if (t) imageScanner = scannerLabel(t.effective);
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	const refresh = usePolling(load, 20_000);

	const info = (k: string) => status?.modules.find((x) => x.key === k);
	const card = (k: string) => overview?.modules.find((c) => c.key === k);
	const locked = (k: string) => {
		const i = info(k);
		return (
			!!i && !i.included && !i.usable && i.reason !== 'quota_empty' && i.reason !== 'cap_reached'
		);
	};
	const counts = $derived.by(() => {
		const out: Record<string, string | undefined> = {};
		const img = card('images');
		if (img?.counts.critical) out.images = '!' + img.counts.critical;
		for (const k of ['secrets', 'config', 'sbom', 'host', 'external']) {
			const c = card(k);
			if (c?.total) out[k] = String(c.total);
		}
		const k8s = card('kubernetes');
		if (k8s?.total) out.kubernetes = (k8s.counts.critical ? '!' : '') + k8s.total;
		return out;
	});
	const hostName = $derived(environments.find((e) => e.runtime !== 'kubernetes')?.name);

	const scanItems = $derived.by((): MenuEntry[] => {
		const items: MenuEntry[] = [
			{
				label: m.sm_scan_menu({ module: moduleName('images') }),
				onselect: () => openScan('images'),
				disabled: !session.canAny(['scan:run'])
			}
		];
		for (const k of ['secrets', 'config', 'host', 'sbom', 'kubernetes', 'external']) {
			const i = info(k);
			if (!i || i.reason === 'no_access') continue;
			items.push({
				label: m.sm_scan_menu({ module: i.name }),
				onselect: () => openScan(k),
				disabled: !i.usable,
				hint: i.usable ? undefined : i.message
			});
		}
		return items;
	});

	function openScan(module: string, envId?: string) {
		if (module === 'external') {
			void goto(vulnTabHref('external'));
			return;
		}
		scanModule = module;
		scanPreset = envId ? { envId } : {};
		scanOpen = true;
	}

	const reportFormats = $derived<ModuleExportFormat[]>(
		report?.module === 'sbom'
			? ['spdx', 'cyclonedx', 'csv', 'json', 'md']
			: ['md', 'json', 'csv', 'sarif']
	);
	const reportItems = $derived<MenuEntry[]>(
		reportFormats.map((f) => ({
			label: formatLabel(f),
			onselect: () => {
				if (!report) return;
				void downloadModuleExport(report.id, f).catch((err: unknown) =>
					toasts.error(m.sm_export_failed(), errorMessage(err))
				);
			}
		}))
	);
</script>

<svelte:head><title>{m.sm_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader
		title={m.sm_title()}
		subtitle={status?.operator ? m.sm_subtitle_operator() : m.sm_subtitle()}
	>
		{#snippet actions()}
			{#if tab === 'policies' && session.can('scan:policy')}
				<button type="button" class="btn btn-primary" onclick={() => createPolicy++}>
					+ {m.scan2_policy_add()}
				</button>
			{:else if tab !== 'policies'}
				{#if report && isPaid(tab) && tab !== 'external'}
					<Menu
						label={m.sm_report()}
						items={reportItems}
						align="end"
						triggerClass="btn btn-secondary"
					>
						{#snippet trigger()}<Download
								class="size-4"
								aria-hidden="true"
							/>{m.sm_report()}{/snippet}
					</Menu>
				{:else}
					<button type="button" class="btn btn-secondary" disabled title={m.sm_report_none()}>
						<Download class="size-4" aria-hidden="true" />{m.sm_report()}
					</button>
				{/if}
				<Menu label={m.sm_scan_now()} items={scanItems} align="end" triggerClass="btn btn-primary">
					{#snippet trigger()}<ShieldCheck
							class="size-4"
							aria-hidden="true"
						/>{m.sm_scan_now()}<ChevronDown class="size-3.5" aria-hidden="true" />{/snippet}
				</Menu>
			{/if}
		{/snippet}
	</PageHeader>

	<VulnTabs active={tab} modules={status?.modules} {counts} />

	{#if failure}<Notice kind="error" title={m.scans_load_failed()}>{failure}</Notice>{/if}

	{#if tab === 'policies'}
		<ScanPoliciesPanel createRequest={createPolicy} />
	{:else if tab === 'images'}
		<ImageScansPanel />
	{:else if !status || !overview}
		{#if !failure}<div class="card p-6"><Spinner label={m.common_loading()} /></div>{/if}
	{:else if tab === 'overview'}
		<VulnOverview {status} {overview} {imageScanner} />
	{:else if locked(tab)}
		<ModuleLocked info={info(tab)!} {status} {hostName} onbooked={() => void refresh()} />
	{:else if tab === 'secrets'}
		<SecretFindings bind:report />
	{:else if tab === 'config'}
		<ConfigFindings bind:report />
	{:else if tab === 'host'}
		<HostCheck
			{environments}
			info={info('host')}
			bind:report
			onscan={(id) => openScan('host', id)}
		/>
	{:else if tab === 'sbom'}
		<SbomLicenses bind:report />
	{:else if tab === 'kubernetes'}
		<K8sFindings
			{environments}
			info={info('kubernetes')}
			bind:report
			onscan={(id) => openScan('kubernetes', id)}
		/>
	{:else if tab === 'external'}
		<ExternalScan info={info('external')} />
	{/if}
</div>

{#if scanModule}
	<ModuleScanDialog
		bind:open={scanOpen}
		module={scanModule}
		{environments}
		preset={scanPreset}
		onstarted={() => void refresh()}
	/>
{/if}
