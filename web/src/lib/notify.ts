/**
 * Notification channels and rules (M6). The field lists mirror the configuration structs of
 * internal/notify; fields marked secret are write-only (the server only says whether a value
 * is stored).
 */
import type { components } from './api/schema';
import type { Tone } from '#lib/containers.ts';
import { m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type NotificationChannel = Schemas['NotificationChannel'];
export type NotificationRule = Schemas['NotificationRule'];
export type NotificationEventInfo = Schemas['NotificationEventInfo'];
export type NotificationSeverity = Schemas['NotificationSeverity'];
export type ChannelKind = NotificationChannel['kind'];

export const CHANNEL_KINDS: ChannelKind[] = [
	'webhook',
	'ntfy',
	'gotify',
	'slack',
	'discord',
	'teams',
	'matrix',
	'email',
	'user_email'
];

export const NOTIFY_SEVERITIES: NotificationSeverity[] = ['info', 'warning', 'error', 'critical'];

export type FieldType = 'text' | 'url' | 'number' | 'select' | 'list' | 'headers' | 'priorities';

export interface FieldDef {
	key: string;
	type: FieldType;
	label: () => string;
	hint?: () => string;
	required?: boolean;
	/** Write-only: never returned by the server. */
	secret?: boolean;
	placeholder?: string;
	options?: { value: string; label: () => string }[];
	/** Priority range for `priorities`. */
	min?: number;
	max?: number;
}

export const CHANNEL_FIELDS: Record<ChannelKind, FieldDef[]> = {
	webhook: [
		{
			key: 'url',
			type: 'url',
			label: m.notify_f_url,
			required: true,
			secret: true,
			placeholder: 'https://example.com/hooks/con10er',
			hint: m.notify_f_webhook_url_hint
		},
		{
			key: 'secret',
			type: 'text',
			label: m.notify_f_hmac,
			secret: true,
			hint: m.notify_f_hmac_hint
		},
		{
			key: 'authorization',
			type: 'text',
			label: m.notify_f_authorization,
			secret: true,
			placeholder: 'Bearer …',
			hint: m.notify_f_authorization_hint
		},
		{ key: 'headers', type: 'headers', label: m.notify_f_headers, hint: m.notify_f_headers_hint }
	],
	ntfy: [
		{
			key: 'server',
			type: 'url',
			label: m.notify_f_server,
			placeholder: 'https://ntfy.sh',
			hint: m.notify_f_ntfy_server_hint
		},
		{
			key: 'topic',
			type: 'text',
			label: m.notify_f_topic,
			required: true,
			secret: true,
			hint: m.notify_f_topic_hint
		},
		{ key: 'token', type: 'text', label: m.notify_f_token_optional, secret: true },
		{ key: 'priorities', type: 'priorities', label: m.notify_f_priorities, min: 1, max: 5 }
	],
	gotify: [
		{
			key: 'url',
			type: 'url',
			label: m.notify_f_server,
			required: true,
			placeholder: 'https://gotify.example.com'
		},
		{
			key: 'token',
			type: 'text',
			label: m.notify_f_app_token,
			required: true,
			secret: true
		},
		{ key: 'priorities', type: 'priorities', label: m.notify_f_priorities, min: 0, max: 10 }
	],
	slack: [
		{
			key: 'webhookUrl',
			type: 'url',
			label: m.notify_f_webhook_url,
			required: true,
			secret: true,
			placeholder: 'https://hooks.slack.com/services/…',
			hint: m.notify_f_slack_hint
		}
	],
	discord: [
		{
			key: 'webhookUrl',
			type: 'url',
			label: m.notify_f_webhook_url,
			required: true,
			secret: true,
			placeholder: 'https://discord.com/api/webhooks/…'
		},
		{ key: 'username', type: 'text', label: m.notify_f_username_display }
	],
	teams: [
		{
			key: 'url',
			type: 'url',
			label: m.notify_f_webhook_url,
			required: true,
			secret: true,
			hint: m.notify_f_teams_hint
		}
	],
	matrix: [
		{
			key: 'homeserver',
			type: 'url',
			label: m.notify_f_homeserver,
			required: true,
			placeholder: 'https://matrix.example.org'
		},
		{
			key: 'accessToken',
			type: 'text',
			label: m.notify_f_access_token,
			required: true,
			secret: true
		},
		{
			key: 'roomId',
			type: 'text',
			label: m.notify_f_room_id,
			required: true,
			placeholder: '!abcdef:example.org',
			hint: m.notify_f_room_id_hint
		}
	],
	email: [
		{
			key: 'host',
			type: 'text',
			label: m.notify_f_smtp_host,
			required: true,
			placeholder: 'smtp.example.com'
		},
		{
			key: 'tls',
			type: 'select',
			label: m.notify_f_tls,
			required: true,
			options: [
				{ value: 'starttls', label: m.notify_f_tls_starttls },
				{ value: 'tls', label: m.notify_f_tls_tls },
				{ value: 'none', label: m.notify_f_tls_none }
			]
		},
		{ key: 'port', type: 'number', label: m.notify_f_port, hint: m.notify_f_port_hint },
		{ key: 'username', type: 'text', label: m.notify_f_username },
		{ key: 'password', type: 'text', label: m.notify_f_password, secret: true },
		{
			key: 'from',
			type: 'text',
			label: m.notify_f_from,
			required: true,
			placeholder: 'CON10ER <alerts@example.com>'
		},
		{
			key: 'to',
			type: 'list',
			label: m.notify_f_to,
			required: true,
			hint: m.notify_f_to_hint
		}
	],
	user_email: [
		{
			key: 'users',
			type: 'list',
			label: m.prof_channel_users,
			required: true,
			hint: m.prof_channel_users_hint
		}
	]
};

export function channelKindLabel(k: string): string {
	switch (k) {
		case 'webhook':
			return 'Webhook';
		case 'ntfy':
			return 'ntfy';
		case 'gotify':
			return 'Gotify';
		case 'slack':
			return 'Slack';
		case 'discord':
			return 'Discord';
		case 'teams':
			return 'Microsoft Teams';
		case 'matrix':
			return 'Matrix';
		case 'email':
			return m.notify_kind_email();
		case 'user_email':
			return m.prof_kind_user_email();
	}
	return k;
}

export function notifySeverityLabel(s: NotificationSeverity): string {
	switch (s) {
		case 'info':
			return m.notify_sev_info();
		case 'warning':
			return m.notify_sev_warning();
		case 'error':
			return m.notify_sev_error();
		case 'critical':
			return m.notify_sev_critical();
	}
	return s;
}

export function notifySeverityTone(s: NotificationSeverity): Tone {
	switch (s) {
		case 'info':
			return 'info';
		case 'warning':
			return 'warn';
		default:
			return 'error';
	}
}

/** Translated label of an event; unknown events use the server's description. */
export function eventLabel(name: string, fallback?: string): string {
	switch (name) {
		case 'job.failed':
			return m.notify_ev_job_failed();
		case 'scan.completed':
			return m.notify_ev_scan_completed();
		case 'image.update_available':
			return m.notify_ev_image_update();
		case 'stack.deploy.succeeded':
			return m.notify_ev_deploy_ok();
		case 'stack.deploy.failed':
			return m.notify_ev_deploy_failed();
		case 'git.sync.failed':
			return m.notify_ev_git_failed();
		case 'agent.connected':
			return m.notify_ev_agent_connected();
		case 'agent.disconnected':
			return m.notify_ev_agent_disconnected();
		case 'auth.lockout':
			return m.notify_ev_lockout();
	}
	return fallback ?? name;
}

/** Label of a rule's event pattern ("*", "stack.*" or an event name). */
export function patternLabel(p: string, events: NotificationEventInfo[] | undefined): string {
	if (p === '*') return m.notify_events_all();
	if (p.endsWith('.*')) return m.notify_events_group({ group: p.slice(0, -2) });
	return eventLabel(p, events?.find((e) => e.name === p)?.description);
}

/** First segment of an event name: the group used for wildcards ("stack" for stack.*). */
export function eventGroup(name: string): string {
	return name.split('.', 1)[0] ?? name;
}
