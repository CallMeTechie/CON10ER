import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import type { Tone } from '#lib/containers.ts';
import { m } from '#lib/i18n.ts';

type Schemas = components['schemas'];

export type ApprovalRequest = Schemas['ApprovalRequest'];
export type ApprovalStatus = Schemas['ApprovalStatus'];
export type ApprovalSummary = Schemas['ApprovalSummary'];
export type PlanStep = Schemas['PlanStep'];
export type AssistantStatus = Schemas['AssistantStatus'];
export type AssistantSettings = Schemas['AssistantSettings'];
export type AssistantTool = Schemas['AssistantTool'];
export type Conversation = Schemas['Conversation'];
export type ConversationDetail = Schemas['ConversationDetail'];
export type ChatMessage = Schemas['ChatMessage'];
export type ChatBlock = Schemas['ChatBlock'];

export const approvalHref = (id: string) => `/approvals/${encodeURIComponent(id)}`;

export function approvalStatusLabel(s: ApprovalStatus): string {
	return {
		pending: m.approval_status_pending,
		approved: m.approval_status_approved,
		rejected: m.approval_status_rejected,
		expired: m.approval_status_expired,
		executed: m.approval_status_executed,
		failed: m.approval_status_failed,
		cancelled: m.approval_status_cancelled
	}[s]();
}

export function approvalStatusTone(s: ApprovalStatus): Tone {
	switch (s) {
		case 'pending':
			return 'warn';
		case 'approved':
			return 'info';
		case 'executed':
			return 'ok';
		case 'failed':
		case 'rejected':
			return 'error';
		default:
			return 'neutral';
	}
}

export function stepStatusLabel(s: PlanStep['status']): string {
	return {
		pending: m.approval_step_pending,
		running: m.approval_step_running,
		succeeded: m.approval_step_succeeded,
		failed: m.approval_step_failed,
		skipped: m.approval_step_skipped
	}[s]();
}

export function stepStatusTone(s: PlanStep['status']): Tone {
	return s === 'succeeded' ? 'ok' : s === 'failed' ? 'error' : s === 'running' ? 'info' : 'neutral';
}

export function levelLabel(level: ApprovalRequest['level']): string {
	return level === 'critical' ? m.approval_level_critical() : m.approval_level_change();
}

export function categoryLabel(c: AssistantTool['category']): string {
	return {
		read: m.ai_category_read,
		change: m.ai_category_change,
		critical: m.ai_category_critical
	}[c]();
}

export function connectionLabel(c: ApprovalRequest['connection']): string {
	return { api: m.approval_conn_api, mcp: m.approval_conn_mcp, chat: m.approval_conn_chat }[c]();
}

export function actorKindLabel(k: ApprovalRequest['actorKind']): string {
	return {
		user: m.approval_actor_user,
		service: m.approval_actor_service,
		assistant: m.approval_actor_assistant
	}[k]();
}

/** Why the current user may not decide; undefined when they may. */
export function cannotDecideText(reason: string | undefined): string | undefined {
	switch (reason) {
		case undefined:
		case '':
			return undefined;
		case 'own_request':
			return m.approval_reason_own();
		case 'already_decided':
			return m.approval_reason_decided();
		case 'service_account':
			return m.approval_reason_service();
		case 'session_required':
			return m.approval_reason_session();
		case 'forbidden':
			return m.approval_reason_forbidden();
		case 'not_pending':
			return m.approval_reason_not_pending();
		default:
			return reason;
	}
}

/** Remaining time until `iso` as "mm:ss" or "h:mm:ss"; "0:00" when passed. */
export function countdown(iso: string, now: number): string {
	const left = Math.max(0, Math.floor((new Date(iso).getTime() - now) / 1000));
	const h = Math.floor(left / 3600);
	const mm = Math.floor((left % 3600) / 60);
	const ss = String(left % 60).padStart(2, '0');
	return h > 0 ? `${h}:${String(mm).padStart(2, '0')}:${ss}` : `${mm}:${ss}`;
}

/** Shared state of the header bell and the kill-switch banner. */
class ApprovalSummaryStore {
	summary = $state<ApprovalSummary | undefined>();

	async refresh(): Promise<void> {
		try {
			this.summary = await call(api.GET('/approvals/summary'));
		} catch {
			// The bell is optional; errors show on the pages themselves.
		}
	}
}

export const approvalSummary = new ApprovalSummaryStore();
