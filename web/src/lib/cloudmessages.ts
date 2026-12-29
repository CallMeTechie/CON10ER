/**
 * Notes for the operator of CON10ER Cloud in the language of the interface: the server sends a
 * code and values next to its German text, which stays for everything unknown here.
 */
import type { components } from '#lib/api/schema.d.ts';
import { m } from '#lib/i18n.ts';

type CloudMessage = components['schemas']['CloudMessage'];
type Params = Record<string, string>;

const MESSAGES: Record<string, (p: Params) => string> = {
	no_host: () => m.cloud_w_no_host(),
	no_place: () => m.cloud_w_no_place(),
	nearly_full: (p) => m.cloud_w_nearly_full({ percent: p.percent ?? '' }),
	no_wildcard: (p) => m.cloud_w_no_wildcard({ domain: p.domain ?? '' }),
	backup_no_target: () => m.cloud_w_backup_no_target(),
	backup_target_gone: () => m.cloud_w_backup_target_gone(),
	backup_no_host: () => m.cloud_w_backup_no_host(),
	backup_failed: (p) => m.cloud_w_backup_failed({ count: p.count ?? '' }),
	host_offline: () => m.cloud_w_host_offline(),
	host_disk: (p) => m.cloud_w_host_disk({ percent: p.percent ?? '' }),
	host_memory: (p) => m.cloud_w_host_memory({ percent: p.percent ?? '' }),
	measure_failed: () => m.cloud_w_measure_failed(),
	host_no_place: () => m.cloud_w_host_no_place(),
	check_no_agent: () => m.cloud_c_no_agent(),
	check_tenant: () => m.cloud_c_tenant(),
	check_offline: () => m.cloud_c_offline(),
	check_docker: () => m.cloud_c_docker(),
	check_runtime: () => m.cloud_c_runtime(),
	check_swarm: () => m.cloud_c_swarm(),
	check_userns: () => m.cloud_c_userns(),
	check_isolation: () => m.cloud_c_isolation({ setting: '"userns-remap": "default"' }),
	check_networks: (p) => m.cloud_c_networks({ count: p.count ?? '', min: p.min ?? '' }),
	check_disk: () => m.cloud_c_disk(),
	check_manual: () => m.cloud_c_manual(),
	check_skipped: (p) => m.cloud_c_skipped({ image: p.image ?? '' }),
	check_create: (p) => m.cloud_c_create({ error: p.error ?? '' }),
	check_start: (p) => m.cloud_c_start({ error: p.error ?? '' }),
	check_docker_api: () => m.cloud_c_docker_api(),
	check_metadata: () => m.cloud_c_metadata(),
	check_ssh: () => m.cloud_c_ssh(),
	check_ipv6: () => m.cloud_c_ipv6(),
	check_ntp: (p) => m.cloud_c_ntp({ server: p.server ?? '' })
};

/** Text of a warning; `text` is what an older server sends alone. */
export function cloudMessageText(d: CloudMessage | undefined, text = ''): string {
	return (d && MESSAGES[d.code]?.(d.params)) || d?.text || text;
}

const KINDS: Record<string, () => string> = {
	memory: m.cloud_on_kind_memory,
	cpu: m.cloud_on_kind_cpu,
	disk: m.cloud_on_kind_disk,
	containers: m.cloud_on_kind_containers
};

type OperatorText = { title: string; text: string };

const NOTICES: Record<string, (p: Params) => OperatorText> = {
	cloud_full: () => ({ title: m.cloud_on_cloud_full(), text: m.cloud_on_cloud_full_text() }),
	backup_failed: (p) =>
		p.count
			? {
					title: m.cloud_on_backup_failed(),
					text: [
						m.cloud_on_backup_failed_text({ count: p.count }),
						p.failed && m.cloud_on_backup_error({ stacks: p.failed }),
						p.tooBig && m.cloud_on_backup_big({ stacks: p.tooBig }),
						p.tooLong && m.cloud_on_backup_long({ stacks: p.tooLong })
					]
						.filter(Boolean)
						.join(' ')
				}
			: { title: m.cloud_on_backup_target(), text: m.cloud_w_backup_target_gone() },
	orphan: (p) => ({
		title: m.cloud_on_orphan(),
		text: m.cloud_on_orphan_text({ stack: p.stack ?? '' })
	}),
	orphan_unknown: (p) => ({
		title: m.cloud_on_orphan_unknown(),
		text: m.cloud_on_orphan_unknown_text({ project: p.project ?? '' })
	}),
	stack_limit: (p) => ({
		title: m.cloud_on_stack_limit(),
		text: m.cloud_on_stack_limit_text({
			tenant: p.tenant ?? '',
			stack: p.stack ?? '',
			what: KINDS[p.kind ?? '']?.() ?? p.kind ?? '',
			value: p.value ?? '',
			limit: p.limit ?? ''
		})
	}),
	delete_unwarned: (p) => ({
		title: m.cloud_on_delete_unwarned(),
		text: m.cloud_on_delete_unwarned_text({ tenant: p.tenant ?? '' })
	}),
	hold_failed: (p) => ({
		title: m.cloud_on_hold_failed(),
		text: m.cloud_on_hold_failed_text({ tenant: p.tenant ?? '' })
	}),
	resume_failed: (p) => ({
		title: m.cloud_on_resume_failed(),
		text: m.cloud_on_resume_failed_text({ stack: p.stack ?? '', tenant: p.tenant ?? '' })
	}),
	domain_conflict: (p) => ({
		title: m.cloud_on_domain_conflict(),
		text: m.cloud_on_domain_conflict_text({ domains: p.domains ?? '', tenant: p.tenant ?? '' })
	}),
	host_disk: (p) => ({
		title: m.cloud_on_host_disk(),
		text: m.cloud_on_host_disk_text({
			host: p.host ?? '',
			free: p.free ?? '',
			total: p.total ?? ''
		})
	}),
	measure: (p) => ({
		title: m.cloud_on_measure(),
		text: m.cloud_on_measure_text({ host: p.host ?? '', count: p.count ?? '' })
	}),
	move_done: (p) => ({
		title: m.cloud_on_move_done({ host: p.host ?? '' }),
		text: m.cloud_on_move_done_text({ moved: p.moved ?? '' })
	}),
	move_failed: (p) => ({
		title: m.cloud_on_move_failed({ host: p.host ?? '' }),
		text: m.cloud_on_move_failed_text({ moved: p.moved ?? '', failed: p.failed ?? '' })
	}),
	move_canceled: (p) => ({
		title: m.cloud_on_move_canceled({ host: p.host ?? '' }),
		text: m.cloud_on_move_done_text({ moved: p.moved ?? '' })
	}),
	move_stuck: (p) => ({
		title: m.cloud_on_move_stuck(),
		text: m.cloud_on_move_stuck_text({ what: p.what ?? '', host: p.host ?? '' })
	}),
	move_leftover: (p) => ({
		title: m.cloud_on_move_leftover(),
		text: m.cloud_on_move_leftover_text({ host: p.host ?? '' })
	}),
	storage_full: (p) => ({
		title: m.cloud_on_storage_full(),
		text: m.cloud_on_storage_full_text({
			tenant: p.tenant ?? '',
			used: p.used ?? '',
			limit: p.limit ?? ''
		})
	})
};

/** Title and text of a notice in the operator's inbox. Notices without `params` are older. */
export function operatorNotice(data: Record<string, unknown>): OperatorText {
	const params = data.params as Params | undefined;
	return (
		(params && NOTICES[String(data.event)]?.(params)) || {
			title: String(data.title ?? ''),
			text: String(data.message ?? '')
		}
	);
}
