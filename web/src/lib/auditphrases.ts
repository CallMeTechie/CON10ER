import { m } from '#lib/i18n.ts';
import { outcomeKind, reasonId, type TenantVerb } from '#lib/auditoutcome.ts';

type Msg = (args?: Record<string, string | number>) => string;
const msgs = m as unknown as Record<string, Msg | undefined>;

/** A message by key (keys are checked by scripts/test-audit-phrases.ts). */
export function msg(key: string, args?: Record<string, string | number>): string {
	const f = msgs[key];
	return f ? f(args) : key;
}

/** Past form for done work and infinitive for attempts in the tenant audit box. */
export const tenantVerbText = (v: TenantVerb, action: string) => msg('ten_audit_' + v, { action });
export const tenantVerbInf = (v: TenantVerb, action: string) => msg('rel040_inf_' + v, { action });

/**
 * Status of a refused or failed attempt, e.g. "abgelehnt (Lizenzgrenze)";
 * undefined for a success. `tone` fits StatusChip.
 */
export function attemptStatus(
	outcome: string | undefined | null,
	reason: unknown
): { text: string; status: string; tone: 'warn' | 'error' } | undefined {
	const kind = outcomeKind(outcome);
	if (kind === 'ok') return undefined;
	const status = kind === 'denied' ? m.rel040_attempt_denied() : m.rel040_attempt_failed();
	const r = reasonId(reason);
	return {
		text: r ? m.rel040_attempt_status({ status, reason: msg('rel040_reason_' + r) }) : status,
		status,
		tone: kind === 'denied' ? 'warn' : 'error'
	};
}
