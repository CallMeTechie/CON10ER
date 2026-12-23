<script lang="ts">
	import { Plus, X } from '@lucide/svelte';
	import AppDomainState from './AppDomainState.svelte';
	import Field from '../Field.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { BackupRepository } from '#lib/backups.ts';
	import type { CloudSettings, CloudTenant } from '#lib/cloud.svelte.ts';
	import { cloudMessageText } from '#lib/cloudmessages.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Upper limits of a stack, addresses and the daily backup. Customers never see the figures. */
	let { open = $bindable(false), ondone }: { open?: boolean; ondone: () => void } = $props();
	const id = $props.id();

	let loaded = $state<CloudSettings | undefined>();
	let repositories = $state<BackupRepository[]>([]);
	let customers = $state<CloudTenant[]>([]);
	let grants = $state<{ domain: string; tenantId: string }[]>([]);
	let failure = $state('');
	let busy = $state(false);
	let f = $state({
		memoryMb: '',
		cpus: '',
		pids: '',
		maxContainers: '',
		diskMb: '',
		tenantDiskMb: '',
		appDomain: '',
		backupRepositoryId: '',
		backupTime: '',
		backupKeepDays: ''
	});
	type NumberKey = 'memoryMb' | 'cpus' | 'pids' | 'maxContainers' | 'diskMb';

	onOpen(
		() => open,
		() => {
			loaded = undefined;
			failure = '';
			void load();
		}
	);

	async function load() {
		try {
			const [s, repos, tenants] = await Promise.all([
				call(api.GET('/cloud/settings')),
				call(api.GET('/backup-repositories')).catch(() => [] as BackupRepository[]),
				call(api.GET('/cloud/tenants'))
			]);
			repositories = repos;
			customers = tenants.filter((t) => t.state !== 'deleted');
			grants = (s.domainGrants ?? []).map((g) => ({ ...g }));
			f = {
				memoryMb: String(s.memoryMb),
				cpus: String(s.cpus),
				pids: String(s.pids),
				maxContainers: String(s.maxContainers),
				diskMb: String(s.diskMb),
				tenantDiskMb: String(s.tenantDiskMb ?? 0),
				appDomain: s.appDomain,
				backupRepositoryId: s.backupRepositoryId,
				backupTime: s.backupTime,
				backupKeepDays: String(s.backupKeepDays)
			};
			loaded = s;
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	const num = (v: string | number | null) => Number(String(v ?? '').replace(',', '.') || '0');
	const limits: { key: NumberKey; label: () => string; step?: number }[] = [
		{ key: 'memoryMb', label: m.cloud_cs_memory },
		{ key: 'cpus', label: m.cloud_cs_cpus, step: 0.25 },
		{ key: 'pids', label: m.cloud_cs_pids },
		{ key: 'maxContainers', label: m.cloud_cs_containers },
		{ key: 'diskMb', label: m.cloud_cs_disk }
	];
	const valid = $derived(
		limits.every(({ key }) => num(f[key]) >= 0) &&
			num(f.tenantDiskMb) >= 0 &&
			grants.every((g) => !g.domain.trim() || g.tenantId) &&
			num(f.backupKeepDays) >= 1 &&
			num(f.backupKeepDays) <= 365 &&
			/^\d\d:\d\d$/.test(f.backupTime)
	);

	async function save() {
		busy = true;
		failure = '';
		try {
			await call(
				api.PUT('/cloud/settings', {
					body: {
						memoryMb: num(f.memoryMb),
						cpus: num(f.cpus),
						pids: num(f.pids),
						maxContainers: num(f.maxContainers),
						diskMb: num(f.diskMb),
						tenantDiskMb: num(f.tenantDiskMb),
						domainGrants: grants
							.filter((g) => g.domain.trim())
							.map((g) => ({ domain: g.domain.trim().toLowerCase(), tenantId: g.tenantId })),
						appDomain: f.appDomain.trim().toLowerCase(),
						backupRepositoryId: f.backupRepositoryId,
						backupTime: f.backupTime,
						backupKeepDays: num(f.backupKeepDays)
					}
				})
			);
			toasts.success(m.cloud_cs_saved());
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.cloud_cs_title()} description={m.cloud_cs_text()} size="lg">
	{#if !loaded}
		{#if failure}<Notice kind="error">{failure}</Notice>
		{:else}<Spinner label={m.common_loading()} />{/if}
	{:else}
		<form
			id="{id}-f"
			class="flex flex-col gap-5"
			onsubmit={(e) => {
				e.preventDefault();
				void save();
			}}
		>
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-1 text-sm font-bold">{m.cloud_cs_limits()}</legend>
				<p class="text-xs text-ink-faint">{m.cloud_cs_limits_hint()}</p>
				<div class="grid gap-3 sm:grid-cols-2">
					{#each limits as l (l.key)}
						<Field
							label={l.label()}
							type="number"
							min={0}
							step={l.step ?? 1}
							bind:value={f[l.key]}
						/>
					{/each}
				</div>
			</fieldset>
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-1 text-sm font-bold">{m.cloud_cs_tenant()}</legend>
				<Field
					label={m.cloud_cs_tenant_disk()}
					hint={m.cloud_cs_tenant_disk_hint()}
					type="number"
					min={0}
					bind:value={f.tenantDiskMb}
				/>
			</fieldset>
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-1 text-sm font-bold">{m.cloud_cs_address()}</legend>
				<Field
					label={m.cloud_cs_domain()}
					hint={m.cloud_cs_domain_hint({ domain: f.appDomain.trim() || 'con10er.cloud' })}
					placeholder="con10er.cloud"
					autocomplete="off"
					spellcheck={false}
					bind:value={f.appDomain}
				/>
				{#if f.appDomain.trim().toLowerCase() !== loaded.appDomain}
					<p class="text-xs text-ink-muted">{m.cloud_ad_save_first()}</p>
				{:else if loaded.appDomain}
					<AppDomainState domain={loaded.appDomain} />
				{/if}
			</fieldset>
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-1 text-sm font-bold">{m.cloud_cs_grants()}</legend>
				<p class="text-xs text-ink-faint">{m.cloud_cs_grants_hint()}</p>
				{#each grants as g, i (i)}
					<div class="flex items-center gap-2 max-sm:flex-wrap">
						<input
							class="input min-w-0 flex-1 max-sm:basis-full"
							aria-label={m.cloud_cs_grant_domain()}
							placeholder="example.com"
							autocomplete="off"
							spellcheck="false"
							bind:value={g.domain}
						/>
						<select
							class="input min-w-0 flex-1"
							aria-label={m.cloud_cs_grant_customer()}
							bind:value={g.tenantId}
						>
							<option value="">{m.cloud_cs_grant_choose()}</option>
							{#each customers as c (c.tenantId)}<option value={c.tenantId}>{c.name}</option>{/each}
						</select>
						<button
							type="button"
							class="btn btn-secondary btn-sm shrink-0 text-ink"
							aria-label={m.cloud_cs_grant_remove({ domain: g.domain || '–' })}
							onclick={() => (grants = grants.filter((_, k) => k !== i))}
						>
							<X class="size-4" aria-hidden="true" />
						</button>
					</div>
				{/each}
				<button
					type="button"
					class="btn btn-secondary btn-sm self-start text-ink"
					onclick={() => (grants = [...grants, { domain: '', tenantId: '' }])}
				>
					<Plus class="size-3.5" aria-hidden="true" />{m.cloud_cs_grant_add()}
				</button>
			</fieldset>
			<fieldset class="flex flex-col gap-3">
				<legend class="mb-1 text-sm font-bold">{m.cloud_cs_backup()}</legend>
				{#if loaded.backupWarning}
					<Notice kind="warning">
						{cloudMessageText(loaded.backupWarningDetail, loaded.backupWarning)}
					</Notice>
				{/if}
				<div class="flex flex-col gap-1.5">
					<label for="{id}-r" class="text-sm font-medium">{m.cloud_cs_repo()}</label>
					<select id="{id}-r" class="input" bind:value={f.backupRepositoryId}>
						<option value="">{m.cloud_cs_repo_none()}</option>
						{#each repositories as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
					</select>
				</div>
				<div class="grid gap-3 sm:grid-cols-2">
					<Field label={m.cloud_cs_time()} type="time" bind:value={f.backupTime} />
					<Field
						label={m.cloud_cs_keep()}
						type="number"
						min={1}
						max={365}
						bind:value={f.backupKeepDays}
					/>
				</div>
			</fieldset>
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		</form>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-secondary text-ink" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-f"
			class="btn btn-primary"
			disabled={!loaded || !valid || busy}
		>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
