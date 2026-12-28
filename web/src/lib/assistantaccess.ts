/**
 * What a finished plan of the assistant set up: the stacks and the DNS records
 * the box "Zugang" of the plan card shows. Values of secrets are never in a plan.
 */
import type { components } from './api/schema';

type PlanStep = Pick<
	components['schemas']['PlanStep'],
	'tool' | 'status' | 'arguments' | 'result' | 'target'
>;

export interface DnsEntry {
	name: string;
	type: string;
	value: string;
}

const SETUP_TOOLS = ['app_install', 'app_publish_verify', 'stack_deploy'];

const field = (v: unknown, key: string): unknown =>
	v && typeof v === 'object' ? (v as Record<string, unknown>)[key] : undefined;

/** The stack of a step: from its result, else its arguments (not a reference to another step). */
export function stepStackId(s: Pick<PlanStep, 'arguments' | 'result'>): string {
	for (const id of [field(s.result, 'stackId'), field(s.arguments, 'stackId')])
		if (typeof id === 'string' && id && !id.startsWith('$')) return id;
	return '';
}

/** Stacks a plan installed or deployed, and the DNS records it set at the provider. */
export function planAccess(steps: PlanStep[]): { stacks: string[]; dns: DnsEntry[] } {
	const stacks = new Set<string>();
	const dns = new Map<string, DnsEntry>();
	const add = (name: unknown, type: unknown, value: unknown) => {
		if (typeof name !== 'string' || typeof type !== 'string' || typeof value !== 'string') return;
		dns.set(`${name} ${type} ${value}`, { name, type, value });
	};
	for (const s of steps) {
		if (s.status !== 'succeeded') continue;
		if (SETUP_TOOLS.includes(s.tool)) {
			const id = stepStackId(s);
			if (id) stacks.add(id);
		}
		if (s.tool === 'app_publish_dns') {
			// "name TYPE value" for each record.
			const set = field(s.result, 'set');
			if (Array.isArray(set))
				for (const r of set) {
					const [name, type, value] = String(r).split(' ');
					add(name, type, value);
				}
		} else if (s.tool === 'domains_dns') {
			const records = field(s.result, 'records');
			if (Array.isArray(records))
				for (const r of records) add(field(r, 'name'), field(r, 'type'), field(r, 'value'));
		}
	}
	return { stacks: [...stacks], dns: [...dns.values()] };
}
