// How an audit entry reads when it was not a success (0.4.0): refused or
// failed attempts must not use the verb of done work ("hat … angelegt").
// Pure functions without imports, so scripts/test-audit-phrases.ts can test them.

/** Outcome of an audit event as stored by the server. */
export type AttemptKind = 'ok' | 'denied' | 'failed';

export function outcomeKind(outcome: string | undefined | null): AttemptKind {
	switch (outcome) {
		case 'denied':
			return 'denied';
		case 'failure':
		case 'failed':
		case 'error':
			return 'failed';
		default:
			return 'ok';
	}
}

/** Known reasons of refused attempts (audit details `reason`), as message ids. */
export type ReasonId =
	'limit' | 'license' | 'quota' | 'daily_limit' | 'internal_target' | 'ingress';

export function reasonId(reason: unknown): ReasonId | undefined {
	switch (reason) {
		case 'tenant_limit':
		case 'license_limit':
			return 'limit';
		case 'license':
		case 'license_required':
			return 'license';
		case 'plan_limit':
			return 'quota';
		case 'quota':
		case 'daily_limit':
		case 'internal_target':
		case 'ingress':
			return reason;
		default:
			return undefined;
	}
}

/** Verb of an action in the audit box of the tenant page (`ten_audit_<id>`, `rel040_inf_<id>`). */
export const TENANT_VERBS = [
	'deployed',
	'assigned',
	'unassigned',
	'created',
	'updated',
	'user_created',
	'deleted',
	'approved',
	'rejected',
	'executed',
	'requested',
	'did'
] as const;
export type TenantVerb = (typeof TENANT_VERBS)[number];

export function tenantVerb(action: string): TenantVerb {
	switch (action) {
		case 'stack.deploy':
			return 'deployed';
		case 'tenant.host.assign':
			return 'assigned';
		case 'tenant.host.unassign':
			return 'unassigned';
		case 'tenant.create':
			return 'created';
		case 'tenant.update':
			return 'updated';
		case 'user.create':
			return 'user_created';
	}
	if (action.endsWith('.create')) return 'created';
	if (action.endsWith('.update')) return 'updated';
	if (action.endsWith('.delete')) return 'deleted';
	if (action.endsWith('.approve') || action.endsWith('.approved')) return 'approved';
	if (action.endsWith('.reject')) return 'rejected';
	if (action.endsWith('.execute')) return 'executed';
	if (action.endsWith('.request')) return 'requested';
	return 'did';
}

/**
 * Message key of the dashboard phrase of an action (`dash_act_…`/`k8s_act_…`);
 * the phrase of a refused or failed attempt is `rel040_try_` + this key.
 */
export function activityKey(action: string): string | undefined {
	const [kind, ...rest] = action.split('.');
	const sub = rest.join('.');
	if (kind === 'stack' || kind === 'container') {
		const k: Record<string, string> = {
			deploy: 'dash_act_stack_deploy',
			rollback: 'dash_act_stack_rollback',
			down: 'dash_act_stack_down',
			pull: 'dash_act_stack_pull',
			create: 'dash_act_stack_create',
			delete: 'dash_act_stack_delete',
			'draft.save': 'dash_act_stack_draft',
			start: 'dash_act_start',
			stop: 'dash_act_stop',
			restart: 'dash_act_restart',
			kill: 'dash_act_kill',
			pause: 'dash_act_pause',
			unpause: 'dash_act_unpause',
			remove: 'dash_act_remove'
		};
		return k[sub];
	}
	const k: Record<string, string> = {
		'auth.login': 'dash_act_login',
		'auth.logout': 'dash_act_logout',
		'auth.setup': 'dash_act_setup',
		'system.start': 'dash_act_system_start',
		'git.sync': 'dash_act_git_sync',
		'git.deploy': 'dash_act_git_deploy',
		'image.pull': 'dash_act_image_pull',
		'image.remove': 'dash_act_image_remove',
		'job.create': 'dash_act_job_create',
		'job.finish': 'dash_act_job_finish',
		'schedule.fire': 'dash_act_schedule_fire',
		'approval.request': 'dash_act_approval_request',
		'approval.approved': 'dash_act_approval_approved',
		'approval.approve': 'dash_act_approval_approved',
		'approval.reject': 'dash_act_approval_reject',
		'approval.execute': 'dash_act_approval_execute',
		'environment.create': 'dash_act_env_create',
		'kubernetes.pod.exec': 'k8s_act_exec',
		'kubernetes.workload.restart': 'k8s_act_restart',
		'kubernetes.workload.scale': 'k8s_act_scale',
		'kubernetes.manifest.apply': 'k8s_act_apply',
		'environment.delete': 'dash_act_env_delete',
		'backup.restore': 'dash_act_backup_restore',
		'user.create': 'dash_act_user_create'
	};
	return Object.hasOwn(k, action) ? k[action] : undefined;
}

