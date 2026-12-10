/** Labels and styles for scan policies, exceptions and the deploy check. */
import type { ScanPolicy, ScanPolicyAction } from '#lib/api/client.ts';
import { getLocale, m } from '#lib/i18n.ts';

export const ACTIONS: ScanPolicyAction[] = ['show', 'warn', 'block'];

export function actionLabel(a: ScanPolicyAction, short = false): string {
	switch (a) {
		case 'block':
			return m.scan2_action_block();
		case 'warn':
			return m.scan2_action_warn();
		default:
			return short ? m.scan2_action_show_short() : m.scan2_action_show();
	}
}

/** Badge classes of an action (colours of the mockups). */
export function actionBadge(a: ScanPolicyAction): string {
	switch (a) {
		case 'block':
			return 'bg-chip-error text-danger-ink';
		case 'warn':
			return 'bg-chip-warn text-[#92400e]';
		default:
			return 'bg-[#f1f3f7] text-[#344054]';
	}
}

/** Text colour of a chosen action in the segmented control. */
export function actionInk(a: ScanPolicyAction): string {
	switch (a) {
		case 'block':
			return 'text-danger-ink';
		case 'warn':
			return 'text-[#92400e]';
		default:
			return 'text-ink';
	}
}

/** Badge classes of a severity. */
export function severityBadge(sev: string | undefined): string {
	switch ((sev ?? '').toLowerCase()) {
		case 'critical':
			return 'bg-chip-error text-danger-ink';
		case 'high':
			return 'bg-chip-warn text-[#92400e]';
		default:
			return 'bg-[#f1f3f7] text-[#344054]';
	}
}

/** Name of a policy's scope for headings, e.g. "env=prod", "Stack shop-prod", "Standard". */
export function policyTitle(p: ScanPolicy): string {
	switch (p.scope) {
		case 'stack':
			return m.scan2_scope_stack_name({ name: p.stackName ?? '–' });
		case 'label':
			return p.label.join(', ');
		default:
			return m.scan2_scope_default();
	}
}

/** Date only, e.g. 02.03.2027. */
export function formatDay(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en-GB' : 'de-DE', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	}).format(d);
}

/** Whole days until a date (negative when past). */
export function daysLeft(value: string): number {
	return Math.ceil((new Date(value).getTime() - Date.now()) / 86_400_000);
}

/** yyyy-mm-dd of a date in local time, for date inputs. */
export function dateInputValue(d: Date): string {
	const p = (n: number) => String(n).padStart(2, '0');
	return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}
