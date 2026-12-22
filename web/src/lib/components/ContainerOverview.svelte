<script lang="ts">
	import { EyeOff } from '@lucide/svelte';
	import type { ContainerDetail } from '#lib/api/client.ts';
	import { formatPorts } from '#lib/containers.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	let {
		container: c,
		section = 'overview'
	}: {
		container: ContainerDetail;
		/** overview: general and times; env: variables; network: ports, networks and mounts. */
		section?: 'overview' | 'env' | 'network';
	} = $props();

	const ports = $derived(formatPorts(c.ports));
	const command = $derived([...(c.entrypoint ?? []), ...c.command].join(' '));

	function restartPolicyLabel(p: string): string {
		switch (p) {
			case '':
			case 'no':
				return m.restart_no();
			case 'always':
				return m.restart_always();
			case 'unless-stopped':
				return m.restart_unless_stopped();
			default:
				return p.startsWith('on-failure') ? m.restart_on_failure() : p;
		}
	}
</script>

{#snippet item(label: string, value: string | undefined, mono = false)}
	<div class="flex flex-col gap-1 border-b border-line-soft py-2.5 sm:flex-row sm:gap-4">
		<dt class="w-40 shrink-0 text-sm text-ink-muted">{label}</dt>
		<dd class="min-w-0 text-sm break-words {mono ? 'font-mono text-[13px]' : ''}">
			{value || '–'}
		</dd>
	</div>
{/snippet}

<div class="grid grid-cols-[minmax(0,1fr)] gap-5 {section === 'env' ? '' : '@main-xl:grid-cols-2'}">
	{#if section === 'overview'}
		<section class="card p-6" aria-labelledby="ov-general">
			<h2 id="ov-general" class="font-display text-base font-semibold">{m.ov_general()}</h2>
			<dl class="mt-3">
				{@render item(m.ov_image(), c.image, true)}
				{@render item(m.ov_id(), c.id, true)}
				{@render item(m.ov_command(), command, true)}
				{@render item(m.ov_workdir(), c.workingDir, true)}
				{@render item(m.ov_user(), c.user, true)}
				{@render item(m.ov_hostname(), c.hostname, true)}
				{@render item(m.ov_restart_policy(), restartPolicyLabel(c.restartPolicy))}
				{@render item(m.ov_restart_count(), String(c.restartCount))}
				{#if c.exitCode != null && c.state !== 'running'}
					{@render item(m.ov_exit_code(), String(c.exitCode))}
				{/if}
				{@render item(m.ov_tty(), c.tty ? m.common_yes() : m.common_no())}
				{#if c.privileged}
					{@render item(m.ov_privileged(), m.common_yes())}
				{/if}
			</dl>
		</section>

		<section class="card p-6" aria-labelledby="ov-times">
			<h2 id="ov-times" class="font-display text-base font-semibold">{m.ov_times()}</h2>
			<dl class="mt-3">
				{@render item(m.ov_created(), formatDateTime(c.createdAt))}
				{@render item(m.ov_started(), formatDateTime(c.startedAt))}
				{@render item(m.ov_finished(), formatDateTime(c.finishedAt))}
			</dl>
		</section>
	{:else if section === 'network'}
		<section class="card p-6" aria-labelledby="ov-ports">
			<h2 id="ov-ports" class="font-display text-base font-semibold">{m.col_ports()}</h2>
			{#if ports.length}
				<ul class="mt-3 flex flex-wrap gap-2">
					{#each ports as p (p)}
						<li class="rounded-md bg-line-soft px-2 py-1 font-mono text-[13px]">{p}</li>
					{/each}
				</ul>
			{:else}
				<p class="mt-3 text-sm text-ink-muted">{m.ov_no_ports()}</p>
			{/if}
		</section>
		<section class="card overflow-hidden" aria-labelledby="ov-networks">
			<h2 id="ov-networks" class="px-6 pt-5 pb-2 font-display text-base font-semibold">
				{m.ov_networks()}
			</h2>
			{#if c.networks.length}
				<div class="overflow-x-auto">
					<table class="data-table">
						<thead>
							<tr>
								<th scope="col">{m.col_name()}</th>
								<th scope="col">{m.ov_ip()}</th>
								<th scope="col">{m.ov_gateway()}</th>
								<th scope="col">{m.ov_mac()}</th>
							</tr>
						</thead>
						<tbody>
							{#each c.networks as n (n.name)}
								<tr>
									<td class="font-medium">{n.name}</td>
									<td class="font-mono text-[13px]">{n.ipAddress || '–'}</td>
									<td class="font-mono text-[13px]">{n.gateway || '–'}</td>
									<td class="font-mono text-[13px]">{n.macAddress || '–'}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{:else}
				<p class="px-6 pb-5 text-sm text-ink-muted">{m.ov_no_networks()}</p>
			{/if}
		</section>

		<section class="card overflow-hidden @main-xl:col-span-2" aria-labelledby="ov-mounts">
			<h2 id="ov-mounts" class="px-6 pt-5 pb-2 font-display text-base font-semibold">
				{m.ov_mounts()}
			</h2>
			{#if c.mounts.length}
				<div class="overflow-x-auto">
					<table class="data-table">
						<thead>
							<tr>
								<th scope="col">{m.ov_mount_type()}</th>
								<th scope="col">{m.ov_mount_source()}</th>
								<th scope="col">{m.ov_mount_target()}</th>
								<th scope="col">{m.ov_mount_mode()}</th>
							</tr>
						</thead>
						<tbody>
							{#each c.mounts as mt, i (i)}
								<tr>
									<td>{mt.type}</td>
									<td class="font-mono text-[13px] break-all">{mt.name || mt.source || '–'}</td>
									<td class="font-mono text-[13px] break-all">{mt.destination}</td>
									<td>{mt.readOnly ? m.ov_mount_ro() : m.ov_mount_rw()}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{:else}
				<p class="px-6 pb-5 text-sm text-ink-muted">{m.ov_no_mounts()}</p>
			{/if}
		</section>
	{:else}
		<section class="card overflow-hidden" aria-labelledby="ov-env">
			<h2 id="ov-env" class="px-6 pt-5 pb-2 font-display text-base font-semibold">{m.ov_env()}</h2>
			{#if c.env.length}
				<div class="overflow-x-auto">
					<table class="data-table">
						<thead>
							<tr>
								<th scope="col" class="w-1/3">{m.col_name()}</th>
								<th scope="col">{m.ov_env_value()}</th>
							</tr>
						</thead>
						<tbody>
							{#each c.env as v, i (i)}
								<tr>
									<td class="font-mono text-[13px] font-medium break-all">{v.name}</td>
									<td class="font-mono text-[13px] break-all">
										{#if v.masked}
											<span class="inline-flex items-center gap-2 text-ink-muted">
												<span aria-hidden="true">••••</span>
												<span
													class="inline-flex items-center gap-1 rounded-full bg-line-soft px-2 py-0.5 font-sans text-[11px] font-semibold tracking-wide uppercase"
												>
													<EyeOff class="size-3" aria-hidden="true" />{m.ov_env_hidden()}
												</span>
											</span>
										{:else}
											{v.value}
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
				<p class="border-t border-line px-6 py-3 text-xs text-ink-faint">
					{meCloud() ? m.cloud_env_mask_note() : m.ov_env_mask_note()}
				</p>
			{:else}
				<p class="px-6 pb-5 text-sm text-ink-muted">{m.ov_no_env()}</p>
			{/if}
		</section>
	{/if}
</div>