/**
 * Generic phrase of an action without its own dashboard phrase: an object
 * (message `v041_obj_<object>`, may contain {name}) and a verb (messages
 * `v041_verb_<verb>` for done work and `v041_try_<verb>` for attempts, with
 * {obj}). Every action of src/lib/auditactions.json (written by the server
 * test TestAuditActions) needs activityKey or an entry here.
 */
export const ACTIVITY_PARTS: Record<string, readonly [object: string, verb: string]> = {
	'agent.certificate.renew': ['agent_cert', 'renewed'],
	'agent.connect': ['agent_of', 'connected'],
	'agent.disconnect': ['agent_of', 'disconnected'],
	'agent.enroll': ['agent_of', 'registered'],
	'alert_rule.create': ['alert_rule', 'created'],
	'alert_rule.delete': ['alert_rule', 'deleted'],
	'alert_rule.test': ['alert_rule', 'tested'],
	'alert_rule.update': ['alert_rule', 'changed'],
	'app.catalog.create': ['app_catalog', 'created'],
	'app.catalog.delete': ['app_catalog', 'deleted'],
	'app.catalog.refresh': ['app_catalog', 'refreshed'],
	'app.catalog.update': ['app_catalog', 'changed'],
	'app.install': ['app', 'installed'],
	'app.setup.keep': ['app_address', 'kept_protected'],
	'app.setup.open': ['app_address', 'opened_all'],
	'app.setup.protect': ['app_address', 'protected'],
	'app.update': ['app', 'updated'],
	'approval.cancel': ['approval', 'withdrawn'],
	'approval.expire': ['approval', 'marked_expired'],
	'approval.hold': ['approval', 'put_on_hold'],
	'approval.pause': ['approval', 'stopped'],
	'approval.reschedule': ['approval', 'rescheduled'],
	'approval.rule.update': ['approval_rules', 'changed'],
	'approval.secret.choose': ['approval_secret', 'set'],
	'approval.secret.reveal': ['approval_secret', 'revealed'],
	'approval.split': ['approval', 'split'],
	'approval.step.complete': ['approval_step', 'completed'],
	'approval.stopped': ['approval', 'stopped'],
	'approval.undo': ['approval', 'undone'],
	'approval.wait': ['approval_dat', 'waited'],
	'assistant.access.cleanup': ['assistant_access', 'pruned'],
	'assistant.autonomy.update': ['assistant_autonomy', 'changed'],
	'assistant.chat': ['chat', 'used'],
	'assistant.disable': ['assistant', 'disabled'],
	'assistant.enable': ['assistant', 'enabled'],
	'assistant.mcp.connect': ['mcp', 'connected'],
	'assistant.provider.update': ['assistant_provider', 'changed'],
	'assistant.rules.update': ['assistant_rules', 'changed'],
	'assistant.share.limit': ['assistant_share_limit', 'checked'],
	'assistant.sharing.update': ['assistant_sharing', 'changed'],
	'assistant.settings.update': ['assistant_settings', 'changed'],
	'assistant.tool.call': ['tool', 'executed'],
	'assistant.window.create': ['window', 'created'],
	'assistant.window.delete': ['window', 'deleted'],
	'assistant.window.update': ['window', 'changed'],
	'audit.verify': ['audit_log', 'checked'],
	'auth.mfa.recovery.regenerate': ['recovery_codes', 'regenerated'],
	'auth.mfa.totp.disable': ['totp', 'disabled'],
	'auth.mfa.totp.enable': ['totp', 'enabled'],
	'auth.mfa.verify': ['second_factor', 'confirmed'],
	'auth.password.forgot': ['password_forgot', 'used'],
	'auth.password.reset': ['password_reset_link', 'used'],
	'auth.session.revoke': ['session', 'ended'],
	'auth.webauthn.delete': ['passkey', 'deleted'],
	'auth.webauthn.register': ['passkey', 'registered'],
	'backup.database_restore_instructions': ['db_restore', 'viewed'],
	'backup.policy.create': ['backup_policy', 'created'],
	'backup.policy.delete': ['backup_policy', 'deleted'],
	'backup.policy.update': ['backup_policy', 'changed'],
	'backup.repository.create': ['backup_repo', 'created'],
	'backup.repository.delete': ['backup_repo', 'deleted'],
	'backup.repository.host_key_changed': ['backup_host_key', 'accepted'],
	'backup.repository.init': ['backup_repo', 'set_up'],
	'backup.repository.update': ['backup_repo', 'changed'],
	'container.exec': ['container_cmd', 'executed'],
	'container.logs.download': ['container_logs', 'downloaded'],
	'dns.delegation.apply': ['dns_delegation', 'set_up'],
	'dns.dyndns': ['dyndns', 'updated'],
	'dns.record.create': ['dns_record', 'created'],
	'dns.record.delete': ['dns_record', 'deleted'],
	'dns.records.set': ['dns_records', 'set'],
	'dns.token.check': ['dns_token', 'checked'],
	'dns.tsig.reveal': ['tsig', 'revealed'],
	'dns.wildcard.apply': ['dns_wildcard', 'set_up'],
	'dns.zone.create': ['dns_zone', 'created'],
	'dns.zone.delete': ['dns_zone', 'deleted'],
	'dns.zone.update': ['dns_zone', 'changed'],
	'edge.kubernetes.apply': ['edge_k8s', 'set_up'],
	'edge.login': ['edge_login', 'signed_in'],
	'edge.route_user.create': ['route_user', 'created'],
	'edge.route_user.delete': ['route_user', 'deleted'],
	'edge.route_user.update': ['route_user', 'changed'],
	'edge.wildcard.create': ['wildcard_cert', 'created'],
	'edge.wildcard.delete': ['wildcard_cert', 'deleted'],
	'edge.wildcard.issue': ['wildcard_cert', 'issued'],
	'edge.wildcard.update': ['wildcard_cert', 'changed'],
	'environment.connection.update': ['env_connection', 'changed'],
	'environment.enrollment.create': ['enrollment', 'generated'],
	'environment.host_shell.disable': ['host_shell', 'disabled'],
	'environment.host_shell.enable': ['host_shell', 'enabled'],
	'environment.labels': ['env_labels', 'changed'],
	'environment.scan_settings': ['env_scan', 'changed'],
	'environment.update': ['host', 'changed'],
	'file.delete': ['file', 'deleted'],
	'file.download': ['file', 'downloaded'],
	'file.helper.pull': ['file_helper', 'pulled'],
	'file.mkdir': ['folder', 'created'],
	'file.read': ['file', 'read'],
	'file.rename': ['file', 'renamed'],
	'file.upload': ['file', 'uploaded'],
	'file.write': ['file', 'saved'],
	'gatecontrol.connect': ['gatecontrol', 'connected'],
	'gatecontrol.disconnect': ['gatecontrol', 'disconnected'],
	'gatecontrol.sync': ['gatecontrol', 'synced'],
	'gateway.pair': ['gateway', 'paired'],
	'gateway.remove': ['gateway', 'removed'],
	'gateway.setup': ['gateway', 'set_up'],
	'gateway.update': ['gateway', 'changed'],
	'git.configure': ['git_source', 'changed'],
	'git.connect': ['git_source', 'connected'],
	'git.credential.create': ['git_credential', 'created'],
	'git.credential.delete': ['git_credential', 'deleted'],
	'git.credential.update': ['git_credential', 'changed'],
	'git.disconnect': ['git_source', 'disconnected'],
	'git.request.merged': ['merge_request', 'merged'],
	'git.webhook.delete': ['webhook', 'deleted'],
	'git.webhook.rotate': ['webhook_secret', 'renewed'],
	'git.writeback': ['git_changes', 'written_back'],
	'group.create': ['group', 'created'],
	'group.delete': ['group', 'deleted'],
	'group.member.add': ['group_member_to', 'added'],
	'group.member.remove': ['group_member_from', 'removed'],
	'group.update': ['group', 'changed'],
	'groupsync.apply': ['user_groups', 'synced'],
	'handbook.feedback': ['handbook_feedback', 'given'],
	'host.shell.end': ['host_terminal', 'ended'],
	'host.shell.grant': ['host_terminal_access', 'granted'],
	'host.shell.start': ['host_terminal', 'started'],
	'idp.create': ['idp', 'created'],
	'idp.delete': ['idp', 'deleted'],
	'idp.mappings.update': ['idp_mappings', 'changed'],
	'idp.test': ['idp', 'tested'],
	'idp.update': ['idp', 'changed'],
	'incident.acknowledge': ['incident', 'acknowledged'],
	'ingress.update': ['ingress', 'changed'],
	'job.cancel': ['job', 'cancelled'],
	'license.activate': ['license', 'activated'],
	'license.addon.add': ['v090_obj_license_addon', 'added'],
	'license.addon.remove': ['v090_obj_license_addon', 'removed'],
	'license.check': ['license', 'checked'],
	'license.eol_import': ['eol_data', 'imported'],
	'license.import': ['license_file', 'imported'],
	'license.keys_import': ['license_keys', 'imported'],
	'license.remove': ['license', 'removed'],
	'monitoring.prometheus.update': ['prometheus', 'changed'],
	'network.remove': ['network', 'removed'],
	'notification.channel.create': ['notify_channel', 'created'],
	'notification.channel.delete': ['notify_channel', 'deleted'],
	'notification.channel.test': ['notify_channel', 'tested'],
	'notification.channel.update': ['notify_channel', 'changed'],
	'notification.rule.create': ['notify_rule', 'created'],
	'notification.rule.delete': ['notify_rule', 'deleted'],
	'notification.rule.update': ['notify_rule', 'changed'],
	'oauth.code_reuse': ['oauth_code_reuse', 'blocked'],
	'oauth.consent': ['oauth_access', 'granted'],
	'oauth.deny': ['oauth_access', 'blocked'],
	'oauth.refresh_reuse': ['oauth_reuse', 'blocked'],
	'oauth.revoke': ['oauth_access', 'revoked'],
	'oauth.token.issue': ['oauth_token', 'issued'],
	'proxy.certificate.retry': ['route_cert', 'rerequested'],
	'proxy.route.create': ['route', 'created'],
	'proxy.route.delete': ['route', 'deleted'],
	'proxy.route.update': ['route', 'changed'],
	'proxy.settings.update': ['proxy_settings', 'changed'],
	'registry.create': ['registry', 'created'],
	'registry.delete': ['registry', 'deleted'],
	'registry.test': ['registry', 'tested'],
	'registry.update': ['registry', 'changed'],
	'resources.prune': ['unused', 'pruned'],
	'role.binding.create': ['role_binding', 'created'],
	'role.binding.delete': ['role_binding', 'deleted'],
	'role.create': ['role', 'created'],
	'role.delete': ['role', 'deleted'],
	'role.update': ['role', 'changed'],
	'scan.assess': ['v120_obj_scan_assessment', 'created'],
	'scan.delete': ['scan', 'deleted'],
	'scan.exception.create': ['scan_exception', 'created'],
	'scan.exception.delete': ['scan_exception', 'deleted'],
	'scan.exception.update': ['scan_exception', 'changed'],
	'scan.export': ['scan', 'downloaded'],
	'scan.external.domain.add': ['v100_obj_ext_domain', 'added'],
	'scan.external.domain.delete': ['v100_obj_ext_domain', 'deleted'],
	'scan.external.domain.update': ['v100_obj_ext_domain', 'changed'],
	'scan.external.domain.verify': ['v100_obj_ext_domain', 'checked'],
	'scan.kubernetes.settings': ['v100_obj_k8s_check_settings', 'changed'],
	'scan.module.billing.export': ['v090_obj_scan_billing', 'downloaded'],
	'scan.module.book': ['v090_obj_scan_module', 'booked'],
	'scan.module.cancel': ['v090_obj_scan_module', 'cancelled'],
	'scan.module.cap': ['v090_obj_scan_module_cap', 'set'],
	'scan.module.export': ['v090_obj_scan_module_run', 'downloaded'],
	'scan.module.offer': ['v090_obj_scan_module_offer', 'changed'],
	'scan.module.run.delete': ['v090_obj_scan_module_run', 'deleted'],
	'scan.module.secret.move': ['v090_obj_moved_secret', 'moved'],
	'scan.policy.block': ['scan_block', 'blocked'],
	'scan.policy.create': ['scan_policy', 'created'],
	'scan.policy.delete': ['scan_policy', 'deleted'],
	'scan.policy.override': ['scan_policy_for', 'overridden'],
	'scan.policy.update': ['scan_policy', 'changed'],
	'schedule.create': ['schedule', 'created'],
	'schedule.delete': ['schedule', 'deleted'],
	'schedule.update': ['schedule', 'changed'],
	'service_account.create': ['service_account', 'created'],
	'service_account.delete': ['service_account', 'deleted'],
	'service_account.update': ['service_account', 'changed'],
	'settings.auth.update': ['auth_settings', 'changed'],
	'settings.scanning.update': ['v072_obj_scan_settings', 'changed'],
	'settings.scan_modules.update': ['v090_obj_scan_module_settings', 'changed'],
	'settings.system_email.delete': ['system_email', 'disabled'],
	'settings.system_email.test': ['system_email', 'tested'],
	'settings.system_email.update': ['system_email', 'changed'],
	'stack.domain.adopt': ['v073_obj_stack_routes', 'accepted'],
	'stack.domain.apply': ['stack_domains', 'applied'],
	'stack.domain.deploy_held': ['stack_domain_deploy', 'held'],
	'stack.domain.remove': ['stack_domain', 'removed'],
	'stack.recreate': ['stack_containers', 'recreated'],
	'stack.group.clear': ['v073_obj_stack_from_group', 'removed'],
	'stack.group.delete': ['v073_obj_stack_group', 'deleted'],
	'stack.group.rename': ['v073_obj_stack_group', 'renamed'],
	'stack.group.set': ['v073_obj_stack_to_group', 'assigned'],
	'stack.secret.delete': ['secret', 'deleted'],
	'stack.secret.move_to_vault': ['v050_obj_secret_vault', 'accepted'],
	'stack.secret.reveal': ['secret', 'revealed'],
	'stack.secret.set': ['secret', 'set'],
	'status_page.create': ['status_page', 'created'],
	'status_page.delete': ['status_page', 'deleted'],
	'status_page.update': ['status_page', 'changed'],
	'support.access.update': ['v060_obj_support_rules', 'changed'],
	'support.bundle': ['support_bundle', 'created'],
	'support.remote.connect': ['v060_obj_rs_connection', 'started'],
	'support.remote.end': ['v060_obj_rs_grant', 'ended'],
	'support.remote.grant': ['v060_obj_rs_grant', 'created'],
	'support.remote.note': ['v060_obj_rs_note', 'created'],
	'support.ticket.cleanup': ['v060_obj_sr_cleanup', 'executed'],
	'support.ticket.create': ['v060_obj_sr', 'created'],
	'support.ticket.download': ['v060_obj_sr_file', 'downloaded'],
	'support.ticket.escalate': ['v060_obj_sr_vendor', 'executed'],
	'support.ticket.file': ['v060_obj_sr_file', 'uploaded'],
	'support.ticket.followup': ['v060_obj_sr_followup', 'added'],
	'support.ticket.forward': ['v060_obj_sr_forward', 'executed'],
	'support.ticket.note': ['v060_obj_sr_note', 'added'],
	'support.ticket.release': ['v060_obj_sr_release', 'executed'],
	'support.ticket.reply': ['v060_obj_sr_reply', 'added'],
	'support.ticket.status': ['v060_obj_sr_status', 'changed'],
	'support.ticket.vendor': ['v060_obj_sr_vendor_reply', 'added'],
	'swarm.config.create': ['swarm_config', 'created'],
	'swarm.config.remove': ['swarm_config', 'removed'],
	'swarm.network.create': ['swarm_network', 'created'],
	'swarm.node.availability': ['swarm_node', 'changed'],
	'swarm.secret.create': ['swarm_secret', 'created'],
	'swarm.secret.remove': ['swarm_secret', 'removed'],
	'swarm.service.create': ['swarm_service', 'created'],
	'swarm.service.image': ['swarm_service_image', 'changed'],
	'swarm.service.remove': ['swarm_service', 'removed'],
	'swarm.service.restart': ['swarm_service', 'restarted'],
	'swarm.service.resume': ['swarm_service', 'resumed'],
	'swarm.service.rollback': ['swarm_service', 'rolled_back'],
	'swarm.service.scale': ['swarm_service', 'scaled'],
	'swarm.stack.deploy': ['swarm_stack', 'deployed'],
	'swarm.stack.remove': ['swarm_stack', 'removed'],
	'tenant.address.assign': ['ip', 'assigned'],
	'tenant.address.create': ['ip', 'created'],
	'tenant.address.delete': ['ip', 'deleted'],
	'tenant.create': ['tenant', 'created'],
	'tenant.delete': ['tenant', 'deleted'],
	'tenant.host.assign': ['host', 'assigned'],
	'tenant.host.unassign': ['host_assignment', 'lifted'],
	'tenant.scanning.assessment': ['v120_obj_scan_assessment_auto', 'changed'],
	'tenant.scanning.update': ['v072_obj_tenant_scan_settings', 'changed'],
	'tenant.suspend': ['tenant', 'suspended'],
	'tenant.switch': ['tenant_to', 'switched'],
	'tenant.update': ['tenant', 'changed'],
	'terminal.recording.download': ['recording', 'downloaded'],
	'tls.renew': ['tls_cert', 'renewed'],
	'tls.update': ['tls', 'changed'],
	'token.create': ['token', 'created'],
	'token.revoke': ['token', 'revoked'],
	'update.agent': ['agent_on', 'updated'],
	'update.check': ['updates', 'searched'],
	'update.server': ['con10er', 'updated'],
	'update.settings': ['update_settings', 'changed'],
	'uptime_check.create': ['uptime_check', 'created'],
	'uptime_check.delete': ['uptime_check', 'deleted'],
	'uptime_check.update': ['uptime_check', 'changed'],
	'user.avatar.delete': ['avatar_of', 'deleted'],
	'user.avatar.update': ['avatar_of', 'uploaded'],
	'user.delete': ['account', 'deleted'],
	'user.email.change': ['email_of', 'changed'],
	'user.email.confirm': ['email_of', 'acknowledged'],
	'user.email.revert': ['v0100_obj_email_change_of', 'undone'],
	'user.identity.link': ['identity', 'linked'],
	'user.identity.unlink': ['identity', 'unlinked'],
	'user.invite.accept': ['v0100_obj_invitation_for', 'acknowledged'],
	'user.invite.resend': ['v0100_obj_invitation_for', 'renewed'],
	'user.password.change': ['password_of', 'changed'],
	'user.profile.update': ['profile_of', 'changed'],
	'user.update': ['account', 'changed'],
	'vault.entry.create': ['v050_obj_vault_entry', 'created'],
	'vault.entry.delete': ['v050_obj_vault_entry', 'deleted'],
	'vault.entry.rotate': ['v050_obj_vault_value', 'renewed'],
	'vault.entry.test': ['v050_obj_vault_entry', 'tested'],
	'vault.entry.use': ['v050_obj_vault_entry', 'used'],
	'vault.entry.update': ['v050_obj_vault_entry', 'changed'],
	'viewas.blocked': ['v060_obj_view_request', 'executed'],
	'viewas.confirm': ['v060_obj_view_password', 'confirmed'],
	'viewas.end': ['v060_obj_view', 'ended'],
	'viewas.extend': ['v060_obj_view', 'extended'],
	'viewas.page': ['v060_obj_view_page', 'viewed'],
	'viewas.start': ['v060_obj_view', 'started'],
	'viewas.tool': ['v060_obj_view_tool', 'used'],
	'volume.remove': ['volume', 'removed'],
	// CON10ER Cloud (0.11.0)
	'audit.anchor': ['v120_obj_audit_anchor', 'saved'],
	'audit.convert': ['v120_obj_audit_names', 'moved'],
	'audit.personal.erase': ['v120_obj_audit_person', 'deleted'],
	'audit.personal.expire': ['v120_obj_audit_old', 'deleted'],
	'audit.personal.settings': ['v120_obj_audit_limit', 'changed'],
	'audit.reveal': ['v120_obj_audit_names', 'viewed'],
	'audit.export': ['v110_obj_audit_export', 'downloaded'],
	'cloud.cleanup': ['v120_obj_cloud_rest', 'removed'],
	'cloud.host.add': ['v120_obj_cloud_host', 'added'],
	'cloud.host.remove': ['v120_obj_cloud_host', 'removed'],
	'cloud.host.update': ['v120_obj_cloud_host', 'changed'],
	'cloud.leftover.delete': ['v150_obj_cloud_leftover', 'deleted'],
	'cloud.move.cancel': ['v150_obj_cloud_move', 'cancelled'],
	'cloud.move.start': ['v150_obj_cloud_move', 'started'],
	'cloud.settings.update': ['v120_obj_cloud_settings', 'changed'],
	'cloud.shop.confirm': ['v110_obj_shop_password', 'confirmed'],
	'cloud.shop.connect': ['v110_obj_shop_link', 'connected'],
	'cloud.shop.disconnect': ['v110_obj_shop_link', 'disconnected'],
	'cloud.shop.rotate': ['v110_obj_shop_token', 'renewed'],
	'cloud.tenant.create': ['v110_obj_cloud_tenant', 'created'],
	'cloud.tenant.delete': ['v110_obj_cloud_tenant', 'deleted'],
	'cloud.tenant.invite': ['v110_obj_cloud_invite', 'renewed'],
	'cloud.tenant.state': ['v110_obj_cloud_state', 'changed'],
	'cloud.tenant.update': ['v110_obj_cloud_tenant', 'changed'],
	// Komplettsicherung (0.7.0)
	'fullbackup.check': ['v070_obj_fb_file', 'checked'],
	'fullbackup.create': ['v070_obj_fb_file', 'created'],
	'fullbackup.delete': ['v070_obj_fb_file', 'deleted'],
	'fullbackup.download': ['v070_obj_fb_file', 'downloaded'],
	'fullbackup.import': ['v070_obj_fb_file', 'imported'],
	'fullbackup.import.unlock': ['v070_obj_fb_file', 'unlocked'],
	'fullbackup.key.passphrase': ['v070_obj_fb_passphrase', 'changed'],
	'fullbackup.key.recovery': ['v070_obj_fb_recovery', 'regenerated'],
	'fullbackup.key.setup': ['v070_obj_fb_key', 'set_up'],
	'fullbackup.schedule.update': ['v070_obj_fb_schedule', 'changed'],
	'fullbackup.server.create': ['v070_obj_fb_server_file', 'created'],
	'fullbackup.server.restore': ['v070_obj_fb_server_file', 'imported'],
	'fullbackup.tenant.export': ['v070_obj_fb_tenant_file', 'created'],
	'fullbackup.tenant.remind': ['v070_obj_fb_reminder', 'reminded'],
	'fullbackup.test_restore': ['v070_obj_fb_file', 'tested'],
	'fullbackup.undo': ['v070_obj_fb_import', 'rolled_back']
};

/** Message key of an object: `v041_obj_<object>`, or the object itself when it already is a key (`v050_obj_…`). */
export function objectKey(object: string): string {
	return /^v\d+_obj_/.test(object) ? object : 'v041_obj_' + object;
}

export function activityParts(action: string): { object: string; verb: string } | undefined {
	if (!Object.hasOwn(ACTIVITY_PARTS, action)) return undefined;
	const [object, verb] = ACTIVITY_PARTS[action]!;
	return { object, verb };
}
